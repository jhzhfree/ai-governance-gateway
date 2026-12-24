package security

import (
	"context"
	"crypto/rand"
	_ "embed"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jhzhfree/ai-governance-gateway/internal/database/migrations/guardrails"
	"strings"
)

//go:embed 001.sql
var schema string

//go:embed 002.sql
var dispatchSchema string

// Install is only invoked by the explicit migrate command.
func Install(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, schema+"\n"+dispatchSchema+"\n"+guardrails.BusinessReceipts+"\n"+guardrails.RouteControls+"\n"+guardrails.RouteLimits+"\n"+guardrails.ContentRules)
	return err
}

// ModelGuard shares the detector and audit store with the standalone service.
type ModelGuard struct{ Pool *pgxpool.Pool }

func (g *ModelGuard) Check(ctx context.Context, tenant, project, requestID, stage string, parts ...string) (bool, error) {
	d := decide(0, "CLEAN")
	for _, s := range append(parts[:len(parts):len(parts)], strings.Join(parts, "")) {
		if reason := detect(s, stage == "output"); reason != "" {
			d = decide(100, reason)
			break
		}
	}
	d.ID = rand.Text()
	d.Policy = "model-rules-v2"
	tx, err := g.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err = record(ctx, tx, Principal{Tenant: tenant, Subject: project}, stage+"/"+requestID, d); err != nil {
		return false, err
	}
	return d.Decision == "ALLOW", tx.Commit(ctx)
}
