package security

import (
	"context"
	"crypto/rand"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The IAM client can check a single exact reference and report its own result.
// A receipt may arrive after release but must follow a check by the same client.
func (s *Service) iamReceipt(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	var input struct {
		Reference string `json:"reference"`
		Status    string `json:"status"`
	}
	if !p.IAMReporter {
		w.WriteHeader(403)
		return
	}
	if decode(http.MaxBytesReader(w, r.Body, 1024), &input) != nil {
		w.WriteHeader(400)
		return
	}
	parts := strings.Split(input.Reference, "/")
	if len(parts) != 3 || !agentID.MatchString(parts[0]) || !agentID.MatchString(parts[1]) || !ticketCode.MatchString(parts[2]) ||
		(input.Status != "CHECK" && input.Status != "OK" && input.Status != "FAILED") {
		w.WriteHeader(400)
		return
	}
	agent, id, ticket := parts[0], parts[1], parts[2]
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	var source string
	err = tx.QueryRow(ctx, `SELECT result->>'source' FROM sec_event WHERE tenant=$1 AND id=$2 AND stage='response/hold' AND agent=$3 AND result->>'ticket'=$4 FOR UPDATE`, p.Tenant, id, agent, ticket).Scan(&source)
	if err == pgx.ErrNoRows {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	stage := "iam/" + id
	var checked bool
	var outcome string
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE actor=$3 AND result->>'status'='CHECK')>0,
 coalesce(max(result->>'status') FILTER(WHERE result->>'status'<>'CHECK'),'')
 FROM sec_event WHERE tenant=$1 AND stage=$2 AND result->>'decision'='IAM_RECEIPT'`, p.Tenant, stage, p.Subject).Scan(&checked, &outcome)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if input.Status == "CHECK" {
		var active bool
		if tx.QueryRow(ctx, "SELECT EXISTS("+activeHolds+" AND h.id=$2)", p.Tenant, id).Scan(&active) != nil {
			w.WriteHeader(503)
			return
		}
		if !active || outcome != "" {
			w.WriteHeader(409)
			return
		}
		if checked {
			w.WriteHeader(204)
			return
		}
	} else {
		if !checked {
			w.WriteHeader(403)
			return
		}
		if outcome == input.Status {
			w.WriteHeader(204)
			return
		}
		if outcome != "" {
			w.WriteHeader(409)
			return
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result)
 VALUES($1,$2,$3,$4,$5,jsonb_build_object('decision','IAM_RECEIPT','source',$6::text,'status',$7::text,'decision_id',$1::text))`, rand.Text(), p.Tenant, p.Subject, agent, stage, source, input.Status)
	if err != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}
