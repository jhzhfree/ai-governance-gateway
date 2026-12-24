package security

import (
	"context"
	"encoding/json"
	"net/http"
)

// Only audit storage receives these fields. Neither responses nor approval
// bindings need the request size or publication metadata.
type policyEvidence struct {
	Mode         string `json:"execution_mode,omitempty"`
	Task         string `json:"execution_id,omitempty"`
	Owner        string `json:"on_behalf_of,omitempty"`
	Grant        string `json:"delegation_id,omitempty"`
	Protection   string `json:"protection_id,omitempty"`
	RulesChanged bool   `json:"rules_changed,omitempty"`
	Application  string `json:"application_id"`
	Scope        string `json:"scope"`
	Revision     int64  `json:"revision"`
	Limit        int    `json:"input_limit"`
	Bytes        int    `json:"input_bytes,omitempty"`
	Prior        int    `json:"previous_limit,omitempty"`
	Author       string `json:"author,omitempty"`
	Rollback     bool   `json:"rollback,omitempty"`
}

const trendSQL = `
WITH days AS (
 SELECT (now() AT TIME ZONE 'UTC')::date - n AS day FROM generate_series(0,6) n
), counts AS (
 SELECT (created AT TIME ZONE 'UTC')::date AS day,count(*) AS total,
 count(*) FILTER (WHERE result->>'decision'='BLOCK') AS blocked,
 count(*) FILTER (WHERE result->>'decision'='APPROVAL') AS approvals,
 count(*) FILTER (WHERE result->>'reason'='ROUTE_INPUT_LIMIT') AS oversized,
 count(*) FILTER (WHERE result->>'reason' IN ('PII','SECRET')) AS sensitive,
 count(*) FILTER (WHERE result->>'reason'='INJECTION') AS injections
 FROM sec_event WHERE tenant=$1 AND created >= ((now() AT TIME ZONE 'UTC')::date-6)::timestamp AT TIME ZONE 'UTC'
 AND created<=now() GROUP BY 1
)
SELECT json_agg(json_build_object('day',days.day,'total',coalesce(total,0),'blocked',coalesce(blocked,0),
 'approvals',coalesce(approvals,0),'oversized',coalesce(oversized,0),'sensitive',coalesce(sensitive,0),
 'injections',coalesce(injections,0)) ORDER BY days.day)
FROM days LEFT JOIN counts USING(day)`

type previewRequest struct {
	Scope    string `json:"scope"`
	Revision *int64 `json:"revision"`
	Policy   string `json:"policy_version"`
	Limit    int    `json:"input_limit"`
}

func (s *Service) preview(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.Reviewer || !p.RouteAdmin || s.registry == nil {
		w.WriteHeader(403)
		return
	}
	var q previewRequest
	if decode(http.MaxBytesReader(w, r.Body, 4096), &q) != nil || q.Scope == "" || q.Policy == "" || q.Revision == nil || *q.Revision < 0 || q.Limit < 1 || q.Limit > 65536 {
		w.WriteHeader(400)
		return
	}
	if s.managed(p)[q.Scope].Limit == 0 {
		w.WriteHeader(404)
		return
	}
	if q.Policy != s.policy {
		w.WriteHeader(409)
		return
	}
	// Read the live limit and all counts in one snapshot without creating a control row.
	var revision int64
	var result json.RawMessage
	err := s.db.QueryRow(ctx, `
 WITH current_limit AS (
 SELECT coalesce(max(revision),0) AS rev,coalesce(max(input_limit),65536) AS lim
 FROM sec_route_control WHERE tenant=$1 AND application=$2 AND scope=$3
 ), sample AS (
 SELECT (result->'evidence'->>'input_bytes')::int AS bytes,created,id
 FROM sec_event WHERE tenant=$1 AND stage=$3 AND created>=now()-interval '168 hours' AND created<=now()
 AND result->'evidence'->>'application_id'=$2 AND result->'evidence' ? 'input_bytes'
 ORDER BY created DESC,id DESC LIMIT 10001
 ), stats AS (
 SELECT count(*) AS samples,count(*) FILTER (WHERE bytes>lim) AS current_hits,
 count(*) FILTER (WHERE bytes>$4::int) AS candidate_hits
 FROM (SELECT * FROM sample ORDER BY created DESC,id DESC LIMIT 10000) t CROSS JOIN current_limit
 ), publications AS (
 SELECT created,actor,result->'evidence' AS change FROM sec_event
 WHERE tenant=$1 AND result->>'decision'='PUBLISH' AND result->>'reason'='ROUTE_LIMIT'
 AND result->'evidence'->>'application_id'=$2 AND result->'evidence'->>'scope'=$3
 ORDER BY created DESC,id DESC LIMIT 10
 )
 SELECT rev,json_build_object('revision',rev,'current_limit',lim,'candidate_limit',$4::int,
 'samples',samples,'truncated',(SELECT count(*) FROM sample)>10000,
 'current_hits',current_hits,'candidate_hits',candidate_hits,
 'history',coalesce((SELECT json_agg(p ORDER BY created DESC) FROM publications p),'[]'))
 FROM current_limit CROSS JOIN stats`, p.Tenant, s.registry.Application, q.Scope, q.Limit).Scan(&revision, &result)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if revision != *q.Revision {
		w.WriteHeader(409)
		return
	}
	respond(w, result)
}
