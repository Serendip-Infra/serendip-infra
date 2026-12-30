package policy_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

var (
	ownInv   = resource.Scope{Kind: resource.KindInvestigation, ID: "inv-1"}
	otherInv = resource.Scope{Kind: resource.KindInvestigation, ID: "inv-2"}
)

// asRun is p acting through a run session on inv-1.
func asRun(p policy.Principal, grants ...policy.Grant) policy.Principal {
	p.Run = &policy.Run{Investigation: ownInv.ID, Grants: grants}
	return p
}

func TestRunIsReadOnly(t *testing.T) {
	w := newWorld(t)
	// Owner at "/" and Secrets Officer: everything the claimant could do,
	// a run may still only read.
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	w.grant(alice, policy.SecretsOfficerRoleID, resource.RootScope, nil)
	run := asRun(alice)
	w.expect(
		check{run, "serendip/components/read", false, web, true},
		check{run, policy.ActionComponentLogsRead, false, web, true},
		check{run, "serendip/secrets/read", false, secret, true},
		check{run, policy.ActionInvestigationsRead, false, projA, true},
		check{run, policy.ActionInvestigationsRun, false, ownInv, true},
		check{run, policy.ActionInvestigationsRun, false, otherInv, false},
		check{run, policy.ActionInvestigationsRun, false, projA, false},
		check{run, policy.ActionInvestigationsWrite, false, projA, false},
		check{run, "serendip/components/write", false, web, false},
		check{run, "serendip/components/delete", false, web, false},
		check{run, policy.ActionAlertAcknowledge, false, projA, false},
		check{run, policy.ActionRoleAssignmentsWrite, false, projA, false},
		check{run, "serendip/secrets/value/read", true, secret, false},
		// The claimant outside the session keeps every role.
		check{alice, "serendip/components/write", false, web, true},
		check{alice, "serendip/secrets/value/read", true, secret, true},
	)
}

// A chat turn's run (plan decision 16) may run only at its own answer.
func TestRunTurnActsOnlyOnItsAnswer(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	run := alice
	run.Run = &policy.Run{Turn: "msg-1"}
	w.expect(
		check{run, policy.ActionInvestigationsRun, false, resource.Scope{Kind: resource.KindIncidentMessage, ID: "msg-1"}, true},
		check{run, policy.ActionInvestigationsRun, false, resource.Scope{Kind: resource.KindIncidentMessage, ID: "msg-2"}, false},
		check{run, policy.ActionInvestigationsRun, false, resource.Scope{Kind: resource.KindInvestigation, ID: ""}, false},
		check{run, policy.ActionInvestigationsRun, false, ownInv, false},
		check{run, "serendip/components/read", false, web, true},
		check{run, "serendip/components/write", false, web, false},
	)
}

func TestRunRefusalsSayWhy(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, resource.RootScope, nil)
	run := asRun(alice)
	for _, tt := range []struct {
		action policy.Action
		at     resource.Scope
		reason string
	}{
		{policy.Action{Name: "serendip/components/write"}, web, "read-only"},
		{policy.Action{Name: "serendip/components/delete"}, web, "read-only"},
		{policy.Action{Name: "serendip/secrets/value/read", Data: true}, secret, "Secret's value"},
		{policy.Action{Name: policy.ActionInvestigationsRun}, otherInv, "its own investigation"},
	} {
		d, err := w.engine.Decide(w.ctx, run, tt.action, tt.at)
		if err != nil {
			t.Fatal(err)
		}
		if d.Effect != policy.Deny || !strings.Contains(d.Reason, tt.reason) {
			t.Errorf("%s at %s = %+v, want deny with %q", tt.action.Name, tt.at, d, tt.reason)
		}
		if desc := d.Describe(tt.action, tt.at); !strings.Contains(desc, tt.reason) {
			t.Errorf("Describe = %q, want the reason", desc)
		}
	}
}

func TestRunReadsNeedTheClaimantsRoles(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.ReaderRoleID, projA, nil)
	run := asRun(alice)
	w.expect(
		check{run, "serendip/components/read", false, web, true},
		check{run, "serendip/components/read", false, appB, false},
		// Reader has no logs; a run doesn't add them.
		check{run, policy.ActionComponentLogsRead, false, web, false},
	)
}

