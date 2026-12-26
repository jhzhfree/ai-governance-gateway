package security

import (
	"encoding/json"
	"errors"
	"os"
)

// RouteRelease is distributed by the trusted deployment controller. It cannot
// replace the IAM endpoint, principal policy, or any unrelated route.
type RouteRelease struct {
	Application string `json:"app"`
	Agent       string `json:"agent"`
	Scope       string `json:"scope"`
	Mode        string `json:"mode"`
	Hash        string `json:"hash"`
	Route       Route  `json:"route"`
}

func (s *Service) Candidate(change RouteRelease) (*Service, string, error) {
	invalid := errors.New("release must match one mandatory workload and its approved fingerprint")
	if s.registry == nil || change.Application != s.registry.Application || change.Route.scope() != change.Scope || !change.Route.Mandatory || change.Mode != change.Route.Mode {
		return nil, "", invalid
	}
	reg := *s.registry
	reg.Routes = append([]Route(nil), reg.Routes...)
	found := false
	for i, r := range reg.Routes {
		if r.scope() != change.Scope {
			continue
		}
		if !r.Mandatory || r.Auth != change.Route.Auth || r.TokenEnv != change.Route.TokenEnv || r.AKB != nil || r.EAC != nil || change.Route.AKB != nil || change.Route.EAC != nil || len(r.Then)+len(change.Route.Then) > 0 {
			return nil, "", invalid
		}
		reg.Routes[i] = change.Route
		found = true
	}
	if !found {
		return nil, "", invalid
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		return nil, "", invalid
	}
	next := *s
	next.policy = "v1-" + digest(s.identities)
	if s.endpoint != "" {
		if err = next.WithOPA(s.endpoint, s.revision); err != nil {
			return nil, "", err
		}
	}
	if err = next.WithRegistry(raw, os.Getenv); err != nil {
		return nil, "", err
	}
	hash := ""
	for _, p := range s.identities {
		_, before := s.registry.find(p, change.Route.Alias)
		route, after := next.registry.find(p, change.Route.Alias)
		if !before && !after {
			continue
		}
		if !before || !after || p.Agent != change.Agent || hash != "" {
			return nil, "", invalid
		}
		hash = next.registry.fingerprint(p, route)
	}
	if hash == "" || change.Hash != "" && change.Hash != hash {
		return nil, "", invalid
	}
	return &next, hash, nil
}
