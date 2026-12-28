package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 035 T006: a Project's overview (plan decision 3).

type overviewDoc struct {
	Name         string
	Environments []struct {
		ID, Name   string
		Production bool
	}
	Applications []struct{ ID, Name string }
	Components   []struct{ ID, Name, Application string }
	Deployments  []struct {
		ID, Name, Component, Environment, Release string
		Version                                   int
		ReleasedAt                                *time.Time
		RollingOut                                *struct {
			Release string
			Version int
		}
		History []struct {
			Release string
			Version int
		}
		Ready     *resource.Condition
		Endpoints []resource.ComponentEndpointStatus
	}
	Attention struct {
		FiringAlerts, OpenIncidents int
		Alerts                      []struct{ ID, Severity, Summary, Component, Environment, Incident string }
		Incidents                   []struct{ ID, Title, Status string }
	}
}

// overviewWorld is projA with the pipeline dev → prod, and the Application
// shop with two Components: shopweb runs in both, apiweb failed in prod.
// An Alert fires for each Component in prod, and Incidents are open and
// closed. projB has its own.
func overviewWorld(t *testing.T) *authzWorld {
	t.Helper()
	ctx := context.Background()
	return newAuthzWorld(t, func(w *authzWorld) {
		must := func(id string, err error) string {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		own := func(name string, kind resource.Kind, owner string) resource.Metadata {
			return resource.Metadata{Name: name, OwnerRefs: []resource.OwnerRef{{Kind: kind, ID: w.id[owner]}}}
		}
		apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](w.db, resource.KindApplication)
		comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
		w.id["shop"] = must(create(ctx, apps, own("shop", resource.KindProject, "projA")))
		w.id["shopweb"] = must(create(ctx, comps, own("shopweb", resource.KindApplication, "shop")))
		w.id["apiweb"] = must(create(ctx, comps, own("apiweb", resource.KindApplication, "shop")))
		w.id["bweb"] = must(create(ctx, comps, own("bweb", resource.KindApplication, "appB")))

		projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](w.db, resource.KindProject)
		p, err := projects.Get(ctx, w.id["projA"])
		if err != nil {
			t.Fatal(err)
		}
		p.Spec.Pipeline = resource.Pipeline{Paths: []resource.PromotionPath{{From: w.id["dev"], To: []string{w.id["prod"]}}}}
		if _, err := projects.Update(ctx, p); err != nil {
			t.Fatal(err)
		}

		numbers := sqlite.NewReleaseNumbers(w.db)
		for _, r := range []string{"r1", "r2"} {
			if err := numbers.Number(ctx, w.id["shopweb"], r); err != nil {
				t.Fatal(err)
			}
		}
		deploys := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment)
		for _, d := range []struct {
			name, comp, env, release string
			ready                    resource.ConditionStatus
			reason                   string
		}{
			{"d-dev", "shopweb", "dev", "r2", resource.ConditionTrue, "Deployed"},
			{"d-prod", "shopweb", "prod", "r1", resource.ConditionTrue, "Deployed"},
			{"d-api", "apiweb", "prod", "", resource.ConditionFalse, "DeployFailed"},
		} {
			st := resource.DeploymentStatus{Release: d.release, Status: resource.Status{Conditions: []resource.Condition{{Type: "Ready", Status: d.ready, Reason: d.reason}}}}
			if d.release != "" {
				st.ReleasedAt = &march
				st.Endpoints = []resource.ComponentEndpointStatus{{Name: "http", URL: "http://" + d.name + ".test"}}
			}
			spec := resource.DeploymentSpec{Component: w.id[d.comp]}
			switch d.name {
			case "d-dev": // follows the latest release, which is failing to start
				st.History, st.RollingOut = []string{"r1", "r0"}, "r3"
			case "d-prod": // r2 was just promoted here, and nothing has reconciled yet
				spec.Release = "r2"
			case "d-api": // its first release fails
				st.RollingOut = "r9"
			}
			got, err := deploys.Create(ctx, resource.Deployment{Metadata: own(d.name, resource.KindEnvironment, d.env), Spec: spec, Status: st})
			w.id[d.name] = must(got.Metadata.ID, err)
		}

		incidents := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](w.db, resource.KindIncident)
		for _, i := range []struct {
			title, project string
			state          resource.IncidentState
		}{{"api is down", "projA", resource.IncidentActive}, {"last week", "projA", resource.IncidentClosed}, {"not yours", "projB", resource.IncidentNew}} {
			got, err := incidents.Create(ctx, resource.Incident{Metadata: own(i.title, resource.KindProject, i.project),
				Spec: resource.IncidentSpec{Title: i.title, Severity: resource.IncidentHigh, Status: i.state}, Status: resource.IncidentStatus{OpenedAt: march}})
			w.id[i.title] = must(got.Metadata.ID, err)
		}
		alerts := sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](w.db, resource.KindAlert)
		for _, a := range []struct {
			name, comp, env string
			sev             resource.Severity
			state, incident string
		}{
			{"slow", "shopweb", "prod", resource.SeverityWarning, resource.AlertFiring, "last week"},
			{"down", "apiweb", "prod", resource.SeverityCritical, resource.AlertFiring, "api is down"},
			{"over", "apiweb", "prod", resource.SeverityCritical, resource.AlertResolved, ""},
			{"elsewhere", "bweb", "", resource.SeverityCritical, resource.AlertFiring, ""},
		} {
			got, err := alerts.Create(ctx, resource.Alert{Metadata: own(a.name, resource.KindComponent, a.comp),
				Spec:   resource.AlertSpec{ComponentID: w.id[a.comp], EnvironmentID: w.id[a.env], Severity: a.sev, Summary: a.name},
				Status: resource.AlertStatus{State: a.state, StartedAt: march, IncidentID: w.id[a.incident]}})
			must(got.Metadata.ID, err)
		}
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-member", policy.ReaderRoleID, "projA")
		w.grant("tok-reader", policy.ReaderRoleID, "dev")
		w.grant("tok-contrib", policy.ContributorRoleID, "shop")
		w.grant("tok-mixed", policy.ReaderRoleID, "projB")
	})
}

