package sqlite_test

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// componentDeleteWorld: Project → Environment (dev) and Application →
// Component web, with a Deployment of web owned by dev (bug #402).
type componentDeleteWorld struct {
	projects                   *sqlite.Store[resource.ProjectSpec, resource.ProjectStatus]
	apps                       *sqlite.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	comps                      *sqlite.Store[resource.ComponentSpec, resource.ComponentStatus]
	deps                       *sqlite.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	project, env, app, web, dp string
}

func newComponentDeleteWorld(t *testing.T) (*componentDeleteWorld, func(kind resource.Kind, id string) bool) {
	t.Helper()
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	w := &componentDeleteWorld{
		projects: sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
		apps:     sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		comps:    sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		deps:     sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
	}
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	must := func(id string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	under := func(k resource.Kind, id string) []resource.OwnerRef { return []resource.OwnerRef{{Kind: k, ID: id}} }
	p, err := w.projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "shop"}})
	w.project = must(p.Metadata.ID, err)
	e, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev", OwnerRefs: under(resource.KindProject, w.project)}})
	w.env = must(e.Metadata.ID, err)
	a, err := w.apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "store", OwnerRefs: under(resource.KindProject, w.project)}})
	w.app = must(a.Metadata.ID, err)
	c, err := w.comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web", OwnerRefs: under(resource.KindApplication, w.app)}, Spec: resource.ComponentSpec{Image: "nginx"}})
	w.web = must(c.Metadata.ID, err)
	spec := resource.DeploymentSpec{Component: w.web}
	d, err := w.deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web", OwnerRefs: under(resource.KindEnvironment, w.env),
		Relationships: resource.DeploymentRelationships(spec)}, Spec: spec})
	w.dp = must(d.Metadata.ID, err)
	exists := func(kind resource.Kind, id string) bool {
		t.Helper()
		ok, err := sqlite.ResourceExists(ctx, db, kind, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	g := graph.NewSQLiteGraph(db)
	below, err := g.Descendants(ctx, graph.ResourceRef{Kind: resource.KindComponent, ID: w.web})
	if err != nil || len(below) != 1 || below[0] != (graph.ResourceRef{Kind: resource.KindDeployment, ID: w.dp}) {
		t.Fatalf("Descendants(web) = %v, %v; want its Deployment, which goes with it", below, err)
	}
	return w, exists
}

// A Component's Deployments go with it, and only on a cascade (#402).
func TestDelete_ComponentTakesItsDeployments(t *testing.T) {
	ctx := context.Background()
	w, exists := newComponentDeleteWorld(t)

	if err := w.comps.Delete(storetest.Approved(ctx, resource.KindComponent, w.web, false), w.web, false); !errors.Is(err, store.ErrHasChildren) {
		t.Fatalf("Delete(web) without cascade = %v, want ErrHasChildren", err)
	}
	if err := w.comps.Delete(storetest.Approved(ctx, resource.KindComponent, w.web, true), w.web, true); err != nil {
		t.Fatalf("Delete(web, cascade) = %v", err)
	}
	if exists(resource.KindComponent, w.web) || exists(resource.KindDeployment, w.dp) {
		t.Error("the Component or its Deployment is still there after the cascade")
	}
	if !exists(resource.KindEnvironment, w.env) || !exists(resource.KindApplication, w.app) {
		t.Error("the cascade removed the Environment or the Application")
	}
}

// An Application's cascade takes its Components' Deployments too, and a
// Project's, which reaches each Deployment twice (through its Environment
// and its Component), removes it once.
func TestDelete_CascadesReachDeployments(t *testing.T) {
	ctx := context.Background()
	w, exists := newComponentDeleteWorld(t)
	if err := w.apps.Delete(storetest.Approved(ctx, resource.KindApplication, w.app, true), w.app, true); err != nil {
		t.Fatalf("Delete(app, cascade) = %v", err)
	}
	if exists(resource.KindDeployment, w.dp) {
		t.Error("the Application's cascade left its Component's Deployment")
	}

	w, exists = newComponentDeleteWorld(t)
	if err := w.projects.Delete(storetest.Approved(ctx, resource.KindProject, w.project, true), w.project, true); err != nil {
		t.Fatalf("Delete(project, cascade) = %v, want the Deployment removed once, not a cycle", err)
	}
	for _, k := range []resource.Kind{resource.KindEnvironment, resource.KindApplication, resource.KindComponent, resource.KindDeployment} {
		id := map[resource.Kind]string{resource.KindEnvironment: w.env, resource.KindApplication: w.app, resource.KindComponent: w.web, resource.KindDeployment: w.dp}[k]
		if exists(k, id) {
			t.Errorf("%s %s survived the Project's cascade", k, id)
		}
	}
}
