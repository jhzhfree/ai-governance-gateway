package security

import (
	"context"
	"crypto/rand"
	"net/http"
)

// A revision is an immutable audit entry. The initial rule has revision zero.
const riskRule = `SELECT coalesce(max((result->>'revision')::bigint),0) AS revision,
 coalesce((array_agg((result->>'threshold')::int ORDER BY (result->>'revision')::bigint DESC))[1],5) AS threshold
 FROM sec_event WHERE tenant=$1 AND stage='risk/threshold'`

func (s *Service) setRisk(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.Reviewer || !p.RouteAdmin {
		w.WriteHeader(403)
		return
	}
	var q struct {
		Threshold int    `json:"threshold"`
		Revision  *int64 `json:"revision"`
	}
	if decode(http.MaxBytesReader(w, r.Body, 1024), &q) != nil || q.Threshold < 2 || q.Threshold > 50 || q.Revision == nil || *q.Revision < 0 {
		w.WriteHeader(400)
		return
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", p.Tenant); err != nil {
		w.WriteHeader(503)
		return
	}
	var rev int64
	var old int
	if tx.QueryRow(ctx, riskRule, p.Tenant).Scan(&rev, &old) != nil {
		w.WriteHeader(503)
		return
	}
	if rev != *q.Revision || old == q.Threshold {
		w.WriteHeader(409)
		return
	}
	rev++
	_, err = tx.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result)
 VALUES($1,$2,$3,$4,'risk/threshold',jsonb_build_object('decision','CONFIG','reason','RISK_THRESHOLD','previous',$5::int,'threshold',$6::int,'revision',$7::bigint,'decision_id',$1::text))`, rand.Text(), p.Tenant, p.Subject, p.Agent, old, q.Threshold, rev)
	if err != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, map[string]any{"revision": rev, "threshold": q.Threshold})
}
