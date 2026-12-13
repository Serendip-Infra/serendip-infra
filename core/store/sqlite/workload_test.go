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
