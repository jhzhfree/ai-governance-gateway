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
}
