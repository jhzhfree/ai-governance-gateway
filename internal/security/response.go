package security

import (
	"context"
	"crypto/rand"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Both the enforcement path and the dashboard derive state from the same audit log.
const activeHolds = `SELECT h.id,h.agent,h.actor,h.result->>'ticket' AS ticket,
 h.created+interval '1 hour' AS expires
 FROM sec_event h WHERE h.tenant=$1 AND h.stage='response/hold'
 AND h.created>statement_timestamp()-interval '1 hour'
 AND NOT EXISTS(SELECT FROM sec_event x WHERE x.tenant=h.tenant
 AND x.stage='response/release' AND x.result->>'source'=h.id AND x.created>=h.created)`

func held(ctx context.Context, tx pgx.Tx, p Principal) (bool, error) {
	// Lock before taking the query snapshot. A concurrent hold must either
	// precede this check or wait for the admission/result transaction to commit.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,0))", digest([]string{p.Tenant, p.Agent})); err != nil {
		return false, err
	}
	var active bool
	err := tx.QueryRow(ctx, "SELECT EXISTS("+activeHolds+" AND h.agent=$2)", p.Tenant, p.Agent).Scan(&active)
	return active, err
}

func (s *Service) response(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.Reviewer {
		w.WriteHeader(403)
		return
	}
	var q struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if decode(http.MaxBytesReader(w, r.Body, 1024), &q) != nil || !agentID.MatchString(q.ID) || (q.Action != "hold" && q.Action != "release") {
		w.WriteHeader(400)
		return
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	var agent, actor, ticket string
	if q.Action == "hold" {
		err = tx.QueryRow(ctx, `SELECT agent,actor,coalesce((SELECT result->>'ticket' FROM sec_event WHERE tenant=$1 AND stage='incident/'||$2 AND result->>'decision'='LINK'),'')
 FROM sec_event WHERE tenant=$1 AND id=$2 AND agent<>'' AND created BETWEEN now()-interval '24 hours' AND now() AND `+incidentFilter, p.Tenant, q.ID).Scan(&agent, &actor, &ticket)
	} else {
		err = tx.QueryRow(ctx, "SELECT agent,actor,ticket FROM ("+activeHolds+") a WHERE id=$2", p.Tenant, q.ID).Scan(&agent, &actor, &ticket)
	}
	if err == pgx.ErrNoRows {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if actor == p.Subject {
		w.WriteHeader(403)
		return
	}
	if ticket == "" {
		w.WriteHeader(409)
		return
	}
	// Serialize operators across gateway replicas. Recheck the exact hold after waiting.
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", digest([]string{p.Tenant, agent})); err != nil {
		w.WriteHeader(503)
		return
	}
	var allowed bool
	check := "SELECT EXISTS(" + activeHolds + " AND h.id=$2)"
	if q.Action == "hold" {
		check = "SELECT NOT EXISTS(" + activeHolds + ` AND h.agent=$3) AND NOT EXISTS(SELECT FROM sec_event WHERE tenant=$1 AND stage='response/hold' AND result->>'source'=$2)`
		err = tx.QueryRow(ctx, check, p.Tenant, q.ID, agent).Scan(&allowed)
	} else {
		err = tx.QueryRow(ctx, check, p.Tenant, q.ID).Scan(&allowed)
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if !allowed {
		w.WriteHeader(409)
		return
	}
	id := rand.Text()
	_, err = tx.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,created,result)
 VALUES($1,$2,$3,$4,$5,clock_timestamp(),jsonb_build_object('decision','RESPONSE','reason',$5::text,'source',$6::text,'ticket',$7::text,'decision_id',$1::text))`, id, p.Tenant, p.Subject, agent, "response/"+q.Action, q.ID, ticket)
	if err != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, map[string]string{"id": id})
}
