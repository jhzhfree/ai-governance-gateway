package security

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jhzhfree/ai-governance-gateway/internal/database/migrations/guardrails"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestApprovedTicketRecovery(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	for range 2 {
		if err := Install(t.Context(), db); err != nil {
			t.Fatal(err)
		}
	}
	var revoked, rebound atomic.Bool
	var posts, gets atomic.Int32
	var saved atomic.Value
	worker := Principal{Tenant: "tenant", Application: "app", Agent: "worker", Subject: "owner", Tools: []Tool{{
		ID: "proxy:mcp:ticket", Version: "1", Resource: "desk", Environment: "production", Action: "write", Arguments: map[string][]string{"title": {"maintenance"}},
	}}}
	reviewer := Principal{Tenant: "tenant", Application: "console", Reviewer: true, Subject: "reviewer"}
	sibling := worker
	sibling.Agent = "different"
	policy, _ := json.Marshal(map[string]Principal{"spiffe://lab/worker": worker, "spiffe://lab/other": sibling, "spiffe://lab/reviewer": reviewer})
	iam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if revoked.Load() {
			w.WriteHeader(403)
			return
		}
		epoch := "epoch"
		if rebound.Load() {
			epoch = "new-binding"
		}
		respond(w, entitlement{Mode: "autonomous", Active: true, Application: "app", Subject: "owner", Agent: "worker", Scope: "proxy:mcp:ticket", Revision: 1, Epoch: epoch, Credential: "cred", Method: "API_KEY"})
	}))
	defer iam.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.Header.Get("Idempotency-Key")
		if k == "" || r.Header.Get("Authorization") != "DPoP service" || r.Header.Get("DPoP") == "" || r.Header.Get("X-Delegation") != "" {
			t.Error("identity or key mismatch")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/call/desk/submit":
			posts.Add(1)
			saved.Store(k)
			var args map[string]string
			if json.NewDecoder(r.Body).Decode(&args) != nil || len(args) != 1 || args["title"] != "maintenance" {
				t.Error("unexpected arguments")
			}
			// Simulate a committed write with no response.
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			c.Close()
		case "GET /v1/receipt/desk/submit":
			if k != saved.Load() {
				t.Error("idempotency key changed")
			}
			n := gets.Add(1)
			state := "SUCCESS"
			id := strings.Repeat("a", 48)
			if n == 1 || n == 3 {
				state = "PENDING_APPROVAL"
				w.WriteHeader(202)
			}
			if n == 4 {
				id = strings.Repeat("b", 48)
			}
			respond(w, map[string]string{"status": state, "invocationId": id, "internal": "private data"})
		default:
			t.Error("unexpected operation")
			w.WriteHeader(404)
		}
	}))
	defer backend.Close()
	cfg, _ := json.Marshal(Registry{Application: "app", VerifyURL: iam.URL, Audience: "https://gateway.example/proxy", Routes: []Route{{
		Alias: "ticket", Kind: "mcp", Version: "1", Resource: "desk", Action: "write", Target: "desk/submit", Endpoint: backend.URL, TokenEnv: "SEC_UPSTREAM_TICKET", EAC: &EACBinding{"tenant", "worker", "owner"},
	}}})
	start := func() *Service {
		s, err := New(db, policy)
		if err != nil {
			t.Fatal(err)
		}
		if s.WithRegistry(cfg, func(string) string { return "service" }) == nil {
			t.Fatal("missing device seed accepted")
		}
		if err = s.WithRegistry(cfg, func(k string) string {
			if strings.HasSuffix(k, "_DPOP_SEED") {
				return strings.Repeat("ab", 32)
			}
			return "service"
		}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	call := func(who, path string, q Request, status int) map[string]string {
		t.Helper()
		b, _ := json.Marshal(q)
		r := httptest.NewRequest("POST", base+path, bytes.NewReader(b))
		uri, _ := url.Parse("spiffe://lab/" + who)
		cert := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Security-Request", "1")
		r.Header.Set("Authorization", "Bearer agk_fixture")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "private data") {
			t.Fatalf("got %d want %d", w.Code, status)
		}
		var out map[string]any
		if status == 200 && json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal("invalid reply")
		}
		fields := map[string]string{}
		for k, v := range out {
			fields[k], _ = v.(string)
		}
		return fields
	}
	q := Request{Mode: "autonomous", Tool: "ticket", Execution: "job-01", Args: map[string]string{"title": "maintenance"}}
	check := Request{Mode: "autonomous", Operation: "status", Tool: "ticket", Execution: "job-01"}
	call("worker", "proxy", check, 404)
	call("worker", "proxy", Request{Mode: "autonomous", Tool: q.Tool, Execution: q.Execution, Args: map[string]string{"key": "injected"}}, 400)
	call("worker", "proxy", Request{Mode: "autonomous", Tool: q.Tool, Execution: q.Execution, Operation: "status", Args: q.Args}, 400)
	call("worker", "proxy", Request{Mode: "autonomous", Tool: q.Tool, Execution: q.Execution, Operation: "status", Approval: "unexpected"}, 400)
	approval := call("worker", "proxy", q, 200)
	if approval["decision"] != "APPROVAL" || posts.Load() != 0 {
		t.Fatal("approval bypass")
	}
	q.Approval = approval["approval_id"]
	call("reviewer", "approvals/"+q.Approval+"/approve", Request{}, 200)
	unknown := call("worker", "proxy", q, 200)
	if unknown["business_status"] != "UNKNOWN" || unknown["decision_id"] != saved.Load() {
		t.Fatal(unknown)
	}
	s = start()
	replay := call("worker", "proxy", q, 200)
	if replay["decision"] != "BLOCK" {
		t.Fatal("approval replay")
	}
	// During an incident, stop new writes while preserving authenticated reconciliation.
	if tag, err := db.Exec(t.Context(), "UPDATE sec_route_control SET paused=true,revision=revision+1 WHERE scope='proxy:mcp:ticket'"); err != nil || tag.RowsAffected() != 1 {
		t.Fatal(tag, err)
	}
	if call("worker", "proxy", Request{Mode: "autonomous", Tool: q.Tool, Execution: "job-02", Args: q.Args}, 200)["reason"] != "ROUTE_PAUSED" {
		t.Fatal("pause ignored")
	}
	call("other", "proxy", check, 403)
	revoked.Store(true)
	call("worker", "proxy", check, 403)
	revoked.Store(false)
	rebound.Store(true)
	call("worker", "proxy", check, 404)
	rebound.Store(false)
	opa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]any{"result": map[string]any{"allow": false, "revision": "denied"}})
	}))
	defer opa.Close()
	if err := s.WithOPA(opa.URL, "denied"); err != nil {
		t.Fatal(err)
	}
	call("worker", "proxy", check, 403)
	s = start()
	for _, state := range []string{"PENDING_APPROVAL", "SUCCESS", "SUCCESS"} {
		got := call("worker", "proxy", check, 200)
		if got["business_status"] != state || got["decision_id"] != unknown["decision_id"] {
			t.Fatal(got)
		}
	}
	call("worker", "proxy", check, 502)
	for _, id := range []string{approval["decision_id"], unknown["decision_id"], replay["decision_id"]} {
		w := httptest.NewRecorder()
		s.get(t.Context(), w, reviewer, "audit/traces/"+id)
		var trace struct {
			Dispatch string `json:"dispatch_id"`
			Business string `json:"business_status"`
			Approval string `json:"approval_state"`
			Events   []struct{ Decision string }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &trace) != nil || strings.Contains(w.Body.String(), "maintenance") || strings.Contains(w.Body.String(), "binding") {
			t.Fatalf("invalid trace status %d", w.Code)
		}
		if id == replay["decision_id"] {
			if trace.Dispatch != "" || trace.Business != "" || len(trace.Events) != 1 {
				t.Fatal("replay inherited original dispatch")
			}
		} else if trace.Dispatch != unknown["decision_id"] || trace.Business != "SUCCESS" || trace.Approval != "redeemed" || len(trace.Events) < 6 || trace.Events[1].Decision != "APPROVED" {
			t.Fatalf("incomplete approval trace: %+v", trace)
		}
	}
	for _, principal := range []Principal{worker, {Tenant: "other", Reviewer: true}} {
		w := httptest.NewRecorder()
		s.get(t.Context(), w, principal, "audit/traces/"+unknown["decision_id"])
		if w.Code != 404 {
			t.Fatal("trace visible outside reviewer tenant")
		}
	}
	if posts.Load() != 1 || gets.Load() != 4 {
		t.Fatal("unexpected traffic", posts.Load(), gets.Load())
	}
}

