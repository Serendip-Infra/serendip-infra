package policy_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// world is a store with an ownership tree and an engine over it:
//
//	/ ── org ── projA ── prod ── app ── web
//	                   └ dev  ── devapp
//	       └─── projB ── appB
//	   secret (owned by app)
type world struct {
	t       testing.TB
	ctx     context.Context
	engine  *policy.Engine
	assign  *sqlite.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	defs    *sqlite.Store[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus]
	bus     event.Bus
	db      *sql.DB
	counter int
}

var (
	org    = resource.Scope{Kind: resource.KindOrganization, ID: "org"}
	projA  = resource.Scope{Kind: resource.KindProject, ID: "projA"}
	projB  = resource.Scope{Kind: resource.KindProject, ID: "projB"}
	prod   = resource.Scope{Kind: resource.KindEnvironment, ID: "prod"}
	dev    = resource.Scope{Kind: resource.KindEnvironment, ID: "dev"}
	app    = resource.Scope{Kind: resource.KindApplication, ID: "app"}
	devapp = resource.Scope{Kind: resource.KindApplication, ID: "devapp"}
	appB   = resource.Scope{Kind: resource.KindApplication, ID: "appB"}
	web    = resource.Scope{Kind: resource.KindComponent, ID: "web"}
	secret = resource.Scope{Kind: resource.KindSecret, ID: "db-password"}

	alice = policy.Principal{Type: resource.PrincipalPerson, ID: "sub-alice"}
	bob   = policy.Principal{Type: resource.PrincipalPerson, ID: "sub-bob"}
	carol = policy.Principal{Type: resource.PrincipalPerson, ID: "sub-carol"}
)

func newWorld(t testing.TB) *world {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	for child, owner := range map[resource.Scope]resource.Scope{
		projA: org, projB: org, prod: projA, dev: projA, app: prod, devapp: dev, appB: projB, web: app, secret: app,
	} {
		if err := graph.SyncEdges(ctx, db, graph.ResourceRef{Kind: child.Kind, ID: child.ID},
			[]resource.OwnerRef{{Kind: owner.Kind, ID: owner.ID}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	bus := event.NewInProcessBus()
	w := &world{t: t, ctx: ctx, bus: bus, db: db,
		assign: sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus),
		defs:   sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](db, resource.KindRoleDefinition).SetBus(bus),
	}
	g := graph.NewSQLiteGraph(db)
	w.engine = policy.NewEngine(w.assign, w.defs, g.Owners)
	stop := w.engine.Watch(bus)
	t.Cleanup(stop)
	return w
}

func (w *world) grant(p policy.Principal, roleID string, at resource.Scope, delegation *resource.Delegation) string {
	w.t.Helper()
	w.counter++
	pt, id := p.Type, p.ID
	created, err := w.assign.Create(w.ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: fmt.Sprintf("ra-%d", w.counter)},
		Spec:     resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: pt, ID: id}, RoleDefinitionID: roleID, Scope: at, Delegation: delegation},
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return created.Metadata.ID
}

func (w *world) grantGroup(group, roleID string, at resource.Scope) {
	w.t.Helper()
	w.grant(policy.Principal{Type: resource.PrincipalGroup, ID: group}, roleID, at, nil)
}

func (w *world) customRole(spec resource.RoleDefinitionSpec) string {
	w.t.Helper()
	created, err := w.defs.Create(w.ctx, resource.RoleDefinition{Metadata: resource.Metadata{Name: spec.RoleName}, Spec: spec})
	if err != nil {
		w.t.Fatal(err)
	}
	return created.Metadata.ID
}

func (w *world) allowed(p policy.Principal, action string, data bool, at resource.Scope) bool {
	w.t.Helper()
	d, err := w.engine.Decide(w.ctx, p, policy.Action{Name: action, Data: data}, at)
	if err != nil {
		w.t.Fatal(err)
	}
	return d.Effect == policy.Allow
}

type check struct {
	who    policy.Principal
	action string
	data   bool
	at     resource.Scope
	want   bool
}

func (w *world) expect(checks ...check) {
	w.t.Helper()
	for _, c := range checks {
		if got := w.allowed(c.who, c.action, c.data, c.at); got != c.want {
			w.t.Errorf("%s %s (data=%v) at %s: allowed=%v, want %v", c.who.ID, c.action, c.data, c.at, got, c.want)
		}
	}
}

func TestReaderOnAProject(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ReaderRoleID, projA, nil)
	w.expect(
		check{alice, "serendip/components/read", false, web, true},
		check{alice, "serendip/applications/read", false, app, true},
		check{alice, "serendip/secrets/read", false, secret, true},
		check{alice, "serendip/secrets/value/read", true, secret, false},
		check{alice, "serendip/components/write", false, web, false},
		check{alice, "serendip/components/delete", false, web, false},
		check{alice, "serendip/applications/read", false, appB, false},
		check{alice, "serendip/applications/read", false, resource.RootScope, false},
		check{bob, "serendip/components/read", false, web, false},
	)
}

func TestContributorOnAnEnvironment(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ContributorRoleID, prod, nil)
	w.expect(
		check{alice, "serendip/components/delete", false, web, true},
		check{alice, "serendip/components/write", false, web, true},
		check{alice, "serendip/applications/delete", false, devapp, false},
		check{alice, policy.ActionRoleAssignmentsWrite, false, prod, false},
		check{alice, policy.ActionRoleAssignmentsDelete, false, web, false},
	)
}

