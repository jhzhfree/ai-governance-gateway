package gateway

import (
	"context"
	"github.com/jhzhfree/ai-governance-gateway/internal/provider"
	"strings"
)

type ModelGuard interface {
	Check(context.Context, string, string, string, string, ...string) (bool, error)
}
type outputBuffer struct {
	content, reasoning strings.Builder
	frames             []string
	size               int
}

func (b *outputBuffer) collect(v provider.Response, stream bool) {
	for _, choice := range v.Choices {
		m := choice.Message
		if stream {
			m = choice.Delta
		}
		if m != nil {
			if m.Content != nil {
				b.content.WriteString(*m.Content)
			}
			b.reasoning.WriteString(m.ReasoningContent)
		}
	}
}
func (b *outputBuffer) check(ctx context.Context, g ModelGuard, org, project, id string) string {
	allowed, err := g.Check(ctx, org, project, id, "output", b.content.String(), b.reasoning.String())
	if err != nil {
		return "guardrails_unavailable"
	}
	if !allowed {
		return "guardrails_blocked"
	}
	return ""
}
