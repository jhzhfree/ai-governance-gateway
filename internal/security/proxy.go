package security

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Routes are operator-owned. Caller data never supplies a URL, model or credential.
type Route struct {
	Auth         string `json:"auth,omitempty"`
	connector    connector
	actor, owner string
	Mode         string `json:"execution_mode,omitempty"`
	Mandatory    bool   `json:"mandatory,omitempty"`
	rules        contentRules
	Then         []AgentHop  `json:"then,omitempty"`
	Caller       string      `json:"caller_agent_id,omitempty"`
	AKB          *AKBBinding `json:"akb,omitempty"`
	EAC          *EACBinding `json:"eac,omitempty"`
	Kind         string      `json:"kind"`
	Alias        string      `json:"alias"`
	Endpoint     string      `json:"endpoint"`
	Target       string      `json:"target"`
	Version      string      `json:"version"`
	Resource     string      `json:"resource"`
	Action       string      `json:"action"`
	TokenEnv     string      `json:"token_env"`
	token        string
	akbKey       string
	deviceKey    ed25519.PrivateKey
}
type Registry struct {
	VerifyURL   string  `json:"verify_url"`
	Application string  `json:"app_id"`
	Audience    string  `json:"audience"`
	Routes      []Route `json:"routes"`
	secret      string
	client      *http.Client
}
type entitlement struct {
	Mode     string `json:"execution_mode"`
	Owner    string `json:"on_behalf_of,omitempty"`
	Grant    string `json:"delegation_id,omitempty"`
	Evidence string `json:"protection_id,omitempty"`
	// Part of the approval digest. Unmanaged bindings retain their original encoding.
	Assignment  string `json:"assignment_version,omitempty"`
	Active      bool   `json:"active"`
	Agent       string `json:"agent_id"`
	Subject     string `json:"local_subject"`
	Application string `json:"app_id"`
	Scope       string `json:"gateway_scope"`
	Revision    int64  `json:"revision"`
	Epoch       string `json:"binding_epoch"`
	Credential  string `json:"credential_id"`
	Method      string `json:"auth_method"`
}

var aliasRE = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")

func safeEndpoint(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1")
}
func (s *Service) WithRegistry(data []byte, env func(string) string) error {
	var reg Registry
	invalid := errors.New("invalid proxy configuration or missing secret")
	reg.secret = env("SEC_IAM_SECRET")
	if decode(bytes.NewReader(data), &reg) != nil || reg.secret == "" || !safeEndpoint(reg.VerifyURL) || !safeEndpoint(reg.Audience) || reg.Application == "" || len(reg.Routes) == 0 {
		return invalid
	}
	seen := map[string]bool{}
	for i := range reg.Routes {
		r := &reg.Routes[i]
		if !aliasRE.MatchString(r.Alias) || seen[r.Alias] || !safeEndpoint(r.Endpoint) || r.Version == "" || r.Resource == "" || r.Target == "" || !strings.HasPrefix(r.TokenEnv, "SEC_UPSTREAM_") {
			return invalid
		}
		if r.AKB != nil {
			r.akbKey = env(r.TokenEnv + "_GATEWAY_KEY")
			if !r.validAKB() || len(r.akbKey) < 32 {
				return invalid
			}
		}
		if r.EAC != nil && (!r.validEAC() || !r.loadDevice(env(r.TokenEnv+"_DPOP_SEED"))) {
			return invalid
		}
		if r.Kind != "agent" && r.Caller != "" {
			return invalid
		}
		if r.Mode == "" {
			r.Mode = "autonomous"
		}
		if r.Mode != "autonomous" && r.Mode != "on_behalf_of" {
			return invalid
		}
		if r.Mode == "on_behalf_of" || r.Kind == "api" {
			r.Mandatory = true
		}
		switch r.Kind {
		case "api":
			if r.Action != "read" && r.Action != "write" && r.Action != "delete" {
				return invalid
			}
		case "llm":
			if r.Action != "read" {
				return invalid
			}
		case "agent":
			if r.Action != "write" || r.Caller == "" || r.Caller == r.Target {
				return invalid
			}
		case "mcp":
			if r.Action != "read" && r.Action != "write" && r.Action != "delete" {
				return invalid
			}
		default:
			return invalid
		}
		seen[r.Alias] = true
		r.token = env(r.TokenEnv)
		if !r.configureConnector(env) || !r.prepareChain(env) {
			return invalid
		}
	}
	reg.client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s.policy = "v2-" + digest([]any{s.policy, reg})
	s.registry = &reg
	return nil
}

func (r Route) delegateTarget() string {
	if r.Kind == "agent" {
		targets := []string{r.Target}
		for _, h := range r.Then {
			targets = append(targets, h.Target)
		}
		return strings.Join(targets, " → ")
	}
	return ""
}

