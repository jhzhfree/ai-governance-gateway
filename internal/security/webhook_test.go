package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestWebhookDelivery(t *testing.T) {
	ctx := t.Context()
	db := testutil.EmptyDatabase(t)
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO sec_event(id,tenant,agent,actor,stage,result,created)
 SELECT id,tenant,'hidden-agent','hidden-name','detect/input',jsonb_build_object('reason',reason,'decision','BLOCK','text','hidden-body'),ts FROM
 (VALUES ('target','acme','PII',now()),('other','elsewhere','PII',now()),('earlier','acme','PII',now()-interval '2 hours'),('ordinary','acme','MODE_MISMATCH',now())) e(id,tenant,reason,ts)`)
	secret := strings.Repeat("k", 32)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var a alert
		if json.Unmarshal(body, &a) != nil || a.Tenant != "acme" || a.Severity != "CRITICAL" || strings.Contains(string(body), "hidden") || r.Method != "POST" || r.URL.Path != "/" {
			t.Errorf("invalid notification %s", body)
		}
		if r.Header.Get("Idempotency-Key") != digest([]string{"acme", a.ID}) {
			t.Error("bad deduplication key")
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(r.Header.Get("X-Alert-Timestamp") + "."))
		mac.Write(body)
		if r.Header.Get("X-Alert-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("invalid signature")
		}
		n := calls.Add(1)
		switch a.ID {
		case "target":
			if n == 1 {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(204)
		case "redirect":
			http.Redirect(w, r, "/forbidden", 307)
		default:
			t.Errorf("unexpected id %s", a.ID)
		}
	}))
	defer server.Close()
	c := alertClient()
	c.Transport = server.Client().Transport
	cfg := map[string]string{"SEC_ALERT_TENANT": "acme", "SEC_ALERT_SINCE": time.Now().Add(-time.Hour).Format(time.RFC3339), "SEC_ALERT_SECRET": secret}
	run := func() error { return notify(ctx, db, func(k string) string { return cfg[k] }, c) }
	for _, url := range []string{"http://127.0.0.1", server.URL + "?token=forbidden", "https://user@example.org"} {
		cfg["SEC_ALERT_URL"] = url
		if run() == nil {
			t.Fatal("accepted unsafe endpoint")
		}
	}
	cfg["SEC_ALERT_URL"] = server.URL
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- run() }()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || calls.Load() != 1 {
		t.Fatal(a, b, calls.Load())
	}
	status := func(id, want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(ctx, scoredIncidents+" SELECT delivery FROM deliveries WHERE source=$2", "acme", id).Scan(&got); err != nil || got != want {
			t.Fatal(id, got, want, err)
		}
	}
	status("target", "RETRY")
	if run() != nil || calls.Load() != 1 {
		t.Fatal("retried too soon")
	}
	age := func() { exec("UPDATE sec_event SET created=created-interval '6 minutes' WHERE stage LIKE 'webhook/%'") }
	age()
	if run() != nil || run() != nil || calls.Load() != 2 {
		t.Fatal("delivery not deduplicated")
	}
	status("target", "SENT")
	exec(`INSERT INTO sec_event(id,tenant,agent,actor,stage,result) VALUES('redirect','acme','agent','actor','detect/input','{"decision":"BLOCK","reason":"SECRET"}')`)
	for range 3 {
		if run() == nil {
			t.Fatal("redirect accepted")
		}
		age()
	}
	if run() != nil || calls.Load() != 5 {
		t.Fatal("retry budget", calls.Load())
	}
	status("redirect", "FAILED")
	exec(`INSERT INTO sec_event(id,tenant,agent,actor,stage,result) VALUES('crash','acme','agent','actor','detect/input','{"decision":"BLOCK","reason":"SECRET"}')`)
	for i := 1; i <= 3; i++ {
		batch, err := claimAlerts(ctx, db, "acme", time.Now().Add(-time.Hour))
		if err != nil || len(batch) != 1 || batch[0].Attempt != i {
			t.Fatal(batch, err)
		}
		status("crash", "SENDING")
		age()
	}
	status("crash", "UNKNOWN")
	if run() != nil || calls.Load() != 5 {
		t.Fatal("ambiguous delivery retried")
	}
}
