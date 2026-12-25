package security

import (
	"context"
	"crypto/rand"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// No caller-supplied alias, text, execution ID, credentials or arguments are
// copied into the pre-authorization audit record.
func (s *Service) rejectProxy(ctx context.Context, w http.ResponseWriter, p Principal, status int, reason, scope string) {
	d := decide(100, reason)
	d.ID = rand.Text()
	d.Policy = s.policy
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	evidence := &policyEvidence{Application: p.Application, Scope: scope}
	if recordEvidence(ctx, tx, p, "access/denied", d, evidence) != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(status)
}

const incidentFilter = `(result->>'decision'='BLOCK' OR
 (result->>'decision'='RECEIPT' AND result->>'reason' IN ('UNKNOWN','FAILED','DENIED','REJECTED','CANCELLED','EXPIRED')))`

// Include five minutes before the display boundary for the first rolling counts.
// Score by evidence, never by request content. Count before applying the page cap.
const scoredIncidents = `
WITH rule AS (` + riskRule + `), samples AS (
 SELECT id,created,actor,agent,stage,result->>'decision' AS decision,result->>'reason' AS reason,
        result->'evidence'->>'application_id' AS application_id,
        CASE WHEN stage='access/denied' THEN nullif(result->'evidence'->>'scope','')
             WHEN starts_with(stage,'proxy:') THEN split_part(stage,'/',1) END AS scope,
        CASE WHEN starts_with(stage,'proxy:') AND result->'evidence'->>'execution_id' IS NOT NULL THEN id
             WHEN starts_with(stage,'proxy:') AND split_part(stage,'/',2)='receipt' THEN split_part(stage,'/',3)
             WHEN starts_with(stage,'proxy:') AND split_part(stage,'/',2) IN ('result','handoff')
               THEN regexp_replace(id,'(-hop-[0-9]+)?-result$','') END AS trace_id
 FROM sec_event WHERE tenant=$1 AND created BETWEEN now()-interval '24 hours 5 minutes' AND now()
 AND ` + incidentFilter + `
), counted AS (
 SELECT *,count(*) OVER(PARTITION BY actor,agent,application_id,scope,reason
 ORDER BY created RANGE BETWEEN interval '5 minutes' PRECEDING AND CURRENT ROW) AS hits
 FROM samples
), scored AS (
 SELECT *,CASE WHEN decision='RECEIPT' THEN 'RECEIPT'
   WHEN reason IN ('SECRET','PII','INJECTION','ROUTE_TERM') THEN 'CONTENT'
   WHEN stage='access/denied' OR reason IN ('NO_GRANT','INVALID_GRANT','OPA_DENIED') THEN 'ACCESS'
   ELSE 'POLICY' END AS category,
 CASE WHEN reason IN ('SECRET','PII','INJECTION','PRODUCTION_DELETE') OR hits>=(SELECT threshold FROM rule) THEN 'CRITICAL'
      WHEN decision='RECEIPT' AND reason<>'UNKNOWN' THEN 'MEDIUM' ELSE 'HIGH' END AS severity
 FROM counted WHERE created>=now()-interval '24 hours'
), deliveries AS (
 SELECT DISTINCT ON (stage) substr(stage,9) AS source, (result->>'attempt')::int AS attempt,
 CASE WHEN result->>'status'='SENDING' AND created<=now()-interval '2 minutes'
 THEN CASE WHEN (result->>'attempt')::int>=3 THEN 'UNKNOWN' ELSE 'RETRY' END
 ELSE result->>'status' END AS delivery, created AS attempted_at
 FROM sec_event WHERE tenant=$1 AND created>=now()-interval '24 hours'
 AND starts_with(stage,'webhook/') AND result->>'decision'='NOTIFY'
 ORDER BY stage,(result->>'attempt')::int DESC,(result->>'status'='SENDING'),created DESC
)`

const incidentsSQL = scoredIncidents + `, iam AS (
 SELECT DISTINCT ON (result->>'source') result->>'source' AS incident, result->>'status' AS iam_status,created AS iam_updated
 FROM sec_event WHERE tenant=$1 AND created>=now()-interval '24 hours' AND result->>'decision'='IAM_RECEIPT'
 ORDER BY result->>'source',(result->>'status'='CHECK'),created DESC
), recent AS (
 SELECT * FROM scored ORDER BY created DESC,id LIMIT 200
), tickets AS (
 SELECT stage,result->>'ticket' AS ticket FROM sec_event WHERE tenant=$1
 AND created>=now()-interval '24 hours' AND stage IN (SELECT 'incident/'||id FROM recent)
 AND result->>'decision'='LINK'
)
SELECT json_build_object('as_of',now(),'rule',(SELECT row_to_json(rule) FROM rule),'holds',(SELECT coalesce(json_agg(a ORDER BY expires),'[]') FROM (` + activeHolds + `) a),'hourly',(
 SELECT json_agg(coalesce(c.total,0) ORDER BY h DESC)
 FROM generate_series(0,23) h LEFT JOIN (
 SELECT least(23,floor(extract(epoch FROM now()-created)/3600)::int) AS bucket,count(*) total
 FROM scored GROUP BY 1) c ON c.bucket=h
 ),'total',count(*),'critical',count(*) FILTER(WHERE severity='CRITICAL'),
 'bursts',count(*) FILTER(WHERE hits>=(SELECT threshold FROM rule)),'actors',count(DISTINCT actor),
 'items',coalesce((SELECT json_agg(r ORDER BY r.created DESC,r.id) FROM (
 SELECT recent.*,tickets.ticket,delivery,attempt,attempted_at,iam_status,iam_updated FROM recent LEFT JOIN iam ON incident=recent.id
 LEFT JOIN deliveries ON source=recent.id LEFT JOIN tickets ON tickets.stage='incident/'||recent.id
 ) r),'[]')) FROM scored`

var ticketCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

func (s *Service) linkIncident(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.Reviewer {
		w.WriteHeader(403)
		return
	}
	var input struct {
		ID     string `json:"id"`
		Ticket string `json:"ticket"`
	}
	if decode(http.MaxBytesReader(w, r.Body, 1024), &input) != nil || !agentID.MatchString(input.ID) || !ticketCode.MatchString(input.Ticket) {
		w.WriteHeader(400)
		return
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `SELECT id FROM sec_event WHERE tenant=$1 AND id=$2 AND created BETWEEN now()-interval '24 hours' AND now() AND `+incidentFilter+` FOR UPDATE`, p.Tenant, input.ID).Scan(&id)
	if err == pgx.ErrNoRows {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	// Serialize links on the source event. The second statement sees the latest commit.
	tag, err := tx.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result)
 SELECT $1,$2,$3,$4,$5,jsonb_build_object('decision','LINK','reason','INCIDENT_TICKET','ticket',$6::text,'decision_id',$1::text)
 WHERE NOT EXISTS(SELECT FROM sec_event WHERE tenant=$2 AND stage=$5)`, rand.Text(), p.Tenant, p.Subject, p.Agent, "incident/"+id, input.Ticket)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if tag.RowsAffected() != 1 {
		w.WriteHeader(409)
		return
	}
	if tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, input)
}

// Only aggregate tenant counters cross the IAM boundary. Classify by the
// server-derived route, not by a client-supplied tool name.
const overviewSQL = scoredIncidents + `
SELECT json_build_object(
 'total',count(*),'critical',count(*) FILTER(WHERE severity='CRITICAL'),
 'holds',(SELECT count(*) FROM (` + activeHolds + `) a),
 'llm',count(*) FILTER(WHERE starts_with(scope,'proxy:llm:')),
 'mcp',count(*) FILTER(WHERE starts_with(scope,'proxy:mcp:')),
 'agent',count(*) FILTER(WHERE starts_with(scope,'proxy:agent:')),
 'api',count(*) FILTER(WHERE starts_with(scope,'proxy:api:')),
 'sent',count(*) FILTER(WHERE delivery='SENT'),
 'retry',count(*) FILTER(WHERE delivery IN ('RETRY','SENDING')),
 'failed',count(*) FILTER(WHERE delivery IN ('FAILED','UNKNOWN'))
) FROM scored LEFT JOIN deliveries ON source=id`
