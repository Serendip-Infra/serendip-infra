package sqlite_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// volumeDeleteWorld: Project → Environment dev and Application →
// Component web, deployed to dev with its volume "data" (spec 032).
type volumeDeleteWorld struct {
	db                              *sql.DB
	projects                        *sqlite.Store[resource.ProjectSpec, resource.ProjectStatus]
	envs                            *sqlite.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	apps                            *sqlite.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	comps                           *sqlite.Store[resource.ComponentSpec, resource.ComponentStatus]
	deps                            *sqlite.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	volumes                         *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus]
	web                             resource.Component
	project, env, app, dp, volumeID string
}

func newVolumeDeleteWorld(t *testing.T) *volumeDeleteWorld {
	t.Helper()
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	w := &volumeDeleteWorld{
		db:       db,
		projects: sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
		envs:     sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		apps:     sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		comps:    sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		deps:     sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		volumes:  sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetUniqueKey(resource.VolumeKey),
	}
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
	e, err := w.envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev", OwnerRefs: under(resource.KindProject, w.project)}})
	w.env = must(e.Metadata.ID, err)
	a, err := w.apps.Create(ctx, resource.Application{Metadata: resource.Metadata{Name: "store", OwnerRefs: under(resource.KindProject, w.project)}})
	w.app = must(a.Metadata.ID, err)
	declared := resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: 1 << 30}
	w.web, err = w.comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web", OwnerRefs: under(resource.KindApplication, w.app)},
		Spec: resource.ComponentSpec{Image: "nginx", Volumes: []resource.ComponentVolume{declared}}})
	must("", err)
	spec := resource.DeploymentSpec{Component: w.web.Metadata.ID}
	d, err := w.deps.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "web", OwnerRefs: under(resource.KindEnvironment, w.env),
		Relationships: resource.DeploymentRelationships(spec)}, Spec: spec})
	w.dp = must(d.Metadata.ID, err)
	v, err := w.volumes.Create(ctx, resource.NewComponentVolume(w.web.Metadata, w.env, declared))
	w.volumeID = must(v.Metadata.ID, err)
	return w
}

func (w *volumeDeleteWorld) hasVolume(t *testing.T) bool {
	t.Helper()
	_, err := w.volumes.Get(context.Background(), w.volumeID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

// A Volume goes with its Component, Environment, Application or Project,
// and only on a cascade.
func TestDelete_VolumeGoesWithItsOwners(t *testing.T) {
	type deleter interface {
		Delete(ctx context.Context, id string, cascade bool) error
	}
	tests := []struct {
		kind resource.Kind
		pick func(*volumeDeleteWorld) (deleter, string)
	}{
		{resource.KindComponent, func(w *volumeDeleteWorld) (deleter, string) { return w.comps, w.web.Metadata.ID }},
		{resource.KindEnvironment, func(w *volumeDeleteWorld) (deleter, string) { return w.envs, w.env }},
		{resource.KindApplication, func(w *volumeDeleteWorld) (deleter, string) { return w.apps, w.app }},
		{resource.KindProject, func(w *volumeDeleteWorld) (deleter, string) { return w.projects, w.project }},
	}
	for _, tc := range tests {
		t.Run(string(tc.kind), func(t *testing.T) {
			ctx := context.Background()
			w := newVolumeDeleteWorld(t)
			// Without its Deployment, so the Volume alone must be what
			// stops a plain delete of the Component and the Environment.
			if err := w.deps.Delete(storetest.Approved(ctx, resource.KindDeployment, w.dp, false), w.dp, false); err != nil {
				t.Fatal(err)
			}
			s, id := tc.pick(w)
			if err := s.Delete(storetest.Approved(ctx, tc.kind, id, false), id, false); !errors.Is(err, store.ErrHasChildren) {
				t.Fatalf("Delete without cascade = %v, want ErrHasChildren", err)
			}
			if !w.hasVolume(t) {
				t.Fatal("the refused delete removed the Volume")
			}
			if err := s.Delete(storetest.Approved(ctx, tc.kind, id, true), id, true); err != nil {
				t.Fatalf("Delete(cascade) = %v", err)
			}
			if w.hasVolume(t) {
				t.Error("the Volume survived the cascade")
			}
		})
	}
}

// The data outlives its Deployment, even on a cascade, and a second
// Volume for the same Component, Environment and name is refused, so a
// new Deployment can only find the first.
func TestDelete_DeploymentKeepsItsVolume(t *testing.T) {
	ctx := context.Background()
	w := newVolumeDeleteWorld(t)
	if err := w.deps.Delete(storetest.Approved(ctx, resource.KindDeployment, w.dp, true), w.dp, true); err != nil {
		t.Fatal(err)
	}
	if !w.hasVolume(t) {
		t.Fatal("the Deployment's delete took its Volume")
	}
	again := resource.NewComponentVolume(w.web.Metadata, w.env, w.web.Spec.Volumes[0])
	if _, err := w.volumes.Create(ctx, again); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a second Volume = %v, want ErrDuplicate", err)
	}
	again.Spec.Name = "logs"
	if _, err := w.volumes.Create(ctx, again); err != nil {
		t.Errorf("a Volume with another name = %v", err)
	}
	// Volumes made on their own have no key and never collide.
	for range 2 {
		if _, err := w.volumes.Create(ctx, resource.Volume{Metadata: resource.Metadata{Name: "own"}, Spec: resource.VolumeSpec{SizeBytes: 1}}); err != nil {
			t.Errorf("a Volume made on its own = %v", err)
		}
	}
}

// The guard refuses an approved delete executed later too, which runs
// through a raw store (cmd/serendipd's registerApprovals), and its text
// names no Deployment.
func TestVolumeDeleteGuard_ApprovedLater(t *testing.T) {
	ctx := context.Background()
	w := newVolumeDeleteWorld(t)
	del := func() error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](w.db, resource.KindVolume).SetDeleteGuard(sqlite.VolumeDeleteGuard).
			Delete(storetest.Approved(ctx, resource.KindVolume, w.volumeID, false), w.volumeID, false)
	}
	err := del()
	used, ok := errors.AsType[*sqlite.VolumeInUseError](err)
	if !ok || !errors.Is(err, store.ErrInUse) || used.DeploymentID != w.dp {
		t.Fatalf("Delete of a Volume in use = %v, want a VolumeInUseError naming %s", err, w.dp)
	}
	if strings.Contains(err.Error(), w.dp) {
		t.Errorf("the error's text names the Deployment: %v", err)
	}
	if err := w.deps.Delete(storetest.Approved(ctx, resource.KindDeployment, w.dp, false), w.dp, false); err != nil {
		t.Fatal(err)
	}
	if err := del(); err != nil {
		t.Fatalf("Delete of an unattached Volume = %v", err)
	}
}
