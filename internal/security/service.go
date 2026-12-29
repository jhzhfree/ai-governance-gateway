package security

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed console.html
var console []byte

type Service struct {
	registry           *Registry
	endpoint, revision string
	db                 *pgxpool.Pool
	identities         map[string]Principal
	policy             string
}

const base = "/api/v1/security/"

func New(db *pgxpool.Pool, config []byte) (*Service, error) {
	var ids map[string]Principal
	if err := decode(strings.NewReader(string(config)), &ids); err != nil || len(ids) == 0 {
		return nil, errors.New("invalid security policy")
	}
	for uri, p := range ids {
		if !strings.HasPrefix(uri, "spiffe://") || p.Tenant == "" || p.Subject == "" || p.Application == "" || (!p.IAMReporter && !p.IAMOverview && !p.Reviewer && p.Agent == "") || ((p.IAMReporter || p.IAMOverview) && (p.Reviewer || p.RouteAdmin || p.Agent != "" || len(p.Tools) > 0)) {
			return nil, errors.New("invalid principal")
		}
		for _, t := range p.Tools {
			if t.ID == "" || t.Version == "" || t.Resource == "" || (t.Environment != "production" && t.Environment != "test") {
				return nil, errors.New("invalid tool")
			}
		}
	}
	return &Service{db: db, identities: ids, policy: "v1-" + digest(ids)}, nil
}
func decode(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}
func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.PeerCertificates[0].URIs) != 1 {
		w.WriteHeader(401)
		return
	}
	p, ok := s.identities[r.TLS.PeerCertificates[0].URIs[0].String()]
	if !ok {
		w.WriteHeader(403)
		return
	}
	if (p.IAMReporter || p.IAMOverview) &&
		!(p.IAMReporter && r.Method == "POST" && r.URL.Path == base+"iam/revocation") &&
		!(p.IAMOverview && r.Method == "GET" && (r.URL.Path == base+"iam/overview" || r.URL.Path == base+"iam/inbox") && r.URL.RawQuery == "") {
		w.WriteHeader(403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	if r.Method == "GET" && r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(console)
		return
	}
	if !strings.HasPrefix(r.URL.Path, base) {
		w.WriteHeader(404)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, base)
	if path == "proxy/controls" && r.Method == "GET" {
		s.controls(ctx, w, r, p)
		return
	}
	if r.Method == "GET" {
		s.get(ctx, w, p, path)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	// Custom header prevents cross-origin form submissions with browser mTLS.
	if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Security-Request") != "1" {
		w.WriteHeader(415)
		return
	}
	if path == "iam/revocation" {
		s.iamReceipt(ctx, w, r, p)
		return
	}
	if path == "audit/incidents/rule" {
		s.setRisk(ctx, w, r, p)
		return
	}
	if path == "audit/incidents/response" {
		s.response(ctx, w, r, p)
		return
	}
	if path == "audit/incidents/link" {
		s.linkIncident(ctx, w, r, p)
		return
	}
	if path == "proxy/controls" {
		s.controls(ctx, w, r, p)
		return
	}
	if path == "proxy/limits/preview" {
		s.preview(ctx, w, r, p)
		return
	}
	if path == "proxy/limits" {
		s.limits(ctx, w, r, p)
		return
	}
	var q Request
	if decode(http.MaxBytesReader(w, r.Body, 65536), &q) != nil {
		w.WriteHeader(400)
		return
	}
	if q.Operation != "" && (path != "proxy" || q.Operation != "status") {
		w.WriteHeader(400)
		return
	}
	var route Route
	var access entitlement
	if path == "proxy" {
		var ok bool
		route, ok = s.registry.find(p, q.Tool)
		if !ok {
			s.rejectProxy(ctx, w, p, 403, "ROUTE_NOT_PERMITTED", "")
			return
		}
		if q.Mode != route.Mode {
			s.rejectProxy(ctx, w, p, 403, "MODE_MISMATCH", route.scope())
			return
		}
		plainMCP := route.Kind == "api" || route.Kind == "mcp" && route.AKB == nil
		if r.URL.RawQuery != "" || q.Action != "" || q.Resource != "" || q.Version != "" || q.Execution == "" || len(q.Execution) > 128 ||
			(route.AKB != nil && (len([]rune(q.Text)) > 80 || q.Args != nil)) || (plainMCP && q.Text != "") || (!plainMCP && (strings.TrimSpace(q.Text) == "" || len(q.Args) > 0)) {
			w.WriteHeader(400)
			return
		}
		var status int
		access, status = s.registry.verify(ctx, r, p, route, q.Execution)
		if status == 401 || status == 403 {
			reason := "IAM_DENIED"
			if status == 401 {
				reason = "CREDENTIAL_REQUIRED"
			}
			s.rejectProxy(ctx, w, p, status, reason, route.scope())
			return
		}
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		q.Tool, q.Version, q.Resource, q.Action = route.scope(), route.Version, route.Resource, route.Action
		if q.Operation == "status" {
			if route.EAC == nil || q.Approval != "" || q.Args != nil {
				w.WriteHeader(400)
				return
			}
			s.checkReceipt(w, ctx, p, route, q, access)
			return
		}
		if route.EAC != nil {
			for name := range q.Args {
				if strings.EqualFold(name, "key") {
					w.WriteHeader(400)
					return
				}
			}
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	var state routeState
	d := decide(0, "CLEAN")
	switch path {
	case "detect/input", "detect/output", "mcp/check-result", "rag/check":
		if strings.TrimSpace(q.Text) == "" {
			w.WriteHeader(400)
			return
		}
		if code := detect(q.Text, path != "detect/input"); code != "" {
			d = decide(100, code)
		}
	case "proxy", "agent/authorize-action", "mcp/authorize", "approvals", "execution-grants/redeem":
		if p.Reviewer || q.Execution == "" || len(q.Execution) > 128 || q.Tool == "" || (path != "proxy" && (q.Text != "" || strings.HasPrefix(q.Tool, "proxy:"))) {
			w.WriteHeader(400)
			return
		}
		if blocked, e := held(ctx, tx, p); e != nil {
			w.WriteHeader(503)
			return
		} else if blocked {
			d = decide(100, "AGENT_ISOLATED")
			break
		}
		redeem := path == "execution-grants/redeem" || (path == "proxy" && q.Approval != "")
		id := q.Approval
		q.Approval = ""
		if path == "proxy" {
			state, err = routeLock(ctx, tx, p, route.scope())
			if err != nil {
				w.WriteHeader(503)
				return
			}
			route.rules = state.Rules
			if !state.Paused && len(q.Text) > state.Limit {
				d = decide(100, "ROUTE_INPUT_LIMIT")
				break
			}
			if state.Paused {
				d = decide(100, "ROUTE_PAUSED")
				break
			}
		}
		fields := []any{p, q, s.policy, access}
		if path == "proxy" {
			fields = append(fields, state.Revision)
		}
		binding := digest(fields)
		d = evaluate(p, q)
		if code := Detect(q.Text); code != "" {
			d = decide(100, code)
		} else if code := route.rules.check(q.Text); code != "" {
			d = decide(100, code)
		}
		if d.Decision != "BLOCK" && s.endpoint != "" {
			allowed, e := s.overlay(ctx, p, q, d)
			if e != nil {
				w.WriteHeader(503)
				return
			}
			if !allowed {
				d = decide(100, "OPA_DENIED")
			}
		}
		if redeem {
			if d.Decision != "APPROVAL" || id == "" {
				d = decide(100, "INVALID_GRANT")
			} else {
				var found string
				err = tx.QueryRow(ctx, `UPDATE sec_approval SET state='redeemed' WHERE tenant=$1 AND id=$2 AND binding=$3 AND state='approved' AND expires>clock_timestamp() RETURNING id`, p.Tenant, id, binding).Scan(&found)
				if errors.Is(err, pgx.ErrNoRows) {
					err = nil
					d = decide(100, "INVALID_GRANT")
				} else {
					d.Decision = "ALLOW"
					d.Reason = "REDEEMED"
					d.Approval = id
				}
			}
		} else if d.Decision == "APPROVAL" {
			err = tx.QueryRow(ctx, `INSERT INTO sec_approval AS a(id,tenant,subject,execution,binding,policy,summary,state) VALUES($1,$2,$3,$4,$5,$6,$7,'pending')
 ON CONFLICT(tenant,subject,execution) DO UPDATE SET binding=a.binding WHERE a.binding=excluded.binding AND a.state IN ('pending','approved') AND a.expires>clock_timestamp() RETURNING id`, rand.Text(), p.Tenant, p.Subject, q.Execution, binding, s.policy, map[string]any{"application": p.Application, "agent": p.Agent, "tool": q.Tool, "version": q.Version, "resource": q.Resource, "action": q.Action, "execution_mode": q.Mode, "on_behalf_of": access.Owner, "delegation_id": access.Grant, "protection_id": access.Evidence, "delegate": route.delegateTarget(), "route_revision": state.Revision, "arguments_hash": digest([]any{q.Args, q.Text})}).Scan(&d.Approval)
		}
	default:
		parts := strings.Split(path, "/")
		if len(parts) != 3 || parts[0] != "approvals" {
			w.WriteHeader(404)
			return
		}
		next := map[string]string{"approve": "approved", "reject": "rejected", "cancel": "cancelled"}[parts[2]]
		if next == "" || (!p.Reviewer && next != "cancelled") {
			w.WriteHeader(403)
			return
		}
		err = tx.QueryRow(ctx, `UPDATE sec_approval SET state=$1, expires=CASE WHEN $1='approved' THEN least(expires,clock_timestamp()+interval '60 seconds') ELSE expires END WHERE tenant=$2 AND id=$3 AND policy=$4 AND expires>clock_timestamp() AND
 (($1='cancelled' AND subject=$5 AND state IN ('pending','approved')) OR ($1<>'cancelled' AND subject<>$5 AND state='pending')) RETURNING id`, next, p.Tenant, parts[1], s.policy, p.Subject).Scan(&d.Approval)
		d.Decision = strings.ToUpper(next)
		d.Reason = "REVIEW"
	}
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(409)
		return
	}
	d.ID = rand.Text()
	d.Policy = s.policy
	stage := path
	if path == "proxy" {
		stage = route.scope()
		if err == nil && d.Decision == "ALLOW" {
			result, e := tx.Exec(ctx, "INSERT INTO sec_dispatch(tenant,subject,execution,decision_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", p.Tenant, p.Subject, q.Execution, d.ID)
			if e != nil {
				w.WriteHeader(503)
				return
			}
			if result.RowsAffected() != 1 {
				w.WriteHeader(409)
				return
			}
			if route.EAC != nil {
				_, err = tx.Exec(ctx, "INSERT INTO sec_business_receipt(decision_id,owner_binding) VALUES($1,$2)", d.ID, receiptBinding(p, route, access))
			}
		}
	}
	var evidence *policyEvidence
	if path == "proxy" {
		evidence = &policyEvidence{Mode: access.Mode, Task: q.Execution, Owner: access.Owner, Grant: access.Grant, Protection: access.Evidence, Application: p.Application, Scope: stage, Revision: state.Revision, Limit: state.Limit, Bytes: len(q.Text)}
	}
	if err != nil || recordEvidence(ctx, tx, p, stage, d, evidence) != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	if path == "proxy" && d.Decision == "ALLOW" {
		if route.EAC != nil {
			s.exchangeReceipt(w, r.Context(), p, route, q, d.ID)
			return
		}
		route.actor, route.owner = p.Agent, access.Owner
		s.forward(w, r.Context(), p, route, q, d, state.Revision)
		return
	}
	respond(w, d)
}
func record(ctx context.Context, tx pgx.Tx, p Principal, path string, d DecisionResult) error {
	return recordEvidence(ctx, tx, p, path, d, nil)
}
func recordEvidence(ctx context.Context, tx pgx.Tx, p Principal, path string, d DecisionResult, evidence *policyEvidence) error {
	payload := struct {
		DecisionResult
		Evidence *policyEvidence `json:"evidence,omitempty"`
	}{d, evidence}
	_, err := tx.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result) VALUES($1,$2,$3,$4,$5,$6)`, d.ID, p.Tenant, p.Subject, p.Agent, path, payload)
	return err
}
func (s *Service) get(ctx context.Context, w http.ResponseWriter, p Principal, path string) {
	var data json.RawMessage
	var err error
	switch {
	case path == "proxy/routes" && s.registry != nil:
		catalog := []map[string]any{}
		for _, r := range s.registry.Routes {
			if _, ok := s.registry.find(p, r.Alias); ok {
				catalog = append(catalog, map[string]any{"alias": r.Alias, "kind": r.Kind, "scope": r.scope(), "execution_mode": r.Mode, "mandatory": r.Mandatory, "route_hash": s.registry.fingerprint(p, r), "resource": r.Resource, "action": r.Action, "version": r.Version})
			}
		}
		respond(w, catalog)
		return
	case path == "policies":
		respond(w, map[string]any{"policy_version": s.policy, "principal": p, "has_registry": s.registry != nil})
		return
	case strings.HasPrefix(path, "audit/traces/") && p.Reviewer:
		id := strings.TrimPrefix(path, "audit/traces/")
		if !agentID.MatchString(id) {
			w.WriteHeader(400)
			return
		}
		err = s.db.QueryRow(ctx, traceSQL, p.Tenant, id).Scan(&data)
	case path == "audit/receipts" && p.Reviewer:
		err = s.db.QueryRow(ctx, `SELECT coalesce(json_agg(r ORDER BY changed_at DESC, decision_id),'[]') FROM (
 SELECT d.subject,d.execution AS execution_id,d.decision_id,b.business_status,b.upstream_id AS invocation_id,b.changed_at
 FROM sec_dispatch d JOIN sec_business_receipt b USING(decision_id)
 WHERE d.tenant=$1 ORDER BY b.changed_at DESC,d.decision_id LIMIT 100) r`, p.Tenant).Scan(&data)
	case path == "iam/inbox" && p.IAMOverview:
		err = s.db.QueryRow(ctx, `SELECT json_build_object(
            'pending', count(*),
            'urgent', count(*) FILTER (WHERE expires <= statement_timestamp() + interval '5 minutes')
        ) FROM sec_approval WHERE tenant=$1 AND state='pending' AND expires>statement_timestamp()`, p.Tenant).Scan(&data)
	case path == "iam/overview" && p.IAMOverview:
		err = s.db.QueryRow(ctx, overviewSQL, p.Tenant).Scan(&data)
	case path == "audit/incidents" && p.Reviewer:
		err = s.db.QueryRow(ctx, incidentsSQL, p.Tenant).Scan(&data)
	case path == "audit/trends" && p.Reviewer:
		err = s.db.QueryRow(ctx, trendSQL, p.Tenant).Scan(&data)
	case path == "audit/events" && p.Reviewer:
		err = s.db.QueryRow(ctx, `SELECT coalesce(json_agg(e),'[]') FROM (SELECT created,actor,agent,stage,result FROM sec_event WHERE tenant=$1 ORDER BY created DESC LIMIT 100) e`, p.Tenant).Scan(&data)
	case strings.HasPrefix(path, "approvals/"):
		err = s.db.QueryRow(ctx, `SELECT json_build_object('id',id,'summary',summary,'subject',subject,'expires',expires,'state',CASE WHEN expires<=clock_timestamp() AND state IN ('pending','approved') THEN 'expired' ELSE state END,'policy',policy,'binding',binding) FROM sec_approval WHERE tenant=$1 AND id=$2 AND (subject=$3 OR $4)`, p.Tenant, strings.TrimPrefix(path, "approvals/"), p.Subject, p.Reviewer).Scan(&data)
	default:
		w.WriteHeader(404)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, data)
}