// CheckProxySchema is read-only. All registries require the route control ledger.
func (s *Service) CheckProxySchema(ctx context.Context) error {
	if s.registry == nil {
		return nil
	}
	if _, err := s.db.Exec(ctx, "SELECT tenant,application,scope,paused,revision,changed_at,input_limit,previous_limit,draft,content_rules,previous_rules FROM sec_route_control LIMIT 0"); err != nil {
		return err
	}
	query := "SELECT decision_id FROM sec_dispatch LIMIT 0"
	for _, route := range s.registry.Routes {
		if route.EAC != nil {
			query = "SELECT d.decision_id,b.owner_binding,b.upstream_id,b.business_status,b.changed_at FROM sec_dispatch d JOIN sec_business_receipt b USING(decision_id) LIMIT 0"
			break
		}
	}
	_, err := s.db.Exec(ctx, query)
	return err
}

func (r Route) scope() string { return "proxy:" + r.Kind + ":" + r.Alias }
func (r Route) matches(t Tool) bool {
	if len(r.Then) > 0 || len(t.Delegates) > 0 {
		if r.Kind != "agent" || len(t.Delegates) != 1+len(r.Then) || t.Delegates[0] != r.Target {
			return false
		}
		for i, h := range r.Then {
			if t.Delegates[i+1] != h.Target {
				return false
			}
		}
	}
	return r.scope() == t.ID && r.Version == t.Version && r.Resource == t.Resource && r.Action == t.Action
}
func (g *Registry) find(p Principal, alias string) (Route, bool) {
	if g != nil && !p.Reviewer && p.Application == g.Application {
		for _, r := range g.Routes {
			if r.Alias == alias && (r.Kind != "agent" || r.Caller == p.Agent) && (r.AKB == nil || r.AKB.matches(p)) && (r.EAC == nil || r.EAC.matches(p)) {
				for _, t := range p.Tools {
					if r.matches(t) {
						return r, true
					}
				}
			}
		}
	}
	return Route{}, false
}

func (g *Registry) fingerprint(p Principal, r Route) string {
	return digest([]any{g.Application, g.Audience, g.VerifyURL, p, r})
}
func (g *Registry) verify(ctx context.Context, in *http.Request, p Principal, r Route, execution string) (entitlement, int) {
	scheme, token, ok := strings.Cut(in.Header.Get("Authorization"), " ")
	proof := in.Header.Get("DPoP")
	if (r.AKB != nil || r.Kind == "agent") && (scheme != "DPoP" || len(in.Header.Values("DPoP")) != 1) {
		return entitlement{}, http.StatusUnauthorized
	}
	if !ok || token == "" || len(in.Header.Values("Authorization")) != 1 || !(scheme == "Bearer" && strings.HasPrefix(token, "agk_") || scheme == "DPoP" && proof != "") {
		return entitlement{}, 401
	}
	body, _ := json.Marshal(map[string]any{"execution_mode": r.Mode, "execution_id": execution, "route_hash": g.fingerprint(p, r), "mandatory": r.Mandatory, "method": "POST", "uri": g.Audience, "scheme": scheme, "token": token, "proof": proof, "gateway_scope": r.scope()})
	req, err := http.NewRequestWithContext(ctx, "POST", g.VerifyURL, bytes.NewReader(body))
	if err != nil {
		return entitlement{}, 503
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-App-Id", g.Application)
	req.Header.Set("X-App-Secret", g.secret)
	res, err := g.client.Do(req)
	if err != nil {
		return entitlement{}, 503
	}
	defer res.Body.Close()
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return entitlement{}, 403
	}
	var a entitlement
	if res.StatusCode != 200 || decode(io.LimitReader(res.Body, 16384), &a) != nil {
		return entitlement{}, 503
	}
	if a.Mode != r.Mode || (r.Mandatory && a.Evidence == "") ||
		(r.Mode == "on_behalf_of" && (a.Owner == "" || a.Grant == "" || a.Method != "DPOP")) ||
		(r.Mode == "autonomous" && (a.Owner != "" || a.Grant != "")) {
		return entitlement{}, 403
	}
	if !a.Active || a.Application != p.Application || a.Agent != p.Agent || a.Subject != p.Subject || a.Scope != r.scope() || a.Revision < 1 || a.Epoch == "" || a.Credential == "" || !(scheme == "Bearer" && a.Method == "API_KEY" || scheme == "DPoP" && a.Method == "DPOP") {
		return entitlement{}, 403
	}
	return a, 0
}

