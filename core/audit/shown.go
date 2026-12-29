package audit

import (
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// shownFields is what an entry about each kind may show (spec 035 plan
// decision 8). A field that isn't here is named when it changes, without its
// values, so adding one to a kind shows nothing until it's listed.
//
// A line is a path and, when it isn't the plain value, how it's shown:
//
//	name       that it changed only (an environment variable)
//	host       a URL's host only (a webhook's path can be its key)
//	url        a URL without its sign-in, query and fragment
//	ref:<Kind> the ID of a resource, for those who may read that one
//	scope      a {kind, id}, likewise
//
// In a path, * is every key of a map and [] every element of a list.
//
// Never list free text people or tools write at length (descriptions, notes,
// comments, reports, logs), settings a provider defines, or anything meant to
// hold a value, key, token or password. An Approval's reason and the one-line
// titles and summaries are listed on purpose (RP-353): the entry is hard to
// understand without them. A kind with nothing to show still has
// its line: a test fails for one that's missing.
var shownFields = map[resource.Kind][]string{
	resource.KindOrganization: {},
	resource.KindTeam:         {},
	resource.KindProject:      {"spec.pipeline.paths[].from ref:Environment", "spec.pipeline.paths[].to[] ref:Environment"},
	resource.KindEnvironment:  {"spec.production", "spec.terminals", "spec.capabilityOverrides.*", "status.availability"},
	resource.KindSite:         {"spec.location"},
	resource.KindCluster:      {"spec.providerId ref:Provider"},

	resource.KindApplication: createdFrom(),
	resource.KindComponent: append(createdFrom(),
		"spec.image", "spec.env.* name",
		"spec.source.repository url", "spec.source.branch", "spec.source.path", "spec.source.dockerfile", "spec.source.homePage",
		"spec.source.credentialSecret ref:Secret", "spec.source.autoBuild",
		"spec.ports[].name", "spec.ports[].port", "spec.ports[].expose",
		"spec.dependencies[].env", "spec.dependencies[].component ref:Component", "spec.dependencies[].port",
		"spec.secretEnv[].env", "spec.secretEnv[].secret ref:Secret", "spec.secretEnv[].key",
		"spec.secretFiles.mountPath", "spec.secretFiles.files[].name", "spec.secretFiles.files[].secret ref:Secret", "spec.secretFiles.files[].key",
		"spec.volumes[].name", "spec.volumes[].mountPath", "spec.volumes[].sizeBytes", "spec.volumes[].storage",
		"status.image"),
	resource.KindDeployment: {"spec.component ref:Component", "spec.release", "spec.identity.type",
		"spec.overrides.env.* name", "spec.overrides.config.* name", "spec.overrides.traits.* name",
		"spec.overrides.secretEnv[].env", "spec.overrides.secretEnv[].secret ref:Secret", "spec.overrides.secretEnv[].key",
		"spec.overrides.secretFiles.mountPath", "spec.overrides.secretFiles.files[].name",
		"spec.overrides.secretFiles.files[].secret ref:Secret", "spec.overrides.secretFiles.files[].key",
		"spec.overrides.volumes[].name", "spec.overrides.volumes[].sizeBytes", "spec.overrides.volumes[].storage",
		"status.release", "status.rollingOut",
		// A terminal session's start and end (sqlite.Terminals), never what
		// was typed or shown.
		"terminal.session", "terminal.instance", "terminal.container", "terminal.endedBecause", "terminal.seconds", "terminal.processesMayRemain"},
	resource.KindBuild: {"spec.commit", "spec.cancel", "status.phase", "status.commit", "status.image"},
	resource.KindVolume: {"spec.sizeBytes", "spec.component ref:Component", "spec.environment ref:Environment", "spec.name", "spec.storage",
		"status.attachedTo ref:Deployment"},
	resource.KindTemplate:        {"spec.displayName"},
	resource.KindTemplateVersion: {"spec.template ref:Template", "spec.version"},

	resource.KindSecret:          {"spec.path", "status.valueVersion"},
	resource.KindSecretsSettings: {"spec.workloadAudit"},

	resource.KindCapability: {"spec.required", "spec.providers", "spec.default", "spec.title", "spec.chosenAt"},
	resource.KindProvider:   {"spec.capabilities", "spec.availability"},
	resource.KindProviderInstance: {"spec.capabilityId", "spec.providerId", "spec.environmentId ref:Environment",
		"spec.config.* name", "spec.settings.* name"},

	resource.KindRoleDefinition: {"spec.roleName", "spec.permissions[].actions", "spec.permissions[].notActions",
		"spec.permissions[].dataActions", "spec.permissions[].notDataActions", "spec.assignableScopes[] scope"},
	resource.KindRoleAssignment: {"spec.principal.type", "spec.principal.id", "spec.roleDefinitionId", "spec.scope scope",
		"spec.delegation.roleDefinitionIds", "spec.delegation.principalTypes"},
	resource.KindPersonAccess: {"spec.blocked", "spec.removed"},
	// What's at the identity provider (sqlite.DirectoryRecords).
	resource.KindPerson:          {"spec.username", "spec.name", "change.what", "change.state"},
	resource.KindGroup:           {"spec.description", "change.what", "change.state"},
	resource.KindGroupMembership: {"spec.group ref:Group", "spec.person ref:Person", "change.what", "change.state"},
	resource.KindSignInSettings:  {"spec.privacyUrl url", "spec.termsUrl url"},
	resource.KindApproval: {"spec.action.verb", "spec.action.target scope", "spec.action.cascade", "spec.action.role",
		"spec.action.address", "spec.action.recoveryPoint ref:RecoveryPoint", "spec.reason", "status.phase", "status.decision.byPolicy"},

	resource.KindAlertRule: {"spec.environmentId ref:Environment", "spec.severity", "spec.summary", "spec.channelIds[] ref:NotificationChannel",
		"spec.intervalMinutes", "spec.enabled", "spec.builtIn",
		"spec.incidents.create", "spec.incidents.grouping", "spec.incidents.windowMinutes", "spec.incidents.investigate",
		"spec.condition.type",
		"spec.condition.metric.metric", "spec.condition.metric.as", "spec.condition.metric.above", "spec.condition.metric.forMinutes",
		"spec.condition.restarts.above", "spec.condition.restarts.windowMinutes",
		"spec.condition.logMatch.text name", "spec.condition.logMatch.above", "spec.condition.logMatch.windowMinutes",
		"spec.condition.packageDisk.percentOfBudget",
		"spec.condition.requestErrorRate.abovePercent", "spec.condition.requestErrorRate.minRequests", "spec.condition.requestErrorRate.windowMinutes",
		"spec.condition.requestLatency.percentile", "spec.condition.requestLatency.aboveMs", "spec.condition.requestLatency.windowMinutes",
		"spec.condition.traceErrors.above", "spec.condition.traceErrors.windowMinutes",
		"spec.condition.nodeHealth.nodeId ref:Node", "spec.condition.nodeHealth.forMinutes",
		"spec.condition.backupHealth.volume ref:Volume",
		"status.silence.until", "status.silence.by"},
	resource.KindAlert: {"spec.ruleId ref:AlertRule", "spec.componentId ref:Component", "spec.environmentId ref:Environment", "spec.nodeId ref:Node",
		"spec.severity", "spec.summary", "status.state", "status.acknowledged.by", "status.incidentId ref:Incident"},
	resource.KindNotificationChannel: {"spec.type", "spec.minSeverity", "spec.default",
		"spec.telegram.botTokenSecretId ref:Secret", "spec.email.smtpServerId ref:SMTPServer",
		"spec.webhook.url host", "spec.webhook.host", "spec.webhook.urlSecretId ref:Secret", "spec.webhook.signingSecretId ref:Secret"},
	resource.KindSMTPServer: {"spec.host", "spec.port", "spec.tls", "spec.usernameSecretId ref:Secret", "spec.passwordSecretId ref:Secret"},
	resource.KindHeartbeat:  {"spec.urlSecretId ref:Secret", "spec.host", "spec.method", "spec.intervalMinutes"},

	resource.KindIncident: {"spec.title", "spec.severity", "spec.status", "spec.owner", "spec.classification", "spec.affected[] scope",
		"status.number"},
	resource.KindIncidentComment: {},
	resource.KindInvestigation: {"spec.purpose", "spec.trigger", "spec.windowMinutes", "spec.runner", "spec.access",
		"status.state", "status.accessBy"},
	// Never in the activity log (Listed), whatever a line here said.
	resource.KindIncidentConversation: {},
	resource.KindIncidentMessage:      {},
	resource.KindAIConnection: {"spec.enabled", "spec.baseURL host", "spec.model", "spec.apiKeySecret ref:Secret", "spec.contextTokens",
		"spec.timeoutMinutes", "spec.source"},
	resource.KindAISettings: {"spec.mask.emails", "spec.mask.publicIPs", "spec.mask.tokens"},

	resource.KindInsightsSettings: {"spec.currency", "spec.kWhPrice", "spec.nodeWatts.*", "spec.cpuWeightPercent", "spec.completeCoveragePercent",
		"spec.minForecastHours", "spec.deployReadyMinutes"},
	resource.KindExpense: {"spec.type", "spec.category", "spec.amount", "spec.salvage", "spec.lifetimeMonths", "spec.from", "spec.until",
		"spec.nodeLinks[].nodeName", "spec.nodeLinks[].from", "spec.nodeLinks[].until"},
	resource.KindBudget: {"spec.amount", "spec.thresholds[].percent", "spec.thresholds[].type", "spec.channelIds[] ref:NotificationChannel"},

	resource.KindNode:           {"spec.role", "spec.address", "spec.schedulable", "spec.drain", "spec.remove", "status.phase"},
	resource.KindJoinInvitation: {"spec.expiresAt", "spec.role", "status.phase", "status.usedBy ref:Node"},
	resource.KindTopologyPlan:   {"spec.goal", "spec.steps[].action", "spec.steps[].nodeId ref:Node", "status.phase", "status.current"},
	// Its parameters and results are the agent's own business.
	resource.KindNodeOperation: {"spec.type", "spec.approvalId ref:Approval", "spec.planId ref:TopologyPlan", "status.phase"},

	resource.KindBackupVault: {"spec.endpoint url", "spec.bucket", "spec.prefix", "spec.region", "spec.accessKeySecretId ref:Secret",
		"spec.secretKeySecretId ref:Secret", "spec.encryptionKeySecretId ref:Secret", "status.keyConfirmed",
		"platformBackupMark.heldSince", "platformBackupMark.takenBy"},
	resource.KindBackupPolicy: append(schedule(), "spec.consistency"),
	resource.KindRecoveryPoint: {"spec.volume ref:Volume", "spec.vault ref:BackupVault", "spec.consistency", "spec.component ref:Component",
		"spec.environment ref:Environment", "spec.volumeName", "spec.policy ref:BackupPolicy", "status.phase", "status.sizeBytes"},
	resource.KindPlatformBackupPolicy: schedule(),
	resource.KindPlatformRecoveryPoint: {"spec.vault ref:BackupVault", "spec.scheduled", "status.phase",
		"platformRestore.backupAt", "platformRestore.restoredAt", "platformRestore.resumedAt", "platformRestore.resumedBy"},

	resource.KindHTTPS: {"spec.domainSource", "spec.domain", "spec.certificateSource", "spec.acme.directory url", "spec.acme.dns.provider",
		"spec.acme.dns.credentialsSecret ref:Secret", "spec.acme.dns.settings.* name", "credentials.* name",
		"imported.names", "imported.issuer", "imported.notBefore", "imported.notAfter", "imported.importedBy"},
	resource.KindImportedCertificate: {},
	resource.KindProtection:          {"mode", "inCluster"},
	resource.KindSetup: {"setup.state", "setup.confirmedBy", "setup.finishedBy", "setup.adopted", "setup.choices.profile",
		"setup.choices.providers.*", "setup.choices.packages", "setup.choices.adminUsername",
		"setup.choices.https.domainSource", "setup.choices.https.domain", "setup.choices.https.certificateSource",
		"firstAdministrator.username", "firstAdministrator.passwordSource"},

	// What Serendip notes that isn't a resource.
	KindNodeCredential:     {"issuedAt", "revokedAt"},
	KindAgentChannel:       {},
	KindNetworkVisibility:  {},
	KindClusterCredential:  {"certificate", "validFrom", "validUntil"},
	KindSignInPage:         {"design", "passwordAgain"},
	KindIdentityCredential: {"secret", "state"},
	KindIdentitySetup:      {"what", "state"},
}

// Kinds only audit rows have: what they're about isn't a resource.
const (
	// KindNodeCredential is a Node's credential, under the Node's ID.
	KindNodeCredential resource.Kind = "NodeCredential"
	// KindAgentChannel is how nodes' agents reach Serendip.
	KindAgentChannel resource.Kind = "AgentChannel"
	// KindNetworkVisibility is whether apps' requests can be seen.
	KindNetworkVisibility resource.Kind = "NetworkVisibility"
	// KindClusterCredential is Serendip's own certificate in the cluster.
	KindClusterCredential resource.Kind = "ClusterCredential"
	// KindSignInPage is the look Serendip gives the identity provider's page.
	KindSignInPage resource.Kind = "SignInPage"
	// KindIdentityCredential is Serendip's own sign-in at the identity
	// provider; its row names where the secret is, never the secret.
	KindIdentityCredential resource.Kind = "IdentityCredential"
	// KindIdentitySetup is what Serendip sets up in the identity provider
	// for people and sign-in.
	KindIdentitySetup resource.Kind = "IdentitySetup"
)

// createdFrom is where a template's resource came from. Its parameters are
// what a person typed into the form.
func createdFrom() []string {
	return []string{"spec.createdFrom.templateName", "spec.createdFrom.version"}
}

func schedule() []string {
	return []string{"spec.vault ref:BackupVault", "spec.schedule.frequency", "spec.schedule.weekday", "spec.schedule.at", "spec.schedule.timeZone",
		"spec.keep", "spec.enabled"}
}

// showAs is how a listed field is shown.
type showAs int

const (
	showNone showAs = iota // not a listed field: one above it, or nothing
	showValue
	showName
	showHost
	showURL
	showRef
	showScope
)

// shownNode is one step of the listed paths.
type shownNode struct {
	kids map[string]*shownNode
	any  *shownNode // every key of a map
	elem *shownNode // every element of a list
	show showAs
	ref  resource.Kind
}

// child is the step for a key, or nil when the list doesn't go there.
func (n *shownNode) child(key string) *shownNode {
	if n == nil {
		return nil
	}
	if k := n.kids[key]; k != nil {
		return k
	}
	return n.any
}

var shownTrees = func() map[resource.Kind]*shownNode {
	out := make(map[resource.Kind]*shownNode, len(shownFields))
	for kind, lines := range shownFields {
		root := &shownNode{}
		for _, l := range lines {
			if err := root.add(l); err != nil {
				panic(fmt.Sprintf("audit: shown fields of %s: %v", kind, err))
			}
		}
		out[kind] = root
	}
	return out
}()

func (n *shownNode) add(line string) error {
	path, how, _ := strings.Cut(line, " ")
	for step := range strings.SplitSeq(path, ".") {
		name, list := strings.CutSuffix(step, "[]")
		if name == "*" {
			if n.any == nil {
				n.any = &shownNode{}
			}
			n = n.any
		} else {
			if n.kids == nil {
				n.kids = map[string]*shownNode{}
			}
			if n.kids[name] == nil {
				n.kids[name] = &shownNode{}
			}
			n = n.kids[name]
		}
		if list {
			if n.elem == nil {
				n.elem = &shownNode{}
			}
			n = n.elem
		}
	}
	ref, isRef := strings.CutPrefix(how, "ref:")
	switch {
	case isRef:
		n.show, n.ref = showRef, resource.Kind(ref)
	case how == "":
		n.show = showValue
	case how == "name":
		n.show = showName
	case how == "host":
		n.show = showHost
	case how == "url":
		n.show = showURL
	case how == "scope":
		n.show = showScope
	default:
		return fmt.Errorf("%q: unknown way to show it", line)
	}
	return nil
}
