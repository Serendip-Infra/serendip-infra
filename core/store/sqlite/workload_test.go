package sqlite_test

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 036: the workload principal lookups, the access edges a role
// assignment write keeps, and the clean-up that removes every assignment
// to a principal that's gone.
func TestWorkloadPrincipals(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	under := func(k resource.Kind, id string) []resource.OwnerRef { return []resource.OwnerRef{{Kind: k, ID: id}} }

	proj, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	env, err := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).Create(ctx,
		resource.Environment{Metadata: resource.Metadata{Name: "dev", OwnerRefs: under(resource.KindProject, proj.Metadata.ID)}})
	if err != nil {
		t.Fatal(err)
	}
	comp, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).Create(ctx,
		resource.Component{Metadata: resource.Metadata{Name: "api"}, Spec: resource.ComponentSpec{Image: "nginx"}})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).Create(ctx,
		resource.Secret{Metadata: resource.Metadata{Name: "db", OwnerRefs: under(resource.KindProject, proj.Metadata.ID)}, Spec: resource.SecretSpec{Path: "db"}})
	if err != nil {
		t.Fatal(err)
	}
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	const principal = "0190d1c0-0000-7000-8000-0000000000aa"
	dep, err := deps.Create(ctx, resource.Deployment{
		Metadata: resource.Metadata{Name: "api", OwnerRefs: under(resource.KindEnvironment, env.Metadata.ID)},
		Spec:     resource.DeploymentSpec{Component: comp.Metadata.ID, Identity: &resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}},
		Status:   resource.DeploymentStatus{Identity: &resource.DeploymentIdentityStatus{PrincipalID: principal}},
	})
	if err != nil {
		t.Fatal(err)
	}

	wp, err := sqlite.LookupWorkload(ctx, db, principal)
	if err != nil {
		t.Fatal(err)
	}
	if wp.DeploymentID != dep.Metadata.ID || wp.ComponentName != "api" || wp.EnvironmentName != "dev" || wp.ProjectID != proj.Metadata.ID || !wp.IdentityOn {
		t.Fatalf("LookupWorkload = %+v", wp)
	}
	if _, err := sqlite.LookupWorkload(ctx, db, "nobody"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("LookupWorkload(nobody) = %v, want ErrNotFound", err)
	}
	if list, err := sqlite.ListWorkloadPrincipals(ctx, db); err != nil || len(list) != 1 {
		t.Fatalf("ListWorkloadPrincipals = %v, %v", list, err)
	}

	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	assign := func(pt resource.PrincipalType, id string, at resource.Scope) {
		t.Helper()
		if _, err := assignments.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "a"},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: pt, ID: id}, RoleDefinitionID: "role", Scope: at}}); err != nil {
			t.Fatal(err)
		}
	}
	edges := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM edges WHERE edge_type = 'has-access-to' AND from_id = ?`, dep.Metadata.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	assign(resource.PrincipalWorkload, principal, resource.Scope{Kind: resource.KindSecret, ID: secret.Metadata.ID})
	assign(resource.PrincipalWorkload, principal, resource.RootScope) // "/" has no node
	assign(resource.PrincipalPerson, "ana", resource.Scope{Kind: resource.KindSecret, ID: secret.Metadata.ID})
	if n := edges(); n != 1 {
		t.Fatalf("access edges: %d, want 1", n)
	}

	// Another principal's clean-up removes nothing and records nothing.
	if n, err := sqlite.DeleteAssignmentsToPrincipal(ctx, db, nil, resource.PrincipalWorkload, "nobody", "test"); err != nil || n != 0 {
		t.Fatalf("DeleteAssignmentsToPrincipal(nobody) = %d, %v", n, err)
	}
	var approvals int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resources WHERE kind = 'Approval'`).Scan(&approvals); err != nil || approvals != 0 {
		t.Fatalf("approvals: %d, %v; want none", approvals, err)
	}

	n, err := sqlite.DeleteAssignmentsToPrincipal(ctx, db, nil, resource.PrincipalWorkload, principal, "test")
	if err != nil || n != 2 {
		t.Fatalf("DeleteAssignmentsToPrincipal = %d, %v; want 2", n, err)
	}
	if n := edges(); n != 0 {
		t.Fatalf("access edges after clean-up: %d", n)
	}
	left, err := assignments.List(ctx, store.ListOptions{})
	if err != nil || len(left) != 1 || left[0].Spec.Principal.ID != "ana" {
		t.Fatalf("assignments left: %v, %v; want only ana's", left, err)
	}
	var audited int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'RoleAssignment' AND after IS NULL AND policy_decision LIKE 'approved: % by policy%'`).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("audited removals: %d, %v; want 2", audited, err)
	}
}

// A deleted Deployment's Approval records the workload principal its
// status held, directly and through a cascade, so the clean-up can remove
// the identity once the record is gone (spec 036 plan decision 8).
func TestDelete_RecordsTheHeldPrincipal(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	under := func(k resource.Kind, id string) []resource.OwnerRef { return []resource.OwnerRef{{Kind: k, ID: id}} }
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	env, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	comp, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).Create(ctx,
		resource.Component{Metadata: resource.Metadata{Name: "api"}, Spec: resource.ComponentSpec{Image: "nginx"}})
	if err != nil {
		t.Fatal(err)
	}
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	deploy := func(name, principal string) resource.Deployment {
		t.Helper()
		d := resource.Deployment{Metadata: resource.Metadata{Name: name, OwnerRefs: under(resource.KindEnvironment, env.Metadata.ID)},
			Spec: resource.DeploymentSpec{Component: comp.Metadata.ID}}
		if principal != "" {
			d.Spec.Identity = &resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}
			d.Status.Identity = &resource.DeploymentIdentityStatus{PrincipalID: principal}
		}
		got, err := deps.Create(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)
	radius := func() map[string]resource.ApprovalRef {
		t.Helper()
		all, err := approvals.List(ctx, store.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]resource.ApprovalRef{}
		for _, a := range all {
			for _, r := range a.Status.BlastRadius {
				out[r.ID] = r
			}
		}
		return out
	}
	approve := func(target resource.Scope, cascade bool) context.Context {
		return store.WithApproval(ctx, store.ApprovalIntent{Approval: resource.Approval{
			Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: target, Cascade: cascade}},
			Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, RequestedBy: resource.ApprovalActor{Actor: "alice"},
				Decision: &resource.ApprovalDecision{ByPolicy: true, Evidence: "allow: Owner"}},
		}})
	}

	direct := deploy("direct", "0190d1c0-0000-7000-8000-0000000000a1")
	if err := deps.Delete(approve(resource.Scope{Kind: resource.KindDeployment, ID: direct.Metadata.ID}, false), direct.Metadata.ID, false); err != nil {
		t.Fatal(err)
	}
	cascaded := deploy("cascaded", "0190d1c0-0000-7000-8000-0000000000a2")
	plain := deploy("plain", "")
	if err := envs.Delete(approve(resource.Scope{Kind: resource.KindEnvironment, ID: env.Metadata.ID}, true), env.Metadata.ID, true); err != nil {
		t.Fatal(err)
	}
	got := radius()
	for id, want := range map[string]string{
		direct.Metadata.ID:   "0190d1c0-0000-7000-8000-0000000000a1",
		cascaded.Metadata.ID: "0190d1c0-0000-7000-8000-0000000000a2",
		plain.Metadata.ID:    "",
		env.Metadata.ID:      "",
	} {
		if r, ok := got[id]; !ok || r.PrincipalID != want {
			t.Errorf("blast radius ref %s = %+v (found %v), want principal %q", id, r, ok, want)
		}
	}
}
