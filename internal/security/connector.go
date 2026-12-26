package security

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type connector struct {
	file, clientID, issuer string
}

func (r *Route) configureConnector(env func(string) string) bool {
	if r.Auth == "" {
		return r.token != ""
	}
	if (r.Kind != "api" && r.Kind != "mcp") || r.EAC != nil || r.AKB != nil || !r.Mandatory ||
		r.TokenEnv != "SEC_UPSTREAM_"+r.Alias || !strings.HasPrefix(r.Endpoint, "https://") {
		return false
	}
	r.connector.file = env(r.TokenEnv + "_FILE")
	switch r.Auth {
	case "bearer", "api_key":
	case "oauth2":
		r.connector.clientID = env(r.TokenEnv + "_CLIENT_ID")
		r.connector.issuer = env(r.TokenEnv + "_TOKEN_URL")
		if r.connector.clientID == "" || !strings.HasPrefix(r.connector.issuer, "https://") || !safeEndpoint(r.connector.issuer) {
			return false
		}
	default:
		return false
	}
	_, ok := r.credential()
	return ok
}

func (r Route) credential() (string, bool) {
	value := r.token
	if path := r.connector.file; path != "" {
		if !filepath.IsAbs(path) {
			return "", false
		}
		f, err := os.Open(path)
		if err != nil {
			return "", false
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0007 != 0 {
			return "", false
		}
		data, err := io.ReadAll(io.LimitReader(f, 8193))
		if err != nil || len(data) > 8192 {
			return "", false
		}
		value = strings.TrimSuffix(string(data), "\n")
	}
	return value, value != "" && !strings.ContainsAny(value, "\r\n")
}

func (g *Registry) authorizeConnector(req *http.Request, r Route) bool {
	if r.Auth == "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
		return true
	}
	secret, ok := r.credential()
	if !ok {
		return false
	}
	switch r.Auth {
	case "api_key":
		req.Header.Set("X-API-Key", secret)
		return true
	case "oauth2":
		token, err := http.NewRequestWithContext(req.Context(), "POST", r.connector.issuer, strings.NewReader("grant_type=client_credentials"))
		if err != nil {
			return false
		}
		token.SetBasicAuth(url.QueryEscape(r.connector.clientID), url.QueryEscape(secret))
		token.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response, err := g.client.Do(token)
		if err != nil {
			return false
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			return false
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, 65537))
		var result struct {
			Access string `json:"access_token"`
			Type   string `json:"token_type"`
			Error  string `json:"error"`
		}
		if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &result) != nil || result.Error != "" ||
			!strings.EqualFold(result.Type, "Bearer") || result.Access == "" || strings.ContainsAny(result.Access, " \r\n\t") {
			return false
		}
		secret = result.Access
	case "bearer":
	default:
		return false
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	return true
}

// CheckConnector is an operator-only probe for an explicitly configured route.
func (s *Service) CheckConnector(ctx context.Context, alias string) error {
	if s.registry != nil {
		for _, r := range s.registry.Routes {
			if r.Alias != alias || r.Auth == "" {
				continue
			}
			req, err := http.NewRequestWithContext(ctx, "HEAD", r.Endpoint, nil)
			if err == nil && s.registry.authorizeConnector(req, r) {
				res, err := s.registry.client.Do(req)
				if err == nil {
					res.Body.Close()
					if res.StatusCode >= 200 && res.StatusCode < 300 {
						return nil
					}
				}
			}
			break
		}
	}
	return fmt.Errorf("connector HEAD check failed")
}