// Spec 024 decision 9: the alerting actions. A Contributor does everything
// but grant a private destination; a Reader only reads.
func TestAlertingActionsByRole(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ContributorRoleID, projA, nil)
	w.grant(bob, policy.ReaderRoleID, projA, nil)
	w.grant(carol, policy.OwnerRoleID, projA, nil)
	w.expect(
		check{alice, "serendip/alertrules/write", false, web, true},
		check{alice, policy.ActionAlertRuleSilence, false, web, true},
		check{alice, policy.ActionAlertAcknowledge, false, web, true},
		check{alice, policy.ActionChannelTest, false, projA, true},
		check{alice, policy.ActionAllowPrivateDestination, false, projA, false},
		check{carol, policy.ActionAllowPrivateDestination, false, projA, true},
		check{carol, policy.ActionAllowPrivateDestination, false, resource.RootScope, false},
		check{bob, "serendip/alertrules/read", false, web, true},
		check{bob, "serendip/alerts/read", false, web, true},
		check{bob, "serendip/notificationchannels/read", false, projA, true},
		check{bob, "serendip/alertrules/write", false, web, false},
		check{bob, policy.ActionAlertAcknowledge, false, web, false},
		check{bob, policy.ActionAllowPrivateDestination, false, projA, false},
	)
}

func TestDataPlaneNeedsASecretsRole(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	w.expect(
		check{alice, "serendip/secrets/delete", false, secret, true},
		check{alice, "serendip/secrets/value/read", true, secret, false},
		check{alice, "serendip/secrets/value/write", true, secret, false},
	)
	w.grant(bob, policy.SecretsUserRoleID, secret, nil)
	w.expect(
		check{bob, "serendip/secrets/value/read", true, secret, true},
		check{bob, "serendip/secrets/read", false, secret, true},
		check{bob, "serendip/secrets/value/write", true, secret, false},
		check{bob, "serendip/secrets/delete", false, secret, false},
	)
	w.grant(alice, policy.SecretsOfficerRoleID, app, nil)
	w.expect(
		check{alice, "serendip/secrets/value/read", true, secret, true},
		check{alice, "serendip/secrets/value/write", true, secret, true},
	)
}

func TestInheritanceIsAdditive(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ContributorRoleID, projA, nil)
	w.grant(alice, policy.ReaderRoleID, app, nil)
	// A lower Reader never removes the inherited Contributor.
	w.expect(check{alice, "serendip/components/delete", false, web, true})
}

func TestNotActionsSubtractOnlyWithinTheirRole(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ContributorRoleID, projA, nil)
	w.expect(check{alice, policy.ActionRoleAssignmentsWrite, false, projA, false})
	w.grant(alice, policy.RBACAdministratorRoleID, projA, nil)
	// Contributor's notActions don't deny what another role grants.
	w.expect(check{alice, policy.ActionRoleAssignmentsWrite, false, app, true})
}

func TestGroups(t *testing.T) {
	w := newWorld(t)
	w.grantGroup("platform", policy.ContributorRoleID, projA)
	member := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-carol", Groups: []string{"eng", "platform"}}
	outsider := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-dave", Groups: []string{"eng"}}
	w.expect(
		check{member, "serendip/components/write", false, web, true},
		check{outsider, "serendip/components/write", false, web, false},
	)
	// A person whose ID happens to equal the group name isn't a member.
	impostor := policy.Principal{Type: resource.PrincipalPerson, ID: "platform"}
	w.expect(check{impostor, "serendip/components/write", false, web, false})
}

func TestCustomRoleWildcards(t *testing.T) {
	w := newWorld(t)
	roleID := w.customRole(resource.RoleDefinitionSpec{
		RoleName:         "Component operator",
		Permissions:      []resource.Permission{{Actions: []string{"serendip/components/*"}, NotActions: []string{"serendip/components/delete"}}},
		AssignableScopes: []resource.Scope{projA},
	})
	w.grant(alice, roleID, app, nil)
	w.expect(
		check{alice, "serendip/components/write", false, web, true},
		check{alice, "SERENDIP/Components/Read", false, web, true},
		check{alice, "serendip/components/delete", false, web, false},
		check{alice, "serendip/applications/write", false, app, false},
	)
}

func TestEvidenceIsTheNearestGrant(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	nearest := w.grant(alice, policy.ReaderRoleID, app, nil)
	d, err := w.engine.Decide(w.ctx, alice, policy.Action{Name: "serendip/components/read"}, web)
	if err != nil || d.Effect != policy.Allow || d.Evidence.AssignmentID != nearest || d.Evidence.RoleName != "Reader" {
		t.Fatalf("decision = %+v, %v; want Reader at the application", d, err)
	}
	if got := d.String(); got != fmt.Sprintf("allow: Reader (%s) at Application/app", nearest) {
		t.Errorf("String() = %q", got)
	}
	denied := policy.Decision{Effect: policy.Deny}
	if got := denied.Describe(policy.Action{Name: "serendip/components/delete"}, web); got != "deny: missing serendip/components/delete at Component/web" {
		t.Errorf("Describe() = %q", got)
	}
}

func TestDanglingAssignmentGrantsNothing(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, "no-such-role", resource.RootScope, nil)
	w.expect(check{alice, "serendip/components/read", false, web, false})
}

