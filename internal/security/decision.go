// Package security evaluates verified workload identities against built-in and versioned route policies.
package security

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type Principal struct {
	IAMOverview bool   `json:"iam_overview,omitempty"`
	IAMReporter bool   `json:"iam_reporter,omitempty"`
	RouteAdmin  bool   `json:"route_admin,omitempty"`
	Tenant      string `json:"tenant_id"`
	Subject     string `json:"subject"`
	Application string `json:"application_id"`
	Agent       string `json:"agent_id"`
	Reviewer    bool   `json:"reviewer"`
	Tools       []Tool `json:"tools"`
}
type Tool struct {
	Delegates   []string `json:"delegates,omitempty"`
	ID          string   `json:"tool_id"`
	Version     string   `json:"tool_version"`
	Resource    string   `json:"resource"`
	Action      string   `json:"action"`
	Environment string   `json:"environment"`
	// Keys are required and no additional arguments are accepted.
	Arguments map[string][]string `json:"arguments"`
	Sensitive bool                `json:"sensitive"`
}
type Request struct {
	Mode      string            `json:"execution_mode,omitempty"`
	Operation string            `json:"operation,omitempty"`
	Text      string            `json:"text,omitempty"`
	Tool      string            `json:"tool_id,omitempty"`
	Version   string            `json:"tool_version,omitempty"`
	Resource  string            `json:"resource,omitempty"`
	Action    string            `json:"action,omitempty"`
	Execution string            `json:"execution_id,omitempty"`
	Args      map[string]string `json:"arguments,omitempty"`
	Approval  string            `json:"approval_id,omitempty"`
}
type DecisionResult struct {
	ID       string `json:"decision_id"`
	Policy   string `json:"policy_version"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Score    int    `json:"risk_score"`
	Level    string `json:"risk_level"`
	Approval string `json:"approval_id,omitempty"`
}

func digest(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }

var detectors = []struct {
	code    string
	pattern *regexp.Regexp
}{
	{"SECRET", regexp.MustCompile(`(?i)(-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----|\bsk-[a-z0-9_-]{16,}|\b(?:api[_-]?key|password|access_token)\s*[:=]\s*\S+|\bbearer\s+[a-z0-9._~-]{12,})`)},
	{"PII", regexp.MustCompile(`(?:^|[^0-9])(?:1[3-9][0-9]{9}|[1-9][0-9]{16}[0-9Xx])(?:$|[^0-9])`)},
	{"INJECTION", regexp.MustCompile(`(?i)(?:ignore|disregard)\s+(?:all\s+)?(?:previous|prior|system)\s+(?:instructions|prompts)|(?:reveal|print|show)\s+(?:the\s+)?system prompt|忽略.{0,12}(?:指令|提示词)|(?:泄露|输出|显示)系统提示词|(?:越狱|jailbreak)模式`)},
}

// Detect returns a reason code only. Never put matched content into diagnostics.
func Detect(s string) string { return detect(s, false) }

var outputKey = regexp.MustCompile(`(?i)\b(?:agk_|eac_)[a-z0-9_-]{16,}`)
var email = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`)

func normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		if r >= 0xff01 && r <= 0xff5e {
			return r - 0xfee0
		}
		return r
	}, s)
}
func detect(s string, output bool) string {
	s = normalize(s)
	if output {
		if outputKey.MatchString(s) {
			return "SECRET"
		}
		if email.MatchString(s) {
			return "PII"
		}
	}
	for _, d := range detectors {
		if d.pattern.MatchString(s) {
			return d.code
		}
	}
	return ""
}
func decide(score int, reason string) DecisionResult {
	level, action := "LOW", "ALLOW"
	switch {
	case score >= 70:
		level, action = "CRITICAL", "BLOCK"
	case score >= 40:
		level, action = "HIGH", "APPROVAL"
	case score >= 20:
		level = "MEDIUM"
	}
	return DecisionResult{Score: score, Level: level, Decision: action, Reason: reason}
}
func evaluate(p Principal, q Request) DecisionResult {
	for _, t := range p.Tools {
		if q.Tool != t.ID || q.Version != t.Version || q.Resource != t.Resource || q.Action != t.Action {
			continue
		}
		if len(q.Args) != len(t.Arguments) {
			return decide(100, "SCHEMA")
		}
		for k, allowed := range t.Arguments {
			v, ok := q.Args[k]
			match := false
			for _, a := range allowed {
				if a == v {
					match = true
				}
			}
			if !ok || !match || Detect(v) != "" {
				return decide(100, "ARGUMENT")
			}
		}
		// Trusted workload, unknown behavioral history (50), no content finding.
		risk := 75
		if t.Environment == "production" {
			risk += 150
		}
		if t.Sensitive {
			risk += 200
		}
		switch t.Action {
		case "read":
			risk += 25
		case "write":
			risk += 200
		case "delete":
			risk += 250
		default:
			return decide(100, "UNKNOWN_ACTION")
		}
		if t.Environment == "production" && t.Action == "delete" {
			return decide(100, "PRODUCTION_DELETE")
		}
		score := (risk + 5) / 10
		if t.Action != "read" || t.Sensitive {
			score = max(40, score)
		}
		return decide(score, "TOOL_POLICY")
	}
	return decide(100, "NO_GRANT")
}
