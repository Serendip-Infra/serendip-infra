package policy

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Agent guardrails (specs/018-agent-manager-poc plan.md decision 9).
// Constitution 5 holds AI to more than roles do: an agent never holds
// authority over access, and its destructive actions wait for approval.

// Actions that change who can do what. No agent may perform them,
// whatever role it holds.
const (
	ActionRoleDefinitionsWrite  = "serendip/authorization/roleDefinitions/write"
	ActionRoleDefinitionsDelete = "serendip/authorization/roleDefinitions/delete"
)

var accessManagementActions = []string{
	ActionRoleAssignmentsWrite, ActionRoleAssignmentsDelete,
	ActionRoleDefinitionsWrite, ActionRoleDefinitionsDelete,
}

// personOnly are acts only a person may take, whatever role an agent
// holds: raising what an AI run may read (specs/029-ai-diagnosis plan
// decision 18; Azure: the on-behalf-of consent a person gives the SRE
// Agent before it reads with more).
//
// Revoking a Node's credential locks its machine out with no approval to
// ask for (spec 031 T011 review): a person does it. So is turning a join
// request down (T012): deciding a join, either way, is a person's.
//
// Making a backup vault's encryption key shows it once, and confirming it
// is a person's word that they saved it (spec 032). Searching a vault gives a
// Project's people backups that may come from another. A backup policy is
// saved by a person too: keeping fewer deletes backups with no one asked,
// and its schedule may stop the app.
//
// Serendip's own backups are a person's alone, but for reading them (spec
// 038 item 13): one holds every Secret, the kit shows the keys to it, and
// making one locks people out for a few seconds.
//
// Removing an uploaded certificate takes its key pair away (spec 034): a
// person's, with no approval for an agent to ask for, as for a backup.
// Changing the HTTPS setting and uploading one are an Owner's (builtins.go)
// but not a person's alone: an Owner's assistant may, as for the AI
// connection, so MCP keeps them (criterion 16; T022's contract review).
//
// Whether the cluster refuses changes that go around Serendip is what holds
// an agent with cluster access of its own (spec 035): a person's. So is
// letting an Environment have terminals: that switch is what keeps a
// person's own tools out of its containers (terminalRefused has the rest).
//
// People and groups decide who can sign in and what they reach (spec 040), so
// changing them is as much a person's as changing roles.
var personOnly = []string{ActionInvestigationsAccess, ActionNodeRevokeCredential, ActionNodeRejectJoin,
	ActionBackupVaultCreateKey, ActionBackupVaultConfirmKey, ActionBackupVaultSearch, ActionBackupPoliciesWrite,
	ActionPlatformBackupPolicyWrite, ActionPlatformBackupPolicyDelete, ActionPlatformBackupCreateKit, ActionPlatformBackupConfirmKit,
	ActionPlatformRecoveryPointsWrite, ActionPlatformRecoveryPointsDelete, ActionPlatformRestoreCancelApproval, ActionPlatformRestoreResume,
	ActionCertificatesDelete, ActionProtectionWrite, ActionEnvironmentAllowTerminals,
	ActionPeopleWrite, ActionPeopleDelete, ActionPeoplePasswordLink, ActionPeopleBlock, ActionPeopleUnblock, ActionPeopleSignOut,
	ActionGroupsWrite, ActionGroupsDelete, ActionGroupMembersWrite, ActionGroupMembersDelete, ActionSignInSettingsWrite}

// isPersonOnly reports whether a is one of them.
func isPersonOnly(a Action) bool {
	if a.Data {
		return false
	}
	for _, m := range personOnly {
		if strings.EqualFold(a.Name, m) {
			return true
		}
	}
	return false
}

// terminalRefused reports whether a opens a terminal and p isn't a person
// acting directly (specs/035 plan decision 15). It's narrower than
// personOnly: an API key is refused too, since a shell in a container is
// for a person at a keyboard (constitution 5: no raw shell for AI).
func terminalRefused(p Principal, a Action) bool {
	return !a.Data && strings.EqualFold(a.Name, ActionDeploymentTerminal) && (p.Type != resource.PrincipalPerson || p.guarded() || p.Run != nil)
}

// ErrAgentGuardrail is wrapped by every refusal of an assignment that
// would break an agent guardrail; it is a validation error, since no caller
// could make such an assignment valid.
var ErrAgentGuardrail = fmt.Errorf("%w: agent guardrail", resource.ErrValidation)

// AgentMayHold reports whether an agent may be assigned role: whether none
// of its (non-data) permission blocks grants a change to role assignments
// or role definitions, wildcards included.
func AgentMayHold(role resource.RoleDefinitionSpec) bool {
	for _, a := range accessManagementActions {
		if Allows(role.Permissions, Action{Name: a}) {
			return false
		}
	}
	return true
}

// managesAccess reports whether a is one of the actions no agent may take.
func managesAccess(a Action) bool {
	if a.Data {
		return false
	}
	for _, m := range accessManagementActions {
		if strings.EqualFold(a.Name, m) {
			return true
		}
	}
	return false
}

// isDelete reports whether a deletes something: any action, control or
// data plane, ending in "/delete" (the API names every delete that way, a
// test there checks it). An agent's delete always needs an approval.
func isDelete(a Action) bool {
	return strings.HasSuffix(strings.ToLower(a.Name), "/delete")
}