func TestNewAssignmentsTakeEffectImmediately(t *testing.T) {
	w := newWorld(t)
	w.expect(check{alice, "serendip/components/read", false, web, false})
	id := w.grant(alice, policy.ReaderRoleID, web, nil)
	w.expect(check{alice, "serendip/components/read", false, web, true})
	if err := w.assign.Delete(storetest.Approved(w.ctx, resource.KindRoleAssignment, id, false), id, false); err != nil {
		t.Fatal(err)
	}
	w.expect(check{alice, "serendip/components/read", false, web, false})
}

func TestConstrainedDelegation(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.RBACAdministratorRoleID, projA, &resource.Delegation{
		RoleDefinitionIDs: []string{policy.ReaderRoleID, policy.ContributorRoleID},
		PrincipalTypes:    []resource.PrincipalType{resource.PrincipalPerson},
	})
	assign := func(caller policy.Principal, to resource.PrincipalRef, role string, at resource.Scope) error {
		return w.engine.CheckAssign(w.ctx, caller, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: role, Scope: at})
	}
	bobRef := resource.PrincipalRef{Type: resource.PrincipalPerson, ID: bob.ID}
	aliceRef := resource.PrincipalRef{Type: resource.PrincipalPerson, ID: alice.ID}
	cases := []struct {
		name string
		err  error
	}{
		{"Reader for another person", assign(alice, bobRef, policy.ReaderRoleID, app)},
		{"Owner is not on the list", assign(alice, bobRef, policy.OwnerRoleID, app)},
		{"a group is not on the list", assign(alice, resource.PrincipalRef{Type: resource.PrincipalGroup, ID: "eng"}, policy.ReaderRoleID, app)},
		{"assigning to herself", assign(alice, aliceRef, policy.ContributorRoleID, app)},
		{"outside her scope", assign(alice, bobRef, policy.ReaderRoleID, appB)},
	}
	want := []bool{true, false, false, false, false}
	for i, c := range cases {
		if ok := c.err == nil; ok != want[i] {
			t.Errorf("%s: err = %v, want ok=%v", c.name, c.err, want[i])
		}
		if c.err != nil && !errors.Is(c.err, policy.ErrForbidden) {
			t.Errorf("%s: err %v doesn't wrap ErrForbidden", c.name, c.err)
		}
	}

	// An unconstrained Owner may assign anything, to anyone, including itself.
	w.grant(bob, policy.OwnerRoleID, resource.RootScope, nil)
	if err := assign(bob, bobRef, policy.OwnerRoleID, projB); err != nil {
		t.Errorf("unconstrained Owner: %v", err)
	}
}

func TestAssignableScopesAndUnknownRoles(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	custom := w.customRole(resource.RoleDefinitionSpec{
		RoleName: "App reader", Permissions: []resource.Permission{{Actions: []string{"*/read"}}}, AssignableScopes: []resource.Scope{app},
	})
	to := resource.PrincipalRef{Type: resource.PrincipalPerson, ID: bob.ID}
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: custom, Scope: web}); err != nil {
		t.Errorf("below an assignable scope: %v", err)
	}
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: custom, Scope: appB}); !errors.Is(err, policy.ErrNotAssignable) {
		t.Errorf("outside the assignable scopes: err = %v", err)
	}
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: "nope", Scope: web}); !errors.Is(err, policy.ErrUnknownRole) {
		t.Errorf("unknown role: err = %v", err)
	}
	w.grant(bob, custom, web, nil)
	if inUse, err := w.engine.RoleInUse(w.ctx, custom); err != nil || !inUse {
		t.Errorf("RoleInUse = %v, %v; want true", inUse, err)
	}
}

func TestLastOwnerAtRoot(t *testing.T) {
	w := newWorld(t)
	first := w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	if err := w.engine.CheckUnassign(w.ctx, alice, first); !errors.Is(err, policy.ErrLastOwner) {
		t.Fatalf("removing the only Owner: err = %v, want ErrLastOwner", err)
	}
	second := w.grant(bob, policy.OwnerRoleID, resource.RootScope, nil)
	if err := w.engine.CheckUnassign(w.ctx, alice, second); err != nil {
		t.Errorf("removing one of two Owners: %v", err)
	}
	// An Owner assignment below "/" is never the protected one.
	lower := w.grant(bob, policy.OwnerRoleID, projA, nil)
	if last, err := w.engine.IsLastRootOwner(w.ctx, lower); err != nil || last {
		t.Errorf("an Owner at a project counted as the last root Owner (%v, %v)", last, err)
	}
	// Someone without permission learns they lack it, not that it's the
	// last Owner.
	carol := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-carol"}
	only := newWorld(t)
	id := only.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	if err := only.engine.CheckUnassign(only.ctx, carol, id); err == nil || errors.Is(err, policy.ErrLastOwner) {
		t.Errorf("unauthorised removal: err = %v, want a missing-permission error", err)
	}
}