func TestRunGrants(t *testing.T) {
	w := newWorld(t)
	// The built-in agent has no stored assignment; its automatic runs read
	// under their grants alone.
	ai := policy.Principal{Type: resource.PrincipalAgent, ID: "serendip-ai"}
	run := asRun(ai,
		policy.Grant{RoleDefinitionID: policy.ReaderRoleID, Scope: projA},
	)
	w.expect(
		check{run, "serendip/components/read", false, web, true},
		check{run, "serendip/components/read", false, projA, true},
		check{run, "serendip/components/read", false, appB, false},
		check{run, "serendip/components/read", false, org, false},
		check{run, policy.ActionComponentLogsRead, false, web, false},
		check{run, policy.ActionInvestigationsRun, false, ownInv, true},
		check{run, "serendip/components/write", false, web, false},
	)
	// Log Reader adds logs; a stored assignment of the agent's is ignored
	// while grants are set.
	w.grant(ai, policy.ReaderRoleID, projB, nil)
	logs := asRun(ai, policy.Grant{RoleDefinitionID: policy.LogReaderRoleID, Scope: prod})
	w.expect(
		check{logs, policy.ActionComponentLogsRead, false, web, true},
		check{logs, policy.ActionComponentLogsRead, false, devapp, false},
		check{logs, "serendip/components/read", false, appB, false},
	)
}

func TestRunGrantsOnlyReadOnlyBuiltIns(t *testing.T) {
	for _, id := range []string{policy.ReaderRoleID, policy.LogReaderRoleID} {
		if err := policy.CheckRunGrants([]policy.Grant{{RoleDefinitionID: id, Scope: projA}}); err != nil {
			t.Errorf("%s refused: %v", id, err)
		}
	}
	for _, id := range []string{
		policy.OwnerRoleID, policy.ContributorRoleID, policy.UserAccessAdministratorRoleID,
		policy.RBACAdministratorRoleID, policy.SecretsOfficerRoleID, policy.SecretsUserRoleID,
		policy.IncidentResponderRoleID, "a-custom-role",
	} {
		err := policy.CheckRunGrants([]policy.Grant{{RoleDefinitionID: id, Scope: projA}})
		if !errors.Is(err, policy.ErrRunGrant) || !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%s: err = %v, want ErrRunGrant", id, err)
		}
	}
	// Decide refuses it too, failing closed.
	w := newWorld(t)
	run := asRun(policy.Principal{Type: resource.PrincipalAgent, ID: "serendip-ai"},
		policy.Grant{RoleDefinitionID: policy.ContributorRoleID, Scope: projA})
	d, err := w.engine.Decide(w.ctx, run, policy.Action{Name: "serendip/components/read"}, web)
	if !errors.Is(err, policy.ErrRunGrant) || d.Effect != policy.Deny {
		t.Errorf("Decide with a Contributor grant = %+v, %v; want deny, ErrRunGrant", d, err)
	}
	if d, err := w.engine.Decide(w.ctx, run, policy.Action{Name: policy.ActionInvestigationsRun}, ownInv); !errors.Is(err, policy.ErrRunGrant) || d.Effect != policy.Deny {
		t.Errorf("the run action with a Contributor grant = %+v, %v; want deny, ErrRunGrant", d, err)
	}
	if _, err := w.engine.GrantedAnywhere(w.ctx, run, policy.Action{Name: "serendip/components/read"}); !errors.Is(err, policy.ErrRunGrant) {
		t.Errorf("GrantedAnywhere with a Contributor grant: err = %v, want ErrRunGrant", err)
	}
}

func TestRunEffectivePermissionsAndGrantedAnywhere(t *testing.T) {
	w := newWorld(t)
	w.grant(alice, policy.OwnerRoleID, projA, nil)
	w.grant(alice, policy.SecretsOfficerRoleID, projA, nil)
	run := asRun(alice)
	perms, err := w.engine.EffectivePermissions(w.ctx, run, web)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []policy.Action{
		{Name: "serendip/components/write"}, {Name: "serendip/components/delete"},
		{Name: policy.ActionAlertAcknowledge}, {Name: policy.ActionInvestigationsRun},
		{Name: "serendip/secrets/value/read", Data: true},
	} {
		if policy.Allows(perms, a) {
			t.Errorf("a run's effective permissions claim %s", a.Name)
		}
	}
	if !policy.Allows(perms, policy.Action{Name: "serendip/components/read"}) {
		t.Error("a run's effective permissions lost reads")
	}
	for action, want := range map[string]bool{
		"serendip/components/read":        true,
		"serendip/components/write":       false,
		policy.ActionInvestigationsRun:    true,
		policy.ActionRoleAssignmentsWrite: false,
	} {
		got, err := w.engine.GrantedAnywhere(w.ctx, run, policy.Action{Name: action})
		if err != nil || got != want {
			t.Errorf("GrantedAnywhere(%s) = %v, %v; want %v", action, got, err, want)
		}
	}
}

