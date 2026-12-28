//go:build litellm_lab

package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jhzhfree/ai-governance-gateway/internal/budget"
	"github.com/jhzhfree/ai-governance-gateway/internal/execution"
	"github.com/jhzhfree/ai-governance-gateway/internal/gateway"
	"github.com/jhzhfree/ai-governance-gateway/internal/provider"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

// Run the SDK with synthetic data in an isolated interpreter, then replay its
// serialized responses through the real gateway and PostgreSQL accounting.
func TestLiteLLMContract(t *testing.T) {
	python := os.Getenv("LITELLM_LAB_PYTHON")
	if !filepath.IsAbs(python) || os.Getenv("TEST_DATABASE_URL") == "" {
		t.Fatal("requires absolute LITELLM_LAB_PYTHON and disposable TEST_DATABASE_URL")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "responses.json")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	script, err := filepath.Abs("../../scripts/litellm_lab.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, python, "-I", script, target)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("synthetic SDK probe failed: %v %s", err, output)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	var samples struct {
		JSON        []json.RawMessage `json:"json"`
		SSE         []json.RawMessage `json:"sse"`
		RateLimited bool              `json:"rate_limited"`
	}
	if json.Unmarshal(raw, &samples) != nil || len(samples.JSON) != 1 || len(samples.SSE) < 2 || !samples.RateLimited {
		t.Fatal("invalid SDK samples")
	}
	var calls atomic.Int64
	catalog, _ := testutil.MainlandCatalog(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req provider.Request
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "fixture-model" || len(req.Messages) != 1 {
			t.Error("incorrect dispatch")
			w.WriteHeader(400)
			return
		}
		if req.Messages[0].Content == "rate-limit" {
			w.WriteHeader(429)
			return
		}
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(samples.JSON[0])
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range samples.SSE {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	pool, ledger, scope := testutil.Database(t)
	scope.Currency = provider.Currency
	testutil.Accounts(t, ledger, scope, 100000, 100000)
	h := &gateway.Handler{Admission: testutil.PassAdmission{}, Circuits: testutil.PassCircuit{}, Providers: catalog, Ledger: ledger, Attempts: execution.New(pool), Authorize: func(context.Context, string, string) (budget.Scope, error) { return scope, nil }}
	call := func(prompt string, stream bool) {
		body := fmt.Sprintf(`{"model":"aliyun/fixture","stream":%t,"max_tokens":8,"messages":[{"role":"user","content":%q}]}`, stream, prompt)
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer synthetic-project")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		row, err := ledger.Get(context.Background(), w.Header().Get("X-Request-ID"))
		if err != nil {
			t.Error(err)
			return
		}
		if prompt == "rate-limit" {
			if w.Code != 502 || row.State != "uncertain" {
				t.Error("rejection did not retain uncertain cost")
			}
			return
		}
		text := w.Body.String()
		if w.Code != 200 || row.State != "settled" || row.Actual == nil || *row.Actual != 14 || !strings.Contains(text, "synthetic answer") || strings.Contains(text, "fixture-model") || !strings.Contains(text, "aliyun/fixture") || stream && !strings.Contains(text, "[DONE]") {
			t.Errorf("invalid response or billing: HTTP %d, state %s", w.Code, row.State)
		}
	}
	call("json", false)
	call("rate-limit", false)
	const n = 100
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; call("sse", true) }()
	}
	close(start)
	wg.Wait()
	if calls.Load() != n+2 {
		t.Fatalf("unexpected dispatch count %d", calls.Load())
	}
	for _, project := range []string{"", scope.Project} {
		var spent, held int64
		err := pool.QueryRow(context.Background(), `SELECT spent,held FROM budget_accounts WHERE organization_id=$1 AND project_id=$2 AND period_id=$3 AND currency=$4`, scope.Organization, project, scope.Period, scope.Currency).Scan(&spent, &held)
		if err != nil || spent != (n+1)*14 || held != 288 {
			t.Fatalf("wrong ledger totals: spent=%d held=%d err=%v", spent, held, err)
		}
	}
}