func getOverview(t *testing.T, w *authzWorld, token string) (overviewDoc, string) {
	t.Helper()
	got := w.do(token, http.MethodGet, "/v1/projects/"+w.id["projA"]+"/overview", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", people[token].Name, got.Code, got.Body)
	}
	raw := got.Body.String()
	var doc overviewDoc
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	return doc, raw
}

func TestProjectOverview_WhatRunsWhere(t *testing.T) {
	w := overviewWorld(t)
	doc, _ := getOverview(t, w, "tok-member")
	if doc.Name != "projA" || len(doc.Environments) != 2 || doc.Environments[0].Name != "dev" || doc.Environments[1].Name != "prod" {
		t.Errorf("name %q, environments %+v; want projA with dev before prod", doc.Name, doc.Environments)
	}
	if len(doc.Applications) != 1 || len(doc.Components) != 2 || doc.Components[0].Name != "apiweb" || doc.Components[1].Application != w.id["shop"] {
		t.Errorf("applications %+v, components %+v", doc.Applications, doc.Components)
	}
	cells := map[string]int{}
	for i, d := range doc.Deployments {
		cells[d.Name] = i
	}
	if len(cells) != 3 {
		t.Fatalf("deployments = %+v, want 3", doc.Deployments)
	}
	dev, prod, api := doc.Deployments[cells["d-dev"]], doc.Deployments[cells["d-prod"]], doc.Deployments[cells["d-api"]]
	if dev.Version != 2 || prod.Version != 1 || prod.Release != "r1" || prod.Environment != w.id["prod"] || prod.Component != w.id["shopweb"] {
		t.Errorf("versions: dev %+v, prod %+v", dev, prod)
	}
	if prod.ReleasedAt == nil || !prod.ReleasedAt.Equal(march) || len(prod.Endpoints) != 1 || prod.Ready == nil || prod.Ready.Status != resource.ConditionTrue {
		t.Errorf("prod = %+v", prod)
	}
	if dev.RollingOut == nil || dev.RollingOut.Release != "r3" || dev.RollingOut.Version != 0 ||
		len(dev.History) != 2 || dev.History[0].Release != "r1" || dev.History[0].Version != 1 || dev.History[1].Version != 0 {
		t.Errorf("dev, rolling out r3 after r1 and r0 = %+v", dev)
	}
	if prod.RollingOut == nil || prod.RollingOut.Release != "r2" || prod.RollingOut.Version != 2 || prod.History != nil {
		t.Errorf("prod, just asked for r2 = %+v", prod)
	}
	if api.RollingOut == nil || api.RollingOut.Release != "r9" {
		t.Errorf("api, whose first release fails = %+v", api)
	}
	if api.Version != 0 || api.ReleasedAt != nil || api.Ready == nil || api.Ready.Reason != "DeployFailed" {
		t.Errorf("api, which never ran = %+v", api)
	}
	at := doc.Attention
	if len(at.Alerts) == 2 && (at.Alerts[0].Incident != w.id["api is down"] || at.Alerts[1].Incident != "") {
		t.Errorf("incidents of the Alerts = %q, %q; want only the open one", at.Alerts[0].Incident, at.Alerts[1].Incident)
	}
	if at.FiringAlerts != 2 || len(at.Alerts) != 2 || at.Alerts[0].Summary != "down" || at.OpenIncidents != 1 || at.Incidents[0].Title != "api is down" {
		t.Errorf("attention = %+v; want down before slow, and the open Incident", at)
	}
}

// A role on one Environment shows that Environment, and nothing says there
// is another.
func TestProjectOverview_OneEnvironmentOnly(t *testing.T) {
	w := overviewWorld(t)
	doc, raw := getOverview(t, w, "tok-reader")
	if len(doc.Environments) != 1 || doc.Environments[0].Name != "dev" || len(doc.Deployments) != 1 || doc.Deployments[0].Name != "d-dev" || doc.Deployments[0].Version != 2 {
		t.Errorf("environments %+v, deployments %+v; want dev's only", doc.Environments, doc.Deployments)
	}
	if doc.Name != "" || len(doc.Components) != 0 || doc.Attention.FiringAlerts != 0 || doc.Attention.OpenIncidents != 0 {
		t.Errorf("overview = %+v; want nothing beside dev", doc)
	}
	for _, hidden := range []string{"projA", "prod", "shopweb", "apiweb", "down", w.id["prod"], w.id["apiweb"], w.id["shop"], w.id["d-prod"]} {
		if strings.Contains(raw, hidden) {
			t.Errorf("the answer names %q: %s", hidden, raw)
		}
	}
}