func (r Route) payload(q Request, id string) any {
	if r.Kind == "api" {
		if q.Args == nil {
			return map[string]string{}
		}
		return q.Args
	}
	if r.Kind == "llm" {
		return map[string]any{"model": r.Target, "stream": false, "max_tokens": 512, "messages": []any{map[string]string{"role": "user", "content": q.Text}}}
	}
	method := "tools/call"
	params := map[string]any{"name": r.Target, "arguments": q.Args}
	if r.Kind == "agent" {
		method = "message/send"
		params = map[string]any{"message": map[string]any{"role": "user", "kind": "message", "messageId": id, "parts": []any{map[string]string{"kind": "text", "text": q.Text}}}}
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

// Only text is released. Protocol metadata and upstream errors stay private.
func (r Route) extract(raw []byte, id string) (string, bool) {
	if r.Kind == "api" {
		var reply struct {
			Output string `json:"output"`
		}
		if decode(bytes.NewReader(raw), &reply) != nil || strings.TrimSpace(reply.Output) == "" {
			return "", false
		}
		return reply.Output, true
	}
	var result struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      string          `json:"id"`
		Error   json.RawMessage `json:"error"`
		Choices []struct{ Message struct{ Content string } }
		Result  struct {
			IsError bool
			Content []struct{ Type, Text string }
			Parts   []struct{ Kind, Text string }
		}
	}
	if json.Unmarshal(raw, &result) != nil || len(result.Error) > 0 {
		return "", false
	}
	if r.Kind == "llm" {
		if len(result.Choices) != 1 {
			return "", false
		}
		v := result.Choices[0].Message.Content
		return v, v != ""
	}
	if result.JSONRPC != "2.0" || result.ID != id || result.Result.IsError {
		return "", false
	}
	var out strings.Builder
	if r.Kind == "mcp" {
		for _, part := range result.Result.Content {
			if part.Type != "text" {
				return "", false
			}
			out.WriteString(part.Text)
		}
	} else {
		for _, part := range result.Result.Parts {
			if part.Kind != "text" {
				return "", false
			}
			out.WriteString(part.Text)
		}
	}
	return out.String(), out.Len() > 0
}
func (g *Registry) send(ctx context.Context, r Route, q Request, id string) (string, bool) {
	b, _ := json.Marshal(r.payload(q, id))
	req, e := http.NewRequestWithContext(ctx, "POST", r.Endpoint, bytes.NewReader(b))
	if e != nil {
		return "", false
	}
	if !g.authorizeConnector(req, r) {
		return "", false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if r.Kind == "api" {
		req.Header.Set("Idempotency-Key", id)
		req.Header.Set("X-Execution-Mode", r.Mode)
		req.Header.Set("X-Agent-Id", r.actor)
		if r.owner != "" {
			req.Header.Set("X-On-Behalf-Of", r.owner)
		}
	}
	if r.Kind == "mcp" {
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	res, e := g.client.Do(req)
	if e != nil {
		return "", false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", false
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return "", false
	}
	return r.extract(raw, id)
}

// A committed dispatch is never retried automatically, even on timeout.
func (s *Service) forward(w http.ResponseWriter, ctx context.Context, p Principal, r Route, q Request, d DecisionResult, revision int64) {
	for step := 0; ; step++ {
		id := d.ID
		stage := r.scope() + "/result"
		last := step == len(r.Then)
		if !last {
			id += "-hop-" + strconv.Itoa(step+1)
			stage = r.scope() + "/handoff/" + strconv.Itoa(step+1) + "/" + r.Target
		}
		var text string
		var ok bool
		event := decide(0, "DELIVERED")
		if r.AKB != nil {
			text, event, ok = s.retrieve(ctx, p, r, q)
		} else {
			text, ok = s.registry.send(ctx, r, q, id)
			if !ok {
				event = decide(100, "UPSTREAM_OUTCOME_UNKNOWN")
			} else if reason := detect(text, true); reason != "" {
				event = decide(100, reason)
			} else if reason := r.rules.check(text); reason != "" {
				event = decide(100, reason)
			}
		}
		if !last && event.Decision == "ALLOW" {
			if len(text) > r.Then[step].MaxBytes {
				event = decide(100, "HANDOFF_TOO_LARGE")
			} else {
				event.Reason = "HANDOFF_AUTHORIZED"
			}
		}
		event.ID = id + "-result"
		event.Policy = d.Policy
		event, committed := s.commitResult(ctx, p, r, stage, event, revision)
		if !committed {
			w.WriteHeader(503)
			return
		}
		if !ok {
			w.WriteHeader(502)
			return
		}
		if event.Decision != "ALLOW" {
			respond(w, event)
			return
		}
		if !last {
			h := r.Then[step]
			r.Target, r.Endpoint, r.token = h.Target, h.Endpoint, h.token
			q = Request{Text: text}
			continue
		}
		respond(w, struct {
			DecisionResult
			Output string `json:"output"`
		}{d, text})
		return
	}
}

// Commit the release decision before delivering text to the next agent or caller.
func (s *Service) commitResult(ctx context.Context, p Principal, r Route, stage string, event DecisionResult, revision int64) (DecisionResult, bool) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	tx, err := s.db.Begin(auditCtx)
	if err != nil {
		return event, false
	}
	defer tx.Rollback(auditCtx)
	state, err := routeLock(auditCtx, tx, p, r.scope())
	if err != nil {
		return event, false
	}
	if blocked, e := held(auditCtx, tx, p); e != nil {
		return event, false
	} else if blocked && event.Decision == "ALLOW" {
		event.Decision, event.Reason, event.Level, event.Score = "BLOCK", "AGENT_ISOLATED", "CRITICAL", 100
	}
	if event.Decision == "ALLOW" && (state.Paused || state.Revision != revision) {
		event.Decision = "BLOCK"
		event.Reason = "ROUTE_CHANGED"
		event.Level = "CRITICAL"
		event.Score = 100
	}
	if record(auditCtx, tx, p, stage, event) != nil || tx.Commit(auditCtx) != nil {
		return event, false
	}
	return event, true
}
