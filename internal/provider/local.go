package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// LocalCatalog is deliberately separate from direct delivery. It never reads
// supplier credentials or falls back to a network endpoint.
func LocalCatalog(path, socket string) (*Catalog, error) {
	if !filepath.IsAbs(socket) || filepath.Clean(socket) != socket {
		return nil, errors.New("absolute local adapter socket required")
	}
	check := func() error {
		dir, err := os.Lstat(filepath.Dir(socket))
		if err != nil || !dir.IsDir() || dir.Mode().Perm()&0077 != 0 {
			return errors.New("private adapter directory required")
		}
		st, err := os.Lstat(socket)
		if err != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0077 != 0 {
			return errors.New("private adapter socket required")
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open adapter inventory")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (256<<10)+1))
	if err != nil {
		return nil, errors.New("cannot read adapter inventory")
	}
	cfg, err := DecodeConfig(raw)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if err := check(); err != nil {
				return nil, err
			}
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socket)
		}}
	return newCatalog(cfg, nil, &http.Client{Transport: tr}, hex.EncodeToString(sum[:]))
}

func (r *Route) openLocal(ctx context.Context, req Request) (*http.Response, error) {
	if req.Model != r.model.ID || !ValidateRequest(req) || req.MaxTokens < 1 || int64(req.MaxTokens) > r.model.MaxOutputTokens {
		return nil, errors.New("invalid local adapter request")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/internal/chat", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("X-Inventory-SHA256", r.inventoryHash)
	return r.client.Do(upstream)
}
