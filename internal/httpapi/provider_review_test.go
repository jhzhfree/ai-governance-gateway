package httpapi_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhzhfree/ai-governance-gateway/internal/control"
	"github.com/jhzhfree/ai-governance-gateway/internal/provider"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestSignedProviderSwitchAndRollback(t *testing.T) {
	f, base := managedSetup(t)
	dir := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	write("review.pem", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	manager, err := base.WithSignedReview("cn-prod", filepath.Join(dir, "review.pem"), dir)
	if err != nil {
		t.Fatal(err)
	}
	*f.store = *control.NewWithCatalog(f.pool, manager).WithProviderManager(manager)
	cfg := testutil.MainlandConfig()
	original := cfg
	original.Models = original.Models[:1]
	replacement := cfg
	replacement.Models = replacement.Models[1:2]
	approve := func(rev int, scope string, ttl time.Duration, config provider.Config) {
		t.Helper()
		b, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		message := fmt.Appendf(nil, "aigw-provider-v1 %s %d %s CHG-42\n%s", scope, rev, time.Now().UTC().Add(ttl).Format(time.RFC3339), b)
		name := fmt.Sprintf("%d.review", rev)
		write(name, message)
		write(name+".sig", ed25519.Sign(priv, message))
	}
	publish := func(actor string, rev int, config provider.Config, status int) {
		t.Helper()
		f.request(f.token(actor), "PUT", "/api/v1/providers", map[string]any{"expected_revision": rev, "configuration": config}, status)
	}
	publish("alice", 0, original, 400)
	approve(0, "cn-dev", time.Hour, original)
	publish("alice", 0, original, 400)
	approve(0, "cn-prod", -time.Hour, original)
	publish("alice", 0, original, 400)
	approve(0, "cn-prod", time.Hour, original)
	write("0.review.sig", make([]byte, ed25519.SignatureSize))
	publish("alice", 0, original, 400)
	approve(0, "cn-prod", time.Hour, original)
	publish("bob", 0, original, 403)
	publish("alice", 0, replacement, 400)
	publish("alice", 0, original, 200)
	publish("alice", 0, original, 409)
	approve(1, "cn-prod", time.Hour, replacement)
	publish("alice", 1, replacement, 200)
	publish("alice", 2, original, 400)
	if _, ok := manager.Find(original.Models[0].ID); ok {
		t.Fatal("removed route still active")
	}
	if _, ok := manager.Find(replacement.Models[0].ID); !ok {
		t.Fatal("replacement missing")
	}
	approve(2, "cn-prod", time.Hour, original)
	publish("alice", 2, original, 200)
	if _, ok := manager.Find(original.Models[0].ID); !ok {
		t.Fatal("rollback failed")
	}
	var count int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM provider_configuration_events WHERE actor_subject='alice' AND revision BETWEEN 1 AND 3").Scan(&count); err != nil || count != 3 {
		t.Fatalf("audit %d %v", count, err)
	}
}
