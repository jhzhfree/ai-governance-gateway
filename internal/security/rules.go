package security

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Route rules can only deny. Literal phrases are bounded and never compiled as regex.
type contentRules struct {
	Email     bool     `json:"block_input_email,omitempty"`
	Terms     []string `json:"terms,omitempty"`
	Injection []string `json:"injection_phrases,omitempty"`
}

func (rules *contentRules) validate() bool {
	seen := map[string]bool{}
	for _, group := range [][]string{rules.Injection, rules.Terms} {
		if len(group) > 12 {
			return false
		}
		for i, term := range group {
			v := strings.ToLower(strings.TrimSpace(normalize(term)))
			if n := utf8.RuneCountInString(v); n < 2 || n > 64 || seen[v] || strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.ContainsRune(v, utf8.RuneError) {
				return false
			}
			group[i] = v
			seen[v] = true
		}
	}
	return true
}

func (rules contentRules) check(text string) string {
	if !rules.Email && len(rules.Terms)+len(rules.Injection) == 0 {
		return ""
	}
	v := strings.ToLower(normalize(text))
	if rules.Email && email.MatchString(v) {
		return "PII"
	}
	for _, term := range rules.Injection {
		if strings.Contains(v, term) {
			return "INJECTION"
		}
	}
	for _, term := range rules.Terms {
		if strings.Contains(v, term) {
			return "ROUTE_TERM"
		}
	}
	return ""
}