func TestAIDiagnosisActionsByRole(t *testing.T) {
	roles := policy.BuiltInRoles()
	for _, tt := range []struct {
		role   string
		action string
		want   bool
	}{
		{policy.ReaderRoleID, policy.ActionInvestigationsRead, true},
		{policy.ReaderRoleID, policy.ActionInvestigationsWrite, false},
		{policy.ReaderRoleID, policy.ActionInvestigationsRun, false},
		{policy.ReaderRoleID, policy.ActionAIConnectionRead, true},
		{policy.IncidentResponderRoleID, policy.ActionInvestigationsRead, true},
		{policy.IncidentResponderRoleID, policy.ActionInvestigationsWrite, true},
		{policy.IncidentResponderRoleID, policy.ActionInvestigationsRun, true},
		{policy.IncidentResponderRoleID, policy.ActionAIConnectionWrite, false},
		{policy.ContributorRoleID, policy.ActionInvestigationsWrite, true},
		{policy.ContributorRoleID, policy.ActionInvestigationsRun, true},
		{policy.ContributorRoleID, policy.ActionAIConnectionRead, true},
		{policy.ContributorRoleID, policy.ActionAIConnectionWrite, false},
		{policy.OwnerRoleID, policy.ActionAIConnectionWrite, true},
		{policy.ReaderRoleID, policy.ActionAISettingsRead, true},
		{policy.IncidentResponderRoleID, policy.ActionAISettingsWrite, false},
		{policy.ContributorRoleID, policy.ActionAISettingsRead, true},
		{policy.ContributorRoleID, policy.ActionAISettingsWrite, false},
		{policy.OwnerRoleID, policy.ActionAISettingsWrite, true},
		// Spec 030: insights settings and expenses are Owner-only to write.
		{policy.ReaderRoleID, policy.ActionInsightsSettingsRead, true},
		{policy.ContributorRoleID, policy.ActionInsightsSettingsRead, true},
		{policy.ContributorRoleID, policy.ActionInsightsSettingsWrite, false},
		{policy.ContributorRoleID, policy.ActionExpensesWrite, false},
		{policy.ContributorRoleID, policy.ActionExpensesDelete, false},
		{policy.ContributorRoleID, "serendip/expenses/read", true},
		{policy.ContributorRoleID, "serendip/budgets/write", true},
		{policy.ContributorRoleID, "serendip/budgets/delete", true},
		{policy.OwnerRoleID, policy.ActionInsightsSettingsWrite, true},
		{policy.OwnerRoleID, policy.ActionExpensesWrite, true},
		{policy.OwnerRoleID, policy.ActionExpensesDelete, true},
		// Spec 036: the secrets settings are Owner-only to write, and
		// Secrets Officer's serendip/secrets/* doesn't reach them.
		{policy.ReaderRoleID, policy.ActionSecretsSettingsRead, true},
		{policy.ContributorRoleID, policy.ActionSecretsSettingsWrite, false},
		{policy.SecretsOfficerRoleID, policy.ActionSecretsSettingsWrite, false},
		{policy.OwnerRoleID, policy.ActionSecretsSettingsWrite, true},
		// Spec 040: what the sign-in page links to is an Owner's.
		{policy.ReaderRoleID, policy.ActionSignInSettingsRead, true},
		{policy.ContributorRoleID, policy.ActionSignInSettingsWrite, false},
		{policy.UserAdministratorRoleID, policy.ActionSignInSettingsWrite, false},
		{policy.OwnerRoleID, policy.ActionSignInSettingsWrite, true},
	} {
		if got := policy.Allows(roles[tt.role].Permissions, policy.Action{Name: tt.action}); got != tt.want {
			t.Errorf("%s: %s = %v, want %v", roles[tt.role].RoleName, tt.action, got, tt.want)
		}
	}
}
