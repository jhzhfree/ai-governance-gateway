package httpapi_test

import (
	"context"
	"crypto/x509"
	"github.com/jhzhfree/ai-governance-gateway/internal/control"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
	chatclient "github.com/jhzhfree/ai-governance-gateway/sdk/inference"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestClientSwitchBeforeDispatchOnly(t *testing.T) {
	var calls atomic.Int32
	healthy := testutil.SupplierFixture(t)
	f := providerSetup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 5 {
			w.WriteHeader(503)
			return
		}
		healthy.ServeHTTP(w, r)
	}))
	o, p, key := providerProject(f)
	const primary, alternate = "aliyun/fixture", "zhipu/fixture"
	limited := parse[control.IssuedKey](t, f.request(f.token("alice"), "POST", projectPath(o, p)+"/keys", map[string]any{"name": "primary only", "models": []string{primary}, "ttl_seconds": 3600}, 201))
	server := httptest.NewTLSServer(f.server.Config.Handler)
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client, err := chatclient.New(server.URL, primary, alternate, roots)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	run := func(secret string, stream bool, status int) chatclient.Trace {
		t.Helper()
		resp, trace, err := client.Complete(ctx, secret, chatclient.Chat{MaxTokens: 8, Stream: stream, Messages: []chatclient.Message{{Role: "user", Content: "hello"}}})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if _, err := io.Copy(io.Discard, resp.Body); err != nil || resp.StatusCode != status {
			t.Fatalf("got %d want %d err=%v", resp.StatusCode, status, err)
		}
		return trace
	}
	for i := 0; i < 5; i++ {
		if run(key.Secret, false, 502).AlternateID != "" {
			t.Fatal("replayed failed dispatch")
		}
	}
	if run(limited.Secret, false, 403).AlternateID == "" || calls.Load() != 5 {
		t.Fatal("alternate did not enforce key ACL")
	}
	for i, stream := range []bool{false, true} {
		trace := run(key.Secret, stream, 200)
		if trace.PrimaryID == "" || trace.AlternateID == "" || trace.PrimaryID == trace.AlternateID || trace.RequestedModel != alternate || calls.Load() != int32(i+6) {
			t.Fatal("unexpected attempt trace")
		}
		var count int
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM budget_reservations WHERE request_id=$1`, trace.PrimaryID).Scan(&count); err != nil || count != 0 {
			t.Fatal("denied primary reserved funds")
		}
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM budget_reservations JOIN inference_attempts USING(request_id) WHERE request_id=$1 AND state='settled' AND model=$2 AND stream=$3`, trace.AlternateID, alternate, stream).Scan(&count); err != nil || count != 1 {
			t.Fatalf("alternate settlement %d %v", count, err)
		}
	}
}