func TestDelegateCantGrantToTheirOwnGroup(t *testing.T) {
	w := newWorld(t)
	delegate := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-erin", Groups: []string{"ops"}}
	w.grant(delegate, policy.RBACAdministratorRoleID, projA, &resource.Delegation{
		RoleDefinitionIDs: []string{policy.ContributorRoleID},
		PrincipalTypes:    []resource.PrincipalType{resource.PrincipalGroup},
	})
	own := resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalGroup, ID: "ops"}, RoleDefinitionID: policy.ContributorRoleID, Scope: app}
	if err := w.engine.CheckAssign(w.ctx, delegate, own); !errors.Is(err, policy.ErrForbidden) {
		t.Errorf("granting to her own group: err = %v, want ErrForbidden", err)
	}
	other := own
	other.Principal.ID = "qa"
	if err := w.engine.CheckAssign(w.ctx, delegate, other); err != nil {
		t.Errorf("granting to another group: %v", err)
	}
}

func TestRunPicksUpOutOfBandChanges(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "oob.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	// No bus: like the break-glass command writing from another process.
	assign := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	defs := sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](db, resource.KindRoleDefinition)
	engine := policy.NewEngine(assign, defs, graph.NewSQLiteGraph(db).Owners)
	read := policy.Action{Name: "serendip/components/read"}
	if d, _ := engine.Decide(ctx, alice, read, web); d.Effect != policy.Deny {
		t.Fatal("allowed before any assignment")
	}
	if _, err := assign.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "oob"},
		Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: alice.ID}, RoleDefinitionID: policy.ReaderRoleID, Scope: resource.RootScope}}); err != nil {
		t.Fatal(err)
	}
	go engine.Run(ctx, time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := engine.Decide(ctx, alice, read, web); d.Effect == policy.Allow {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("an assignment written without an event was never picked up")
}

func TestBuiltInRolesAreValid(t *testing.T) {
	for id, r := range policy.BuiltInRoles() {
		if err := resource.ValidateRoleDefinition(r, false); err != nil {
			t.Errorf("built-in %s (%s): %v", r.RoleName, id, err)
		}
	}
	if len(policy.BuiltInRoles()) != 15 {
		t.Errorf("%d built-in roles, want 15", len(policy.BuiltInRoles()))
	}
}

// Logs are their own action (spec 020 plan decision 9): the read-only and
// access-management roles don't get them, Log Reader adds them, and the
// roles that change things keep them. Traces (spec 025) go with logs.
// Stored metrics (spec 023) are an ordinary read.
func TestLogsAreTheirOwnRead(t *testing.T) {
	roles := policy.BuiltInRoles()
	want := map[string]map[string]bool{
		policy.ReaderRoleID:                  {policy.ActionComponentTracesRead: false, policy.ActionComponentLogsRead: false, policy.ActionComponentRuntimeRead: true, policy.ActionPlatformRead: true, policy.ActionObservabilityRead: true, "serendip/deployments/read": true},
		policy.LogReaderRoleID:               {policy.ActionComponentTracesRead: true, policy.ActionComponentLogsRead: true, policy.ActionComponentRuntimeRead: true, policy.ActionPlatformRead: true, policy.ActionObservabilityRead: true, "serendip/deployments/write": false},
		policy.UserAccessAdministratorRoleID: {policy.ActionComponentTracesRead: false, policy.ActionComponentLogsRead: false, policy.ActionComponentRuntimeRead: true, policy.ActionObservabilityRead: true},
		policy.RBACAdministratorRoleID:       {policy.ActionComponentTracesRead: false, policy.ActionComponentLogsRead: false, policy.ActionObservabilityRead: true},
		policy.ContributorRoleID:             {policy.ActionComponentTracesRead: true, policy.ActionComponentLogsRead: true, "serendip/deployments/write": true, "serendip/deployments/delete": true, policy.ActionObservabilityRead: true},
		policy.OwnerRoleID:                   {policy.ActionComponentTracesRead: true, policy.ActionComponentLogsRead: true, policy.ActionObservabilityRead: true},
		policy.SecretsUserRoleID:             {policy.ActionComponentTracesRead: false, policy.ActionComponentLogsRead: false, policy.ActionObservabilityRead: false},
	}
	for id, actions := range want {
		for a, ok := range actions {
			if got := policy.Allows(roles[id].Permissions, policy.Action{Name: a}); got != ok {
				t.Errorf("%s: %s = %v, want %v", roles[id].RoleName, a, got, ok)
			}
		}
	}
}

// Incident Responder (spec 028 plan decision 9) is Reader plus working
// Incidents, as Microsoft Sentinel Responder: no deletes, no comment
// deletes, nothing else changed, no logs or traces.
func TestIncidentResponder(t *testing.T) {
	roles := policy.BuiltInRoles()
	for _, tt := range []struct {
		role   string
		action string
		want   bool
	}{
		{policy.BackupContributorRoleID, "serendip/recoverypoints/read", true},
		{policy.BackupContributorRoleID, "serendip/recoverypoints/write", true},
		{policy.BackupContributorRoleID, "serendip/recoverypoints/delete", false},
		{policy.BackupContributorRoleID, "serendip/backuppolicies/write", true},
		{policy.BackupContributorRoleID, "serendip/backuppolicies/delete", true},
		{policy.BackupContributorRoleID, "serendip/backupvaults/write", false},
		{policy.BackupContributorRoleID, "serendip/deployments/write", false},
		{policy.BackupContributorRoleID, policy.ActionComponentLogsRead, false},
		{policy.IncidentResponderRoleID, "serendip/incidents/read", true},
		{policy.IncidentResponderRoleID, policy.ActionIncidentsWrite, true},
		{policy.IncidentResponderRoleID, policy.ActionIncidentCommentsWrite, true},
		{policy.IncidentResponderRoleID, "serendip/incidents/delete", false},
		{policy.IncidentResponderRoleID, policy.ActionIncidentCommentsDelete, false},
		{policy.IncidentResponderRoleID, "serendip/components/read", true},
		{policy.IncidentResponderRoleID, "serendip/components/write", false},
		{policy.IncidentResponderRoleID, "serendip/alertrules/write", false},
		{policy.IncidentResponderRoleID, policy.ActionAlertAcknowledge, false},
		{policy.IncidentResponderRoleID, policy.ActionComponentLogsRead, false},
		{policy.IncidentResponderRoleID, policy.ActionComponentTracesRead, false},
		{policy.ReaderRoleID, "serendip/incidents/read", true},
		{policy.ReaderRoleID, policy.ActionIncidentCommentsWrite, false},
		{policy.ContributorRoleID, policy.ActionIncidentCommentsDelete, true},
		{policy.ContributorRoleID, "serendip/incidents/delete", true},
	} {
		if got := policy.Allows(roles[tt.role].Permissions, policy.Action{Name: tt.action}); got != tt.want {
			t.Errorf("%s: %s = %v, want %v", roles[tt.role].RoleName, tt.action, got, tt.want)
		}
	}
}

func TestLogReaderDecides(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ReaderRoleID, projA, nil)
	bob := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-bob"}
	w.grant(bob, policy.LogReaderRoleID, projA, nil)
	for _, tt := range []struct {
		who  policy.Principal
		a    string
		want policy.Effect
	}{
		{alice, policy.ActionComponentLogsRead, policy.Deny},
		{alice, policy.ActionComponentRuntimeRead, policy.Allow},
		{bob, policy.ActionComponentLogsRead, policy.Allow},
		{bob, "serendip/components/write", policy.Deny},
	} {
		d, err := w.engine.Decide(w.ctx, tt.who, policy.Action{Name: tt.a}, web)
		if err != nil || d.Effect != tt.want {
			t.Errorf("%s %s = %v, %v; want %v", tt.who.ID, tt.a, d.Effect, err, tt.want)
		}
	}
}

