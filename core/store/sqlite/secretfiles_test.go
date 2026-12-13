package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// Spec 036 plan decision 6: the secret-files package's users are the
// Deployments with secret files, from their Component or their overrides.
func TestSecretFileUsers(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	under := func(k resource.Kind, id string) []resource.OwnerRef { return []resource.OwnerRef{{Kind: k, ID: id}} }
	files := &resource.SecretFiles{Files: []resource.SecretFile{{Name: "f", Secret: "0190d1c0-0000-7000-8000-0000000000aa", Key: "k"}}}

	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	dev, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	prod, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "prod"}})
	if err != nil {
		t.Fatal(err)
	}
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	plain, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "api"}, Spec: resource.ComponentSpec{Image: "nginx"}})
	if err != nil {
		t.Fatal(err)
	}
	withFiles, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}, Spec: resource.ComponentSpec{Image: "nginx", SecretFiles: files}})
	if err != nil {
		t.Fatal(err)
	}
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	deploy := func(env string, comp string, overrides *resource.SecretFiles) string {
		t.Helper()
		d, err := deps.Create(ctx, resource.Deployment{
			Metadata: resource.Metadata{Name: "d", OwnerRefs: under(resource.KindEnvironment, env)},
			Spec:     resource.DeploymentSpec{Component: comp, Overrides: resource.DeploymentOverrides{SecretFiles: overrides}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return d.Metadata.ID
	}
	deploy(dev.Metadata.ID, plain.Metadata.ID, nil)                                    // no files
	deploy(dev.Metadata.ID, plain.Metadata.ID, &resource.SecretFiles{MountPath: "/x"}) // a directory, no files
	apiProd := deploy(prod.Metadata.ID, plain.Metadata.ID, files)
	webDev := deploy(dev.Metadata.ID, withFiles.Metadata.ID, nil)

	got, err := sqlite.SecretFileUsers(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	want := []sqlite.SecretFileUser{
		{DeploymentID: apiProd, ComponentName: "api", EnvironmentName: "prod"},
		{DeploymentID: webDev, ComponentName: "web", EnvironmentName: "dev"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("SecretFileUsers = %+v\nwant %+v", got, want)
	}
}

// A delete guard runs in the delete's transaction, reading through it, on
// the typed store and on a raw one (the approval executor's), and its
// refusal leaves the resource and records no Approval.
func TestSetDeleteGuard(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	insts := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance)
	inst, err := insts.Create(ctx, resource.ProviderInstance{Metadata: resource.Metadata{Name: "files"},
		Spec: resource.ProviderInstanceSpec{CapabilityID: "files", ProviderID: "files", Settings: json.RawMessage(`{"every":"5m"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	inUse := true
	guard := func(ctx context.Context, q graph.Queryer, id string, spec json.RawMessage) error {
		var n int
		// Through q: a read through db would wait for ever on SQLite's one
		// connection.
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM resources WHERE id = ?`, id).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("the guard's read: %d, %v", n, err)
		}
		seen = append(seen, string(spec))
		if inUse {
			return fmt.Errorf("%w: in use", store.ErrInUse)
		}
		return nil
	}

	raw := sqlite.NewStore[json.RawMessage, json.RawMessage](db, resource.KindProviderInstance).SetDeleteGuard(guard)
	for name, del := range map[string]func() error{
		"typed": func() error {
			return insts.SetDeleteGuard(guard).Delete(storetest.Approved(ctx, resource.KindProviderInstance, inst.Metadata.ID, false), inst.Metadata.ID, false)
		},
		"raw": func() error {
			return raw.Delete(storetest.Approved(ctx, resource.KindProviderInstance, inst.Metadata.ID, false), inst.Metadata.ID, false)
		},
	} {
		if err := del(); !errors.Is(err, store.ErrInUse) {
			t.Fatalf("%s: Delete = %v, want ErrInUse", name, err)
		}
	}
	if _, err := insts.Get(ctx, inst.Metadata.ID); err != nil {
		t.Fatalf("refused delete removed it: %v", err)
	}
	var approvals int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resources WHERE kind = 'Approval'`).Scan(&approvals); err != nil || approvals != 0 {
		t.Fatalf("approvals recorded by refused deletes = %d, %v", approvals, err)
	}
	if len(seen) != 2 || seen[0] != seen[1] {
		t.Fatalf("specs the guard saw = %q", seen)
	}
	var spec resource.ProviderInstanceSpec
	if err := json.Unmarshal([]byte(seen[0]), &spec); err != nil || spec.ProviderID != "files" || string(spec.Settings) != `{"every":"5m"}` {
		t.Fatalf("the guard's spec = %s (%v)", seen[0], err)
	}

	inUse = false
	if err := raw.Delete(storetest.Approved(ctx, resource.KindProviderInstance, inst.Metadata.ID, false), inst.Metadata.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := insts.Get(ctx, inst.Metadata.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("after the delete: %v", err)
	}
}