// approvalVerbActions are the node and plan actions that, like a delete,
// an agent's roles allow only through a person's approval (spec 031 plan
// decision 5): a drain or remove asked by an agent, or through an AI
// assistant, waits for a person. So does a restore over a Volume's data
// (spec 032).
var approvalVerbActions = []string{ActionNodeJoin, ActionNodeDrain, ActionNodeRemove, ActionTopologyPlanApply, ActionVolumesRestore}

// needsPersonForAgent reports whether an agent allowed a still needs a
// person's approval for it.
func needsPersonForAgent(a Action) bool {
	return isDelete(a) || (!a.Data && slices.Contains(approvalVerbActions, a.Name))
}

// checkAgentAssignment applies the guardrails to an assignment for an
// agent: a role it may hold, and the sponsor its other assignments name.
func (e *Engine) checkAgentAssignment(ctx context.Context, spec resource.RoleAssignmentSpec, role resource.RoleDefinitionSpec) error {
	if spec.Principal.Type != resource.PrincipalAgent {
		return nil
	}
	if err := e.refresh(ctx); err != nil {
		return err
	}
	if !AgentMayHold(role) {
		return fmt.Errorf("%w: an agent can't hold %q, which can change role assignments or role definitions", ErrAgentGuardrail, role.RoleName)
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if s, ok := e.sponsors[spec.Principal.ID]; ok && spec.Principal.Sponsor != nil && (spec.Principal.Sponsor.Type != s.Type || spec.Principal.Sponsor.ID != s.ID) {
		return fmt.Errorf("%w: agent %s already has a different sponsor; every assignment for an agent names the same one",
			ErrAgentGuardrail, spec.Principal.ID)
	}
	return nil
}

// Investigation runs (specs/029-ai-diagnosis plan decision 2). A runner
// acts through a run session: the claimant's principal with a Run
// restriction, which keeps it read-only whatever the claimant's roles say.

// Run restricts a principal to an investigation run.
type Run struct {
	// Investigation is the ID of the run's own Investigation: the only
	// target where the run action is allowed.
	Investigation string
	// Turn is the ID of the chat answer (an IncidentMessage) the run
	// answers instead, when it's a chat turn (plan decision 16): then the
	// run action is allowed only there.
	Turn string
	// Grants, when set, replace the principal's stored assignments: the
	// built-in agent (agent:serendip-ai) has none, and its automatic runs
	// read under these (Azure: a managed identity's Monitoring Reader).
	// Only read-only built-in roles may be granted (CheckRunGrants).
	Grants []Grant
}

// Own is the run's own target: its Investigation, or its chat answer.
func (r *Run) Own() resource.Scope {
	if r.Turn != "" {
		return resource.Scope{Kind: resource.KindIncidentMessage, ID: r.Turn}
	}
	return resource.Scope{Kind: resource.KindInvestigation, ID: r.Investigation}
}

// Grant is a role a run reads under, at a scope.
type Grant struct {
	RoleDefinitionID string
	Scope            resource.Scope
}

// Reasons recorded with a run's refusals.
const (
	reasonRunReadOnly   = "an investigation run is read-only"
	reasonRunData       = "an investigation run never reads a Secret's value"
	reasonRunOtherRun   = "an investigation run acts only on its own investigation"
	reasonRunOwnRun     = "the run's own investigation"
	runGrantIDPrefix    = "run-grant-"
	errRunGrantReadOnly = "only a read-only built-in role can be granted to a run"
)

// ErrRunGrant is wrapped when a run carries a grant it may not hold.
var ErrRunGrant = fmt.Errorf("%w: run grant", resource.ErrValidation)

// readOnlyRole reports whether every permission block of role grants only
// actions ending in "/read", and no data actions: Reader and Log Reader
// among the built-ins.
func readOnlyRole(role resource.RoleDefinitionSpec) bool {
	for _, p := range role.Permissions {
		if len(p.DataActions) > 0 {
			return false
		}
		for _, a := range p.Actions {
			if !isRead(a) {
				return false
			}
		}
	}
	return len(role.Permissions) > 0
}

// CheckRunGrants refuses any grant that isn't a read-only built-in role,
// so a Contributor grant can never widen what a run may do.
func CheckRunGrants(grants []Grant) error {
	for _, g := range grants {
		role, ok := builtInRoles[g.RoleDefinitionID]
		if !ok || !readOnlyRole(role) {
			return fmt.Errorf("%w: %s, not %q", ErrRunGrant, errRunGrantReadOnly, g.RoleDefinitionID)
		}
	}
	return nil
}

// isRead reports whether an action (or a pattern) ends in "/read".
func isRead(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), "/read")
}

// decideRun applies a run's restriction before any role is consulted. It
// returns done when the restriction alone settles the decision.
func decideRun(r *Run, a Action, target resource.Scope) (d Decision, done bool) {
	switch {
	case a.Data:
		return Decision{Effect: Deny, Reason: reasonRunData}, true
	case strings.EqualFold(a.Name, ActionInvestigationsRun):
		if target == r.Own() && target.ID != "" {
			// The session exists only because its claim was allowed
			// under the claimant's roles (or the built-in agent's), so
			// the run action at its own Investigation needs no role.
			return Decision{Effect: Allow, Reason: reasonRunOwnRun}, true
		}
		return Decision{Effect: Deny, Reason: reasonRunOtherRun}, true
	case !isRead(a.Name):
		return Decision{Effect: Deny, Reason: reasonRunReadOnly}, true
	}
	return Decision{}, false
}

// runNotActions narrow a run's effective permissions to reads: every
// Serendip action ends in /read, /write, /delete, /action or /run.
var runNotActions = []string{"*/write", "*/delete", "*/action", "*/run"}
