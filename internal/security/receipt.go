package security

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

// One EAC service credential is explicitly scoped to one workload mapping.
// Never derive an EAC account or delegation header from caller arguments.
type EACBinding struct {
	Tenant  string `json:"tenant_id"`
	Agent   string `json:"agent_id"`
	Subject string `json:"subject"`
}

func (b EACBinding) matches(p Principal) bool {
	return b.Tenant == p.Tenant && b.Subject == p.Subject && b.Agent == p.Agent
}

var eacTool = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}/[a-zA-Z0-9_-]{1,64}$`)
var invocation = regexp.MustCompile(`^[0-9a-f]{48}$`)

func (r Route) validEAC() bool {
	u, err := url.Parse(r.Endpoint)
	return err == nil && r.Endpoint == u.Scheme+"://"+u.Host && r.Kind == "mcp" && r.Action == "write" && eacTool.MatchString(r.Target) && r.EAC.Subject != "" && r.EAC.Tenant != "" && r.EAC.Agent != ""
}
func receiptBinding(p Principal, r Route, a entitlement) string {
	// Allow credential renewal, but never cross an IAM binding epoch or reroute a lookup.
	return digest([]any{p.Tenant, p.Application, p.Subject, p.Agent, r, a.Epoch, a.Mode, a.Owner, a.Grant})
}

type businessReceipt struct {
	ID     string `json:"invocationId,omitempty"`
	Status string `json:"status"`
}

func terminal(s string) bool {
	switch s {
	case "SUCCESS", "FAILED", "DENIED", "REJECTED", "CANCELLED", "EXPIRED":
		return true
	}
	return false
}

// Each hop proves possession of its own device key. A caller proof is
// bound to the proxy audience and cannot be forwarded to EAC.
func (r *Route) loadDevice(seedHex string) bool {
	seed, err := hex.DecodeString(seedHex)
	if err != nil || len(seed) != ed25519.SeedSize {
		return false
	}
	r.deviceKey = ed25519.NewKeyFromSeed(seed)
	return true
}

func (r Route) signDevice(req *http.Request) {
	enc := base64.RawURLEncoding.EncodeToString
	pub := r.deviceKey.Public().(ed25519.PublicKey)
	header, _ := json.Marshal(map[string]any{"alg": "EdDSA", "typ": "dpop+jwt", "jwk": map[string]string{"kty": "OKP", "crv": "Ed25519", "x": enc(pub)}})
	ath := sha256.Sum256([]byte(r.token))
	claims, _ := json.Marshal(map[string]any{"htm": req.Method, "htu": req.URL.String(), "ath": enc(ath[:]), "iat": time.Now().Unix(), "jti": rand.Text()})
	message := enc(header) + "." + enc(claims)
	req.Header.Set("Authorization", "DPoP "+r.token)
	req.Header.Set("DPoP", message+"."+enc(ed25519.Sign(r.deviceKey, []byte(message))))
}

func (g *Registry) eac(ctx context.Context, r Route, q Request, key string) (businessReceipt, bool) {
	method, path := http.MethodGet, "/v1/receipt/"
	var body io.Reader
	if q.Operation != "status" {
		method, path = http.MethodPost, "/v1/call/"
		if q.Args == nil {
			q.Args = map[string]string{}
		}
		b, _ := json.Marshal(q.Args)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.Endpoint+path+r.Target, body)
	if err != nil {
		return businessReceipt{}, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	r.signDevice(req)
	req.Header.Set("Idempotency-Key", key)
	// net/http may retry replayable POSTs with an idempotency header. Never resend.
	req.GetBody = nil
	res, err := g.client.Do(req)
	if err != nil {
		return businessReceipt{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 202 {
		return businessReceipt{}, false
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	var x businessReceipt
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &x) != nil || !invocation.MatchString(x.ID) {
		return businessReceipt{}, false
	}
	switch x.Status {
	case "UNKNOWN", "PENDING_APPROVAL", "QUEUED", "LEASED", "DISPATCHING", "RUNNING":
		return x, true
	}
	return x, terminal(x.Status) && res.StatusCode == 200
}
func (s *Service) checkReceipt(w http.ResponseWriter, ctx context.Context, p Principal, r Route, q Request, a entitlement) {
	var id string
	err := s.db.QueryRow(ctx, `SELECT d.decision_id FROM sec_dispatch d JOIN sec_business_receipt b USING(decision_id)
 WHERE d.tenant=$1 AND d.subject=$2 AND d.execution=$3 AND b.owner_binding=$4`, p.Tenant, p.Subject, q.Execution, receiptBinding(p, r, a)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if s.endpoint != "" {
		allowed, e := s.overlay(ctx, p, q, decide(40, "RECEIPT"))
		if e != nil {
			w.WriteHeader(503)
			return
		}
		if !allowed {
			w.WriteHeader(403)
			return
		}
	}
	s.exchangeReceipt(w, ctx, p, r, q, id)
}
func (s *Service) exchangeReceipt(w http.ResponseWriter, ctx context.Context, p Principal, r Route, q Request, id string) {
	x, ok := s.registry.eac(ctx, r, q, id)
	if !ok {
		x = businessReceipt{Status: "UNKNOWN"}
	}
	audit, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	tx, err := s.db.Begin(audit)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(audit)
	var prev businessReceipt
	err = tx.QueryRow(audit, `SELECT coalesce(upstream_id,''),business_status FROM sec_business_receipt WHERE decision_id=$1 FOR UPDATE`, id).Scan(&prev.ID, &prev.Status)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if ok && prev.ID != "" && prev.ID != x.ID {
		w.WriteHeader(502)
		return
	}
	if ok && terminal(prev.Status) {
		x = prev
	}
	if ok {
		_, err = tx.Exec(audit, `UPDATE sec_business_receipt SET upstream_id=$1,business_status=$2,changed_at=clock_timestamp() WHERE decision_id=$3`, x.ID, x.Status, id)
	}
	event := DecisionResult{ID: rand.Text(), Policy: s.policy, Decision: "RECEIPT", Reason: x.Status}
	if err != nil || record(audit, tx, p, r.scope()+"/receipt/"+id, event) != nil || tx.Commit(audit) != nil {
		w.WriteHeader(503)
		return
	}
	if !ok && q.Operation == "status" {
		w.WriteHeader(503)
		return
	}
	respond(w, map[string]any{"decision": "RECEIPT", "decision_id": id, "execution_id": q.Execution, "business_status": x.Status, "invocation_id": x.ID})
}
