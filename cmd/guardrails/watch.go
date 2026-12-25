package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jhzhfree/ai-governance-gateway/internal/security"
)

type watcher struct {
	dir, scope, agent string
	base              *security.Service
	active            atomic.Pointer[security.Service]
	last              string
	ready             func(context.Context) error
}

func (w *watcher) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	s := w.active.Load()
	if s == nil {
		rw.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	s.ServeHTTP(rw, r)
}

type order struct {
	ID     string                 `json:"id"`
	Base   bool                   `json:"base"`
	Change *security.RouteRelease `json:"change"`
}

func (w *watcher) refresh() error {
	raw, err := os.ReadFile(filepath.Join(w.dir, "desired.json"))
	if err != nil {
		return err
	}
	var o order
	if json.Unmarshal(raw, &o) != nil || o.ID == "" || o.Base != (o.Change == nil) {
		return errors.New("invalid order")
	}
	next := w.base
	hash := "base"
	if !o.Base {
		c := o.Change
		if c.Scope != w.scope || c.Agent != w.agent || c.Hash == "" {
			return errors.New("release mismatch")
		}
		hash = c.Hash
		if w.last != string(raw) {
			next, _, err = w.base.Candidate(*c)
			if err != nil {
				return err
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err = w.ready(ctx); err != nil {
		return err
	}
	if w.last != string(raw) {
		w.active.Store(next)
		w.last = string(raw)
	}
	status, _ := json.Marshal(map[string]any{"id": o.ID, "hash": hash, "time": time.Now().Unix()})
	tmp, err := os.CreateTemp(w.dir, ".ack-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(status)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(w.dir, "ack.json"))
}
func (w *watcher) run() {
	for {
		if err := w.refresh(); err != nil {
			fmt.Fprintln(os.Stderr, "gateway release not acknowledged")
		}
		time.Sleep(2 * time.Second)
	}
}
