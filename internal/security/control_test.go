package security

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestRouteControlBoundaries(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	if err := Install(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	admin := Principal{Tenant: "t", Application: "console", Subject: "review", Reviewer: true, RouteAdmin: true}
	publisher := admin
	publisher.Subject = "publisher"
	viewer := admin
	viewer.RouteAdmin = false
	other := admin
	other.Tenant = "other"
	worker := Principal{Tenant: "t", Application: "app", Subject: "owner", Agent: "worker", Tools: []Tool{{ID: "proxy:agent:research", Version: "1", Resource: "lab", Action: "write", Environment: "test"}}}
	policy, _ := json.Marshal(map[string]Principal{"spiffe://lab/publisher": publisher, "spiffe://lab/admin": admin, "spiffe://lab/viewer": viewer, "spiffe://lab/other": other, "spiffe://lab/worker": worker})
	s, err := New(db, policy)
	if err != nil {
		t.Fatal(err)
	}
	call := func(who, path string, q any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(q)
		method := "POST"
		if q == nil {
			method = "GET"
		}
		r := httptest.NewRequest(method, base+path, bytes.NewReader(b))
		uri, _ := url.Parse("spiffe://lab/" + who)
		cert := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{cert}}, PeerCertificates: []*x509.Certificate{cert}}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Security-Request", "1")
		r.Header.Set("Authorization", "DPoP fixture")
		r.Header.Set("DPoP", "fixture")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	const path = "proxy/controls"
	const scope = "proxy:agent:research"
	change := func(rev int, paused bool) map[string]any {
		return map[string]any{"scope": scope, "revision": rev, "paused": paused, "policy_version": s.policy}
	}
	var assignment atomic.Value
	assignment.Store("group:1")
	iam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, entitlement{Mode: "autonomous", Assignment: assignment.Load().(string), Active: true, Application: "app", Subject: "owner", Agent: "worker", Scope: scope, Revision: 1, Epoch: "epoch", Credential: "cred", Method: "DPOP"})
	}))
	defer iam.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     string
			Method string
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil || msg.Method != "message/send" || r.Header.Get("Authorization") != "Bearer service" || r.Header.Get("DPoP") != "" {
			t.Error("delegation")
		}
		if call("admin", path, change(2, true)).Code != 200 || call("admin", path, change(3, false)).Code != 200 {
			t.Error("in-flight controls")
		}
		respond(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"parts": []map[string]string{{"kind": "text", "text": "withheld"}}}})
	}))
	defer backend.Close()
	cfg, _ := json.Marshal(Registry{Application: "app", VerifyURL: iam.URL, Audience: "https://gateway.example/proxy", Routes: []Route{{Alias: "research", Caller: "worker", Kind: "agent", Version: "1", Resource: "lab", Action: "write", Target: "research", Endpoint: backend.URL, TokenEnv: "SEC_UPSTREAM_RESEARCH"}}})
	if err = s.WithRegistry(cfg, func(string) string { return "service" }); err != nil {
		t.Fatal(err)
	}
	if call("viewer", path, nil).Code != 403 || call("other", path, change(0, true)).Code != 404 || call("admin", path, map[string]int{}).Code != 400 {
		t.Fatal("access checks")
	}
	wrong := worker
	wrong.Agent = "other"
	if _, ok := s.registry.find(wrong, "research"); ok {
		t.Fatal("unregistered caller")
	}
	bearer := httptest.NewRequest("POST", base+"proxy", nil)
	bearer.Header.Set("Authorization", "Bearer agk_fixture")
	if _, status := s.registry.verify(t.Context(), bearer, worker, s.registry.Routes[0], "test"); status != 401 {
		t.Fatal(status)
	}
	stale := change(0, true)
	stale["policy_version"] = "previous"
	if call("admin", path, stale).Code != 409 {
		t.Fatal("stale policy accepted")
	}
	proxy := func(q Request) DecisionResult {
		w := call("worker", "proxy", q)
		var d DecisionResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || bytes.Contains(w.Body.Bytes(), []byte("withheld")) {
			t.Fatal(w.Code, w.Body)
		}
		return d
	}
	approve := func(id string) Request {
		q := Request{Mode: "autonomous", Tool: "research", Text: "research", Execution: id}
		d := proxy(q)
		if d.Decision != "APPROVAL" || call("admin", "approvals/"+d.Approval+"/approve", Request{}).Code != 200 {
			t.Fatal(d)
		}
		q.Approval = d.Approval
		return q
	}
	priorGroup := approve("before-group-update")
	assignment.Store("group:2")
	if got := proxy(priorGroup); got.Reason != "INVALID_GRANT" {
		t.Fatal("assignment change did not invalidate approval", got)
	}
	old := approve("old")
	codes := make(chan int, 2)
	for range 2 {
		go func() { codes <- call("admin", path, change(0, true)).Code }()
	}
	if a, b := <-codes, <-codes; !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatal(a, b)
	}
	if proxy(old).Reason != "ROUTE_PAUSED" || call("admin", path, change(1, false)).Code != 200 || proxy(old).Decision != "BLOCK" {
		t.Fatal("stale approval")
	}
	if d := proxy(approve("new")); d.Reason != "ROUTE_CHANGED" {
		t.Fatal(d)
	}
	var changes int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM sec_event WHERE stage LIKE 'controls/app/proxy:agent:research/%' AND actor='review'").Scan(&changes); err != nil || changes != 4 {
		t.Fatal(changes, err)
	}
	old = approve("before-limit")
	limit := func(who, op string, rev int, id string, value int, status int) routeState {
		t.Helper()
		q := map[string]any{"scope": scope, "policy_version": s.policy, "revision": rev, "operation": op}
		if id != "" {
			q["draft_id"] = id
		}
		if value != 0 {
			q["input_limit"] = value
		}
		w := call(who, "proxy/limits", q)
		var state routeState
		if w.Code != status || (status == 200 && json.Unmarshal(w.Body.Bytes(), &state) != nil) {
			t.Fatal(op, w.Code, w.Body)
		}
		return state
	}
	limit("viewer", "propose", 4, "", 4, 403)
	limit("other", "propose", 4, "", 4, 404)
	limit("admin", "propose", 4, "", 65537, 400)
	pending := limit("admin", "propose", 4, "", 8, 200)
	if pending.Draft == nil || pending.Limit != 65536 {
		t.Fatal(pending)
	}
	id := pending.Draft.ID
	limit("admin", "publish", 4, id, 0, 403)
	limit("publisher", "publish", 4, "stale", 0, 409)
	limit("publisher", "propose", 4, "", 7, 409)
	live := limit("publisher", "publish", 4, id, 0, 200)
	if live.Limit != 8 || live.Revision != 5 || live.Draft != nil || proxy(old).Decision != "BLOCK" {
		t.Fatal(live)
	}
	limit("publisher", "publish", 4, id, 0, 409)
	if d := proxy(Request{Mode: "autonomous", Tool: "research", Text: "中文本", Execution: "size"}); d.Reason != "ROUTE_INPUT_LIMIT" {
		t.Fatal(d)
	}
	revert := limit("publisher", "rollback", 5, "", 0, 200)
	if revert.Draft == nil || !revert.Draft.Rollback {
		t.Fatal(revert)
	}
	restored := limit("admin", "publish", 5, revert.Draft.ID, 0, 200)
	if restored.Limit != 65536 || restored.Revision != 6 || proxy(old).Decision != "BLOCK" {
		t.Fatal(restored)
	}
	pending = limit("admin", "propose", 6, "", 12, 200)
	limit("admin", "reject", 6, pending.Draft.ID, 0, 200)
	limit("publisher", "publish", 6, pending.Draft.ID, 0, 409)
	pending = limit("admin", "propose", 6, "", 15, 200)
	if call("admin", path, change(6, true)).Code != 200 {
		t.Fatal("pause failed")
	}
	limit("publisher", "publish", 7, pending.Draft.ID, 0, 409)
	if call("admin", path, change(7, false)).Code != 200 {
		t.Fatal("resume failed")
	}
	pending = limit("admin", "propose", 8, "", 15, 200)
	publication := map[string]any{"operation": "publish", "scope": scope, "revision": 8, "policy_version": s.policy, "draft_id": pending.Draft.ID}
	for range 2 {
		go func() { codes <- call("publisher", "proxy/limits", publication).Code }()
	}
	if a, b := <-codes, <-codes; !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatal("concurrent publish", a, b)
	}
	prior := Request{Mode: "autonomous", Tool: "research", Text: "draft", Execution: "rules-only"}
	prior.Approval = proxy(prior).Approval
	if prior.Approval == "" || call("admin", "approvals/"+prior.Approval+"/approve", Request{}).Code != 200 {
		t.Fatal("missing prior approval")
	}
	rules := map[string]any{"scope": scope, "revision": 9, "policy_version": s.policy, "input_limit": 15, "operation": "propose", "content_rules": contentRules{Terms: []string{"research"}}}
	result := call("admin", "proxy/limits", rules)
	if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &pending) != nil || pending.Draft == nil {
		t.Fatal(result.Code, result.Body)
	}
	limit("publisher", "publish", 9, pending.Draft.ID, 0, 200)
	if got := proxy(prior); got.Reason != "INVALID_GRANT" {
		t.Fatal("rule publication revived prior approval", got)
	}
	if got := proxy(Request{Mode: "autonomous", Tool: "research", Text: "Research", Execution: "content"}); got.Reason != "ROUTE_TERM" {
		t.Fatal(got)
	}
	revert = limit("publisher", "rollback", 10, "", 0, 200)
	restored = limit("admin", "publish", 10, revert.Draft.ID, 0, 200)
	if len(restored.Rules.Terms) != 0 || restored.Limit != 15 {
		t.Fatal(restored)
	}
	pending = limit("admin", "propose", 11, "", 20, 200)
	// Reject new publication events in this isolated database to test transaction rollback.
	if _, err := db.Exec(t.Context(), `ALTER TABLE sec_event ADD CONSTRAINT reject_publication CHECK (result->>'decision'<>'PUBLISH') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	limit("publisher", "publish", 11, pending.Draft.ID, 0, 503)
	var current struct{ Routes []routeState }
	w := call("admin", path, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &current) != nil || len(current.Routes) != 1 {
		t.Fatal(w.Code, w.Body)
	}
	active := current.Routes[0]
	if active.Limit != 15 || active.Revision != 11 || active.Draft == nil || active.Draft.ID != pending.Draft.ID {
		t.Fatal("publication not rolled back", active)
	}
	const previewPath = "proxy/limits/preview"
	query := map[string]any{"scope": scope, "policy_version": s.policy, "input_limit": 8, "revision": 11}
	if call("viewer", previewPath, query).Code != 403 || call("other", previewPath, query).Code != 404 {
		t.Fatal("preview access")
	}
	var stats struct {
		Samples   int
		Current   int `json:"current_hits"`
		Candidate int `json:"candidate_hits"`
		History   []struct{ Change policyEvidence }
	}
	w = call("admin", previewPath, query)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &stats) != nil || stats.Samples == 0 || stats.Current != 0 || stats.Candidate != 1 || len(stats.History) != 5 || stats.History[0].Change.Limit != 15 || !stats.History[0].Change.Rollback || !stats.History[0].Change.RulesChanged || bytes.Contains(w.Body.Bytes(), []byte("中文本")) {
		t.Fatal(w.Code, w.Body)
	}
	query["revision"] = 8
	if call("admin", previewPath, query).Code != 409 {
		t.Fatal("stale simulation")
	}
	var days []struct{ Oversized, Total int }
	w = call("viewer", "audit/trends", nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &days) != nil || len(days) != 7 || days[6].Oversized+days[5].Oversized != 1 {
		t.Fatal(w.Code, w.Body)
	}
	w = call("other", "audit/trends", nil)
	if json.Unmarshal(w.Body.Bytes(), &days) != nil || len(days) != 7 || days[6].Total != 0 {
		t.Fatal(w.Body)
	}
	guard := ModelGuard{Pool: db}
	if ok, err := guard.Check(t.Context(), "t", "app", "example", "output", "person＠exa", "mple.org"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if detect("agk_12345678\u200b12345678", true) != "SECRET" || detect("report ready", true) != "" {
		t.Fatal("output checks")
	}
}
