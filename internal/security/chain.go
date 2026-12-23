package security

import (
	"regexp"
	"strings"
)

// A hop can only consume text. No caller-selected tools, URLs or credentials.
type AgentHop struct {
	Target   string `json:"target"`
	Endpoint string `json:"endpoint"`
	TokenEnv string `json:"token_env"`
	MaxBytes int    `json:"max_input_bytes"`
	token    string
}

var agentID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func (r *Route) prepareChain(env func(string) string) bool {
	if len(r.Then) == 0 {
		return true
	}
	if r.Kind != "agent" || len(r.Then) > 2 || !agentID.MatchString(r.Caller) || !agentID.MatchString(r.Target) || strings.EqualFold(r.Caller, r.Target) {
		return false
	}
	seen := map[string]bool{strings.ToLower(r.Caller): true, strings.ToLower(r.Target): true}
	endpoints := map[string]bool{strings.ToLower(r.Endpoint): true}
	tokens := map[string]bool{r.token: true}
	limit := 65536
	for i := range r.Then {
		h := &r.Then[i]
		name, endpoint := strings.ToLower(h.Target), strings.ToLower(h.Endpoint)
		if !agentID.MatchString(h.Target) || seen[name] || !safeEndpoint(h.Endpoint) || endpoints[endpoint] || !strings.HasPrefix(h.TokenEnv, "SEC_UPSTREAM_") || h.MaxBytes < 1 || h.MaxBytes > limit {
			return false
		}
		h.token = env(h.TokenEnv)
		if h.token == "" || tokens[h.token] {
			return false
		}
		seen[name], endpoints[endpoint], tokens[h.token] = true, true, true
		limit = h.MaxBytes
	}
	return true
}