func BenchmarkDecide(b *testing.B) {
	w := newWorld(b)
	ctx := w.ctx
	for i := range 100 {
		p := policy.Principal{Type: resource.PrincipalPerson, ID: fmt.Sprintf("sub-%d", i)}
		w.grant(p, policy.ReaderRoleID, projB, nil)
	}
	w.grant(alice, policy.ContributorRoleID, projA, nil)
	a := policy.Action{Name: "serendip/components/write"}
	b.ReportAllocs()
	for b.Loop() {
		if d, err := w.engine.Decide(ctx, alice, a, web); err != nil || d.Effect != policy.Allow {
			b.Fatal(d, err)
		}
	}
}

// A constrained delegate who may grant a role that can itself assign roles
// must pass on a delegation no wider than their own, or they could mint an
// unconstrained administrator.
func TestDelegateCantMintAWiderAdministrator(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.RBACAdministratorRoleID, projA, &resource.Delegation{
		RoleDefinitionIDs: []string{policy.ReaderRoleID, policy.RBACAdministratorRoleID},
		PrincipalTypes:    []resource.PrincipalType{resource.PrincipalPerson},
	})
	to := resource.PrincipalRef{Type: resource.PrincipalPerson, ID: bob.ID}
	try := func(d *resource.Delegation) error {
		return w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: policy.RBACAdministratorRoleID, Scope: app, Delegation: d})
	}
	if err := try(nil); !errors.Is(err, policy.ErrForbidden) {
		t.Errorf("unconstrained administrator: err = %v, want ErrForbidden", err)
	}
	if err := try(&resource.Delegation{RoleDefinitionIDs: []string{policy.OwnerRoleID}, PrincipalTypes: []resource.PrincipalType{resource.PrincipalPerson}}); !errors.Is(err, policy.ErrForbidden) {
		t.Errorf("delegation wider than hers: err = %v, want ErrForbidden", err)
	}
	if err := try(&resource.Delegation{RoleDefinitionIDs: []string{policy.ReaderRoleID}, PrincipalTypes: []resource.PrincipalType{resource.PrincipalPerson}}); err != nil {
		t.Errorf("delegation within hers: %v", err)
	}
	// Roles that can't assign need no delegation.
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: to, RoleDefinitionID: policy.ReaderRoleID, Scope: app}); err != nil {
		t.Errorf("plain Reader: %v", err)
	}
}

// Ownership is cached, but a resource's change event drops its entry, so
// moving it takes effect on the next decision.
func TestOwnershipCacheFollowsMoves(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ReaderRoleID, projA, nil)
	read := "serendip/components/read"
	w.expect(check{alice, read, false, web, true}) // caches web > app > prod > projA
	move := func(child, owner resource.Scope) {
		t.Helper()
		if err := graph.SyncEdges(w.ctx, w.db, graph.ResourceRef{Kind: child.Kind, ID: child.ID}, []resource.OwnerRef{{Kind: owner.Kind, ID: owner.ID}}, nil); err != nil {
			t.Fatal(err)
		}
		w.bus.Publish(event.Event{Type: event.EventUpdated, Kind: child.Kind, ID: child.ID})
	}
	move(app, appB) // the application leaves projA for projB's tree
	w.expect(check{alice, read, false, web, false})
	move(app, prod)
	w.expect(check{alice, read, false, web, true})
}

