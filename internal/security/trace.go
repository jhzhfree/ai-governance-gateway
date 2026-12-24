package security

// A caller may reuse an execution ID in a rejected attempt. Follow a dispatch
// only when the recorded decision itself or its approved redemption matches.
// Project individual fields; raw summaries and receipt bindings stay private.
const traceSQL = `
WITH root AS (
 SELECT e.*,e.result->'evidence' AS proof
 FROM sec_event e
 WHERE e.tenant=$1 AND e.id=$2 AND starts_with(e.stage,'proxy:')
   AND e.result->'evidence'->>'scope'=e.stage
   AND e.result->'evidence'->>'execution_id' IS NOT NULL
), link AS (
 SELECT r.*,a.id approval_id,
   CASE WHEN a.state IN ('approved','pending') AND a.expires<=statement_timestamp()
        THEN 'expired' ELSE a.state END approval_state
 FROM root r LEFT JOIN sec_approval a ON a.tenant=r.tenant AND a.subject=r.actor
   AND a.execution=r.proof->>'execution_id' AND a.id=r.result->>'approval_id'
), context AS (
 SELECT l.*,d.decision_id dispatched,d.created dispatched_at
 FROM link l LEFT JOIN sec_dispatch d ON d.tenant=l.tenant AND d.subject=l.actor
 AND d.execution=l.proof->>'execution_id'
 AND (d.decision_id=l.id OR EXISTS (
   SELECT 1 FROM sec_event x WHERE x.tenant=l.tenant AND x.id=d.decision_id
   AND x.actor=l.actor AND x.agent=l.agent AND x.stage=l.stage
   AND x.result->>'approval_id'=l.approval_id AND x.result->>'reason'='REDEEMED'))
), related AS (
 SELECT e.id,e.created,e.actor,e.stage,e.result FROM context c JOIN sec_event e ON e.tenant=c.tenant
 WHERE e.id=c.id OR e.id=c.dispatched
 OR (c.approval_id IS NOT NULL AND e.result->>'approval_id'=c.approval_id
     AND (e.stage IN ('approvals/'||c.approval_id||'/approve','approvals/'||c.approval_id||'/reject',
                       'approvals/'||c.approval_id||'/cancel')
          OR (e.stage=c.stage AND e.actor=c.actor AND e.agent=c.agent AND e.result->>'decision'='APPROVAL')))
 OR (e.actor=c.actor AND e.agent=c.agent AND
     (e.id IN (c.dispatched||'-result',c.dispatched||'-hop-1-result',c.dispatched||'-hop-2-result')
      OR e.stage=c.stage||'/receipt/'||c.dispatched))
), ranked AS (
 SELECT *,row_number() OVER (PARTITION BY result->>'decision' ORDER BY created DESC,id) AS n FROM related
)
SELECT json_build_object(
 'decision_id',c.id,'subject',c.actor,'agent',c.agent,'scope',c.stage,
 'application_id',c.proof->>'application_id','execution_id',c.proof->>'execution_id',
 'execution_mode',c.proof->>'execution_mode','delegation_id',c.proof->>'delegation_id',
 'protection_id',c.proof->>'protection_id','revision',c.proof->'revision',
 'policy_version',c.result->>'policy_version','approval_id',c.approval_id,'approval_state',c.approval_state,
 'dispatch_id',c.dispatched,'dispatched_at',c.dispatched_at,
 'business_status',b.business_status,'invocation_id',b.upstream_id,'changed_at',b.changed_at,
 'truncated',EXISTS(SELECT FROM ranked WHERE n>30),
 'events',(SELECT json_agg(json_build_object('id',id,'created',created,'actor',actor,'stage',stage,
   'decision',result->>'decision','reason',result->>'reason') ORDER BY created,id)
   FROM ranked WHERE n<=30 OR id=c.id)
) FROM context c LEFT JOIN sec_business_receipt b ON b.decision_id=c.dispatched`