func TestReceiptMigrationReadiness(t *testing.T) {
	ctx := t.Context()
	db := testutil.EmptyDatabase(t)
	if _, err := db.Exec(ctx, schema+"\n"+dispatchSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO sec_dispatch(tenant,subject,execution,decision_id) VALUES('t','s','prior','d')"); err != nil {
		t.Fatal(err)
	}
	s := Service{db: db, registry: &Registry{Routes: []Route{{}}}}
	if s.CheckProxySchema(ctx) == nil {
		t.Fatal("missing controls accepted")
	}
	if _, err := db.Exec(ctx, guardrails.RouteControls); err != nil {
		t.Fatal(err)
	}
	if s.CheckProxySchema(ctx) == nil {
		t.Fatal("missing route limits accepted")
	}
	if _, err := db.Exec(ctx, guardrails.RouteLimits); err != nil {
		t.Fatal(err)
	}
	if s.CheckProxySchema(ctx) == nil {
		t.Fatal("missing content rules accepted")
	}
	if _, err := db.Exec(ctx, guardrails.ContentRules); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckProxySchema(ctx); err != nil {
		t.Fatal(err)
	}
	s.registry.Routes[0].EAC = &EACBinding{}
	if s.CheckProxySchema(ctx) == nil {
		t.Fatal("EAC enabled on old schema")
	}
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckProxySchema(ctx); err != nil {
		t.Fatal(err)
	}
	// Rolling back to a v2 reader must preserve the original dispatch.
	s.registry.Routes[0].EAC = nil
	if err := s.CheckProxySchema(ctx); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.QueryRow(ctx, "SELECT decision_id FROM sec_dispatch WHERE execution='prior'").Scan(&id); err != nil || id != "d" {
		t.Fatal(id, err)
	}
}

func TestReceiptAuditScope(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	if err := Install(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(t.Context(), `INSERT INTO sec_dispatch(tenant,subject,execution,decision_id) VALUES('one','alice','job','d1'),('two','bob','other','d2');
 INSERT INTO sec_business_receipt(decision_id,owner_binding) VALUES('d1','private'),('d2','private')`)
	if err != nil {
		t.Fatal(err)
	}
	s := Service{db: db}
	for _, reviewer := range []bool{true, false} {
		w := httptest.NewRecorder()
		s.get(t.Context(), w, Principal{Tenant: "one", Reviewer: reviewer}, "audit/receipts")
		if !reviewer {
			if w.Code != 404 {
				t.Fatal(w.Code)
			}
			continue
		}
		var rows []map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 1 || rows[0]["execution_id"] != "job" || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
