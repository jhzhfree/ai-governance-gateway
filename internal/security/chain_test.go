package security

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestChainPolicy(t *testing.T) {
	route := Route{Kind: "agent", Alias: "oa", Caller: "assistant", Target: "research", Endpoint: "https://example.org/a", token: "first"}
	h := AgentHop{Target: "review", Endpoint: "https://example.org/b", TokenEnv: "SEC_UPSTREAM_B", MaxBytes: 32}
	c := AgentHop{Target: "final", Endpoint: "https://example.org/c", TokenEnv: "SEC_UPSTREAM_C", MaxBytes: 16}
	env := func(k string) string { return k }
	route.Then = []AgentHop{h, c}
	grant := Tool{ID: route.scope()}
	if !route.prepareChain(env) || route.matches(grant) {
		t.Fatal("implicit grant")
	}
	grant.Delegates = []string{"research", "review", "final"}
	if !route.matches(grant) {
		t.Fatal("explicit grant denied")
	}
	grant.Delegates[1] = "other"
	if route.matches(grant) {
		t.Fatal("wrong chain")
	}
	for _, mutate := range []func(*Route){
		func(r *Route) { r.Then[1].Target = "ASSISTANT" },
		func(r *Route) { r.Then[1].Target = "review" },
		func(r *Route) { r.Then[1].TokenEnv = h.TokenEnv },
		func(r *Route) { r.Then[1].Endpoint = h.Endpoint },
		func(r *Route) { r.Then[1].MaxBytes = 33 },
		func(r *Route) { r.Then[0].MaxBytes = 0 },
		func(r *Route) { r.Then = append(r.Then, c) },
		func(r *Route) { r.Kind = "llm" },
	} {
		r := route
		r.Then = []AgentHop{h, c}
		mutate(&r)
		if r.prepareChain(env) {
			t.Fatal("invalid chain accepted")
		}
	}
}

func TestChainRelease(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	if err := Install(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var output atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     string
			Params struct {
				Message struct{ Parts []struct{ Text string } }
			}
		}
		if json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.Params.Message.Parts) != 1 {
			t.Error("message")
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+r.URL.Path {
			t.Error("credential")
		}
		want := map[string]string{"/a": "original", "/b": "draft", "/c": "reviewed"}
		if msg.Params.Message.Parts[0].Text != want[r.URL.Path] {
			t.Error("unexpected input")
		}
		calls.Add(1)
		result := map[string]string{"/a": output.Load().(string), "/b": "reviewed", "/c": "done"}[r.URL.Path]
		respond(w, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"parts": []map[string]string{{"kind": "text", "text": result}}}})
	}))
	defer server.Close()
	s := Service{db: db, registry: &Registry{client: server.Client()}}
	route := Route{Kind: "agent", Alias: "oa", Target: "a", Endpoint: server.URL + "/a", token: "/a", Then: []AgentHop{{Target: "b", Endpoint: server.URL + "/b", token: "/b", MaxBytes: 16}, {Target: "c", Endpoint: server.URL + "/c", token: "/c", MaxBytes: 12}}}
	for _, tc := range []struct {
		id, text, reason string
		count            int32
		revision         int64
	}{
		{"dynamic", "restricted", "ROUTE_TERM", 1, 0}, {"good", "draft", "done", 3, 0}, {"secret", "a@example.org", "PII", 1, 0}, {"large", strings.Repeat("中", 6), "HANDOFF_TOO_LARGE", 1, 0}, {"changed", "draft", "ROUTE_CHANGED", 1, 1},
	} {
		calls.Store(0)
		route.rules = contentRules{Terms: []string{"restricted"}}
		output.Store(tc.text)
		w := httptest.NewRecorder()
		s.forward(w, context.Background(), Principal{Tenant: "t", Application: "app"}, route, Request{Text: "original"}, DecisionResult{ID: tc.id, Decision: "ALLOW"}, tc.revision)
		if w.Code != 200 || calls.Load() != tc.count || !strings.Contains(w.Body.String(), tc.reason) || strings.Contains(w.Body.String(), tc.text) {
			t.Fatal(tc.id, w.Code, w.Body)
		}
	}

	var count int
	if err := db.QueryRow(t.Context(), `SELECT count(*) FROM sec_event WHERE tenant='t' AND id LIKE 'good-hop-%' AND result->>'reason'='HANDOFF_AUTHORIZED' AND result::text NOT LIKE '%draft%'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
	// Reuse a recorded event ID to force a primary-key failure at the first handoff.
	calls.Store(0)
	output.Store("draft")
	w := httptest.NewRecorder()
	s.forward(w, t.Context(), Principal{Tenant: "t", Application: "app"}, route, Request{Text: "original"}, DecisionResult{ID: "good", Decision: "ALLOW"}, 0)
	if w.Code != 503 || calls.Load() != 1 || w.Body.Len() != 0 {
		t.Fatal(w.Code, calls.Load(), w.Body)
	}
}
