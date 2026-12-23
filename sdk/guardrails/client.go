// Package guardrails wraps an existing MCP executor at the trusted tool boundary.
package guardrails

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	base string
	http *http.Client
}
type Call struct {
	Tool      string            `json:"tool_id"`
	Version   string            `json:"tool_version"`
	Resource  string            `json:"resource"`
	Action    string            `json:"action"`
	Execution string            `json:"execution_id"`
	Args      map[string]string `json:"arguments"`
	Approval  string            `json:"approval_id,omitempty"`
}
type Decision struct {
	ID       string `json:"decision_id"`
	Outcome  string `json:"decision"`
	Approval string `json:"approval_id"`
}

var (
	ErrUnavailable = errors.New("security decision unavailable")
	ErrBlocked     = errors.New("operation blocked")
	ErrPending     = errors.New("approval required")
	ErrUnknown     = errors.New("execution outcome unknown; reconcile before retry")
	ErrWithheld    = errors.New("execution completed but result withheld")
)

func New(origin string, cert tls.Certificate, roots *x509.CertPool) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" || len(cert.Certificate) == 0 {
		return nil, ErrUnavailable
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: roots, MinVersion: tls.VersionTLS13}}
	return &Client{strings.TrimRight(origin, "/") + "/api/v1/security/", &http.Client{Transport: transport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) post(ctx context.Context, path string, v any) (Decision, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Decision{}, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+path, bytes.NewReader(b))
	if err != nil {
		return Decision{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Security-Request", "1")
	res, err := c.http.Do(req)
	if err != nil {
		return Decision{}, ErrUnavailable
	}
	defer res.Body.Close()
	var d Decision
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&d) != nil || d.ID == "" {
		return Decision{}, ErrUnavailable
	}
	return d, nil
}

// Execute must be installed at the server that holds the actual tool credentials.
// The callback must bind the exact resource and recheck business permissions.
// Never automatically repeat a callback after ErrUnknown or ErrWithheld.
func (c *Client) Execute(ctx context.Context, q Call, run func(context.Context, Call) (string, error)) (string, Decision, error) {
	q.Args = maps.Clone(q.Args)
	path := "mcp/authorize"
	if q.Approval != "" {
		path = "execution-grants/redeem"
	}
	d, err := c.post(ctx, path, q)
	if err != nil {
		return "", d, err
	}
	if d.Outcome == "APPROVAL" {
		return "", d, ErrPending
	}
	if d.Outcome != "ALLOW" {
		return "", d, ErrBlocked
	}
	result, err := run(ctx, q)
	if err != nil {
		return "", d, ErrUnknown
	}
	check, err := c.post(ctx, "mcp/check-result", map[string]string{"text": result})
	if err != nil || check.Outcome != "ALLOW" {
		return "", d, ErrWithheld
	}
	return result, d, nil
}
