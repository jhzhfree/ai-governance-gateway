package security

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type routeState struct {
	Rules      contentRules `json:"content_rules"`
	PriorRules contentRules `json:"previous_rules"`
	Limit      int          `json:"input_limit,omitempty"`
	Previous   *int         `json:"previous_limit,omitempty"`
	Draft      *limitDraft  `json:"draft,omitempty"`

	Scope    string `json:"scope"`
	Resource string `json:"resource"`
	Target   string `json:"delegate,omitempty"`
	Paused   bool   `json:"paused"`
	Revision int64  `json:"revision"`
}
type routeChange struct {
	Scope    string `json:"scope"`
	Revision *int64 `json:"revision"`
	Paused   *bool  `json:"paused"`
	Policy   string `json:"policy_version"`
}

// The shared lock lasts only to the dispatch or result transaction commit.
// It serializes each boundary with a pause without holding locks during network I/O.
func routeLock(ctx context.Context, tx pgx.Tx, p Principal, scope string) (routeState, error) {
	state := routeState{Scope: scope}
	_, err := tx.Exec(ctx, `INSERT INTO sec_route_control(tenant,application,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.Tenant, p.Application, scope)
	if err != nil {
		return state, err
	}
	err = tx.QueryRow(ctx, `SELECT paused,revision,input_limit,content_rules FROM sec_route_control WHERE tenant=$1 AND application=$2 AND scope=$3 FOR SHARE`, p.Tenant, p.Application, scope).Scan(&state.Paused, &state.Revision, &state.Limit, &state.Rules)
	return state, err
}

func (s *Service) managed(p Principal) map[string]routeState {
	out := map[string]routeState{}
	for _, principal := range s.identities {
		if principal.Tenant != p.Tenant {
			continue
		}
		for _, route := range s.registry.Routes {
			if r, ok := s.registry.find(principal, route.Alias); ok {
				state := routeState{Scope: r.scope(), Resource: r.Resource}
				if r.Kind != "mcp" || r.AKB != nil {
					state.Limit = 65536
				}
				if r.Kind == "agent" {
					state.Target = r.delegateTarget()
				}
				out[state.Scope] = state
			}
		}
	}
	return out
}

func (s *Service) controls(ctx context.Context, w http.ResponseWriter, r *http.Request, p Principal) {
	if !p.RouteAdmin || !p.Reviewer || s.registry == nil {
		w.WriteHeader(403)
		return
	}
	known := s.managed(p)
	app := s.registry.Application
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(ctx, `SELECT scope,paused,revision,input_limit,previous_limit,draft,content_rules,previous_rules FROM sec_route_control WHERE tenant=$1 AND application=$2`, p.Tenant, app)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var scope string
			var paused bool
			var rev int64
			var limit int
			var previous *int
			var draft *limitDraft
			var rules, prior contentRules
			if rows.Scan(&scope, &paused, &rev, &limit, &previous, &draft, &rules, &prior) != nil {
				w.WriteHeader(503)
				return
			}
			if state, ok := known[scope]; ok {
				if state.Limit != 0 {
					state.Rules, state.PriorRules = rules, prior
					state.Limit, state.Previous, state.Draft = limit, previous, draft
				}
				state.Paused = paused
				state.Revision = rev
				known[scope] = state
			}
		}
		if rows.Err() != nil {
			w.WriteHeader(503)
			return
		}
		list := []routeState{}
		for _, route := range s.registry.Routes {
			if state, ok := known[route.scope()]; ok {
				list = append(list, state)
			}
		}
		respond(w, map[string]any{"application_id": app, "policy_version": s.policy, "routes": list})
		return
	}
	var q routeChange
	if decode(http.MaxBytesReader(w, r.Body, 4096), &q) != nil || q.Revision == nil || *q.Revision < 0 || q.Paused == nil || q.Scope == "" {
		w.WriteHeader(400)
		return
	}
	state, ok := known[q.Scope]
	if !ok {
		w.WriteHeader(404)
		return
	}
	if q.Policy != s.policy {
		w.WriteHeader(409)
		return
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO sec_route_control(tenant,application,scope) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.Tenant, app, q.Scope)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	err = tx.QueryRow(ctx, `UPDATE sec_route_control SET paused=$4,draft=NULL,revision=revision+1,changed_at=clock_timestamp()
 WHERE tenant=$1 AND application=$2 AND scope=$3 AND revision=$5 AND paused<>$4 RETURNING revision,input_limit,previous_limit,content_rules,previous_rules`, p.Tenant, app, q.Scope, *q.Paused, *q.Revision).Scan(&state.Revision, &state.Limit, &state.Previous, &state.Rules, &state.PriorRules)
	if errors.Is(err, pgx.ErrNoRows) {
		w.WriteHeader(409)
		return
	}
	if known[q.Scope].Limit == 0 {
		state.Limit = 0
		state.Previous = nil
	}
	state.Paused = *q.Paused
	action := "RESUMED"
	if state.Paused {
		action = "PAUSED"
	}
	d := DecisionResult{ID: rand.Text(), Policy: s.policy, Decision: action, Reason: "ROUTE_CONTROL"}
	if err != nil || record(ctx, tx, p, "controls/"+app+"/"+q.Scope+"/"+strconv.FormatInt(state.Revision, 10), d) != nil || tx.Commit(ctx) != nil {
		w.WriteHeader(503)
		return
	}
	respond(w, state)
}
