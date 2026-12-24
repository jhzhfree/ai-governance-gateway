package security

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The mapped AKB session is held by the gateway, never supplied by a tool call.
type AKBBinding struct {
	Tenant   string `json:"tenant_id"`
	Agent    string `json:"agent_id"`
	Subject  string `json:"subject"`
	UserCode string `json:"user_code"`
	KB       int64  `json:"knowledge_base_id"`
}

func (b AKBBinding) matches(p Principal) bool {
	return b.Tenant == p.Tenant && b.Agent == p.Agent && b.Subject == p.Subject
}
func (r Route) validAKB() bool {
	b := r.AKB
	u, err := url.Parse(r.Endpoint)
	return err == nil && u.Path == "/api/knowledge/agent/passages" && u.RawPath == "" && r.EAC == nil &&
		r.Kind == "mcp" && r.Action == "read" && r.Target == "akb.passages" && b.KB > 0 &&
		r.Resource == "kb:"+strconv.FormatInt(b.KB, 10) && b.Subject != "" && b.Agent != "" && b.Tenant != "" && strings.TrimSpace(b.UserCode) != ""
}

type passage struct {
	Source   string `json:"source"`
	Unit     string `json:"unit"`
	Revision int    `json:"revision"`
	Text     string `json:"text"`
}

func (g *Registry) passages(ctx context.Context, r Route, keyword string) ([]passage, bool) {
	body, _ := json.Marshal(map[string]any{"knowledgeBaseId": r.AKB.KB, "expectedSubject": r.AKB.UserCode, "keyword": keyword})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	req.Header.Set("X-AKB-Gateway", r.akbKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	res, err := g.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, false
	}
	var reply struct {
		Success bool      `json:"success"`
		Data    []passage `json:"data"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &reply) != nil || !reply.Success || reply.Data == nil || len(reply.Data) > 3 {
		return nil, false
	}
	for _, x := range reply.Data {
		if x.Source == "" || x.Unit == "" || x.Revision < 1 || strings.TrimSpace(x.Text) == "" || len([]rune(x.Text)) > 800 {
			return nil, false
		}
	}
	return reply.Data, true
}

// Re-read the current session, ACLs, revisions and projected text before release.
// Compare the complete ordered projection, including empty results.
func (s *Service) retrieve(ctx context.Context, p Principal, r Route, q Request) (string, DecisionResult, bool) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	first, ok := s.registry.passages(ctx, r, q.Text)
	if !ok {
		return "", decide(100, "AKB_UNAVAILABLE"), false
	}
	var combined strings.Builder
	for _, x := range first {
		for _, v := range []string{x.Source, x.Unit, x.Text} {
			if reason := r.rules.check(v); reason != "" {
				return "", decide(100, reason), true
			}
			if reason := detect(v, true); reason != "" {
				return "", decide(100, reason), true
			}
		}
		combined.WriteString(x.Text)
	}
	if reason := detect(combined.String(), true); reason != "" {
		return "", decide(100, reason), true
	}
	if reason := r.rules.check(combined.String()); reason != "" {
		return "", decide(100, reason), true
	}
	next, ok := s.registry.passages(ctx, r, q.Text)
	if !ok {
		return "", decide(100, "AKB_UNAVAILABLE"), false
	}
	if digest(first) != digest(next) {
		return "", decide(100, "AKB_CHANGED"), true
	}
	if s.endpoint != "" {
		allowed, err := s.overlay(ctx, p, q, evaluate(p, q))
		if err != nil {
			return "", decide(100, "OPA_UNAVAILABLE"), false
		}
		if !allowed {
			return "", decide(100, "OPA_DENIED"), true
		}
	}
	data, _ := json.Marshal(first)
	return string(data), decide(0, "AKB_CHECKED"), true
}
