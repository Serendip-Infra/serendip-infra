package policy

import (
	"maps"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Built-in role IDs. They never change, so scripts and stored assignments
// can reference them across installs (Azure gives its built-in roles the
// same GUID everywhere for the same reason).
const (
	OwnerRoleID                   = "0190d1c0-0000-7000-8000-000000000001"
	ContributorRoleID             = "0190d1c0-0000-7000-8000-000000000002"
	ReaderRoleID                  = "0190d1c0-0000-7000-8000-000000000003"
	UserAccessAdministratorRoleID = "0190d1c0-0000-7000-8000-000000000004"
	RBACAdministratorRoleID       = "0190d1c0-0000-7000-8000-000000000005"
	SecretsOfficerRoleID          = "0190d1c0-0000-7000-8000-000000000006"
	SecretsUserRoleID             = "0190d1c0-0000-7000-8000-000000000007"
	LogReaderRoleID               = "0190d1c0-0000-7000-8000-000000000008"
	IncidentResponderRoleID       = "0190d1c0-0000-7000-8000-000000000009"
	NodeAgentRoleID               = "0190d1c0-0000-7000-8000-00000000000a"
	NodeOnboardingRoleID          = "0190d1c0-0000-7000-8000-00000000000b"
	BackupContributorRoleID       = "0190d1c0-0000-7000-8000-00000000000c"
	TerminalUserRoleID            = "0190d1c0-0000-7000-8000-00000000000d"
	UserAdministratorRoleID       = "0190d1c0-0000-7000-8000-00000000000e"
	GroupsAdministratorRoleID     = "0190d1c0-0000-7000-8000-00000000000f"
)

// WorkloadAssignableRoles are the roles a workload principal may hold
// (spec 036): one list, so a later capability adds its data roles here
// rather than a new rule. Each must grant only data actions a workload
// uses through its identity.
var WorkloadAssignableRoles = []string{SecretsUserRoleID, SecretsOfficerRoleID}

// Actions the policy itself relies on.
const (
	ActionRoleAssignmentsWrite  = "serendip/authorization/roleAssignments/write"
	ActionRoleAssignmentsDelete = "serendip/authorization/roleAssignments/delete"
)

// Actions on what Components run (specs/020-openchoreo-console-features
// plan.md decision 9). Deployments use the usual
// serendip/deployments/{read,write,delete}.
const (
	// ActionComponentRuntimeRead reads what a Component runs as, and its
	// events.
	ActionComponentRuntimeRead = "serendip/components/runtime/read"
	// ActionComponentLogsRead reads a Component's logs. It's its own action,
	// left out of the read-only roles, because logs can carry sensitive
	// data (Log Reader grants it).
	ActionComponentLogsRead = "serendip/components/logs/read"
	// ActionComponentTracesRead reads a Component's stored traces
	// (specs/025-networking plan decision 14). Like logs, it's left out of
	// the read-only roles: span attributes carry URLs, queries and user
	// data (Log Reader grants it, as Azure's Log Analytics Reader reads
	// Application Insights' traces).
	ActionComponentTracesRead = "serendip/components/traces/read"
	// ActionPlatformRead reads the platform's description: where workloads
	// run, and the component types and traits available.
	ActionPlatformRead = "serendip/platform/read"
	// ActionObservabilityRead reads a Deployment's stored metrics
	// (specs/023-observability plan decision 11). Unlike logs, it's in
	// the read-only roles through */read.
	ActionObservabilityRead = "serendip/observability/read"
)

// Alerting actions beyond read, write and delete (specs/024-alerts plan
// decision 9). The namespaces follow the API's paths, as every action's
// does: serendip/alertrules/*, serendip/alerts/*,
// serendip/notificationchannels/*, serendip/smtpservers/* and
// serendip/heartbeat/*.
const (
	// ActionAlertRuleSilence silences and unsilences a rule.
	ActionAlertRuleSilence = "serendip/alertrules/silence/action"
	// ActionAlertAcknowledge acknowledges an Alert. It's a write, not a
	// delete, so an agent needs no Approval for it.
	ActionAlertAcknowledge = "serendip/alerts/acknowledge/action"
	// ActionChannelTest sends a channel's test message.
	ActionChannelTest = "serendip/notificationchannels/test/action"
	// ActionAllowPrivateDestination sets a channel's (or the heartbeat's)
	// allowance to reach a private address or to use plain HTTP. It's in
	// Contributor's NotActions, so only an Owner holds it: the allowance
	// lifts the check that keeps notifications off internal services.
	ActionAllowPrivateDestination = "serendip/notificationchannels/allowPrivateDestination/action"
)

// Incident actions beyond read, write and delete (specs/028-incidents
// plan decision 9), under serendip/incidents/* like the API's paths.
const (
	ActionIncidentsWrite        = "serendip/incidents/write"
	ActionIncidentCommentsWrite = "serendip/incidents/comments/write"
	// ActionIncidentCommentsDelete deletes anyone's comment. As in
	// Microsoft Sentinel, Contributor and Owner hold it and Incident
	// Responder doesn't.
	ActionIncidentCommentsDelete = "serendip/incidents/comments/delete"
)

// AI diagnosis actions (specs/029-ai-diagnosis plan decision 12).
// Investigations and chat conversations sit under serendip/incidents/*,
// like the API's paths; the AI connection is platform-wide.
const (
	// ActionInvestigationsRead reads investigations, and one's own chat
	// conversations. Reader has it through */read.
	ActionInvestigationsRead = "serendip/incidents/investigations/read"
	// ActionInvestigationsWrite starts, cancels and judges investigations,
	// drafts postmortems, and starts or writes in a chat.
	ActionInvestigationsWrite = "serendip/incidents/investigations/write"
	// ActionInvestigationsRun claims, renews, submits and releases an
	// investigation, and relays a chat's message deltas: what a runner
	// does. A run principal holds it only at its own Investigation.
	ActionInvestigationsRun = "serendip/incidents/investigations/run"
	// ActionInvestigationsAccess raises an investigation's or one's own
	// chat's access level to cluster reads (plan decision 18). It's a
	// person's act: the agent guardrails deny it whatever the roles say
	// (personOnly), and a run, being read-only, never holds it.
	ActionInvestigationsAccess = "serendip/incidents/investigations/access/action"
	// ActionAIConnectionRead reads the AI connection's settings.
	ActionAIConnectionRead = "serendip/ai/connection/read"
	// ActionAIConnectionWrite changes the AI connection. It's in
	// Contributor's NotActions and decided at "/", so only an Owner at
	// "/" holds it: the connection says where incident data is sent.
	ActionAIConnectionWrite = "serendip/ai/connection/write"
	// ActionAISettingsRead reads the AI settings (the masking classes).
	ActionAISettingsRead = "serendip/ai/settings/read"
	// ActionAISettingsWrite changes the AI settings. Like the connection
	// it's in Contributor's NotActions and decided at "/", so only an
	// Owner at "/" holds it: turning a masking class off sends more
	// incident data to a runner.
	ActionAISettingsWrite = "serendip/ai/settings/write"
	// ActionInsightsSettingsRead reads the insights settings (currency,
	// kWh price, node watts, the CPU/memory weight; spec 030).
	ActionInsightsSettingsRead = "serendip/insightssettings/read"
	// ActionInsightsSettingsWrite changes the insights settings. It's in
	// Contributor's NotActions and decided at "/", so only an Owner at "/"
	// holds it: the settings price every Project's costs.
	ActionInsightsSettingsWrite = "serendip/insightssettings/write"
	// ActionSecretsSettingsRead reads the Secrets capability's settings
	// (spec 036: whether workloads' access is audited).
	ActionSecretsSettingsRead = "serendip/secretssettings/read"
	// ActionSecretsSettingsWrite changes them. It's outside
	// serendip/secrets/*, so Secrets Officer doesn't hold it, in
	// Contributor's NotActions and decided at "/", so only an Owner at "/"
	// holds it: the audit covers every Project's workloads.
	ActionSecretsSettingsWrite = "serendip/secretssettings/write"
	// ActionExpensesWrite and ActionExpensesDelete enter and remove
	// expenses (spec 030). Like the insights settings they're in
	// Contributor's NotActions and decided at "/": an expense is the
	// platform's spending, entered by an Owner at "/".
	ActionExpensesWrite  = "serendip/expenses/write"
	ActionExpensesDelete = "serendip/expenses/delete"
	// ActionCostsRead reads the cost analysis at a scope (spec 030 plan
	// decision 18): at "/", every line and node; below it, only the
	// scope's own Deployments. Reader's "*/read" covers it.
	ActionCostsRead = "serendip/costs/read"
	// ActionDeliveriesRead reads delivery records and the delivery
	// insights (spec 030 plan decision 18), decided at the Application
	// or, for a Project's Applications side by side, the Project. Reader's
	// "*/read" covers it.
	ActionDeliveriesRead = "serendip/deliveries/read"
)

// Node actions (specs/031-small-3-more-nodes plan decisions 3, 4), under
// serendip/nodes/*, serendip/joininvitations/* and
// serendip/topologyplans/* like the API's paths. Node writes, node
// actions and plans are in Contributor's NotActions and decided at "/",
// so only an Owner at "/" holds them, as for expenses: they change which
// machines the cluster runs on. (Azure: Contributor doesn't manage Arc
// machines' onboarding; Azure Connected Machine Resource Administrator
// does.) Reader's "*/read" reads nodes,
// invitations and plans.
const (
	ActionNodesRead   = "serendip/nodes/read"
	ActionNodesWrite  = "serendip/nodes/write"
	ActionNodesDelete = "serendip/nodes/delete"
	// ActionNodeActions covers join, rejectJoin, cordon, uncordon, drain,
	// remove and revokeCredential (serendip/nodes/<verb>/action).
	ActionNodeActions = "serendip/nodes/*/action"
	// ActionNodeJoin lets a machine that asked to join do so (a join
	// Approval).
	ActionNodeJoin             = "serendip/nodes/join/action"
	ActionNodeCordon           = "serendip/nodes/cordon/action"
	ActionNodeUncordon         = "serendip/nodes/uncordon/action"
	ActionNodeDrain            = "serendip/nodes/drain/action"
	ActionNodeRemove           = "serendip/nodes/remove/action"
	ActionNodeRevokeCredential = "serendip/nodes/revokeCredential/action"
	// ActionNodeRejectJoin turns a machine's join request down.
	ActionNodeRejectJoin = "serendip/nodes/rejectJoin/action"
	// ActionNodeAgent covers what a machine's agent does on its own Node:
	// heartbeats, reports, claiming and finishing operations. Only Node
	// Agent (and Owner, through "*") holds it; Contributor doesn't, so a
	// person can't speak as a machine.
	ActionNodeAgent = "serendip/nodes/agent/*"
	// ActionJoinInvitations covers reading, creating and revoking join
	// invitations: what Node Onboarding holds.
	ActionJoinInvitations      = "serendip/joininvitations/*"
	ActionJoinInvitationsRead  = "serendip/joininvitations/read"
	ActionJoinInvitationsWrite = "serendip/joininvitations/write"
	// ActionJoinInvitationRevoke ends an invitation before it's used.
	ActionJoinInvitationRevoke = "serendip/joininvitations/revoke/action"
	ActionTopologyPlansRead    = "serendip/topologyplans/read"
	ActionTopologyPlansWrite   = "serendip/topologyplans/write"
	ActionTopologyPlansDelete  = "serendip/topologyplans/delete"
	// ActionAvailabilityRead reads the platform's availability per layer
	// (plan decision 14), decided at "/". Reader's "*/read" covers it.
	ActionAvailabilityRead = "serendip/availability/read"
	// ActionTopologyPlanActions covers apply and any later plan verb.
	ActionTopologyPlanActions = "serendip/topologyplans/*/action"
	ActionTopologyPlanApply   = "serendip/topologyplans/apply/action"
)

// Backup vault actions (specs/032-storage plan decisions 8 and 11), under
// serendip/backupvaults/* like the API's paths. Writes are decided at "/"
// and all but reading is in Contributor's NotActions, so only an Owner at
// "/" holds them: a vault says where every Project's data is sent.
const (
	ActionBackupVaultsWrite  = "serendip/backupvaults/write"
	ActionBackupVaultsDelete = "serendip/backupvaults/delete"
	// ActionBackupVaultActions covers the key's steps and any later verb.
	ActionBackupVaultActions = "serendip/backupvaults/*/action"
	// ActionBackupVaultCreateKey makes a vault's encryption key and shows
	// it once; ActionBackupVaultConfirmKey records that it was saved. Both
	// are person-only.
	ActionBackupVaultCreateKey  = "serendip/backupvaults/createKey/action"
	ActionBackupVaultConfirmKey = "serendip/backupvaults/confirmKey/action"
	// ActionBackupVaultSearch finds the backups in a vault and records them
	// in a Project. It shows names from every Project, and is person-only.
	ActionBackupVaultSearch = "serendip/backupvaults/search/action"
)

// Backup actions (specs/032-storage plan decision 11).
const (
	// ActionBackupPolicies covers everything on policies.
	ActionBackupPolicies = "serendip/backuppolicies/*"
	// ActionBackupPoliciesWrite is person-only.
	ActionBackupPoliciesWrite = "serendip/backuppolicies/write"
	// ActionRecoveryPointsWrite asks for a backup.
	ActionRecoveryPointsWrite = "serendip/recoverypoints/write"
	// ActionRecoveryPointsRestore takes a backup's files out of its vault.
	// It's needed at the backup, and for a new Volume at the Environment it
	// goes to.
	ActionRecoveryPointsRestore = "serendip/recoverypoints/restore/action"
	// ActionVolumesRestore replaces a Volume's data with a backup's, through
	// a restore Approval. It needs ActionRecoveryPointsRestore too.
	ActionVolumesRestore = "serendip/volumes/restore/action"
)

// Platform backup actions (specs/038-platform-backup plan decision 12), under
// serendip/platformbackups/* like the API's paths, and decided at "/". All
// but reading are in Contributor's NotActions, so only an Owner at "/" holds
// them: a platform backup holds every Secret and sign-in, and making one
// stops both services. All but reading are person-only too. (Azure: backing
// up a Key Vault needs its own backup permission, which Contributor on the
// vault doesn't give.)
const (
	ActionPlatformBackupPolicyRead   = "serendip/platformbackups/policy/read"
	ActionPlatformBackupPolicyWrite  = "serendip/platformbackups/policy/write"
	ActionPlatformBackupPolicyDelete = "serendip/platformbackups/policy/delete"
	// ActionPlatformBackupCreateKit makes the recovery kit and shows it
	// once; ActionPlatformBackupConfirmKit records that it was saved.
	ActionPlatformBackupCreateKit      = "serendip/platformbackups/policy/createKit/action"
	ActionPlatformBackupConfirmKit     = "serendip/platformbackups/policy/confirmKit/action"
	ActionPlatformRecoveryPointsRead   = "serendip/platformbackups/recoverypoints/read"
	ActionPlatformRecoveryPointsWrite  = "serendip/platformbackups/recoverypoints/write"
	ActionPlatformRecoveryPointsDelete = "serendip/platformbackups/recoverypoints/delete"
	// The review after a restore (plan decision 11): reading it, cancelling
	// an approved operation that hasn't run, and resuming. Reading is like
	// the other platform backup reads (Reader at "/" has it); cancelling
	// and resuming are Owner-only, by the NotActions below.
	ActionPlatformRestoreRead           = "serendip/platformbackups/restore/read"
	ActionPlatformRestoreCancelApproval = "serendip/platformbackups/restore/cancelApproval/action"
	ActionPlatformRestoreResume         = "serendip/platformbackups/restore/resume/action"
	// What Contributor's NotActions hold back.
	actionPlatformBackupsWrite   = "serendip/platformbackups/*/write"
	actionPlatformBackupsDelete  = "serendip/platformbackups/*/delete"
	actionPlatformBackupsActions = "serendip/platformbackups/*/action"
)

// Setup actions (specs/033-setup-wizard plan decision 9), decided at "/".
// Reading what setup chose is a read (Reader at "/" has it). Finishing it is
// in Contributor's NotActions, so only an Owner at "/" ends setup, as only
// an Owner may change the platform-wide settings it leads to. (Azure: what
// was deployed into a subscription, Microsoft.Resources/deployments/read, is
// a Reader's read.)
const (
	ActionSetupRead   = "serendip/setup/read"
	ActionSetupFinish = "serendip/setup/finish/action"
)

// HTTPS and certificate actions (specs/034-https plan decision 13), under
// serendip/platform/https/* and serendip/platform/certificates/* like the
// API's paths, and decided at "/". Reader reads both through "*/read";
// Contributor checks a draft. Changing either is an Owner's: the domain
// also says where sign-in sends its codes, so choosing it would let a
// Contributor reach an Owner's session (T022's security review), as the AI
// connection, which says where incident data goes, is an Owner's. An
// Owner's assistant may change them; no agent can hold Owner, so another
// agent only through a custom role an Owner grants. Removing an uploaded
// certificate is a delete with an Approval, a person's alone (agents.go). (Azure: App Service's Microsoft.Web/certificates/*
// and Microsoft.Web/sites/hostNameBindings/*, for the gateway; for the
// redirect URIs sign-in moves to, Entra's app registrations, which take the
// application's owner or an Application Administrator.)
const (
	ActionHTTPSRead  = "serendip/platform/https/read"
	ActionHTTPSWrite = "serendip/platform/https/write"
	// ActionHTTPSCheck checks a draft setting (its names resolve, the ACME
	// directory answers, the DNS credentials work) and changes nothing.
	ActionHTTPSCheck         = "serendip/platform/https/check/action"
	ActionCertificatesRead   = "serendip/platform/certificates/read"
	ActionCertificatesWrite  = "serendip/platform/certificates/write"
	ActionCertificatesDelete = "serendip/platform/certificates/delete"
)

// Protection actions (specs/035 plan decision 12), decided at "/". Reader
// reads the setting; changing whether the cluster refuses changes that
// aren't Serendip's is an Owner's, and a person's alone (agents.go). (Azure:
// a resource group's locks, Microsoft.Authorization/locks/*, which take an
// Owner or a User Access Administrator.)
const (
	ActionProtectionRead  = "serendip/platform/protection/read"
	ActionProtectionWrite = "serendip/platform/protection/write"
)

// Terminal actions (specs/035 plan decision 15). Both are in Contributor's
// NotActions: whoever is in a container can read every Secret given to it,
// which Contributor may not. (Azure: Microsoft.App/containerApps/exec/action,
// which Contributor has; Serendip is stricter.)
const (
	// ActionDeploymentTerminal opens a terminal in a running instance of a
	// Deployment. Only a person signed in themselves may (agents.go).
	ActionDeploymentTerminal = "serendip/deployments/terminal/action"
	// ActionEnvironmentAllowTerminals turns terminals on for an Environment.
	// Turning them off is an ordinary write.
	ActionEnvironmentAllowTerminals = "serendip/environments/allowTerminals/action"
)

// People and group actions (specs/040 plan decision 6), decided at "/". Owner
// has them, and User Administrator and Groups Administrator theirs. The roles
// for working on resources don't, reading included: the lists hold everyone's
// email, and what an AI run may read follows Reader. The two roles that assign
// roles read them, as they do the directory. All but reading are a person's
// alone (agents.go), and people.go has what a role by itself doesn't settle.
// (Azure: Entra ID's User Administrator and Groups Administrator.)
const (
	ActionPeopleRead         = "serendip/people/read"
	ActionPeopleWrite        = "serendip/people/write"
	ActionPeopleDelete       = "serendip/people/delete"
	ActionPeoplePasswordLink = "serendip/people/passwordLink/action"
	ActionPeopleBlock        = "serendip/people/block/action"
	ActionPeopleUnblock      = "serendip/people/unblock/action"
	ActionPeopleSignOut      = "serendip/people/signOut/action"
	ActionGroupsRead         = "serendip/groups/read"
	ActionGroupsWrite        = "serendip/groups/write"
	ActionGroupsDelete       = "serendip/groups/delete"
	// ActionGroupMembersWrite puts someone in a group;
	// ActionGroupMembersDelete takes them out.
	ActionGroupMembersWrite  = "serendip/groups/members/write"
	ActionGroupMembersDelete = "serendip/groups/members/delete"

	// ActionSignInSettingsRead reads what the sign-in page links to (plan
	// decision 10); ActionSignInSettingsWrite changes it, an Owner's alone.
	ActionSignInSettingsRead  = "serendip/signinsettings/read"
	ActionSignInSettingsWrite = "serendip/signinsettings/write"

	actionPeople = "serendip/people/*"
	actionGroups = "serendip/groups/*"
)

// rootOnlyRoles act on the whole install, so anywhere but "/" they'd grant
// nothing.
var rootOnlyRoles = []string{UserAdministratorRoleID, GroupsAdministratorRoleID}

// RootOnly reports whether a role can be given only at "/".
func RootOnly(id string) bool { return slices.Contains(rootOnlyRoles, id) }

// PersonMayHold reports whether a role can be given to a person or a group:
// every one but Node Agent, which is a machine's own.
func PersonMayHold(id string) bool { return id != NodeAgentRoleID }

// builtInRoles mirror Azure's built-in roles of the same names and meaning
// (spec.md "Built-in roles").
var builtInRoles = map[string]resource.RoleDefinitionSpec{
	OwnerRoleID: {
		RoleName:    "Owner",
		Description: "Full access to resources at the scope, including assigning roles. No data actions: reading a Secret's value needs a Secrets role.",
		Permissions: []resource.Permission{{Actions: []string{"*"}}},
	},
	ContributorRoleID: {
		RoleName:    "Contributor",
		Description: "Create, change and delete resources at the scope. Can't assign roles, read Secret values, let a notification channel reach a private address, change the AI connection or AI settings, change the insights settings, the secrets settings or expenses, change nodes, topology plans, backup vaults or the platform's own backups, change the domain and certificates, change the cluster's protection, open a terminal in an app or allow terminals in an environment, see or manage people and groups, change the sign-in settings, or finish the first setup.",
		Permissions: []resource.Permission{{
			Actions: []string{"*"},
			NotActions: []string{"serendip/authorization/*/write", "serendip/authorization/*/delete", ActionAllowPrivateDestination, ActionAIConnectionWrite, ActionAISettingsWrite,
				ActionInsightsSettingsWrite, ActionSecretsSettingsWrite, ActionExpensesWrite, ActionExpensesDelete,
				ActionNodesWrite, ActionNodesDelete, ActionNodeActions, ActionNodeAgent, ActionTopologyPlansWrite, ActionTopologyPlansDelete, ActionTopologyPlanActions,
				ActionBackupVaultsWrite, ActionBackupVaultsDelete, ActionBackupVaultActions,
				actionPlatformBackupsWrite, actionPlatformBackupsDelete, actionPlatformBackupsActions, ActionSetupFinish,
				ActionHTTPSWrite, ActionCertificatesWrite, ActionCertificatesDelete, ActionProtectionWrite,
				ActionDeploymentTerminal, ActionEnvironmentAllowTerminals, actionPeople, actionGroups, ActionSignInSettingsWrite},
		}},
	},
	ReaderRoleID: {
		RoleName:    "Reader",
		Description: "Read resources at the scope, including Secret metadata. No changes, no Secret values, no logs or traces (Log Reader adds those).",
		Permissions: []resource.Permission{{Actions: []string{"*/read"}, NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead, ActionPeopleRead, ActionGroupsRead}}},
	},
	UserAccessAdministratorRoleID: {
		RoleName:    "User Access Administrator",
		Description: "Read everything and manage access (role assignments and custom roles) at the scope. Can't change resources or read logs or traces.",
		Permissions: []resource.Permission{{Actions: []string{"*/read", "serendip/authorization/*"}, NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead}}},
	},
	RBACAdministratorRoleID: {
		RoleName:    "Role Based Access Control Administrator",
		Description: "Create and remove role assignments at the scope, limited by the delegation on its own assignment. Can't read logs or traces.",
		Permissions: []resource.Permission{{Actions: []string{"*/read", ActionRoleAssignmentsWrite, ActionRoleAssignmentsDelete}, NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead}}},
	},
	LogReaderRoleID: {
		RoleName:    "Log Reader",
		Description: "Read resources at the scope, and Components' logs and traces. No changes, no Secret values.",
		Permissions: []resource.Permission{{Actions: []string{"*/read"}, NotActions: []string{ActionPeopleRead, ActionGroupsRead}}},
	},
	SecretsOfficerRoleID: {
		RoleName:    "Secrets Officer",
		Description: "Everything on Secrets at the scope, including reading and writing their values.",
		Permissions: []resource.Permission{{
			Actions:     []string{"serendip/secrets/*"},
			DataActions: []string{"serendip/secrets/value/*"},
		}},
	},
	IncidentResponderRoleID: {
		RoleName:    "Incident Responder",
		Description: "Read resources at the scope, and work Incidents: take, change status and severity, comment, write the postmortem, start and run AI investigations. No deletes and no other changes.",
		Permissions: []resource.Permission{{
			// Reader's, plus working Incidents: Microsoft Sentinel
			// Responder is Sentinel Reader plus incidents/* without
			// delete. Starting and running an investigation is part of
			// working an Incident (specs/029-ai-diagnosis decision 12).
			Actions:    []string{"*/read", ActionIncidentsWrite, ActionIncidentCommentsWrite, ActionInvestigationsWrite, ActionInvestigationsRun, ActionInvestigationsAccess},
			NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead, ActionPeopleRead, ActionGroupsRead},
		}},
	},
	NodeAgentRoleID: {
		RoleName:    "Node Agent",
		Description: "What a machine's agent does on its own Node: heartbeats, reports and its approved operations. Assignable only to a node, at its Node; Serendip assigns it when the node's credential is issued.",
		// Azure: an Arc machine's system-assigned managed identity, with
		// its role at the machine.
		Permissions: []resource.Permission{{Actions: []string{ActionNodeAgent}}},
	},
	NodeOnboardingRoleID: {
		RoleName:    "Node Onboarding",
		Description: "Create, read and revoke join invitations, and read nodes. Can't approve a join or change a node.",
		// Azure: Azure Connected Machine Onboarding.
		Permissions: []resource.Permission{{Actions: []string{ActionJoinInvitations, ActionNodesRead}}},
	},
	BackupContributorRoleID: {
		RoleName:    "Backup Contributor",
		Description: "Read resources at the scope, back up volumes, manage their backup policies and restore a backup to a new volume. Can't restore over a volume that exists, delete a backup, or keep fewer than there are, or change a backup vault. Using a vault also needs reading it, and stopping an app for a backup needs changing its deployment.",
		// Azure: Backup Contributor, which also can't delete a vault.
		Permissions: []resource.Permission{{
			Actions:    []string{"*/read", ActionBackupPolicies, ActionRecoveryPointsWrite, ActionRecoveryPointsRestore},
			NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead, ActionPeopleRead, ActionGroupsRead},
		}},
	},
	TerminalUserRoleID: {
		RoleName:    "Terminal User",
		Description: "Read resources at the scope, and open a terminal in a running app where its environment allows terminals. A terminal can read every Secret given to the app. No changes to resources, no logs or traces.",
		Permissions: []resource.Permission{{
			Actions:    []string{"*/read", ActionDeploymentTerminal},
			NotActions: []string{ActionComponentLogsRead, ActionComponentTracesRead, ActionPeopleRead, ActionGroupsRead},
		}},
	},
	UserAdministratorRoleID: {
		RoleName:    "User Administrator",
		Description: "Add, block, sign out and remove people, and make links to set a password. Can't do so to someone who manages access, people or groups: that takes an Owner. Can't give roles or change groups. Assignable only at \"/\".",
		Permissions: []resource.Permission{{Actions: []string{actionPeople, ActionGroupsRead}}},
	},
	GroupsAdministratorRoleID: {
		RoleName:    "Groups Administrator",
		Description: "Make, describe and delete groups, and add and remove their members. Adding someone to a group with roles also needs the right to give those roles, and taking them out or deleting it the right to remove them. Assignable only at \"/\".",
		Permissions: []resource.Permission{{Actions: []string{actionGroups, ActionPeopleRead}}},
	},
	SecretsUserRoleID: {
		RoleName:    "Secrets User",
		Description: "Read Secrets and their values at the scope. Can't change or delete them.",
		Permissions: []resource.Permission{{
			Actions:     []string{"serendip/secrets/read"},
			DataActions: []string{"serendip/secrets/value/read"},
		}},
	},
}

// BuiltInRoles returns the built-in role definitions by ID. The map is a
// copy; callers may not change the built-ins.
func BuiltInRoles() map[string]resource.RoleDefinitionSpec {
	return maps.Clone(builtInRoles)
}

// IsBuiltIn reports whether id names a built-in role.
func IsBuiltIn(id string) bool {
	_, ok := builtInRoles[id]
	return ok
}
