package inference

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNoAmbiguousReplay(t *testing.T) {
	const id = "abcdefgh12345678"
	const body = `{"error":{"code":"supplier_circuit_open","message":"supplier_circuit_open","request_id":"abcdefgh12345678"}}`
	for _, tc := range []struct {
		name                            string
		status                          int
		payload, request, delay, backup string
		calls                           int
	}{
		{"disabled", 503, body, id, "30", "", 1},
		{"denied twice", 503, body, id, "30", "b", 2},
		{"different ID", 503, body, "abcdefghijklmnop", "30", "b", 1},
		{"missing delay", 503, body, id, "", "b", 1},
		{"generic failure", 503, "unavailable", id, "30", "b", 1},
		{"upstream error", 502, body, id, "30", "b", 1},
		{"authorization", 403, body, id, "30", "b", 1},
		{"redirect", 307, body, id, "30", "b", 1},
		{"partial stream", 200, "data: truncated", id, "30", "b", 1},
		{"truncated", 503, body[:len(body)-1], id, "30", "b", 1},
		{"oversized", 503, body + strings.Repeat(" ", 2048), id, "30", "b", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := New("https://gateway.example", "a", tc.backup, nil)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				count++
				if count > 2 || r.URL.Host != "gateway.example" || r.Header.Get("Authorization") != "Bearer sample" {
					t.Fatal("unexpected dispatch")
				}
				h := http.Header{}
				h.Set("X-Request-ID", tc.request)
				h.Set("Content-Type", "application/json")
				h.Set("Retry-After", tc.delay)
				h.Set("Location", "https://elsewhere.example/")
				return &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.payload))}, nil
			})
			resp, _, err := c.Complete(context.Background(), "sample", Chat{})
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if err != nil || string(got) != tc.payload || count != tc.calls {
				t.Fatalf("calls=%d or changed response", count)
			}
		})
	}
}

func TestNoRetryTransportFailure(t *testing.T) {
	for _, origin := range []string{"http://gateway.example", "https://user@gateway.example", "https://gateway.example/path", "https://gateway.example?key=x"} {
		if _, err := New(origin, "a", "b", nil); err == nil {
			t.Fatal("accepted unsafe origin")
		}
	}
	c, err := New("https://gateway.example", "a", "b", nil)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) { count++; return nil, context.DeadlineExceeded })
	if _, _, err := c.Complete(context.Background(), "sample", Chat{}); err == nil || count != 1 {
		t.Fatal("retried unknown dispatch")
	}
}