// failingAssignments is a store whose listing always fails, as when the
// database is unavailable.
type failingAssignments struct {
	store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
}

func (failingAssignments) List(context.Context, store.ListOptions) ([]resource.RoleAssignment, error) {
	return nil, errors.New("database unavailable")
}

// When the index can't be loaded, every answer refuses: a decision is a
// Deny with the error, and the last-Owner check says "last" so nothing is
// removed on a guess.
func TestFailsClosedWhenTheIndexCantLoad(t *testing.T) {
	w := newWorld(t)
	engine := policy.NewEngine(failingAssignments{w.assign}, w.defs, graph.NewSQLiteGraph(w.db).Owners)
	d, err := engine.Decide(w.ctx, alice, policy.Action{Name: "serendip/components/read"}, web)
	if err == nil || d.Effect != policy.Deny {
		t.Errorf("Decide = %+v, %v; want Deny with an error", d, err)
	}
	if last, err := engine.IsLastRootOwner(w.ctx, "any"); err == nil || !last {
		t.Errorf("IsLastRootOwner = %v, %v; want true with an error", last, err)
	}
	if err := engine.CheckUnassign(w.ctx, alice, "any"); err == nil {
		t.Error("CheckUnassign succeeded without an index")
	}
}

// Node roles (spec 031 plan decisions 3, 4; criteria 23, 24).
func TestNodeRoles(t *testing.T) {
	w := newWorld(t)
	nodeA := resource.Scope{Kind: resource.KindNode, ID: "node-a"}
	nodeB := resource.Scope{Kind: resource.KindNode, ID: "node-b"}
	plan := resource.Scope{Kind: resource.KindTopologyPlan, ID: "plan-1"}
	agentA := policy.Principal{Type: resource.PrincipalNode, ID: "node-a"}
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	w.grant(bob, policy.ContributorRoleID, resource.RootScope, nil)
	w.grant(carol, policy.NodeOnboardingRoleID, resource.RootScope, nil)
	w.grant(agentA, policy.NodeAgentRoleID, nodeA, nil)
	dave := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-dave"}
	w.grant(dave, policy.ReaderRoleID, resource.RootScope, nil)

	var checks []check
	// Contributor can't change nodes, act on them, speak as their agent,
	// or write or apply plans; it reads them all.
	for _, a := range []string{policy.ActionNodesWrite, policy.ActionNodesDelete, policy.ActionNodeCordon, policy.ActionNodeUncordon,
		policy.ActionNodeDrain, policy.ActionNodeRemove, policy.ActionNodeRevokeCredential, policy.ActionNodeRejectJoin, "serendip/nodes/agent/heartbeat/action",
		policy.ActionTopologyPlansWrite, policy.ActionTopologyPlansDelete, policy.ActionTopologyPlanApply} {
		checks = append(checks, check{who: bob, action: a, at: nodeA}, check{who: alice, action: a, at: nodeA, want: true})
	}
	for _, a := range []string{policy.ActionNodesRead, policy.ActionJoinInvitationsRead, policy.ActionTopologyPlansRead} {
		checks = append(checks, check{who: bob, action: a, at: nodeA, want: true}, check{who: dave, action: a, at: nodeA, want: true})
	}
	checks = append(checks,
		check{who: bob, action: policy.ActionTopologyPlansRead, at: plan, want: true},
		check{who: bob, action: policy.ActionTopologyPlanApply, at: plan},
		check{who: dave, action: policy.ActionNodeCordon, at: nodeA},
		check{who: dave, action: policy.ActionJoinInvitationsWrite, at: resource.RootScope},
	)
	// Node Onboarding: invitations and reading nodes, nothing else.
	checks = append(checks,
		check{who: carol, action: policy.ActionJoinInvitationsWrite, at: resource.RootScope, want: true},
		check{who: carol, action: policy.ActionJoinInvitationsRead, at: resource.RootScope, want: true},
		check{who: carol, action: "serendip/joininvitations/revoke/action", at: resource.RootScope, want: true},
		check{who: carol, action: policy.ActionNodesRead, at: nodeA, want: true},
		check{who: carol, action: policy.ActionNodesWrite, at: nodeA},
		check{who: carol, action: policy.ActionNodeCordon, at: nodeA},
		check{who: carol, action: "serendip/nodes/agent/heartbeat/action", at: nodeA},
		check{who: carol, action: policy.ActionTopologyPlansRead, at: plan},
		check{who: carol, action: "serendip/projects/read", at: projA},
		check{who: carol, action: "serendip/approvals/write", at: resource.RootScope},
	)
	// Node Agent at node A: its agent actions at A only.
	checks = append(checks,
		check{who: agentA, action: "serendip/nodes/agent/heartbeat/action", at: nodeA, want: true},
		check{who: agentA, action: "serendip/nodes/agent/operations/claim/action", at: nodeA, want: true},
		check{who: agentA, action: "serendip/nodes/agent/heartbeat/action", at: nodeB},
		check{who: agentA, action: "serendip/nodes/agent/heartbeat/action", at: resource.RootScope},
		check{who: agentA, action: policy.ActionNodesRead, at: nodeA},
		check{who: agentA, action: policy.ActionNodeCordon, at: nodeA},
		check{who: agentA, action: policy.ActionJoinInvitationsWrite, at: resource.RootScope},
	)
	w.expect(checks...)

	// Node Agent is assignable only to a node, at a Node.
	asNode := resource.PrincipalRef{Type: resource.PrincipalNode, ID: "node-b"}
	asPerson := resource.PrincipalRef{Type: resource.PrincipalPerson, ID: dave.ID}
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: asNode, RoleDefinitionID: policy.NodeAgentRoleID, Scope: nodeB}); err != nil {
		t.Errorf("node at its Node: %v", err)
	}
	for name, spec := range map[string]resource.RoleAssignmentSpec{
		"at /":         {Principal: asNode, RoleDefinitionID: policy.NodeAgentRoleID, Scope: resource.RootScope},
		"at a Project": {Principal: asNode, RoleDefinitionID: policy.NodeAgentRoleID, Scope: projA},
		"to a person":  {Principal: asPerson, RoleDefinitionID: policy.NodeAgentRoleID, Scope: nodeB},
	} {
		if err := w.engine.CheckAssign(w.ctx, alice, spec); !errors.Is(err, policy.ErrNotAssignable) {
			t.Errorf("Node Agent %s: err = %v, want ErrNotAssignable", name, err)
		}
	}
}

