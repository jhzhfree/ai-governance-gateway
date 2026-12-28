// Package inference supports an explicit, single alternate model on a gateway's
// pre-dispatch circuit denial. It never replays an upstream attempt.
package inference

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Client struct {
	endpoint, primary, alternate string
	http                         *http.Client
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type Chat struct {
	Messages  []Message `json:"messages"`
	MaxTokens int       `json:"max_tokens"`
	Stream    bool      `json:"stream"`
}

// Trace records gateway attempts even when the final request fails.
type Trace struct {
	PrimaryID      string
	AlternateID    string
	RequestedModel string
}

var alias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
var requestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
var delay = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)

// New binds both routes to one trusted HTTPS origin. Supply an empty alternate
// to disable switching. Only use routes approved for the same data.
func New(origin, primary, alternate string, roots *x509.CertPool) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || !alias.MatchString(primary) || primary == alternate || (alternate != "" && !alias.MatchString(alternate)) {
		return nil, errors.New("invalid inference origin or route pair")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, IdleConnTimeout: 90 * time.Second, DisableCompression: true}
	return &Client{endpoint: "https://" + u.Host + "/v1/chat/completions", primary: primary, alternate: alternate, http: &http.Client{Transport: transport, Timeout: 125 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) send(ctx context.Context, key, model string, chat Chat) (*http.Response, error) {
	payload, err := json.Marshal(struct {
		Model string `json:"model"`
		Chat
	}{model, chat})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	return c.http.Do(req)
}

type prefixedBody struct {
	io.Reader
	io.Closer
}

// Require the gateway's exact denial envelope. Unknown formats fail closed.
func circuitDenied(resp *http.Response) (bool, error) {
	id := resp.Header.Get("X-Request-ID")
	if resp.StatusCode != 503 || len(resp.Header.Values("X-Request-ID")) != 1 || !requestID.MatchString(id) || len(resp.Header.Values("Retry-After")) != 1 || !delay.MatchString(resp.Header.Get("Retry-After")) || len(resp.Header.Values("Content-Type")) != 1 || resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Content-Encoding") != "" {
		return false, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil {
		resp.Body.Close()
		return false, err
	}
	expected := `{"error":{"code":"supplier_circuit_open","message":"supplier_circuit_open","request_id":"` + id + `"}}`
	if len(raw) > 1024 || string(bytes.TrimSpace(raw)) != expected {
		resp.Body = prefixedBody{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
		return false, nil
	}
	return true, resp.Body.Close()
}

// Complete returns the final HTTP response, including non-2xx responses.
// The caller must close its body. Use a context deadline for both attempts.
func (c *Client) Complete(ctx context.Context, key string, chat Chat) (*http.Response, Trace, error) {
	trace := Trace{RequestedModel: c.primary}
	if key == "" || strings.ContainsAny(key, " \r\n\t") {
		return nil, trace, errors.New("invalid project key")
	}
	resp, err := c.send(ctx, key, c.primary, chat)
	if err != nil {
		return nil, trace, err
	}
	trace.PrimaryID = resp.Header.Get("X-Request-ID")
	if c.alternate == "" {
		return resp, trace, nil
	}
	denied, err := circuitDenied(resp)
	if err != nil {
		return nil, trace, err
	}
	if !denied {
		return resp, trace, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, trace, err
	}
	trace.RequestedModel = c.alternate
	resp, err = c.send(ctx, key, c.alternate, chat)
	if resp != nil {
		trace.AlternateID = resp.Header.Get("X-Request-ID")
	}
	return resp, trace, err
}
