package delivery_test

import (
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestAffects(t *testing.T) {
	app := func(id string) resource.Scope { return resource.Scope{Kind: resource.KindApplication, ID: id} }
	env := func(id string) resource.Scope { return resource.Scope{Kind: resource.KindEnvironment, ID: id} }
	comp := func(id string) resource.Scope { return resource.Scope{Kind: resource.KindComponent, ID: id} }
	dep := func(id string) resource.Scope { return resource.Scope{Kind: resource.KindDeployment, ID: id} }
	placed := map[string]delivery.Placement{
		"d-prod":  {Component: "web", Environment: "prod"},
		"d-dev":   {Component: "web", Environment: "dev"},
		"d-other": {Component: "elsewhere", Environment: "prod"},
	}
	s := delivery.Scope{Application: "shop", Environment: "prod", Components: map[string]bool{"web": true, "api": true},
		Deployment: func(id string) (delivery.Placement, bool) { p, ok := placed[id]; return p, ok }}
	for _, tc := range []struct {
		name     string
		affected []resource.Scope
		ok       bool
		comps    []string
	}{
		{"an Alert's: the Application, a Component and the Environment", []resource.Scope{comp("web"), app("shop"), env("prod")}, true, []string{"web"}},
		{"the Application in no Environment: all its Components", []resource.Scope{app("shop")}, true, nil},
		{"another Environment", []resource.Scope{app("shop"), env("dev")}, false, nil},
		{"one of two Environments", []resource.Scope{app("shop"), env("dev"), env("prod")}, true, nil},
		{"another Application", []resource.Scope{app("blog"), env("prod")}, false, nil},
		{"only another Application's Component", []resource.Scope{comp("elsewhere")}, false, nil},
		{"a Deployment here", []resource.Scope{dep("d-prod")}, true, []string{"web"}},
		{"the Application and a Deployment in another Environment", []resource.Scope{app("shop"), dep("d-dev")}, false, nil},
		{"another Application's Deployment", []resource.Scope{app("shop"), dep("d-other")}, true, nil},
		{"a Deployment no longer stored", []resource.Scope{dep("gone")}, false, nil},
		{"a Project only", []resource.Scope{{Kind: resource.KindProject, ID: "p"}}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comps, ok := delivery.Affects(tc.affected, s)
			if ok != tc.ok || !slices.Equal(comps, tc.comps) {
				t.Errorf("Affects = %v, %v; want %v, %v", comps, ok, tc.comps, tc.ok)
			}
		})
	}
}
