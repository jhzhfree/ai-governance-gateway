package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jhzhfree/ai-governance-gateway/internal/security"
	"os"
	"path/filepath"
	"testing"
)

func TestRelease(t *testing.T) {
	t.Setenv("SEC_IAM_SECRET", "test")
	t.Setenv("SEC_UPSTREAM_LAB", "test")
	policy, _ := os.ReadFile("../../deploy/security/proxy-policy.example.json")
	reg, _ := os.ReadFile("../../deploy/security/registry.example.json")
	var registry security.Registry
	if err := json.Unmarshal(reg, &registry); err != nil {
		t.Fatal(err)
	}
	registry.Routes = registry.Routes[:1]
	registry.Routes[0].Mandatory = true
	reg, _ = json.Marshal(registry)
	s, err := security.New(nil, policy)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WithRegistry(reg, os.Getenv); err != nil {
		t.Fatal(err)
	}
	w := watcher{dir: t.TempDir(), scope: "proxy:llm:chat", agent: "11111111-1111-1111-1111-111111111111", base: s, ready: func(context.Context) error { return nil }}
	c := security.RouteRelease{Application: registry.Application, Agent: w.agent, Scope: w.scope, Mode: "autonomous", Route: registry.Routes[0]}
	c.Route.Mode = c.Mode
	c.Route.Target = "other"
	_, hash, err := s.Candidate(c)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*security.RouteRelease){
		"cross app":      func(x *security.RouteRelease) { x.Application = "other" },
		"cross agent":    func(x *security.RouteRelease) { x.Agent = "other" },
		"wrong mode":     func(x *security.RouteRelease) { x.Mode = "on_behalf_of" },
		"unprotected":    func(x *security.RouteRelease) { x.Route.Mandatory = false },
		"changed secret": func(x *security.RouteRelease) { x.Route.TokenEnv = "SEC_UPSTREAM_OTHER" },
	} {
		x := c
		mutate(&x)
		if _, _, err := s.Candidate(x); err == nil {
			t.Fatal(name)
		}
	}
	c.Hash = hash
	put := func(o order) error {
		raw, _ := json.Marshal(o)
		if err := os.WriteFile(filepath.Join(w.dir, "desired.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		return w.refresh()
	}
	if put(order{ID: "1", Change: &c}) != nil || w.active.Load() == s || w.active.Load() == nil {
		t.Fatal("not activated")
	}
	active := w.active.Load()
	c.Route.Target = "modified"
	if put(order{ID: "2", Change: &c}) == nil || w.active.Load() != active {
		t.Fatal("wrong fingerprint accepted")
	}
	w.ready = func(context.Context) error { return errors.New("offline") }
	if put(order{ID: "3", Base: true}) == nil || w.active.Load() != active {
		t.Fatal("unhealthy switch")
	}
	w.ready = func(context.Context) error { return nil }
	if put(order{ID: "4", Base: true}) != nil || w.active.Load() != s {
		t.Fatal("rollback failed")
	}
}
