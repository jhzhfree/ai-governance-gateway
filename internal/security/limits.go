package security

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
)

type limitDraft struct {
	Rules    contentRules `json:"content_rules"`
	ID       string       `json:"id"`
	Author   string       `json:"author"`
	Limit    int          `json:"input_limit"`
	Policy   string       `json:"policy_version"`
	Rollback bool         `json:"rollback"`
}
type limitRequest struct {
	Rules     *contentRules `json:"content_rules,omitempty"`
	Scope     string        `json:"scope"`
	Revision  *int64        `json:"revision"`
	Policy    string        `json:"policy_version"`
	Operation string        `json:"operation"`
	Limit     *int          `json:"input_limit,omitempty"`
	ID        string        `json:"draft_id,omitempty"`
}

func (s *Service) limits(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.RouteAdmin || !p.Reviewer || s.registry == nil {
		w.WriteHeader(403)
		return
	}
	var q limitRequest
	if decode(http.MaxBytesReader(w, r.Body, 16384), &q) != nil || q.Scope == "" || q.Revision == nil || *q.Revision < 0 || q.Policy == "" {
		w.WriteHeader(400)
		return
	}
	state, ok := s.managed(p)[q.Scope]
	if !ok || state.Limit == 0 {
		w.WriteHeader(404)
		return
	}
	if q.Policy != s.policy {
		w.WriteHeader(409)
		return
	}
	app := s.registry.Application
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	key := []any{p.Tenant, app, q.Scope}
	if _, err = tx.Exec(ctx, `INSERT INTO sec_route_control(tenant,application,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, key...); err != nil {
		w.WriteHeader(503)
		return
	}
	err = tx.QueryRow(ctx, `SELECT paused,revision,input_limit,previous_limit,draft,content_rules,previous_rules FROM sec_route_control WHERE tenant=$1 AND application=$2 AND scope=$3 FOR UPDATE`, key...).Scan(&state.Paused, &state.Revision, &state.Limit, &state.Previous, &state.Draft, &state.Rules, &state.PriorRules)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if state.Revision != *q.Revision {
		w.WriteHeader(409)
		return
	}
	if q.Rules != nil && (q.Operation != "propose" || !q.Rules.validate()) {
		w.WriteHeader(400)
		return
	}
	before := state.Limit
	draft := state.Draft
	switch q.Operation {
	case "propose", "rollback":
		if q.ID != "" || (q.Operation == "propose") != (q.Limit != nil) {
			w.WriteHeader(400)
			return
		}
		if draft != nil {
			w.WriteHeader(409)
			return
		}
		rules := state.Rules
		if q.Rules != nil {
			rules = *q.Rules
		}
		if q.Operation == "rollback" {
			rules = state.PriorRules
			q.Limit = state.Previous
		}
		if q.Limit == nil || (*q.Limit == before && digest(rules) == digest(state.Rules)) {
			w.WriteHeader(409)
			return
		}
		if *q.Limit < 1 || *q.Limit > 65536 {
			w.WriteHeader(400)
			return
		}
		draft = &limitDraft{Rules: rules, ID: rand.Text(), Author: p.Subject, Limit: *q.Limit, Policy: s.policy, Rollback: q.Operation == "rollback"}
		state.Draft = draft
	case "publish", "reject":
		if q.Limit != nil || q.ID == "" {
			w.WriteHeader(400)
			return
		}
		if draft == nil || q.ID != draft.ID {
			w.WriteHeader(409)
			return
		}
		if q.Operation == "publish" {
			if draft.Author == p.Subject {
				w.WriteHeader(403)
				return
			}
			if draft.Policy != s.policy {
				w.WriteHeader(409)
				return
			}
			state.PriorRules, state.Rules = state.Rules, draft.Rules
			state.Previous = &before
			state.Limit = draft.Limit
			state.Revision++
		}
		state.Draft = nil
	default:
		w.WriteHeader(400)
		return
	}
	_, err = tx.Exec(ctx, `UPDATE sec_route_control SET input_limit=$4,previous_limit=$5,draft=$6,revision=$7,content_rules=$8,previous_rules=$9,changed_at=clock_timestamp() WHERE tenant=$1 AND application=$2 AND scope=$3`, append(key, state.Limit, state.Previous, state.Draft, state.Revision, state.Rules, state.PriorRules)...)
	d := DecisionResult{ID: rand.Text(), Policy: s.policy, Decision: strings.ToUpper(q.Operation), Reason: "ROUTE_LIMIT"}
	stage := fmt.Sprintf("limits/%s/%s/v%d/%d-%d/%s", app, q.Scope, state.Revision, before, draft.Limit, draft.ID)
	var evidence *policyEvidence
	if q.Operation == "publish" {
		evidence = &policyEvidence{RulesChanged: digest(state.Rules) != digest(state.PriorRules), Application: app, Scope: q.Scope, Revision: state.Revision, Limit: state.Limit, Prior: before, Author: draft.Author, Rollback: draft.Rollback}
	}
	if err != nil || recordEvidence(ctx, tx, p, stage, d, evidence) != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, state)
}