// A role on an Application shows its Components, not where they run.
func TestProjectOverview_OneApplicationOnly(t *testing.T) {
	w := overviewWorld(t)
	doc, raw := getOverview(t, w, "tok-contrib")
	if len(doc.Components) != 2 || len(doc.Environments) != 0 || len(doc.Deployments) != 0 {
		t.Errorf("overview = %+v", doc)
	}
	// Its Alerts are in /v1/alerts for this caller, so they're here too.
	if at := doc.Attention; at.FiringAlerts != 2 || len(at.Alerts) != 2 || at.Alerts[0].Environment != "" || at.Alerts[0].Incident != "" {
		t.Errorf("attention = %+v; want the two firing Alerts, naming no Environment and no Incident", at)
	}
	if strings.Contains(raw, w.id["prod"]) || strings.Contains(raw, "d-prod") {
		t.Errorf("the answer names an Environment: %s", raw)
	}
}

// A role on one Component shows that one and its Alerts, and names nothing
// else.
func TestProjectOverview_OneComponentOnly(t *testing.T) {
	w := overviewWorld(t)
	w.grant("tok-nobody", policy.ReaderRoleID, "apiweb")
	doc, raw := getOverview(t, w, "tok-nobody")
	if len(doc.Components) != 1 || doc.Components[0].Name != "apiweb" || len(doc.Applications) != 0 || len(doc.Environments) != 0 || len(doc.Deployments) != 0 {
		t.Errorf("overview = %+v; want apiweb only", doc)
	}
	if at := doc.Attention; at.FiringAlerts != 1 || len(at.Alerts) != 1 || at.Alerts[0].Summary != "down" || at.Alerts[0].Environment != "" {
		t.Errorf("attention = %+v; want its one firing Alert", at)
	}
	for _, hidden := range []string{"projA", "shopweb", "prod", "slow", w.id["shopweb"], w.id["prod"], w.id["d-api"]} {
		if strings.Contains(raw, hidden) {
			t.Errorf("the answer names %q: %s", hidden, raw)
		}
	}
}

// Who may read none of it learns nothing, not even whether it exists.
func TestProjectOverview_Refused(t *testing.T) {
	w := overviewWorld(t)
	for _, token := range []string{"tok-nobody", "tok-mixed"} {
		there := w.do(token, http.MethodGet, "/v1/projects/"+w.id["projA"]+"/overview", nil)
		missing := w.do(token, http.MethodGet, "/v1/projects/no-such/overview", nil)
		detail := func(b []byte, id string) string {
			var p struct{ Title, Detail string }
			_ = json.Unmarshal(b, &p)
			return p.Title + ": " + strings.ReplaceAll(p.Detail, id, "ID")
		}
		a, b := detail(there.Body.Bytes(), w.id["projA"]), detail(missing.Body.Bytes(), "no-such")
		if there.Code != http.StatusForbidden || missing.Code != http.StatusForbidden || a != b {
			t.Errorf("%s: %d %q and %d %q; want the same refusal", people[token].Name, there.Code, a, missing.Code, b)
		}
	}
	w.expect("tok-owner", http.MethodGet, "/v1/projects/no-such/overview", nil, http.StatusNotFound)
}

// Whatever may be read here may be read through the kind's own list too.
func TestProjectOverview_NoMoreThanTheLists(t *testing.T) {
	w := overviewWorld(t)
	for _, token := range []string{"tok-owner", "tok-member", "tok-reader", "tok-contrib"} {
		doc, _ := getOverview(t, w, token)
		listed := w.names(token, "/v1/deployments")
		for _, d := range doc.Deployments {
			if !slices.Contains(listed, d.Name) {
				t.Errorf("%s: %s is in the overview, not in /v1/deployments", people[token].Name, d.Name)
			}
		}
		comps := w.names(token, "/v1/components")
		for _, c := range doc.Components {
			if !slices.Contains(comps, c.Name) {
				t.Errorf("%s: %s is in the overview, not in /v1/components", people[token].Name, c.Name)
			}
		}
	}
}

func TestProjectOverview_ProductionIsWhatsMarked(t *testing.T) {
	w := overviewWorld(t)
	doc, _ := getOverview(t, w, "tok-member")
	for _, e := range doc.Environments {
		if e.Production {
			t.Errorf("%s is production, and nobody said so", e.Name)
		}
	}
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment)
	env, err := envs.Get(context.Background(), doc.Environments[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	env.Spec.Production = true
	if _, err := envs.Update(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if doc, _ = getOverview(t, w, "tok-member"); doc.Environments[0].Production || !doc.Environments[1].Production {
		t.Errorf("environments %+v; want only prod marked", doc.Environments)
	}
}
