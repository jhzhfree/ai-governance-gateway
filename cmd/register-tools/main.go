// Command register-tools produces an offline configuration bundle, never credentials.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/jhzhfree/ai-governance-gateway/internal/security"
)

type operation struct {
	Auth      string              `json:"auth,omitempty"`
	Kind      string              `json:"kind"`
	Alias     string              `json:"alias"`
	Mode      string              `json:"execution_mode"`
	Endpoint  string              `json:"endpoint"`
	Target    string              `json:"target"`
	Resource  string              `json:"resource"`
	Action    string              `json:"action"`
	Version   string              `json:"version"`
	Sensitive bool                `json:"sensitive"`
	Arguments map[string][]string `json:"arguments"`
}
type manifest struct {
	Tenant      string      `json:"tenant_id"`
	Application string      `json:"app_id"`
	Agent       string      `json:"agent_id"`
	Subject     string      `json:"local_subject"`
	SPIFFE      string      `json:"spiffe_id"`
	VerifyURL   string      `json:"verify_url"`
	Audience    string      `json:"audience"`
	Operations  []operation `json:"operations"`
}
type bundle struct {
	Registry    security.Registry             `json:"registry"`
	Policy      map[string]security.Principal `json:"policy"`
	Permissions []string                      `json:"iam_scopes"`
	Workflow    map[string]string             `json:"OPS_BUSINESS_ROUTES"`
}

var invalid = errors.New("invalid manifest: require one workload, explicit modes, API/MCP/LLM/Agent aliases and enumerated arguments")
var agentName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var field = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,63}$")

func generate(data []byte) (bundle, error) {
	var m manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF || len(m.Operations) == 0 {
		return bundle{}, invalid
	}
	p := security.Principal{Tenant: m.Tenant, Application: m.Application, Agent: m.Agent, Subject: m.Subject}
	b := bundle{Registry: security.Registry{VerifyURL: m.VerifyURL, Audience: m.Audience, Application: m.Application}, Workflow: map[string]string{}}
	for _, o := range m.Operations {
		if (o.Kind != "api" && o.Kind != "mcp" && o.Kind != "llm" && o.Kind != "agent") || (o.Mode != "autonomous" && o.Mode != "on_behalf_of") ||
			o.Alias == "ticket" || o.Alias == "passages" || o.Arguments == nil {
			return bundle{}, invalid
		}
		for key, values := range o.Arguments {
			if !field.MatchString(key) || len(values) == 0 {
				return bundle{}, invalid
			}
			for _, v := range values {
				if v == "" || security.Detect(v) != "" {
					return bundle{}, invalid
				}
			}
		}
		scope := "proxy:" + o.Kind + ":" + o.Alias
		b.Registry.Routes = append(b.Registry.Routes, security.Route{Auth: o.Auth, Kind: o.Kind, Mode: o.Mode, Mandatory: true, Alias: o.Alias,
			Endpoint: o.Endpoint, Target: o.Target, Version: o.Version, Resource: o.Resource, Action: o.Action,
			TokenEnv: "SEC_UPSTREAM_" + o.Alias})
		p.Tools = append(p.Tools, security.Tool{ID: scope, Version: o.Version, Resource: o.Resource, Action: o.Action,
			Environment: "production", Sensitive: o.Sensitive, Arguments: o.Arguments})
		b.Permissions = append(b.Permissions, scope)
		switch o.Kind {
		case "api", "mcp":
			b.Workflow[o.Alias] = o.Mode
		case "llm", "agent":
			// Text-only routes are not Octop enumerated business tools.
			if len(o.Arguments) != 0 {
				return bundle{}, invalid
			}
			if o.Kind == "agent" {
				if !agentName.MatchString(m.Agent) || !agentName.MatchString(o.Target) || strings.EqualFold(m.Agent, o.Target) {
					return bundle{}, invalid
				}
				b.Registry.Routes[len(b.Registry.Routes)-1].Caller = m.Agent
				p.Tools[len(p.Tools)-1].Delegates = []string{o.Target}
			}
		}
	}
	if len(strings.Join(b.Permissions, " ")) > 2048 {
		return bundle{}, invalid
	}
	b.Policy = map[string]security.Principal{m.SPIFFE: p}
	policy, _ := json.Marshal(b.Policy)
	registry, _ := json.Marshal(b.Registry)
	s, err := security.New(nil, policy)
	// Validate the generated files with the production parser. No network or secret access.
	if err != nil || s.WithRegistry(registry, func(key string) string {
		if strings.HasSuffix(key, "_FILE") {
			return ""
		}
		if strings.HasSuffix(key, "_TOKEN_URL") {
			return "https://validation.invalid/token"
		}
		return "validation-only"
	}) != nil {
		return bundle{}, invalid
	}
	return b, nil
}
func main() {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 1048577))
	if err != nil || len(data) > 1048576 {
		fmt.Fprintln(os.Stderr, "cannot read manifest (1 MiB maximum)")
		os.Exit(1)
	}
	result, err := generate(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err = enc.Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