// Workload roles (spec 036 plan decision 2; criterion 8): a workload holds
// only the roles on WorkloadAssignableRoles, and they decide its data
// actions like anyone else's.
func TestWorkloadRoles(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	wl := policy.Principal{Type: resource.PrincipalWorkload, ID: "0190d1c0-1111-7000-8000-000000000001"}
	asWorkload := resource.PrincipalRef{Type: resource.PrincipalWorkload, ID: wl.ID}

	for _, role := range []string{policy.SecretsUserRoleID, policy.SecretsOfficerRoleID} {
		if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: asWorkload, RoleDefinitionID: role, Scope: secret}); err != nil {
			t.Errorf("workload %s at a Secret: %v", role, err)
		}
	}
	for _, role := range []string{policy.OwnerRoleID, policy.ContributorRoleID, policy.ReaderRoleID,
		policy.UserAccessAdministratorRoleID, policy.RBACAdministratorRoleID, policy.LogReaderRoleID,
		policy.IncidentResponderRoleID, policy.NodeAgentRoleID, policy.NodeOnboardingRoleID, policy.BackupContributorRoleID, policy.TerminalUserRoleID,
		policy.UserAdministratorRoleID, policy.GroupsAdministratorRoleID} {
		if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: asWorkload, RoleDefinitionID: role, Scope: projA}); !errors.Is(err, policy.ErrNotAssignable) {
			t.Errorf("workload %s: err = %v, want ErrNotAssignable", role, err)
		}
	}
	// A custom role isn't on the list either, whatever it grants.
	custom := w.customRole(resource.RoleDefinitionSpec{RoleName: "Secret Peeker", Permissions: []resource.Permission{{DataActions: []string{"serendip/secrets/value/read"}}}, AssignableScopes: []resource.Scope{projA}})
	if err := w.engine.CheckAssign(w.ctx, alice, resource.RoleAssignmentSpec{Principal: asWorkload, RoleDefinitionID: custom, Scope: projA}); !errors.Is(err, policy.ErrNotAssignable) {
		t.Errorf("workload custom role: err = %v, want ErrNotAssignable", err)
	}
	// Only the Owner may assign: the role list isn't a way around authority.
	dave := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-dave"}
	if err := w.engine.CheckAssign(w.ctx, dave, resource.RoleAssignmentSpec{Principal: asWorkload, RoleDefinitionID: policy.SecretsUserRoleID, Scope: secret}); err == nil {
		t.Error("an unprivileged caller assigned to a workload")
	}

	w.grant(wl, policy.SecretsUserRoleID, secret, nil)
	if !w.allowed(wl, "serendip/secrets/value/read", true, secret) {
		t.Error("Secrets User workload can't read the value")
	}
	if w.allowed(wl, "serendip/secrets/value/write", true, secret) {
		t.Error("Secrets User workload may write the value")
	}
	if w.allowed(wl, "serendip/secrets/value/read", true, resource.Scope{Kind: resource.KindSecret, ID: "other"}) {
		t.Error("the workload reads a Secret it holds no role on")
	}
}

// stallingAssignments lists through its store, then waits, once, until
// release closes: a reload that has read the assignments and hasn't yet
// put them in place.
type stallingAssignments struct {
	store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	read    chan struct{} // closed once the stalled listing has read
	release chan struct{}
	armed   chan struct{} // holds one token while the next listing stalls
}

func (s stallingAssignments) List(ctx context.Context, o store.ListOptions) ([]resource.RoleAssignment, error) {
	as, err := s.Store.List(ctx, o)
	select {
	case <-s.armed:
		close(s.read)
		<-s.release
	default:
	}
	return as, err
}

