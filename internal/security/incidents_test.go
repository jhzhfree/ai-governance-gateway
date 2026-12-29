package security

import (
	"bytes"
	"encoding/json"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIncidentIsolationAndLink(t *testing.T) {
	ctx := t.Context()
	db := testutil.EmptyDatabase(t)
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := Service{db: db}
	viewer := Principal{Tenant: "ops", Subject: "reviewer", Reviewer: true}
	other := Principal{Tenant: "another", Subject: "reviewer", Reviewer: true}
	worker := Principal{Tenant: "ops", Subject: "bot", Agent: "agent", Application: "app"}
	for range 5 {
		w := httptest.NewRecorder()
		s.rejectProxy(ctx, w, worker, 403, "MODE_MISMATCH", "proxy:api:orders")
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	_, err := db.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result,created) VALUES
 ('ignored','ops','bot','agent','proxy:api:orders','{"decision":"ALLOW"}',now()),
 ('foreign','another','bot','agent','proxy:api:orders','{"decision":"BLOCK","reason":"SECRET"}',now()),
 ('old','ops','bot','agent','proxy:api:orders','{"decision":"BLOCK","reason":"SECRET"}',now()-interval '25 hours'),
 ('out-result','ops','bot','agent','proxy:api:orders/result','{"decision":"BLOCK","reason":"SECRET","private":"hidden"}',now()),
 ('unknown','ops','bot','agent','proxy:mcp:desk/receipt/id99','{"decision":"RECEIPT","reason":"UNKNOWN"}',now())`)
	if err != nil {
		t.Fatal(err)
	}
	list := func(p Principal, code int) string {
		w := httptest.NewRecorder()
		s.get(ctx, w, p, "audit/incidents")
		if w.Code != code {
			t.Fatalf("list status %d", w.Code)
		}
		return w.Body.String()
	}
	list(worker, 404)
	data := list(viewer, 200)
	var result struct {
		Hourly                          []int
		Total, Critical, Bursts, Actors int
		Items                           []struct {
			ID    string
			Trace string `json:"trace_id"`
		}
	}
	if err = json.Unmarshal([]byte(data), &result); err != nil || len(result.Hourly) != 24 || result.Hourly[23] != 7 || result.Total != 7 || result.Critical != 2 || result.Bursts != 1 || result.Actors != 1 || len(result.Items) != 7 || strings.Contains(data, "hidden") || strings.Contains(data, "foreign") {
		t.Fatal(data)
	}
	admin := viewer
	admin.RouteAdmin = true
	change := func(p Principal, body string) int {
		w := httptest.NewRecorder()
		s.setRisk(ctx, w, httptest.NewRequest("POST", "/", strings.NewReader(body)), p)
		return w.Code
	}
	const ruleBody = `{"threshold":3,"revision":0}`
	if change(viewer, ruleBody) != 403 || change(admin, `{"threshold":1,"revision":0}`) != 400 || change(admin, `{"threshold":3}`) != 400 {
		t.Fatal("invalid threshold accepted")
	}
	updates := make(chan int, 2)
	for range 2 {
		go func() { updates <- change(admin, ruleBody) }()
	}
	first, secondCode := <-updates, <-updates
	if first+secondCode != 609 || first != 200 && first != 409 {
		t.Fatal(first, secondCode)
	}
	var snapshot struct {
		Rule             struct{ Threshold, Revision int }
		Bursts, Critical int
	}
	if json.Unmarshal([]byte(list(viewer, 200)), &snapshot) != nil || snapshot.Rule.Threshold != 3 || snapshot.Rule.Revision != 1 || snapshot.Bursts != 3 || snapshot.Critical != 4 {
		t.Fatal(snapshot)
	}
	if json.Unmarshal([]byte(list(other, 200)), &snapshot) != nil || snapshot.Rule.Threshold != 5 || snapshot.Rule.Revision != 0 {
		t.Fatal(snapshot)
	}
	for _, e := range result.Items {
		if (e.ID == "out-result" && e.Trace != "out") || (e.ID == "unknown" && e.Trace != "id99") {
			t.Fatal(e)
		}
	}
	link := func(p Principal, id, ticket string) int {
		data, _ := json.Marshal(map[string]string{"id": id, "ticket": ticket})
		w := httptest.NewRecorder()
		s.linkIncident(ctx, w, httptest.NewRequest("POST", "/", bytes.NewReader(data)), p)
		return w.Code
	}
	if link(worker, "unknown", "SEC1") != 403 || link(other, "unknown", "SEC1") != 404 || link(viewer, "old", "SEC1") != 404 || link(viewer, "ignored", "SEC1") != 404 || link(viewer, "unknown", "bad ticket") != 400 {
		t.Fatal("invalid incident link accepted")
	}
	done := make(chan int, 2)
	for range 2 {
		go func() { done <- link(viewer, "unknown", "SEC-43") }()
	}
	a, b := <-done, <-done
	if !(a == 200 && b == 409 || a == 409 && b == 200) || strings.Count(list(viewer, 200), "SEC-43") != 1 {
		t.Fatal(a, b)
	}

	act := func(p Principal, id, action string) int {
		data, _ := json.Marshal(map[string]string{"id": id, "action": action})
		w := httptest.NewRecorder()
		s.response(ctx, w, httptest.NewRequest("POST", "/", bytes.NewReader(data)), p)
		return w.Code
	}
	if act(worker, "unknown", "hold") != 403 || act(other, "unknown", "hold") != 404 || act(viewer, "out-result", "hold") != 409 {
		t.Fatal("invalid response accepted")
	}
	for range 2 {
		go func() { done <- act(viewer, "unknown", "hold") }()
	}
	a, b = <-done, <-done
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatal(a, b)
	}
	var holds struct{ Holds []struct{ ID, Agent string } }
	if json.Unmarshal([]byte(list(viewer, 200)), &holds) != nil || len(holds.Holds) != 1 || holds.Holds[0].Agent != "agent" {
		t.Fatal(holds)
	}
	id := holds.Holds[0].ID
	reporter := Principal{Tenant: "ops", Subject: "iam", IAMReporter: true}
	report := func(p Principal, ticket, status string) int {
		data, _ := json.Marshal(map[string]string{"reference": "agent/" + id + "/" + ticket, "status": status})
		w := httptest.NewRecorder()
		s.iamReceipt(ctx, w, httptest.NewRequest("POST", "/", bytes.NewReader(data)), p)
		return w.Code
	}
	foreign := reporter
	foreign.Tenant = "other"
	if report(viewer, "SEC-43", "CHECK") != 403 || report(foreign, "SEC-43", "CHECK") != 404 || report(reporter, "SEC-43", "OK") != 403 || report(reporter, "wrong", "CHECK") != 404 || report(reporter, "SEC-43", "CHECK") != 204 {
		t.Fatal("reference check")
	}
	if !strings.Contains(list(viewer, 200), "CHECK") {
		t.Fatal("missing verification")
	}
	check := func(p Principal, want bool) {
		tx, e := db.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback(ctx)
		if got, e := held(ctx, tx, p); e != nil || got != want {
			t.Fatal(got, e)
		}
	}
	check(worker, true)
	overview := func(p Principal, code int) map[string]int {
		w := httptest.NewRecorder()
		s.get(ctx, w, p, "iam/overview")
		if w.Code != code {
			t.Fatal(w.Code)
		}
		var counts map[string]int
		if code == 200 && (json.Unmarshal(w.Body.Bytes(), &counts) != nil || len(counts) != 10) {
			t.Fatal(w.Body.String())
		}
		return counts
	}
	overview(reporter, 404)
	overview(viewer, 404)
	counts := overview(Principal{Tenant: "ops", IAMOverview: true}, 200)
	if counts["total"] != 7 || counts["critical"] != 4 || counts["api"] != 6 || counts["mcp"] != 1 || counts["holds"] != 1 {
		t.Fatal(counts)
	}
	if overview(Principal{Tenant: "another", IAMOverview: true}, 200)["total"] != 1 {
		t.Fatal("tenant isolation")
	}
	out, ok := s.commitResult(ctx, worker, Route{Kind: "api", Alias: "orders"}, "proxy:api:orders/result", DecisionResult{ID: "late-result", Decision: "ALLOW"}, 0)
	if !ok || out.Decision != "BLOCK" || out.Reason != "AGENT_ISOLATED" {
		t.Fatal(out, ok)
	}
	check(Principal{Tenant: "another", Agent: "agent"}, false)
	check(Principal{Tenant: "ops", Agent: "other"}, false)
	second := viewer
	second.Subject = "second"
	if act(viewer, id, "release") != 403 || act(other, id, "release") != 404 || act(second, id, "release") != 200 || act(viewer, "unknown", "hold") != 409 {
		t.Fatal("release or replay")
	}
	check(worker, false)
	if report(reporter, "SEC-43", "CHECK") != 409 || report(reporter, "SEC-43", "FAILED") != 204 || report(reporter, "SEC-43", "FAILED") != 204 || report(reporter, "SEC-43", "OK") != 409 || !strings.Contains(list(viewer, 200), "FAILED") {
		t.Fatal("late receipt")
	}
	if link(viewer, "out-result", "SEC-44") != 200 || act(viewer, "out-result", "hold") != 200 || act(second, id, "release") != 404 {
		t.Fatal("stale release")
	}
	check(worker, true)
	if _, err = db.Exec(ctx, "UPDATE sec_event SET created=now()-interval '61 minutes' WHERE stage='response/hold'"); err != nil {
		t.Fatal(err)
	}
	check(worker, false)
}

func TestIAMInboxCounts(t *testing.T) {
	ctx := t.Context()
	db := testutil.EmptyDatabase(t)
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := Service{db: db}
	get := func(p Principal, code int) map[string]int {
		w := httptest.NewRecorder()
		s.get(ctx, w, p, "iam/inbox")
		if w.Code != code {
			t.Fatal(w.Code)
		}
		var counts map[string]int
		if code == 200 && (json.Unmarshal(w.Body.Bytes(), &counts) != nil || len(counts) != 2) {
			t.Fatal(w.Body.String())
		}
		return counts
	}
	get(Principal{Tenant: "ops", IAMReporter: true}, 404)
	get(Principal{Tenant: "ops", Reviewer: true}, 404)
	_, err := db.Exec(ctx, `INSERT INTO sec_approval(id,tenant,subject,execution,binding,policy,summary,state,expires)
 SELECT id,tenant,'bot',id,'binding','policy','{}',state,now()+minutes*interval '1 minute'
 FROM (VALUES ('a','ops','pending',2),('b','ops','pending',8),('c','ops','approved',1),
 ('d','ops','pending',-1),('e','other','pending',1),('f','ops','cancelled',1)) x(id,tenant,state,minutes)`)
	if err != nil {
		t.Fatal(err)
	}
	p := Principal{Tenant: "ops", IAMOverview: true}
	if c := get(p, 200); c["pending"] != 2 || c["urgent"] != 1 {
		t.Fatal(c)
	}
	p.Tenant = "empty"
	if c := get(p, 200); c["pending"] != 0 || c["urgent"] != 0 {
		t.Fatal(c)
	}
}
