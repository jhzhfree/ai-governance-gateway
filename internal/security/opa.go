package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

// WithOPA pins the revision of a deny-only overlay. It cannot turn a local denial into a grant.
func (s *Service) WithOPA(endpoint, revision string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || revision == "" || (u.Scheme != "https" && !(u.Scheme == "http" && u.Hostname() == "127.0.0.1")) {
		return errors.New("invalid OPA endpoint or revision")
	}
	s.endpoint = endpoint
	s.revision = revision
	s.policy = "v1-" + digest([]string{s.policy, endpoint, revision})
	return nil
}
func (s *Service) overlay(ctx context.Context, p Principal, q Request, d DecisionResult) (bool, error) {
	payload, _ := json.Marshal(map[string]any{"input": map[string]any{"tenant": p.Tenant, "agent": p.Agent, "application": p.Application, "subject": p.Subject, "tool": q.Tool, "version": q.Version, "resource": q.Resource, "action": q.Action, "risk": d.Score}})
	req, err := http.NewRequestWithContext(ctx, "POST", s.endpoint, bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	var out struct {
		Result struct {
			Allow    *bool
			Revision string
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&out) != nil || out.Result.Allow == nil || out.Result.Revision != s.revision {
		return false, errors.New("OPA decision unavailable")
	}
	return *out.Result.Allow, nil
}