// A decision made after a change never reads the index from before it,
// even while another decision is reloading for that change: it waits for
// the reload. Before, the reload cleared the stale mark as it began, so a
// decision arriving meanwhile went ahead on the old index, allowing a
// revoked assignment (and refusing a new one) until the reload finished.
func TestADecisionAfterAChangeNeverReadsTheIndexFromBefore(t *testing.T) {
	w := newWorld(t)
	stall := stallingAssignments{Store: w.assign, read: make(chan struct{}), release: make(chan struct{}), armed: make(chan struct{}, 1)}
	engine := policy.NewEngine(stall, w.defs, graph.NewSQLiteGraph(w.db).Owners)
	t.Cleanup(engine.Watch(w.bus))
	read := policy.Action{Name: "serendip/components/read"}
	decide := func() policy.Effect {
		d, err := engine.Decide(w.ctx, alice, read, web)
		if err != nil {
			t.Error(err)
		}
		return d.Effect
	}
	id := w.grant(alice, policy.ReaderRoleID, web, nil)
	if decide() != policy.Allow {
		t.Fatal("the grant doesn't allow")
	}

	// The grant is revoked; the next decision reloads, and its reload
	// stalls once it has read.
	if err := w.assign.Delete(storetest.Approved(w.ctx, resource.KindRoleAssignment, id, false), id, false); err != nil {
		t.Fatal(err)
	}
	stall.armed <- struct{}{}
	first := make(chan policy.Effect, 1)
	go func() { first <- decide() }()
	<-stall.read

	// Another decision, also after the revocation, must not answer from
	// the index from before it.
	later := make(chan policy.Effect, 1)
	go func() { later <- decide() }()
	select {
	case got := <-later:
		t.Fatalf("a decision after the revocation answered %v while the index from before it was still in place", got)
	case <-time.After(100 * time.Millisecond):
	}
	// One whose request ends while it waits gives up, refusing.
	cctx, cancel := context.WithTimeout(w.ctx, 50*time.Millisecond)
	defer cancel()
	if d, err := engine.Decide(cctx, alice, read, web); err == nil || d.Effect != policy.Deny {
		t.Errorf("a decision whose request ended while it waited = %+v, %v; want Deny with an error", d, err)
	}
	close(stall.release)
	for name, ch := range map[string]chan policy.Effect{"the reloading decision": first, "the later decision": later} {
		if got := <-ch; got != policy.Deny {
			t.Errorf("%s = %v, want Deny", name, got)
		}
	}
}

func TestAssignedScopes(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ReaderRoleID, web, nil)
	w.grant(alice, policy.ContributorRoleID, web, nil)
	w.grantGroup("eng", policy.ReaderRoleID, projB)
	w.grant(bob, policy.ReaderRoleID, projA, nil)
	member := alice
	member.Groups = []string{"eng"}
	// A run with its own grants has theirs, whoever it runs as.
	run := alice
	run.Run = &policy.Run{Grants: []policy.Grant{{RoleDefinitionID: policy.ReaderRoleID, Scope: dev}, {RoleDefinitionID: policy.LogReaderRoleID, Scope: dev}}}
	for _, tt := range []struct {
		name string
		p    policy.Principal
		want []resource.Scope
	}{{"two roles at one scope", alice, []resource.Scope{web}}, {"and a group's", member, []resource.Scope{web, projB}}, {"nobody", carol, nil}, {"a run", run, []resource.Scope{dev}}} {
		got, err := w.engine.AssignedScopes(w.ctx, tt.p)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
}

// While a caller's groups aren't known, any group may be theirs.
func TestDelegateWithUnknownGroupsCantGrantToAGroup(t *testing.T) {
	w := newWorld(t)
	delegate := policy.Principal{Type: resource.PrincipalPerson, ID: "sub-erin"}
	w.grant(delegate, policy.RBACAdministratorRoleID, projA, &resource.Delegation{
		RoleDefinitionIDs: []string{policy.ContributorRoleID},
		PrincipalTypes:    []resource.PrincipalType{resource.PrincipalGroup, resource.PrincipalPerson},
	})
	delegate.GroupsUnknown = true
	give := func(typ resource.PrincipalType, id string) error {
		return w.engine.CheckAssign(w.ctx, delegate, resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: typ, ID: id}, RoleDefinitionID: policy.ContributorRoleID, Scope: app})
	}
	if err := give(resource.PrincipalGroup, "g-1"); !errors.Is(err, policy.ErrForbidden) {
		t.Errorf("to a group: err = %v, want ErrForbidden", err)
	}
	if err := give(resource.PrincipalPerson, "sub-dave"); err != nil {
		t.Errorf("to a person: %v", err)
	}
}

// An Owner assignment whose group doesn't exist is no Owner.
func TestLastOwnerDoesntCountAMissingGroup(t *testing.T) {
	w := newWorld(t)
	real := w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	dead := w.grant(policy.Principal{Type: resource.PrincipalGroup, ID: "gone"}, policy.OwnerRoleID, resource.RootScope, nil)
	if last, err := w.engine.IsLastRootOwner(w.ctx, real); err != nil || last {
		t.Fatalf("with a second Owner: %v, %v", last, err)
	}
	a, err := w.assign.Get(w.ctx, dead)
	if err != nil {
		t.Fatal(err)
	}
	a.Status.Conditions = []resource.Condition{{Type: resource.ConditionPrincipalFound, Status: resource.ConditionFalse}}
	if _, err := w.assign.Update(w.ctx, a); err != nil {
		t.Fatal(err)
	}
	if last, err := w.engine.IsLastRootOwner(w.ctx, real); err != nil || !last {
		t.Errorf("the only real Owner: %v, %v; want last", last, err)
	}
	if last, err := w.engine.IsLastRootOwner(w.ctx, dead); err != nil || last {
		t.Errorf("the missing group's: %v, %v; want it removable", last, err)
	}
}
