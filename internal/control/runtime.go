package control

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jhzhfree/ai-governance-gateway/internal/circuit"
	"github.com/jhzhfree/ai-governance-gateway/internal/identity"
	"github.com/jhzhfree/ai-governance-gateway/internal/observe"
)

type RouteStatus struct {
	Model      string `json:"model"`
	Provider   string `json:"provider"`
	State      string `json:"state"`
	RetryAfter int    `json:"retry_after"`
	Failures   int    `json:"failures"`
	Threshold  int    `json:"threshold"`
}
type ExecutionHour struct {
	Start      time.Time `json:"start"`
	Completed  int64     `json:"completed"`
	Failed     int64     `json:"failed"`
	Canceled   int64     `json:"canceled"`
	Unfinished int64     `json:"unfinished"`
}

type FailureGroup struct {
	Provider  string    `json:"provider"`
	Code      string    `json:"code"`
	Status    *int      `json:"status"`
	Count     int64     `json:"count"`
	RequestID string    `json:"request_id"`
	Latest    time.Time `json:"latest"`
}

type Runtime struct {
	Failures             []FailureGroup    `json:"failures"`
	ExecutionHours       [24]ExecutionHour `json:"execution_hours"`
	ObservedAt           time.Time         `json:"observed_at"`
	Models               []RouteStatus     `json:"models"`
	OpenHolds            int64             `json:"open_holds"`
	HeldAmount           string            `json:"held_amount"`
	UnfinishedExecutions int64             `json:"unfinished_executions"`
	Instance             *observe.Snapshot `json:"instance"`
}

func (s *Store) Runtime(ctx context.Context, p identity.Principal, org, project string) (v Runtime, err error) {
	v.Models = []RouteStatus{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, err := projectRole(ctx, tx, p, org, project); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&v.ObservedAt); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT model FROM project_models WHERE organization_id=$1 AND project_id=$2 ORDER BY model`, org, project)
		if err != nil {
			return err
		}
		allowed := map[string]bool{}
		for rows.Next() {
			var model string
			if err := rows.Scan(&model); err != nil {
				rows.Close()
				return err
			}
			allowed[model] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, model := range s.modelsIn(ctx, tx) {
			if !allowed[model.ID] {
				continue
			}
			status := circuit.Snapshot{State: "not_applicable"}
			if model.Provider != "mock" {
				var err error
				status, err = circuit.Read(ctx, tx, model.PriceVersion, v.ObservedAt)
				if err != nil {
					return err
				}
			}
			v.Models = append(v.Models, RouteStatus{model.ID, model.Provider, status.State, status.RetryAfter, status.Failures, circuit.Threshold})
		}
		if err := readExecutionHours(ctx, tx, org, project, &v); err != nil {
			return err
		}
		v.Failures = []FailureGroup{}
		for _, h := range v.ExecutionHours {
			if h.Failed > 0 {
				if err := readFailureGroups(ctx, tx, org, project, &v); err != nil {
					return err
				}
				break
			}
		}
		return tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE r.state IN ('reserved','dispatched','uncertain')),COALESCE(sum(r.reserved) FILTER(WHERE r.state IN ('reserved','dispatched','uncertain')),0)::text,count(*) FILTER(WHERE a.outcome='unfinished') FROM budget_reservations r LEFT JOIN inference_attempts a USING(request_id) WHERE r.organization_id=$1 AND r.project_id=$2`, org, project).Scan(&v.OpenHolds, &v.HeldAmount, &v.UnfinishedExecutions)
	})
	return
}

// Bucket by ledger entry time so late completions update the original hour.
// Keep the range predicate on the indexed project history columns.
func readExecutionHours(ctx context.Context, tx pgx.Tx, org, project string, v *Runtime) error {
	start := v.ObservedAt.UTC().Truncate(time.Hour).Add(-23 * time.Hour)
	for i := range v.ExecutionHours {
		v.ExecutionHours[i].Start = start.Add(time.Duration(i) * time.Hour)
	}
	rows, err := tx.Query(ctx, `SELECT date_trunc('hour',r.created_at,'UTC'),
 count(*) FILTER (WHERE a.outcome='completed'),
 count(*) FILTER (WHERE a.outcome='failed'),
 count(*) FILTER (WHERE a.outcome='canceled'),
 count(*) FILTER (WHERE a.outcome='unfinished')
 FROM budget_reservations r JOIN inference_attempts a USING(request_id)
 WHERE r.organization_id=$1 AND r.project_id=$2 AND r.created_at >= $3 AND r.created_at < $4
 GROUP BY 1`, org, project, start, v.ObservedAt)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var h ExecutionHour
		if err := rows.Scan(&h.Start, &h.Completed, &h.Failed, &h.Canceled, &h.Unfinished); err != nil {
			return err
		}
		h.Start = h.Start.UTC()
		v.ExecutionHours[int(h.Start.Sub(start)/time.Hour)] = h
	}
	return rows.Err()
}

// Rank failed attempts in the same repeatable-read snapshot and time window.
// Pick a stable sample per group without accumulating arrays of request IDs.
func readFailureGroups(ctx context.Context, tx pgx.Tx, org, project string, v *Runtime) error {
	rows, err := tx.Query(ctx, `WITH ranked AS (
 SELECT a.provider,a.error_code,a.upstream_status,r.request_id,r.created_at,
 count(*) OVER g AS hits,
 row_number() OVER (g ORDER BY r.created_at DESC,r.request_id DESC) AS rn
 FROM budget_reservations r JOIN inference_attempts a USING(request_id)
 WHERE r.organization_id=$1 AND r.project_id=$2 AND r.created_at >= $3 AND r.created_at < $4 AND a.outcome='failed'
 WINDOW g AS (PARTITION BY a.provider,a.error_code,a.upstream_status)
 )
 SELECT provider,error_code,upstream_status,hits,request_id,created_at
 FROM ranked WHERE rn=1 ORDER BY hits DESC,created_at DESC,request_id DESC LIMIT 8`, org, project, v.ExecutionHours[0].Start, v.ObservedAt)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var g FailureGroup
		if err := rows.Scan(&g.Provider, &g.Code, &g.Status, &g.Count, &g.RequestID, &g.Latest); err != nil {
			return err
		}
		v.Failures = append(v.Failures, g)
	}
	return rows.Err()
}
