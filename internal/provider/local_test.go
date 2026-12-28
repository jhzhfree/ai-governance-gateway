package provider_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jhzhfree/ai-governance-gateway/internal/provider"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestLocalCatalogIsolation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path, socket := filepath.Join(dir, "models.json"), filepath.Join(dir, "sdk.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := testutil.MainlandConfig()
	cfg.Models = cfg.Models[:1]
	m := &cfg.Models[0]
	write := func() []byte {
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	write()
	if _, err = provider.LocalCatalog(path, socket); err == nil {
		t.Fatal("accepted legacy route")
	}
	m.AccountRef = "acct"
	m.DeploymentID = "bj-1"
	m.ResponseMode = "json"
	raw := write()
	var calls atomic.Int32
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req provider.Request
		if r.Method != "POST" || r.URL.Path != "/internal/chat" || r.Header.Get("X-Inventory-SHA256") != fmt.Sprintf("%x", sha256.Sum256(raw)) || len(r.Header.Values("Authorization")) != 0 || json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != m.ID {
			t.Error("unexpected adapter request")
		}
		w.Header().Set("Location", "http://localhost/internal/other")
		w.WriteHeader(307)
	})}
	go server.Serve(listener)
	defer server.Close()
	catalog, err := provider.LocalCatalog(path, socket)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := provider.New(cfg, func(string) string { return "synthetic" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	native, _ := direct.Find(m.ID)
	route, _ := catalog.Find(m.ID)
	if native.PriceVersion() == route.PriceVersion() {
		t.Fatal("engine change missing from route identity")
	}
	req := provider.Request{Model: m.ID, Messages: []provider.Message{{Role: "user", Content: "synthetic"}}, MaxTokens: 1}
	res, err := route.Open(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 307 {
		t.Fatal("redirect followed")
	}
	reject := func(r provider.Request) {
		if response, err := route.Open(context.Background(), r); err == nil {
			response.Body.Close()
			t.Fatal("unexpected dispatch")
		}
	}
	invalid := req
	invalid.Model = "aliyun/other"
	reject(invalid)
	invalid = req
	invalid.Stream = true
	reject(invalid)
	if err = os.Chmod(socket, 0666); err != nil {
		t.Fatal(err)
	}
	reject(req)
	if _, err = provider.LocalCatalog(path, socket); err == nil {
		t.Fatal("accepted public socket")
	}
	if err = server.Close(); err != nil {
		t.Fatal(err)
	}
	reject(req)
	if calls.Load() != 1 {
		t.Fatal("unexpected replay")
	}
}
