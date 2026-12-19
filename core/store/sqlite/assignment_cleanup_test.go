package sqlite_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Bug #549: the role assignments at a scope a delete removes, directly or
// through a cascade, go with it, in the delete's transaction: audited,
// listed in its Approval, each with its event. A pinned blast radius
// doesn't include them. The startup sweep removes those an earlier delete
// left behind.
func TestDelete_RemovesAssignmentsAtRemovedScopes(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	bus := &recordingBus{}
	under := func(k resource.Kind, id string) []resource.OwnerRef { return []resource.OwnerRef{{Kind: k, ID: id}} }

	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).SetBus(bus)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).SetBus(bus)
	secrets := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetBus(bus)
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)

	project := func(name string) resource.Project {
		t.Helper()
		p, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	secret := func(name, projectID string) resource.Secret {
		t.Helper()
		s, err := secrets.Create(ctx, resource.Secret{Metadata: resource.Metadata{Name: name, OwnerRefs: under(resource.KindProject, projectID)}, Spec: resource.SecretSpec{Path: name}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	assign := func(pt resource.PrincipalType, who string, at resource.Scope) string {
		t.Helper()
		a, err := assignments.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: who},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: pt, ID: who}, RoleDefinitionID: "role", Scope: at}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Metadata.ID
	}
	approve := func(target resource.Scope, cascade bool, radius ...resource.Scope) context.Context {
		in := intent(target, cascade)
		in.ExpectedRadius = radius
		return store.WithApproval(audit.WithActor(ctx, "alice"), in)
	}
	exists := func(id string) bool {
		t.Helper()
		ok, err := sqlite.ResourceExists(ctx, db, resource.KindRoleAssignment, id)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	inRadius := func(target string) map[string]bool {
		t.Helper()
		all, err := approvals.List(ctx, store.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range all {
			if a.Spec.Action.Target.ID == target {
				out := map[string]bool{}
				for _, r := range a.Status.BlastRadius {
					out[r.ID] = true
				}
				return out
			}
		}
		t.Fatalf("no Approval for %s", target)
		return nil
	}

	// A workload principal held by a Deployment outside what's deleted:
	// its "has-access-to" edge to the deleted Secret goes too.
	other := project("other")
	otherEnv, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev", OwnerRefs: under(resource.KindProject, other.Metadata.ID)}})
	if err != nil {
		t.Fatal(err)
	}
	comp, err := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).Create(ctx,
		resource.Component{Metadata: resource.Metadata{Name: "api"}, Spec: resource.ComponentSpec{Image: "nginx"}})
	if err != nil {
		t.Fatal(err)
	}
	const principal = "0190d1c0-0000-7000-8000-0000000000bb"
	dep, err := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).Create(ctx, resource.Deployment{
		Metadata: resource.Metadata{Name: "api", OwnerRefs: under(resource.KindEnvironment, otherEnv.Metadata.ID)},
		Spec:     resource.DeploymentSpec{Component: comp.Metadata.ID, Identity: &resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}},
		Status:   resource.DeploymentStatus{Identity: &resource.DeploymentIdentityStatus{PrincipalID: principal}},
	})
	if err != nil {
		t.Fatal(err)
	}
	accessEdges := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM edges WHERE edge_type = 'has-access-to' AND from_id = ?`, dep.Metadata.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Direct: a Secret deleted on its own.
	p := project("p")
	alone := secret("alone", p.Metadata.ID)
	aloneRef := resource.Scope{Kind: resource.KindSecret, ID: alone.Metadata.ID}
	atAlone := assign(resource.PrincipalPerson, "ana", aloneRef)
	if err := secrets.Delete(approve(aloneRef, false), alone.Metadata.ID, false); err != nil {
		t.Fatal(err)
	}
	if exists(atAlone) {
		t.Error("the assignment at the deleted Secret is still there")
	}
	if r := inRadius(alone.Metadata.ID); !r[atAlone] || len(r) != 2 {
		t.Errorf("direct delete's blast radius = %v, want the Secret and %s", r, atAlone)
	}

	// Cascade: the Project, its Environment and Secret, with a radius
	// pinned before the assignments were made.
	env, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev", OwnerRefs: under(resource.KindProject, p.Metadata.ID)}})
	if err != nil {
		t.Fatal(err)
	}
	s := secret("db", p.Metadata.ID)
	pRef := resource.Scope{Kind: resource.KindProject, ID: p.Metadata.ID}
	sRef := resource.Scope{Kind: resource.KindSecret, ID: s.Metadata.ID}
	pinned := []resource.Scope{pRef, {Kind: resource.KindEnvironment, ID: env.Metadata.ID}, sRef}
	gone := []string{
		assign(resource.PrincipalPerson, "bob", pRef),
		assign(resource.PrincipalPerson, "carol", resource.Scope{Kind: resource.KindEnvironment, ID: env.Metadata.ID}),
		assign(resource.PrincipalPerson, "dave", sRef),
		assign(resource.PrincipalWorkload, principal, sRef),
	}
	kept := []string{
		assign(resource.PrincipalPerson, "erin", resource.RootScope),
		assign(resource.PrincipalPerson, "frank", resource.Scope{Kind: resource.KindProject, ID: other.Metadata.ID}),
		assign(resource.PrincipalWorkload, principal, resource.Scope{Kind: resource.KindProject, ID: other.Metadata.ID}),
	}
	if n := accessEdges(); n != 2 {
		t.Fatalf("access edges before: %d, want 2", n)
	}
	auditedBefore := countAudited(t, db)
	if err := projects.Delete(approve(pRef, true, pinned...), p.Metadata.ID, true); err != nil {
		t.Fatalf("cascade delete with a radius pinned before the assignments: %v", err)
	}
	radius := inRadius(p.Metadata.ID)
	for _, id := range gone {
		if exists(id) {
			t.Errorf("assignment %s at a removed scope is still there", id)
		}
		if !radius[id] {
			t.Errorf("assignment %s isn't in the Approval's blast radius", id)
		}
	}
	for _, id := range kept {
		if !exists(id) {
			t.Errorf("assignment %s at a scope that's still there was removed", id)
		}
	}
	if len(radius) != len(pinned)+len(gone) {
		t.Errorf("blast radius has %d rows, want %d", len(radius), len(pinned)+len(gone))
	}
	if n := countAudited(t, db) - auditedBefore; n != len(gone) {
		t.Errorf("audited assignment removals by alice: %d, want %d", n, len(gone))
	}
	if n := accessEdges(); n != 1 {
		t.Errorf("access edges after: %d, want 1 (the other Project)", n)
	}
	deletedEvents := map[string]bool{}
	for _, e := range bus.snapshot() {
		if e.Type == event.EventDeleted && e.Kind == resource.KindRoleAssignment {
			deletedEvents[e.ID] = true
		}
	}
	for _, id := range append(gone, atAlone) {
		if !deletedEvents[id] {
			t.Errorf("no Deleted event for assignment %s", id)
		}
	}
}

// countAudited counts alice's RoleAssignment removals in the audit log.
func countAudited(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'RoleAssignment' AND after IS NULL AND actor = 'alice'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The startup sweep removes the assignments whose scope is already gone,
// under one Approval decided by policy, and is a no-op after that.
func TestSweepAssignmentsAtMissingScopes(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "serendipd")
	db := openMigrated(t)
	bus := &recordingBus{}
	p, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	assign := func(at resource.Scope) string {
		t.Helper()
		a, err := assignments.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "a"},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "ana"}, RoleDefinitionID: "role", Scope: at}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Metadata.ID
	}
	orphan := assign(resource.Scope{Kind: resource.KindProject, ID: "0190d1c0-0000-7000-8000-00000000dead"})
	// Same ID, another kind: the scope's kind counts too.
	wrongKind := assign(resource.Scope{Kind: resource.KindEnvironment, ID: p.Metadata.ID})
	assign(resource.Scope{Kind: resource.KindProject, ID: p.Metadata.ID})
	assign(resource.RootScope)

	n, err := sqlite.SweepAssignmentsAtMissingScopes(ctx, db, bus)
	if err != nil || n != 2 {
		t.Fatalf("sweep = %d, %v; want 2", n, err)
	}
	left, err := assignments.List(ctx, store.ListOptions{})
	if err != nil || len(left) != 2 {
		t.Fatalf("assignments left: %d, %v; want 2", len(left), err)
	}
	for _, a := range left {
		if a.Metadata.ID == orphan || a.Metadata.ID == wrongKind {
			t.Errorf("assignment %s at a missing scope is still there", a.Metadata.ID)
		}
	}
	all, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).List(ctx, store.ListOptions{})
	if err != nil || len(all) != 1 {
		t.Fatalf("approvals: %d, %v; want 1", len(all), err)
	}
	if a := all[0]; a.Status.Phase != resource.ApprovalExecuted || a.Status.Decision == nil || !a.Status.Decision.ByPolicy || len(a.Status.BlastRadius) != 2 {
		t.Errorf("sweep's Approval = %+v", a.Status)
	}
	var audited int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'RoleAssignment' AND after IS NULL AND actor = 'serendipd' AND policy_decision LIKE 'approved: % by policy%'`).Scan(&audited); err != nil || audited != 2 {
		t.Errorf("audited removals: %d, %v; want 2", audited, err)
	}
	if got := len(bus.snapshot()); got != 3 {
		t.Errorf("events: %d, want 2 Deleted and the Approval's", got)
	}

	if n, err := sqlite.SweepAssignmentsAtMissingScopes(ctx, db, bus); err != nil || n != 0 {
		t.Fatalf("second sweep = %d, %v; want 0", n, err)
	}
	if all, _ := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).List(ctx, store.ListOptions{}); len(all) != 1 {
		t.Errorf("approvals after a second sweep: %d, want 1", len(all))
	}
}
