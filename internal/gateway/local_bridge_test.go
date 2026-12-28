//go:build litellm_lab

package gateway_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhzhfree/ai-governance-gateway/internal/budget"
	"github.com/jhzhfree/ai-governance-gateway/internal/execution"
	"github.com/jhzhfree/ai-governance-gateway/internal/gateway"
	"github.com/jhzhfree/ai-governance-gateway/internal/provider"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestLocalBridge(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "engine.sock")
	path := filepath.Join(dir, "config.json")
	cfg := testutil.MainlandConfig()
	cfg.Models = cfg.Models[:1]
	m := &cfg.Models[0]
	m.AccountRef = "lab"
	m.DeploymentID = "beijing"
	m.ResponseMode = "both"
	raw, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../scripts/litellm_bridge_lab.py")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Getenv("LITELLM_LAB_PYTHON"), "-I", script, socket, path)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "AIGW_ALIYUN_API_KEY=synthetic", "PATH=/usr/bin:/bin"}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for i := 0; i < 300; i++ {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	catalog, err := provider.LocalCatalog(path, socket)
	if err != nil {
		t.Fatal(err)
	}
	pool, ledger, scope := testutil.Database(t)
	scope.Currency = provider.Currency
	testutil.Accounts(t, ledger, scope, 10000, 10000)
	h := &gateway.Handler{Admission: testutil.PassAdmission{}, Circuits: testutil.PassCircuit{}, Providers: catalog, Ledger: ledger, Attempts: execution.New(pool), Authorize: func(context.Context, string, string) (budget.Scope, error) { return scope, nil }}
	call := func(prompt string, stream bool, success bool) {
		t.Helper()
		body := fmt.Sprintf(`{"model":"aliyun/fixture","stream":%t,"max_tokens":8,"messages":[{"role":"user","content":%q}]}`, stream, prompt)
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer synthetic-project")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		row, err := ledger.Get(ctx, w.Header().Get("X-Request-ID"))
		if err != nil {
			t.Fatal(err)
		}
		if !success {
			incomplete := stream && w.Code == 200 && strings.Contains(w.Body.String(), "upstream_stream_incomplete")
			if (!incomplete && w.Code != 502) || row.State != "uncertain" || strings.Contains(w.Body.String(), "[DONE]") {
				t.Fatalf("bad failure status %d %s", w.Code, row.State)
			}
			return
		}
		if w.Code != 200 || row.State != "settled" || row.Actual == nil || *row.Actual != 14 || !strings.Contains(w.Body.String(), "synthetic answer") || stream && !strings.Contains(w.Body.String(), "[DONE]") {
			t.Fatalf("bad %s result %d %s", prompt, w.Code, row.State)
		}
	}
	call("json", false, true)
	call("stream", true, true)
	call("rate-limit", false, false)
	call("redirect", false, false)
	call("missing", false, false)
	call("missing", true, false)
	call("truncated", true, false)
	if err := os.WriteFile(path, append(raw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	h.Providers, err = provider.LocalCatalog(path, socket)
	if err != nil {
		t.Fatal(err)
	}
	call("stale", false, false)
	calls, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || strings.Count(string(calls), "dispatch") != 7 {
		t.Fatalf("unexpected attempts %q %v", calls, err)
	}
}
