package delivery

import (
	"slices"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Placement is where a Deployment runs: its Component and Environment.
type Placement struct {
	Component, Environment string
}

// Scope is what an Incident is matched against: one Application's
// Components in one Environment (spec item 10, "Incident resolution").
type Scope struct {
	Application string
	Environment string
	// Components are the Application's Components.
	Components map[string]bool
	// Deployment places a Deployment an Incident names; ok is false for
	// one not stored (it's then ignored).
	Deployment func(id string) (Placement, bool)
}

// Affects reports whether an Incident whose affected resources are
// affected bears on the scope, and which of its Components:
//
//   - it names the Application, one of its Components, or a Deployment of
//     one of them;
//   - and it names the scope's Environment (directly or through a named
//     Deployment), or no Environment at all.
//
// components lists the scope's Components it names; none means all of
// them. A named Component narrows an Incident that also names the
// Application: an Alert's Incident always names both, and the Component
// is the precise one.
func Affects(affected []resource.Scope, s Scope) (components []string, ok bool) {
	appNamed, envNamed, envMatch := false, false, false
	add := func(c string) {
		if s.Components[c] && !slices.Contains(components, c) {
			components = append(components, c)
		}
	}
	for _, a := range affected {
		switch a.Kind {
		case resource.KindApplication:
			appNamed = appNamed || a.ID == s.Application
		case resource.KindEnvironment:
			envNamed = true
			envMatch = envMatch || a.ID == s.Environment
		case resource.KindComponent:
			add(a.ID)
		case resource.KindDeployment:
			if s.Deployment == nil {
				continue
			}
			p, found := s.Deployment(a.ID)
			if !found || !s.Components[p.Component] {
				continue
			}
			envNamed = true
			if p.Environment == s.Environment {
				envMatch = true
				add(p.Component)
			}
		}
	}
	if !(appNamed || len(components) > 0) || (envNamed && !envMatch) {
		return nil, false
	}
	return components, true
}
