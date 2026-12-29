package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// Mux is where a handler registers its routes: a plain *http.ServeMux in
// unit tests, or NewServer's authorizing mux, which refuses any route
// without an entry in the route table.
type Mux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// targetKind says how a route finds the scope it's decided at
// (specs/017-authorization plan.md decision 3).
type targetKind int

const (
	// targetResource is the resource named by {id}.
	targetResource targetKind = iota
	// targetParent is the would-be parent of a created resource: each of
	// the body's ownerRefs, or "/" when there are none.
	targetParent
	// targetRoot is "/": platform-wide reads and settings.
	targetRoot
	// targetGraph is the resource named by {kind} and {id}.
	targetGraph
	// targetAssignmentBody is a role assignment's scope, from the body.
	targetAssignmentBody
	// targetRoleBody is each assignable scope of a custom role, from the
	// body: creating a role needs write wherever it could be assigned.
	targetRoleBody
	// targetAssignment is the scope of the role assignment named by {id}.
	targetAssignment
	// targetRole is each assignable scope of the custom role named by
	// {id}.
	targetRole
	// targetRoleChange is each scope the custom role named by {id} is
	// assignable at now, and each one the body gives it.
	targetRoleChange
	// targetApprovalBody is the delete an approval request asks for, from
	// the body: the same checks as the DELETE itself (spec 019).
	targetApprovalBody
	// targetApprovalDecide is the delete the approval named by {id} asks
	// for, as it stands now: an approver must be allowed it themselves.
	targetApprovalDecide
	// targetApprovalRead is the approval named by {id}: read on its
	// target, or on the nearest owner that still exists.
	targetApprovalRead
	// targetSingleton is a kind's one resource, found by kind (the
	// heartbeat): there's no {id} in the path, so a DELETE's approval
	// names the singleton's ID as it stands. With none, it's decided at
	// "/" and the handler answers 404.
	targetSingleton
	// targetTemplateVersion is the version named by {id} (its Template)
	// and {version} (its label), so a delete's Approval names the version.
	// With none, it's decided at the Template, and the handler answers
	// 404 (or 400 for a built-in).
	targetTemplateVersion
	// targetIncidentComment is the comment named by {commentId}, beneath
	// the Incident named by {id} (spec 028), so a delete's Approval names
	// the comment. A comment that isn't the Incident's is decided at the
	// Incident, and the handler answers 404.
	targetIncidentComment
	// targetInvestigation is the Investigation named by {iid}, beneath the
	// Incident named by {id} (spec 029). One that isn't the Incident's is
	// decided at the Incident, and the handler answers 404.
	targetInvestigation
	// targetConversation is the conversation named by {cid}, beneath the
	// Incident {id}; targetMessage the message {mid} beneath it (spec 029
	// plan decision 16). Either is decided at its owner when it isn't
	// beneath it.
	targetConversation
	targetMessage
	// targetCostScope is the cost analysis' scope, from the "scope" query
	// parameter (spec 030): "/" (or none), or Project/{id},
	// Application/{id} or Environment/{id}. Anything else is decided at
	// "/", and the handler answers 400.
	targetCostScope
	// targetDeliveryScope is the delivery routes' scope, from the query
	// (spec 030): the Application named by "application", else the
	// Project named by "project". Neither, or both, is decided at "/", and
	// the handler answers 400.
	targetDeliveryScope
	// targetDirectory is what's at the identity provider (spec 040): a
	// person or group named by {id}, or {person}'s membership of the group
	// {id}. All of it is decided at "/", and the audit names it.
	targetDirectory
)

// rule is one route's authorization requirement.
type rule struct {
	// authOnly routes need a caller and nothing more: anyone may ask who
	// they are (GET /v1/session).
	authOnly bool
	// list routes are fetched unchecked and filtered item by item to what
	// the caller may read (decision 4).
	list   bool
	action policy.Action
	target targetKind
	// kind is the resource kind a targetResource or targetParent route
	// is about.
	kind resource.Kind
	// allowNeedsApproval lets a NeedsApproval decision through, marked on
	// the context (needsApprovalFrom): an approval request is how such an
	// action is asked for. Everywhere else it is refused.
	allowNeedsApproval bool
	// builtInPublic lets anyone signed in through when {id} is a built-in
	// template's (spec 027 plan decision 5): they're starters, readable
	// like the built-in role definitions. Only on reads, and on using a
	// template, whose every write is checked by its handler.
	builtInPublic bool
	// readsOthers routes answer with other resources' details (an
	// Incident's timeline): the read filter goes on the context, as on a
	// graph route, and the handler passes each through it.
	readsOthers bool
	// setupOnly routes are setup's (spec 033): only the setup code's holder
	// may call them, and that caller may call nothing else.
	setupOnly bool
}

// resourcePaths maps each resource kind served under /v1 to its path
// segment, which is also its action namespace (decision 2):
// serendip/{path}/{read|write|delete}.
var resourcePaths = map[resource.Kind]string{
	resource.KindOrganization:        "organizations",
	resource.KindTeam:                "teams",
	resource.KindProject:             "projects",
	resource.KindEnvironment:         "environments",
	resource.KindSite:                "sites",
	resource.KindCluster:             "clusters",
	resource.KindNode:                "nodes",
	resource.KindApplication:         "applications",
	resource.KindComponent:           "components",
	resource.KindCapability:          "capabilities",
	resource.KindProvider:            "providers",
	resource.KindProviderInstance:    "provider-instances",
	resource.KindIncident:            "incidents",
	resource.KindAlertRule:           "alertrules",
	resource.KindNotificationChannel: "notificationchannels",
	resource.KindSMTPServer:          "smtpservers",
	resource.KindVolume:              "volumes",
	resource.KindSecret:              "secrets",
	resource.KindDeployment:          "deployments",
	resource.KindTemplate:            "templates",
	// Spec 030 (plan decision 18): expenses are at "/", Owner-only to
	// write; budgets are owned by a Project or by nothing.
	resource.KindExpense: "expenses",
	resource.KindBudget:  "budgets",
	// Spec 031 (plan decision 16): invitations and plans are at "/";
	// neither has generic updates or deletes (node_handler.go).
	resource.KindJoinInvitation: "joininvitations",
	resource.KindTopologyPlan:   "topologyplans",
	// Spec 032: where backups go, at "/".
	resource.KindBackupVault: "backupvaults",
	// Spec 032: a schedule, owned by the Volume it backs up.
	resource.KindBackupPolicy: "backuppolicies",
}

// nestedPaths are kinds served only beneath their owner's routes, with no
// generic create, update or delete routes of their own, but with their own
// action namespace: serendip/{path}/{verb}. A Build is triggered on its
// Component and goes with it (specs/022-builds plan decisions 5 and 11).
//
// Alerts are written only by serendipd, so they have reads and
// acknowledge but no generic writes; the heartbeat is a singleton at "/"
// with its own routes (specs/024-alerts plan decisions 9, 12 and 15).
var nestedPaths = map[resource.Kind]string{
	resource.KindBuild:     "builds",
	resource.KindAlert:     "alerts",
	resource.KindHeartbeat: "heartbeat",
	// A template's versions are published and deleted beneath it, and
	// never updated (spec 027 plan decision 1).
	resource.KindTemplateVersion: "templates/versions",
	// An Incident's comments are written and deleted beneath it (spec 028
	// plan decision 1), with their own write and delete actions.
	resource.KindIncidentComment: "incidents/comments",
	// An Incident's investigations (spec 029 plan decision 1).
	resource.KindInvestigation: "incidents/investigations",
	// A backup is asked for on its Volume and outlives it (spec 032).
	resource.KindRecoveryPoint: "recoverypoints",
	// Serendip's own backups (spec 038): the policy is a singleton, and
	// both share serendip/platformbackups/*.
	resource.KindPlatformBackupPolicy:  "platformbackups/policy",
	resource.KindPlatformRecoveryPoint: "platformbackups/recoverypoints",
	// The HTTPS setting and the uploaded certificate (spec 034): not
	// stored resources, served by their own routes; the certificate's
	// removal is a delete with an Approval naming it.
	resource.KindHTTPS:               "platform/https",
	resource.KindImportedCertificate: "platform/certificates",
	resource.KindProtection:          "platform/protection",
	// At the identity provider, not stored here (spec 040, ADR 0037). Their
	// deletes are a person's only, so no approval request names them.
	resource.KindPerson:          "people",
	resource.KindGroup:           "groups",
	resource.KindGroupMembership: "groups/members",
}

// approvableNested are the nestedPaths kinds an approval request may name:
// they have a DELETE route of their own.
var approvableNested = map[resource.Kind]bool{
	resource.KindTemplateVersion: true,
	resource.KindIncidentComment: true,
	resource.KindRecoveryPoint:   true,
	// DELETE /v1/platformbackup/backups/{id}.
	resource.KindPlatformRecoveryPoint: true,
}

// singletonKinds are the kinds with one resource per install, served by
// targetSingleton routes. They can be named by an approval request, like
// the kinds in resourcePaths.
var singletonKinds = map[resource.Kind]bool{
	resource.KindHeartbeat:            true,
	resource.KindPlatformBackupPolicy: true,
}

// personSingletons are singleton kinds whose delete is a person's only
// (core/policy's personOnly): targetSingleton finds the one resource for
// the Approval the delete records, but an approval request never names
// it, since an agent is refused outright and nothing would carry the
// request out (spec 034: the uploaded certificate).
var personSingletons = map[resource.Kind]bool{
	resource.KindImportedCertificate: true,
}

// actionPath is kind's action namespace, from resourcePaths or
// nestedPaths.
func actionPath(kind resource.Kind) (string, bool) {
	if p, ok := resourcePaths[kind]; ok {
		return p, true
	}
	p, ok := nestedPaths[kind]
	return p, ok
}

func authzAction(what, verb string) policy.Action {
	return policy.Action{Name: "serendip/authorization/" + what + "/" + verb}
}

// approvalsAction is decided at "/" when the approval a route names doesn't
// exist: only a "*" role holds it, so anyone else can't tell a missing
// approval from a forbidden one.
func approvalsAction(verb string) policy.Action {
	return policy.Action{Name: "serendip/approvals/" + verb}
}

func action(kind resource.Kind, verb string) policy.Action {
	if kind == resource.KindGroupMembership && verb == "read" {
		// Who's in a group is part of reading it; Reader's "*/read" would
		// pass a name of its own.
		return policy.Action{Name: policy.ActionGroupsRead}
	}
	p, _ := actionPath(kind)
	return policy.Action{Name: "serendip/" + p + "/" + verb}
}

// routeTable is the single source of every /v1 route's requirement. A
// route registered without an entry here panics at startup, and a test
// enumerates the registered routes, so a new route can't slip through
// unchecked (decision 2, acceptance criterion 9).
func routeTable() map[string]rule {
	t := map[string]rule{
		"GET /v1/session": {authOnly: true},
		// The catch-all only ever answers 404.
		"/": {authOnly: true},

		"GET /v1/readiness": {action: policy.Action{Name: "serendip/readiness/read"}, target: targetRoot},
		// A capability's default provider is a platform-wide setting.
		"GET /v1/capabilities/{name}/default": {action: policy.Action{Name: "serendip/capabilities/read"}, target: targetRoot},
		"PUT /v1/capabilities/{name}/default": {action: policy.Action{Name: "serendip/capabilities/write"}, target: targetRoot},

		// Read on the named resource; the action follows its kind.
		"GET /v1/graph/{kind}/{id}/children":     {target: targetGraph},
		"GET /v1/graph/{kind}/{id}/dependents":   {target: targetGraph},
		"GET /v1/graph/{kind}/{id}/blast-radius": {target: targetGraph},

		// Authorization itself (T006). Anyone may read role definitions and
		// ask what they may do: neither is secret, and someone with access
		// to one project still needs the role names to understand it. The
		// principals list is a directory, so its handler also requires
		// being able to assign roles somewhere (plan.md decision 2).
		"GET /v1/authorization/roleDefinitions":         {authOnly: true},
		"GET /v1/authorization/roleDefinitions/{id}":    {authOnly: true},
		"POST /v1/authorization/roleDefinitions":        {action: authzAction("roleDefinitions", "write"), target: targetRoleBody, kind: resource.KindRoleDefinition},
		"PUT /v1/authorization/roleDefinitions/{id}":    {action: authzAction("roleDefinitions", "write"), target: targetRoleChange, kind: resource.KindRoleDefinition},
		"DELETE /v1/authorization/roleDefinitions/{id}": {action: authzAction("roleDefinitions", "delete"), target: targetRole, kind: resource.KindRoleDefinition},
		"GET /v1/authorization/actions":                 {authOnly: true},
		"GET /v1/authorization/roleAssignments":         {list: true, kind: resource.KindRoleAssignment},
		"GET /v1/authorization/roleAssignments/{id}":    {action: authzAction("roleAssignments", "read"), target: targetAssignment, kind: resource.KindRoleAssignment},
		"POST /v1/authorization/roleAssignments":        {action: authzAction("roleAssignments", "write"), target: targetAssignmentBody, kind: resource.KindRoleAssignment},
		"DELETE /v1/authorization/roleAssignments/{id}": {action: authzAction("roleAssignments", "delete"), target: targetAssignment, kind: resource.KindRoleAssignment},
		"GET /v1/authorization/permissions":             {authOnly: true},
		"GET /v1/authorization/principals":              {authOnly: true},
		// Directory data, gated in the handler like the list above.
		"GET /v1/authorization/principals/person/{id}/groups": {authOnly: true},
		"GET /v1/authorization/directory":                     {authOnly: true},

		// Approvals (spec 019). A request is decided like the delete it asks
		// for; deciding needs that delete allowed; reading follows the
		// target. The actions here apply only when the approval is missing.
		"POST /v1/approvals":              {target: targetApprovalBody, allowNeedsApproval: true},
		"GET /v1/approvals":               {list: true, kind: resource.KindApproval},
		"GET /v1/approvals/{id}":          {action: approvalsAction("read"), target: targetApprovalRead, kind: resource.KindApproval},
		"POST /v1/approvals/{id}/approve": {action: approvalsAction("write"), target: targetApprovalDecide, kind: resource.KindApproval},
		"POST /v1/approvals/{id}/reject":  {action: approvalsAction("write"), target: targetApprovalDecide, kind: resource.KindApproval},

		// Declared dependencies and topology, and the platform (spec 020).
		"GET /v1/components/{id}/dependencies": {action: action(resource.KindComponent, "read"), target: targetResource, kind: resource.KindComponent},
		"GET /v1/applications/{id}/topology":   {action: action(resource.KindApplication, "read"), target: targetResource, kind: resource.KindApplication},
		// Filtered part by part by its handler, so someone with a role on one
		// Environment sees that one (spec 035 plan decision 3).
		"GET /v1/projects/{id}/overview": {list: true, kind: resource.KindProject},
		// It makes Serendip ask a registry, so it takes what creating an app
		// there takes, not a read (spec 035 item 48).
		"GET /v1/projects/{id}/imagePorts": {action: action(resource.KindComponent, "write"), target: targetResource, kind: resource.KindProject},
		"GET /v1/packages":                 {action: action(resource.KindProviderInstance, "read"), target: targetRoot},
		"GET /v1/packages/{name}":          {action: action(resource.KindProviderInstance, "read"), target: targetRoot},
		"GET /v1/platform":                 {action: policy.Action{Name: policy.ActionPlatformRead}, target: targetRoot},
		// A package's settings (spec 036) are its ProviderInstance's: written
		// as installing it is, at "/".
		"PUT /v1/packages/{name}": {action: action(resource.KindProviderInstance, "write"), target: targetRoot, kind: resource.KindProviderInstance},
		// What a Component can be configured with (spec 020).
		"GET /v1/components/{id}/schemas": {action: action(resource.KindComponent, "read"), target: targetResource, kind: resource.KindComponent},
		// What a Deployment runs as, and its logs, read live (spec 020);
		// logs are their own action, as they can hold sensitive data.
		"GET /v1/deployments/{id}/runtime": {action: policy.Action{Name: policy.ActionComponentRuntimeRead}, target: targetResource, kind: resource.KindDeployment},
		"GET /v1/deployments/{id}/events":  {action: policy.Action{Name: policy.ActionComponentRuntimeRead}, target: targetResource, kind: resource.KindDeployment},
		"GET /v1/deployments/{id}/logs":    {action: policy.Action{Name: policy.ActionComponentLogsRead}, target: targetResource, kind: resource.KindDeployment},
		// Terminals (spec 035 plan decision 14). The session's own checks go
		// further: the Environment's setting, and every 30 seconds again.
		"GET /v1/deployments/{id}/terminals":              terminalRule,
		"POST /v1/deployments/{id}/terminals":             terminalRule,
		"GET /v1/deployments/{id}/terminals/{sid}/output": terminalRule,
		"POST /v1/deployments/{id}/terminals/{sid}/input": terminalRule,
		"POST /v1/deployments/{id}/terminals/{sid}/size":  terminalRule,
		"POST /v1/deployments/{id}/terminals/{sid}/close": terminalRule,
		// Promote reads the source Deployment; the handler checks writing
		// deployments at the target Environment (spec 020).
		"POST /v1/deployments/{id}/promote": {action: action(resource.KindDeployment, "read"), target: targetResource, kind: resource.KindDeployment},

		// Builds (spec 022 plan decision 11): runs are decided at the
		// Build, which inherits from its Component; logs are the logs
		// action, as build output can carry secrets.
		"POST /v1/components/{id}/builds": {action: action(resource.KindBuild, "write"), target: targetResource, kind: resource.KindComponent},
		"GET /v1/components/{id}/builds":  {action: action(resource.KindBuild, "read"), target: targetResource, kind: resource.KindComponent},
		"GET /v1/builds/{id}":             {action: action(resource.KindBuild, "read"), target: targetResource, kind: resource.KindBuild},
		"POST /v1/builds/{id}/cancel":     {action: action(resource.KindBuild, "write"), target: targetResource, kind: resource.KindBuild},
		"GET /v1/builds/{id}/events":      {action: action(resource.KindBuild, "read"), target: targetResource, kind: resource.KindBuild},
		"GET /v1/builds/{id}/logs":        {action: policy.Action{Name: policy.ActionComponentLogsRead}, target: targetResource, kind: resource.KindBuild},

		// Stored logs and metrics (spec 023 plan decision 11). An
		// Application's search reads the Application here; its handler
		// keeps only the Deployments whose logs the caller may read.
		"GET /v1/deployments/{id}/logs/search":  {action: policy.Action{Name: policy.ActionComponentLogsRead}, target: targetResource, kind: resource.KindDeployment},
		"GET /v1/applications/{id}/logs/search": {action: action(resource.KindApplication, "read"), target: targetResource, kind: resource.KindApplication},
		"GET /v1/deployments/{id}/metrics":      {action: policy.Action{Name: policy.ActionObservabilityRead}, target: targetResource, kind: resource.KindDeployment},

		// Networking and traces (specs/025-networking plan decision 14).
		// Flows and traffic are connection metadata, read like metrics; an
		// Application's traffic reads the Application here, and its handler
		// keeps only the Deployments the caller may read metrics of. Traces
		// are their own data action, like logs.
		"GET /v1/networking":                        {action: policy.Action{Name: policy.ActionPlatformRead}, target: targetRoot},
		"GET /v1/deployments/{id}/flows":            {action: policy.Action{Name: policy.ActionObservabilityRead}, target: targetResource, kind: resource.KindDeployment},
		"GET /v1/applications/{id}/traffic":         {action: action(resource.KindApplication, "read"), target: targetResource, kind: resource.KindApplication},
		"GET /v1/deployments/{id}/traces":           {action: policy.Action{Name: policy.ActionComponentTracesRead}, target: targetResource, kind: resource.KindDeployment},
		"GET /v1/deployments/{id}/traces/{traceId}": {action: policy.Action{Name: policy.ActionComponentTracesRead}, target: targetResource, kind: resource.KindDeployment},

		"POST /v1/secrets/{id}/value": {action: policy.Action{Name: "serendip/secrets/value/write", Data: true}, target: targetResource, kind: resource.KindSecret},
		"GET /v1/secrets/{id}/value":  {action: policy.Action{Name: "serendip/secrets/value/read", Data: true}, target: targetResource, kind: resource.KindSecret},
		// A Secret's access log (spec 036): the audit's entries are logs,
		// so they need the logs action (Log Reader), as Key Vault's
		// diagnostic logs need Log Analytics Reader.
		"GET /v1/secrets/{id}/accesslog": {action: policy.Action{Name: policy.ActionComponentLogsRead}, target: targetResource, kind: resource.KindSecret},
		// Platform-wide: whether the cluster encrypts Secrets at rest
		// (spec 026). It names no Secret and no value.
		"GET /v1/secrets/status": {action: action(resource.KindSecret, "read"), target: targetRoot},
		// The Secrets capability's settings (spec 036): a singleton at "/",
		// written only by an Owner there, as Contributor's NotActions hold
		// the write back and Secrets Officer's serendip/secrets/* doesn't
		// reach it.
		"GET /v1/secrets/settings": {action: policy.Action{Name: policy.ActionSecretsSettingsRead}, target: targetRoot},
		"PUT /v1/secrets/settings": {action: policy.Action{Name: policy.ActionSecretsSettingsWrite}, target: targetRoot},
	}
	maps.Copy(t, alertingRoutes())
	maps.Copy(t, templateRoutes())
	maps.Copy(t, incidentRoutes())
	maps.Copy(t, aiRoutes())
	maps.Copy(t, insightsRoutes())
	maps.Copy(t, agentRouteRules())
	for kind, path := range resourcePaths {
		t["POST /v1/"+path] = rule{action: action(kind, "write"), target: targetParent, kind: kind}
		t["GET /v1/"+path] = rule{list: true, action: action(kind, "read"), kind: kind}
		t["GET /v1/"+path+"/{id}"] = rule{action: action(kind, "read"), target: targetResource, kind: kind}
		t["PUT /v1/"+path+"/{id}"] = rule{action: action(kind, "write"), target: targetResource, kind: kind}
		t["DELETE /v1/"+path+"/{id}"] = rule{action: action(kind, "delete"), target: targetResource, kind: kind}
	}
	// A ProviderInstance installs a platform-wide package (spec 020), so
	// writing one is decided at "/", whatever owner its body names: owning
	// it by a Project must not let that Project's Contributor install a
	// package for everyone (T016 security review). Its handler also refuses
	// any owner, so its delete, decided at the instance, inherits from "/"
	// alone.
	pi := resourcePaths[resource.KindProviderInstance]
	for _, route := range []string{"POST /v1/" + pi, "PUT /v1/" + pi + "/{id}"} {
		t[route] = rule{action: action(resource.KindProviderInstance, "write"), target: targetRoot, kind: resource.KindProviderInstance}
	}
	// SMTP servers are platform-only (their validation refuses an owner),
	// so writing one is decided at "/" whatever the body names, as for a
	// ProviderInstance.
	smtp := resourcePaths[resource.KindSMTPServer]
	for _, route := range []string{"POST /v1/" + smtp, "PUT /v1/" + smtp + "/{id}"} {
		t[route] = rule{action: action(resource.KindSMTPServer, "write"), target: targetRoot, kind: resource.KindSMTPServer}
	}
	// Expenses are platform-wide (their validation refuses an owner), so
	// writing one is decided at "/" whatever the body names, as for an
	// SMTP server (spec 030 plan decision 18).
	ex := resourcePaths[resource.KindExpense]
	for _, route := range []string{"POST /v1/" + ex, "PUT /v1/" + ex + "/{id}"} {
		t[route] = rule{action: action(resource.KindExpense, "write"), target: targetRoot, kind: resource.KindExpense}
	}
	// Nodes, invitations and plans are the platform's (spec 031 plan
	// decision 4): their writes and actions are decided at "/", or at the
	// Node, which inherits from "/" alone.
	t["POST /v1/"+resourcePaths[resource.KindNode]] = rule{action: action(resource.KindNode, "write"), target: targetRoot, kind: resource.KindNode}
	t["POST /v1/"+resourcePaths[resource.KindJoinInvitation]] = rule{action: action(resource.KindJoinInvitation, "write"), target: targetRoot, kind: resource.KindJoinInvitation}
	// Invitations are created and revoked, plans only read: neither has
	// the generic updates or deletes (node_handler.go).
	for _, route := range []string{"PUT /v1/joininvitations/{id}", "DELETE /v1/joininvitations/{id}",
		"POST /v1/topologyplans", "PUT /v1/topologyplans/{id}", "DELETE /v1/topologyplans/{id}"} {
		delete(t, route)
	}
	maps.Copy(t, nodeRoutes())
	maps.Copy(t, backupVaultRoutes())
	maps.Copy(t, recoveryPointRoutes())
	maps.Copy(t, platformBackupRoutes())
	maps.Copy(t, platformRestoreRoutes())
	maps.Copy(t, setupRoutes())
	maps.Copy(t, setupRestoreRoutes())
	maps.Copy(t, httpsRoutes())
	maps.Copy(t, protectionRoutes())
	maps.Copy(t, activityRoutes())
	maps.Copy(t, peopleRoutes())
	// Built-in templates are readable by anyone signed in (spec 027 plan
	// decision 5); a stored one is read at its scope as usual.
	tp := resourcePaths[resource.KindTemplate]
	t["GET /v1/"+tp+"/{id}"] = rule{action: action(resource.KindTemplate, "read"), target: targetResource, kind: resource.KindTemplate, builtInPublic: true}
	return t
}

// templateRoutes are spec 027's version routes (plan decisions 1 and 5),
// decided at the Template, which a version inherits from; a delete is
// decided at the version itself, so its Approval names it.
func templateRoutes() map[string]rule {
	tmpl, ver := resource.KindTemplate, resource.KindTemplateVersion
	return map[string]rule{
		"GET /v1/templates/{id}/versions":              {action: action(ver, "read"), target: targetResource, kind: tmpl, builtInPublic: true},
		"GET /v1/templates/{id}/versions/{version}":    {action: action(ver, "read"), target: targetResource, kind: tmpl, builtInPublic: true},
		"POST /v1/templates/{id}/versions":             {action: action(ver, "write"), target: targetResource, kind: tmpl},
		"DELETE /v1/templates/{id}/versions/{version}": {action: action(ver, "delete"), target: targetTemplateVersion, kind: ver},
		// Using a template needs reading its versions (Azure:
		// templateSpecs/versions/read); every resource it makes is then
		// admitted as its own route would (template_create.go).
		"POST /v1/templates/{id}/preview": {action: action(ver, "read"), target: targetResource, kind: tmpl, builtInPublic: true},
		"POST /v1/templates/{id}/create":  {action: action(ver, "read"), target: targetResource, kind: tmpl, builtInPublic: true},
	}
}

// incidentRoutes are spec 028's routes beyond the generic CRUD on
// incidents (plan decisions 9 and 10). Status changes and Alerts are
// writes on the Incident; adding or removing an Alert also needs read on
// it, checked by the handler. Comments are decided at the Incident, which
// they inherit from, except an edit or delete, decided at the comment.
func incidentRoutes() map[string]rule {
	inc, com, inv := resource.KindIncident, resource.KindIncidentComment, resource.KindInvestigation
	conv, msg := resource.KindIncidentConversation, resource.KindIncidentMessage
	runAction := policy.Action{Name: policy.ActionInvestigationsRun}
	return map[string]rule{
		"POST /v1/incidents/{id}/status":                 {action: action(inc, "write"), target: targetResource, kind: inc},
		"POST /v1/incidents/{id}/alerts":                 {action: action(inc, "write"), target: targetResource, kind: inc},
		"GET /v1/incidents/{id}/timeline":                {action: action(inc, "read"), target: targetResource, kind: inc, readsOthers: true},
		"GET /v1/incidents/{id}/comments":                {action: action(inc, "read"), target: targetResource, kind: inc},
		"POST /v1/incidents/{id}/comments":               {action: action(com, "write"), target: targetResource, kind: inc},
		"PUT /v1/incidents/{id}/comments/{commentId}":    {action: action(com, "write"), target: targetIncidentComment, kind: com},
		"DELETE /v1/incidents/{id}/comments/{commentId}": {action: action(com, "delete"), target: targetIncidentComment, kind: com},

		// A run's own routes (spec 029 plan decisions 2 and 6): the claim
		// is made with the runner's credential, the rest with the run
		// token, which core/policy allows only at its own Investigation.
		"POST /v1/incidents/{id}/investigations/{iid}/claim":   {action: runAction, target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/renew":   {action: runAction, target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/release": {action: runAction, target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/submit":  {action: runAction, target: targetInvestigation, kind: inv},

		// Investigations for people (plan decisions 10, 13 and 15). Apply
		// needs only read here: the prepared operation is served through
		// its own route as the caller, whose rule is the real check.
		"GET /v1/incidents/{id}/investigations":               {action: action(inv, "read"), target: targetResource, kind: inc},
		"POST /v1/incidents/{id}/investigations":              {action: action(inv, "write"), target: targetResource, kind: inc},
		"GET /v1/incidents/{id}/investigations/{iid}":         {action: action(inv, "read"), target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/cancel": {action: action(inv, "write"), target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/judge":  {action: action(inv, "write"), target: targetInvestigation, kind: inv},
		// Raising what a run may read (plan decision 18): person-only in
		// core/policy, so no agent or run passes it.
		"POST /v1/incidents/{id}/investigations/{iid}/access":                      {action: policy.Action{Name: policy.ActionInvestigationsAccess}, target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/investigations/{iid}/recommendations/{rid}/apply": {action: action(inv, "read"), target: targetInvestigation, kind: inv},
		"POST /v1/incidents/{id}/postmortem/draft":                                 {action: action(inv, "write"), target: targetResource, kind: inc},
		"GET /v1/incidents/{id}/history":                                           {action: action(inc, "read"), target: targetResource, kind: inc},

		// The chat card (plan decisions 12 and 16): investigations/read or
		// /write, then the handler's owner check (404 for anyone else). A
		// turn's runner claims with its own credential and writes with the
		// run token, which core/policy allows only at its own answer.
		"GET " + chatConversationsPath:                {action: action(inv, "read"), target: targetResource, kind: inc},
		"POST " + chatConversationsPath:               {action: action(inv, "write"), target: targetResource, kind: inc},
		"GET " + chatConversationPath:                 {action: action(inv, "read"), target: targetConversation, kind: conv},
		"POST " + chatConversationPath + "/access":    {action: policy.Action{Name: policy.ActionInvestigationsAccess}, target: targetConversation, kind: conv},
		"GET " + chatMessagesPath:                     {action: action(inv, "read"), target: targetConversation, kind: conv},
		"POST " + chatMessagesPath:                    {action: action(inv, "write"), target: targetConversation, kind: conv},
		"GET " + chatTurnPath:                         {action: action(inv, "read"), target: targetMessage, kind: msg},
		"GET " + chatTurnPath + "/stream":             {action: action(inv, "read"), target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/cancel":            {action: action(inv, "write"), target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/actions/{n}/apply": {action: action(inv, "read"), target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/claim":             {action: runAction, target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/renew":             {action: runAction, target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/deltas":            {action: runAction, target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/submit":            {action: runAction, target: targetMessage, kind: msg},
		"POST " + chatTurnPath + "/release":           {action: runAction, target: targetMessage, kind: msg},
	}
}

// aiRoutes are spec 029's AI settings (plan decisions 6, 8, 14 and 19).
// The connection and the masking classes are decided at "/": their writes
// are Owner-only, as
// Contributor's NotActions hold them back. The work poll needs only a
// caller: it answers only the jobs the caller may run.
func aiRoutes() map[string]rule {
	read, write := policy.Action{Name: policy.ActionAIConnectionRead}, policy.Action{Name: policy.ActionAIConnectionWrite}
	settingsRead, settingsWrite := policy.Action{Name: policy.ActionAISettingsRead}, policy.Action{Name: policy.ActionAISettingsWrite}
	return map[string]rule{
		"GET /v1/ai":                  {action: read, target: targetRoot},
		"GET /v1/ai/connection":       {action: read, target: targetRoot},
		"PUT /v1/ai/connection":       {action: write, target: targetRoot},
		"POST /v1/ai/connection/test": {action: write, target: targetRoot},
		"GET /v1/ai/work":             {authOnly: true},
		"GET /v1/ai/settings":         {action: settingsRead, target: targetRoot},
		"PUT /v1/ai/settings":         {action: settingsWrite, target: targetRoot},
	}
}

// insightsRoutes are spec 030's insights settings (plan decision 18), a
// singleton at "/": read with read at "/", written only by an Owner there,
// as Contributor's NotActions hold the write back. And its cost routes.
func insightsRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/insights/settings": {action: policy.Action{Name: policy.ActionInsightsSettingsRead}, target: targetRoot},
		"PUT /v1/insights/settings": {action: policy.Action{Name: policy.ActionInsightsSettingsWrite}, target: targetRoot},
		// The cost analysis is decided at its scope; the nodes are the
		// platform's, so they're decided at "/".
		"GET /v1/costs":       {action: policy.Action{Name: policy.ActionCostsRead}, target: targetCostScope, readsOthers: true},
		"GET /v1/costs/nodes": {action: policy.Action{Name: policy.ActionCostsRead}, target: targetRoot},
		// The delivery routes link Builds and Incidents: readsOthers puts
		// the read filter on the context, so only those the caller may
		// read are listed or counted (criterion 29).
		"GET /v1/deliveries":        {action: policy.Action{Name: policy.ActionDeliveriesRead}, target: targetDeliveryScope, readsOthers: true},
		"GET /v1/insights/delivery": {action: policy.Action{Name: policy.ActionDeliveriesRead}, target: targetDeliveryScope, readsOthers: true},
	}
}

// alertingRoutes are spec 024's routes beyond the generic CRUD on
// alertrules, notificationchannels and smtpservers (plan decisions 9, 12
// and 15). Writing a rule also needs read on each channel it names, and
// a channel's allowances need ActionAllowPrivateDestination: both are
// checked by the handlers (alerting_authz.go), which know the body.
func alertingRoutes() map[string]rule {
	rules, alerts := resource.KindAlertRule, resource.KindAlert
	channels, hb := resource.KindNotificationChannel, resource.KindHeartbeat
	return map[string]rule{
		// Silencing changes a rule's status, so both directions are
		// POSTs: a DELETE route is a delete, with its Approval.
		"POST /v1/alertrules/{id}/silence":   {action: policy.Action{Name: policy.ActionAlertRuleSilence}, target: targetResource, kind: rules},
		"POST /v1/alertrules/{id}/unsilence": {action: policy.Action{Name: policy.ActionAlertRuleSilence}, target: targetResource, kind: rules},

		// Alerts: lists are filtered to what the caller may read, Alert by
		// Alert (each inherits from its rule).
		"GET /v1/alerts":                   {list: true, action: action(alerts, "read"), kind: alerts},
		"GET /v1/alerts/summary":           {list: true, action: action(alerts, "read"), kind: alerts},
		"GET /v1/alerts/{id}":              {action: action(alerts, "read"), target: targetResource, kind: alerts},
		"POST /v1/alerts/{id}/acknowledge": {action: policy.Action{Name: policy.ActionAlertAcknowledge}, target: targetResource, kind: alerts},

		"POST /v1/notificationchannels/{id}/test": {action: policy.Action{Name: policy.ActionChannelTest}, target: targetResource, kind: channels},
		// Find chat reads the bot token for the caller, so it needs the
		// Secret's value read, as naming it in a channel does.
		"POST /v1/secrets/{id}/telegramchats": {action: policy.Action{Name: "serendip/secrets/value/read", Data: true}, target: targetResource, kind: resource.KindSecret},

		// The heartbeat, at "/" only.
		"GET /v1/heartbeat":       {action: action(hb, "read"), target: targetRoot, kind: hb},
		"PUT /v1/heartbeat":       {action: action(hb, "write"), target: targetRoot, kind: hb},
		"DELETE /v1/heartbeat":    {action: action(hb, "delete"), target: targetSingleton, kind: hb},
		"POST /v1/heartbeat/test": {action: action(hb, "write"), target: targetRoot, kind: hb},
	}
}

// authorizer decides every /v1 request against the policy engine.
type authorizer struct {
	engine *policy.Engine
	tree   ownership
	db     dbForAudit
	table  map[string]rule
	// approvals reads the approval an approval route names; exists says
	// whether a resource is still there (an approval outlives its target).
	approvals approvalReader
	exists    func(ctx context.Context, kind resource.Kind, id string) (bool, error)
	// singleton finds a singleton kind's one resource (targetSingleton).
	singleton func(ctx context.Context, kind resource.Kind) (id string, ok bool, err error)
	// templateVersion finds a stored version by Template and label
	// (targetTemplateVersion).
	templateVersion func(ctx context.Context, templateID, label string) (id string, ok bool, err error)
}

// approvalReader reads one approval.
type approvalReader interface {
	Get(ctx context.Context, id string) (resource.Approval, error)
}

// ownership is what the authorizer reads from the resource graph.
type ownership interface {
	// Owners returns a resource's direct owners.
	Owners(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
	// Descendants returns everything a resource owns, at any depth.
	Descendants(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

// dbForAudit writes the audit row of a refused mutation.
type dbForAudit func(ctx context.Context, kind resource.Kind, resourceID, decision string) error

func newAuthorizer(engine *policy.Engine, tree ownership, recordDenied dbForAudit, approvals approvalReader,
	exists func(ctx context.Context, kind resource.Kind, id string) (bool, error),
	singleton func(ctx context.Context, kind resource.Kind) (string, bool, error),
	templateVersion func(ctx context.Context, templateID, label string) (string, bool, error)) *authorizer {
	return &authorizer{engine: engine, tree: tree, db: recordDenied, table: routeTable(), approvals: approvals, exists: exists,
		singleton: singleton, templateVersion: templateVersion}
}

// authzMux registers routes on mux wrapped in their authorization check.
type authzMux struct {
	mux      *http.ServeMux
	a        *authorizer
	patterns []string
	// pause refuses writes while Serendip waits for a restore's review
	// (pauseGate); nil never does.
	pause *reconcile.Pause
	// setup refuses all but setup and readiness while the install waits
	// for its first setup (setupGateFor); nil never does.
	setup *reconcile.SetupGate
}

func (m *authzMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	ru, ok := m.a.table[pattern]
	if !ok {
		panic(fmt.Sprintf("api: route %q has no authorization rule (api/authz.go routeTable)", pattern))
	}
	m.patterns = append(m.patterns, pattern)
	m.mux.HandleFunc(pattern, asksFor(m.a.nodeGate(pattern, ru, runGate(pattern, ru, m.a.wrap(ru, setupGateFor(pattern, ru, m.setup, m.a.db, pauseGate(pattern, ru, m.pause, m.a.db, h)))))))
}

// callerKey carries the authenticated caller as the policy sees it.
type callerKey struct{}

func withCaller(ctx context.Context, p policy.Principal) context.Context {
	return context.WithValue(ctx, callerKey{}, p)
}

func callerFrom(ctx context.Context) (policy.Principal, bool) {
	p, ok := ctx.Value(callerKey{}).(policy.Principal)
	return p, ok && p.ID != ""
}

// readFilterKey carries the per-request "may the caller read this?" check
// that lists and graph results are filtered with.
type readFilterKey struct{}

type readFilter func(ctx context.Context, kind resource.Kind, id string) (bool, error)

// deciderKey carries a "may the caller do this there?" check for list
// handlers whose items aren't ordinary resources (role assignments).
type deciderKey struct{}

type decider func(ctx context.Context, act policy.Action, at resource.Scope) (bool, error)

// allowedAt answers through the request's decider, which the authorizer
// attaches to every route it lets through. Without one it refuses: a
// permission check never fails open (spec 020 T006 found a handler's extra
// check silently passing on a route that had none).
func allowedAt(ctx context.Context, act policy.Action, at resource.Scope) (bool, error) {
	d, ok := ctx.Value(deciderKey{}).(decider)
	if !ok {
		return false, nil
	}
	return d(ctx, act, at)
}

// withDecider lets a handler ask further "may the caller do this there?"
// questions of the policy engine (allowedAt).
func (a *authorizer) withDecider(ctx context.Context, caller policy.Principal) context.Context {
	return context.WithValue(ctx, deciderKey{}, decider(func(ctx context.Context, act policy.Action, at resource.Scope) (bool, error) {
		d, err := a.engine.Decide(ctx, caller, act, at)
		return d.Effect == policy.Allow, err
	}))
}

func (a *authorizer) wrap(ru rule, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reqID := audit.RequestIDFrom(r.Context())
		caller, ok := callerFrom(r.Context())
		if !ok {
			// Every /v1 route sits behind authMiddleware; no caller here
			// means a wiring mistake, so refuse rather than guess.
			WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", reqID)
			return
		}
		if isSetupCaller(caller) != ru.setupOnly {
			what := "the setup code opens setup's routes only"
			if ru.setupOnly {
				what = "this route needs the setup code (Authorization: Setup <code>)"
			}
			on := ru
			var id string
			on.kind, id = refusedOn(ru.kind, ru, r)
			a.refuse(w, r, on, id, errors.New(what))
			return
		}
		if ru.setupOnly {
			h(w, r)
			return
		}
		ctx := a.withDecider(r.Context(), caller)
		switch {
		case ru.authOnly, ru.builtInPublic && template.IsBuiltIn(r.PathValue("id")):
			h(w, r.WithContext(ctx))
			return
		case ru.list:
			ctx = context.WithValue(ctx, readFilterKey{}, readFilter(a.readable(caller)))
			// One page's approvals share targets and owners: each existence
			// check and decision is made once per request (T012 review).
			seen := map[resource.Scope]bool{}
			exists := func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
				s := resource.Scope{Kind: kind, ID: id}
				if ok, hit := seen[s]; hit {
					return ok, nil
				}
				ok, err := a.exists(ctx, kind, id)
				if err == nil {
					seen[s] = ok
				}
				return ok, err
			}
			decided := map[[2]resource.Scope]bool{}
			ctx = context.WithValue(ctx, approvalFilterKey{}, approvalFilter(func(ctx context.Context, ap resource.Approval) (bool, error) {
				at, err := a.approvalScope(ctx, ap, exists)
				if err != nil {
					return false, err
				}
				key := [2]resource.Scope{{Kind: ap.Spec.Action.Target.Kind}, at}
				if ok, hit := decided[key]; hit {
					return ok, nil
				}
				d, err := a.engine.Decide(ctx, caller, action(ap.Spec.Action.Target.Kind, "read"), at)
				if err != nil {
					return false, err
				}
				decided[key] = d.Effect == policy.Allow
				return decided[key], nil
			}))
			h(w, r.WithContext(ctx))
			return
		}

		checks, resourceID, err := a.checks(ctx, r, ru)
		var bad *badBody
		if errors.As(err, &bad) {
			// Refused here, never handed on: a body the check couldn't
			// read is a body whose owners were never checked.
			bad.write(w, r)
			return
		}
		var refused *refusal
		if errors.As(err, &refused) {
			a.refuse(w, r, ru, resourceID, refused.err)
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		decisions := make([]string, 0, len(checks))
		needsApproval := false
		for _, c := range checks {
			d, err := a.engine.Decide(ctx, caller, c.action, c.scope)
			if err != nil {
				a.fail(w, r, err)
				return
			}
			if d.Effect == policy.NeedsApproval && ru.allowNeedsApproval {
				needsApproval = true
			} else if d.Effect != policy.Allow {
				on := ru
				on.kind, resourceID = refusedCheck(ru.kind, resourceID, c, checks)
				a.deny(w, r.WithContext(ctx), on, c, resourceID, d)
				return
			}
			decisions = append(decisions, d.Describe(c.action, c.scope))
		}
		if needsApproval {
			ctx = context.WithValue(ctx, needsApprovalKey{}, true)
		}
		evidence := strings.Join(decisions, "; ")
		ctx = audit.WithPolicyDecision(ctx, evidence)
		if ru.target == targetGraph || ru.readsOthers {
			ctx = context.WithValue(ctx, readFilterKey{}, readFilter(a.readable(caller)))
		}
		if r.Method == http.MethodDelete {
			// Every delete records an Approval (constitution 5, spec 019):
			// policy allowed it, so policy approves it, and the store
			// writes it in the delete's own transaction.
			in := policyApproval(ctx, caller, ru, resourceID,
				ru.target != targetDirectory && r.URL.Query().Get("cascade") == "true", evidence)
			if in.Approval.Spec.Action.Cascade {
				// What a cascade removes must be what was just checked: a
				// child added since then would go without its own delete
				// being decided, so the store refuses a changed tree
				// (ErrStale, 409; T012 review).
				for _, c := range checks {
					in.ExpectedRadius = append(in.ExpectedRadius, c.scope)
				}
			}
			ctx = store.WithApproval(ctx, in)
			// The delete's audit rows name the Approval that allowed them,
			// as an executed request's do (spec 019 criterion 10).
			ctx = audit.WithPolicyDecision(ctx, fmt.Sprintf("approved: %s by policy (%s)", in.Approval.Metadata.ID, evidence))
			w = &approvalHeaderWriter{ResponseWriter: w, id: in.Approval.Metadata.ID}
		}
		h(w, r.WithContext(ctx))
	}
}

// badBody is a create or update body that can't be read for its owners.
// The request is refused with the same answer decodeBody gives: 413 when
// too large, otherwise 400.
type badBody struct{ err error }

func (b *badBody) Error() string { return b.err.Error() }

func (b *badBody) write(w http.ResponseWriter, r *http.Request) {
	var tooBig *http.MaxBytesError
	if errors.As(b.err, &tooBig) {
		writeTooLarge(w, r)
		return
	}
	WriteProblem(w, http.StatusBadRequest, "malformed request body", b.err.Error(), audit.RequestIDFrom(r.Context()))
}

// errUnknownKind is a graph route naming a kind the API doesn't serve.
var errUnknownKind = errors.New("unknown resource kind")

// check is one action that must be allowed at one scope.
type check struct {
	action policy.Action
	scope  resource.Scope
}

// checks resolves what a request must be allowed to do, and where, plus
// the resource ID for a denied-mutation audit row (decision 3).
func (a *authorizer) checks(ctx context.Context, r *http.Request, ru rule) ([]check, string, error) {
	id := r.PathValue("id")
	switch ru.target {
	case targetRoot:
		return []check{{ru.action, resource.RootScope}}, "", nil
	case targetDirectory:
		if ru.kind == resource.KindGroupMembership {
			id = resource.MembershipID(id, r.PathValue("person"))
		}
		return []check{{ru.action, resource.RootScope}}, id, nil
	case targetSingleton:
		sid, ok, err := a.singleton(ctx, ru.kind)
		if err != nil {
			return nil, "", err
		}
		if !ok {
			// Nothing to delete: decided at "/", and the handler answers
			// 404 to whoever may delete it.
			return []check{{ru.action, resource.RootScope}}, "", nil
		}
		out, err := a.deleteChecks(ctx, resource.Scope{Kind: ru.kind, ID: sid}, false)
		if err != nil {
			return nil, "", err
		}
		out[0].action = ru.action
		return out, sid, nil
	case targetTemplateVersion:
		vid, ok, err := a.templateVersion(ctx, id, r.PathValue("version"))
		if err != nil {
			return nil, "", err
		}
		if !ok {
			return []check{{ru.action, resource.Scope{Kind: resource.KindTemplate, ID: id}}}, "", nil
		}
		out, err := a.deleteChecks(ctx, resource.Scope{Kind: ru.kind, ID: vid}, false)
		if err != nil {
			return nil, "", err
		}
		out[0].action = ru.action
		return out, vid, nil
	case targetIncidentComment, targetInvestigation:
		kind, cid := resource.KindIncidentComment, r.PathValue("commentId")
		if ru.target == targetInvestigation {
			kind, cid = resource.KindInvestigation, r.PathValue("iid")
		}
		owners, err := a.tree.Owners(ctx, graph.ResourceRef{Kind: kind, ID: cid})
		if err != nil {
			return nil, "", err
		}
		if !slices.Contains(owners, graph.ResourceRef{Kind: resource.KindIncident, ID: id}) {
			return []check{{ru.action, resource.Scope{Kind: resource.KindIncident, ID: id}}}, "", nil
		}
		self := resource.Scope{Kind: kind, ID: cid}
		if r.Method != http.MethodDelete {
			return []check{{ru.action, self}}, cid, nil
		}
		out, err := a.deleteChecks(ctx, self, false)
		if err != nil {
			return nil, "", err
		}
		out[0].action = ru.action
		return out, cid, nil
	case targetConversation, targetMessage:
		incident := resource.Scope{Kind: resource.KindIncident, ID: id}
		conv := resource.Scope{Kind: resource.KindIncidentConversation, ID: r.PathValue("cid")}
		ok, err := a.owns(ctx, incident, conv)
		if err != nil || !ok {
			return []check{{ru.action, incident}}, "", err
		}
		if ru.target == targetConversation {
			return []check{{ru.action, conv}}, conv.ID, nil
		}
		msg := resource.Scope{Kind: resource.KindIncidentMessage, ID: r.PathValue("mid")}
		if ok, err = a.owns(ctx, conv, msg); err != nil || !ok {
			return []check{{ru.action, conv}}, "", err
		}
		return []check{{ru.action, msg}}, msg.ID, nil
	case targetCostScope:
		scope, ok := costScope(r.URL.Query().Get("scope"))
		if !ok {
			scope = resource.RootScope
		}
		return []check{{ru.action, scope}}, scope.ID, nil
	case targetDeliveryScope:
		scope, ok := deliveryScope(r)
		if !ok {
			scope = resource.RootScope
		}
		return []check{{ru.action, scope}}, scope.ID, nil
	case targetGraph:
		kind := resource.Kind(r.PathValue("kind"))
		if _, ok := actionPath(kind); !ok {
			return nil, "", errUnknownKind
		}
		return []check{{action(kind, "read"), resource.Scope{Kind: kind, ID: id}}}, id, nil
	case targetAssignmentBody:
		doc, err := bodyDoc(r)
		if err != nil {
			return nil, "", err
		}
		return []check{{ru.action, doc.Spec.Scope}}, "", nil
	case targetRoleBody:
		doc, err := bodyDoc(r)
		if err != nil {
			return nil, "", err
		}
		return scopeChecks(ru.action, doc.Spec.AssignableScopes), "", nil
	case targetAssignment:
		// An assignment that doesn't exist is decided at "/": an Owner
		// learns it's missing (404), anyone else gets 403 either way.
		at := resource.RootScope
		all, err := a.engine.Assignments(ctx)
		if err != nil {
			return nil, "", err
		}
		for _, x := range all {
			if x.Metadata.ID == id {
				at = x.Spec.Scope
			}
		}
		return []check{{ru.action, at}}, id, nil
	case targetRole:
		role, ok, err := a.engine.Role(ctx, id)
		if err != nil {
			return nil, "", err
		}
		if !ok || policy.IsBuiltIn(id) {
			return []check{{ru.action, resource.RootScope}}, id, nil
		}
		return scopeChecks(ru.action, role.AssignableScopes), id, nil
	case targetRoleChange:
		role, ok, err := a.engine.Role(ctx, id)
		if err != nil {
			return nil, "", err
		}
		if !ok || policy.IsBuiltIn(id) {
			return []check{{ru.action, resource.RootScope}}, id, nil
		}
		doc, err := bodyDoc(r)
		if err != nil {
			return nil, "", err
		}
		return append(scopeChecks(ru.action, role.AssignableScopes), scopeChecks(ru.action, doc.Spec.AssignableScopes)...), id, nil
	case targetParent:
		owners, err := bodyOwners(r)
		if err != nil {
			return nil, "", err
		}
		if len(owners) == 0 {
			return []check{{ru.action, resource.RootScope}}, "", nil
		}
		// An owner of a kind the API doesn't serve is still checked, with
		// the created kind's action at that scope: only an assignment on
		// it, or above it, can allow that.
		out := make([]check, 0, len(owners))
		for _, o := range owners {
			out = append(out, check{ru.action, o})
		}
		return out, "", nil
	case targetApprovalBody:
		act, err := approvalBodyAction(r)
		if err != nil {
			return nil, "", err
		}
		out, err := a.actionChecks(ctx, act)
		return out, act.Target.ID, err
	case targetApprovalDecide:
		ap, err := a.approvals.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return []check{{ru.action, resource.RootScope}}, id, nil
		}
		if err != nil {
			return nil, "", err
		}
		// Who may decide comes before what they may do: an agent or the
		// requester is refused as such, not as a missing permission.
		caller, _ := callerFrom(ctx)
		if err := policy.MayDecide(caller, ap.Status.RequestedBy.Principal); err != nil {
			return nil, id, &refusal{err}
		}
		out, err := a.actionChecks(ctx, ap.Spec.Action)
		if err != nil {
			return nil, "", err
		}
		if ap.Spec.Action.Verb != resource.ApprovalVerbDelete {
			// A node verb or plan apply removes nothing beyond its own
			// action: its blast radius is its target.
			return out, id, nil
		}
		// What the requester was shown, too, wherever it still exists: an
		// approver must be allowed everything the approval would remove,
		// as reviewed and as it is now. (A changed tree fails execution as
		// stale anyway.)
		for _, ref := range ap.Status.BlastRadius {
			c := check{deleteAction(ref.Kind), ref.Scope()}
			if slices.Contains(out, c) {
				continue
			}
			ok, err := a.exists(ctx, ref.Kind, ref.ID)
			if err != nil {
				return nil, "", err
			}
			if ok {
				out = append(out, c)
			}
		}
		return out, id, nil
	case targetApprovalRead:
		ap, err := a.approvals.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return []check{{ru.action, resource.RootScope}}, id, nil
		}
		if err != nil {
			return nil, "", err
		}
		at, err := a.approvalScope(ctx, ap, a.exists)
		if err != nil {
			return nil, "", err
		}
		return []check{{action(ap.Spec.Action.Target.Kind, "read"), at}}, id, nil
	}
	self := resource.Scope{Kind: ru.kind, ID: id}
	ref := graph.ResourceRef{Kind: self.Kind, ID: self.ID}
	if r.Method == http.MethodDelete {
		out, err := a.deleteChecks(ctx, self, ru.target == targetResource && r.URL.Query().Get("cascade") == "true")
		if err != nil {
			return nil, "", err
		}
		// The rule's own action, for access management's own delete verbs.
		out[0].action = ru.action
		return out, id, nil
	}
	out := []check{{ru.action, self}}
	if r.Method == http.MethodPut {
		moves, err := a.moveChecks(ctx, r, ru, ref)
		if err != nil {
			return nil, "", err
		}
		out = append(out, moves...)
	}
	return out, id, nil
}

// owns says whether owner directly owns child.
func (a *authorizer) owns(ctx context.Context, owner, child resource.Scope) (bool, error) {
	owners, err := a.tree.Owners(ctx, graph.ResourceRef{Kind: child.Kind, ID: child.ID})
	if err != nil {
		return false, err
	}
	return slices.Contains(owners, graph.ResourceRef{Kind: owner.Kind, ID: owner.ID}), nil
}

// actionChecks is what an approval's action needs: a delete's checks, or
// for a node verb or plan apply, its action at the target (spec 031 plan
// decision 5).
func (a *authorizer) actionChecks(ctx context.Context, act resource.ApprovalAction) ([]check, error) {
	if act.Verb == resource.ApprovalVerbDelete {
		return a.deleteChecks(ctx, act.Target, act.Cascade)
	}
	name, ok := verbActions[act.Verb]
	if !ok {
		return nil, &badBody{fmt.Errorf("%w: action.verb: %q", resource.ErrValidation, act.Verb)}
	}
	if act.Verb == resource.ApprovalVerbRestore {
		// Replacing the Volume's data, and reading the backup's.
		return []check{{policy.Action{Name: name}, act.Target},
			{policy.Action{Name: policy.ActionRecoveryPointsRestore}, resource.Scope{Kind: resource.KindRecoveryPoint, ID: act.RecoveryPoint}}}, nil
	}
	return []check{{policy.Action{Name: name}, act.Target}}, nil
}

// verbActions are the actions an approval's verbs other than delete need.
var verbActions = map[resource.ApprovalVerb]string{
	resource.ApprovalVerbJoin:    policy.ActionNodeJoin,
	resource.ApprovalVerbDrain:   policy.ActionNodeDrain,
	resource.ApprovalVerbRemove:  policy.ActionNodeRemove,
	resource.ApprovalVerbApply:   policy.ActionTopologyPlanApply,
	resource.ApprovalVerbRestore: policy.ActionVolumesRestore,
}

// deleteChecks is what deleting target needs: delete on it, and with
// cascade, delete on everything it owns, each by its own kind. A DELETE, an
// approval request and an approval decision all check exactly this.
func (a *authorizer) deleteChecks(ctx context.Context, target resource.Scope, cascade bool) ([]check, error) {
	out := []check{{deleteAction(target.Kind), target}}
	if !cascade {
		return out, nil
	}
	below, err := a.tree.Descendants(ctx, graph.ResourceRef{Kind: target.Kind, ID: target.ID})
	if err != nil {
		return nil, err
	}
	for _, d := range below {
		out = append(out, check{deleteAction(d.Kind), resource.Scope{Kind: d.Kind, ID: d.ID}})
	}
	return out, nil
}

// approvalScope is where reading ap is decided: its target, or once that
// is gone, the nearest owner recorded at request time that still exists,
// or "/" (spec 019 plan.md decision 9).
func (a *authorizer) approvalScope(ctx context.Context, ap resource.Approval, exists func(ctx context.Context, kind resource.Kind, id string) (bool, error)) (resource.Scope, error) {
	for _, s := range append([]resource.Scope{ap.Spec.Action.Target}, ap.Status.OwnerChain...) {
		ok, err := exists(ctx, s.Kind, s.ID)
		if err != nil {
			return resource.Scope{}, err
		}
		if ok {
			return s, nil
		}
	}
	return resource.RootScope, nil
}

// approvalBodyAction reads an approval request's action, the same way the
// handler decodes it. Only the kinds the API serves may be requested;
// access management is deleted with DELETE.
func approvalBodyAction(r *http.Request) (resource.ApprovalAction, error) {
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return resource.ApprovalAction{}, &badBody{err}
	}
	var spec resource.ApprovalSpec
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&spec); err != nil {
		return resource.ApprovalAction{}, &badBody{err}
	}
	if err := resource.ValidateApprovalSpec(spec); err != nil {
		return resource.ApprovalAction{}, &badBody{err}
	}
	if _, ok := resourcePaths[spec.Action.Target.Kind]; !ok && !singletonKinds[spec.Action.Target.Kind] && !approvableNested[spec.Action.Target.Kind] {
		return resource.ApprovalAction{}, &badBody{fmt.Errorf("%w: action.target.kind: %q can't be requested; only the kinds the API serves can",
			resource.ErrValidation, spec.Action.Target.Kind)}
	}
	return spec.Action, nil
}

// needsApprovalKey marks a request let through on a NeedsApproval decision
// (rule.allowNeedsApproval).
type needsApprovalKey struct{}

// needsApprovalFrom reports whether some check on this request answered
// NeedsApproval rather than Allow.
func needsApprovalFrom(ctx context.Context) bool {
	v, _ := ctx.Value(needsApprovalKey{}).(bool)
	return v
}

// asksFor puts what the request asks for on its context, for the audit row
// if it's refused.
func asksFor(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var v audit.Verb
		switch r.Method {
		case http.MethodDelete:
			v = audit.VerbDelete
		case http.MethodPut, http.MethodPatch:
			v = audit.VerbUpdate
		}
		if v != "" {
			r = r.WithContext(audit.WithRequestVerb(r.Context(), v))
		}
		next(w, r)
	}
}

// refusedOn is the resource a request refused before its checks was about:
// the one its rule's kind names, which on a nested route isn't {id}.
func refusedOn(kind resource.Kind, ru rule, r *http.Request) (resource.Kind, string) {
	switch ru.target {
	case targetDirectory:
		if kind == resource.KindGroupMembership {
			return kind, resource.MembershipID(r.PathValue("id"), r.PathValue("person"))
		}
	case targetIncidentComment:
		return kind, r.PathValue("commentId")
	case targetInvestigation:
		return kind, r.PathValue("iid")
	case targetConversation:
		return kind, r.PathValue("cid")
	case targetMessage:
		return kind, r.PathValue("mid")
	case targetTemplateVersion:
		// Named by its number: its ID takes a lookup, the Template doesn't.
		return resource.KindTemplate, r.PathValue("id")
	}
	return kind, r.PathValue("id")
}

// refusedCheck is the resource a request refused on failed was about. A rule
// without a kind (an approval request) is about the resource its checks have
// under id; failed may be another one that it takes along.
func refusedCheck(kind resource.Kind, id string, failed check, checks []check) (resource.Kind, string) {
	if kind != "" {
		return kind, id
	}
	for _, c := range checks {
		if id != "" && c.scope.ID == id {
			return c.scope.Kind, id
		}
	}
	return failed.scope.Kind, failed.scope.ID
}

// refusal is a request refused before any permission check, by a rule
// roles can't express (policy.MayDecide).
type refusal struct{ err error }

func (r *refusal) Error() string { return r.err.Error() }

// refuse answers a refusal with 403 and audits it.
func (a *authorizer) refuse(w http.ResponseWriter, r *http.Request, ru rule, resourceID string, err error) {
	reqID := audit.RequestIDFrom(r.Context())
	if aerr := a.db(r.Context(), ru.kind, resourceID, "deny: "+err.Error()); aerr != nil {
		log.Printf("api: audit a refused %s %s (request %s): %v", r.Method, r.URL.Path, reqID, aerr)
	}
	WriteProblem(w, http.StatusForbidden, "forbidden", strings.TrimPrefix(err.Error(), policy.ErrForbidden.Error()+": "), reqID)
}

// scopeChecks is act at each scope, or at "/" when there are none.
func scopeChecks(act policy.Action, scopes []resource.Scope) []check {
	if len(scopes) == 0 {
		return []check{{act, resource.RootScope}}
	}
	out := make([]check, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, check{act, s})
	}
	return out
}

// deleteAction is delete for a kind, or for a kind the API doesn't serve,
// an action only a "*" role (Owner) holds.
func deleteAction(kind resource.Kind) policy.Action {
	if _, ok := actionPath(kind); ok {
		return action(kind, "delete")
	}
	return policy.Action{Name: "serendip/" + string(kind) + "/delete"}
}

// moveChecks is what a PUT changing a resource's owners also needs: write
// at every owner it gains and every owner it loses, so it can't be moved
// into or out of a scope the caller doesn't control; and write at "/"
// when it loses all its owners.
func (a *authorizer) moveChecks(ctx context.Context, r *http.Request, ru rule, ref graph.ResourceRef) ([]check, error) {
	next, err := bodyOwners(r)
	if err != nil {
		return nil, err
	}
	cur, err := a.tree.Owners(ctx, ref)
	if err != nil {
		return nil, err
	}
	now := make([]resource.Scope, 0, len(cur))
	for _, o := range cur {
		now = append(now, resource.Scope{Kind: o.Kind, ID: o.ID})
	}
	var out []check
	for _, o := range next {
		if !slices.Contains(now, o) {
			out = append(out, check{ru.action, o})
		}
	}
	for _, o := range now {
		if !slices.Contains(next, o) {
			out = append(out, check{ru.action, o})
		}
	}
	if len(next) == 0 && len(now) > 0 {
		out = append(out, check{ru.action, resource.RootScope})
	}
	return out, nil
}

// bodyOwners returns the request body's metadata.ownerRefs as scopes (see
// bodyDoc).
func bodyOwners(r *http.Request) ([]resource.Scope, error) {
	doc, err := bodyDoc(r)
	if err != nil {
		return nil, err
	}
	out := make([]resource.Scope, 0, len(doc.Metadata.OwnerRefs))
	for _, o := range doc.Metadata.OwnerRefs {
		out = append(out, resource.Scope{Kind: o.Kind, ID: o.ID})
	}
	return out, nil
}

// probe is the part of a request body authorization decides on.
type probe struct {
	Metadata struct {
		OwnerRefs []resource.OwnerRef `json:"ownerRefs"`
	} `json:"metadata"`
	Spec struct {
		Scope            resource.Scope   `json:"scope"`
		AssignableScopes []resource.Scope `json:"assignableScopes"`
	} `json:"spec"`
}

// bodyDoc reads the body's probe and puts the body back for the handler.
// It decodes exactly as decodeBody does (the first JSON value, through
// json.Decoder), so what's checked here is what the handler stores.
func bodyDoc(r *http.Request) (probe, error) {
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return probe{}, &badBody{err}
	}
	var doc probe
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&doc); err != nil {
		return probe{}, &badBody{err}
	}
	return doc, nil
}

// readable returns the check list and graph results are filtered with.
func (a *authorizer) readable(caller policy.Principal) func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
	return func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		if kind == resource.KindApproval {
			return a.approvalReadable(ctx, caller, id)
		}
		if _, ok := actionPath(kind); !ok {
			return false, nil
		}
		d, err := a.engine.Decide(ctx, caller, action(kind, "read"), resource.Scope{Kind: kind, ID: id})
		return d.Effect == policy.Allow, err
	}
}

// approvalReadable reports whether caller may read the approval id: read
// on its target, or on the nearest owner that still exists.
func (a *authorizer) approvalReadable(ctx context.Context, caller policy.Principal, id string) (bool, error) {
	ap, err := a.approvals.Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	at, err := a.approvalScope(ctx, ap, a.exists)
	if err != nil {
		return false, err
	}
	d, err := a.engine.Decide(ctx, caller, action(ap.Spec.Action.Target.Kind, "read"), at)
	return d.Effect == policy.Allow, err
}

// approvalFilterKey carries the list filter for approvals, which decides on
// the approval itself rather than re-reading it by ID.
type approvalFilterKey struct{}

type approvalFilter func(ctx context.Context, ap resource.Approval) (bool, error)

// filterReadableApprovals keeps the approvals the caller may read. Without
// a filter (a handler on a plain mux, in unit tests) everything is kept, as
// for filterReadable.
func filterReadableApprovals(ctx context.Context, items []resource.Approval) ([]resource.Approval, error) {
	f, ok := ctx.Value(approvalFilterKey{}).(approvalFilter)
	if !ok {
		return items, nil
	}
	out := make([]resource.Approval, 0, len(items))
	for _, it := range items {
		ok, err := f(ctx, it)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, it)
		}
	}
	return out, nil
}

// deny answers 403 naming the missing action and scope (spec.md
// "Enforcement"); that's safe, since the caller named the resource. A
// refused mutation is audited; a refused read is only logged (decision 8).
func (a *authorizer) deny(w http.ResponseWriter, r *http.Request, ru rule, c check, resourceID string, d policy.Decision) {
	reqID := audit.RequestIDFrom(r.Context())
	act, target := c.action, c.scope
	desc := d.Describe(act, target)
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		log.Printf("api: %s %s refused for %s (request %s): %s", r.Method, r.URL.Path, audit.ActorFrom(r.Context()), reqID, desc)
	} else {
		kind := ru.kind
		if kind == "" {
			kind = target.Kind
		}
		if err := a.db(r.Context(), kind, resourceID, desc); err != nil {
			log.Printf("api: audit a refused %s %s (request %s): %v", r.Method, r.URL.Path, reqID, err)
		}
	}
	switch {
	case d.Effect == policy.NeedsApproval:
		writeProblemType(w, ProblemNeedsApproval, http.StatusForbidden, "approval required",
			fmt.Sprintf("%s at %s needs an approval (%s), so nothing was changed. Request one with POST /v1/approvals and "+
				`{"action": {"verb": "delete", "target": {"kind": %q, "id": %q}, "cascade": %t}, "reason": "..."}`,
				act.Name, target, d.Reason, approvalTargetKind(ru, target), resourceID, r.URL.Query().Get("cascade") == "true"), reqID)
	case d.Reason != "":
		WriteProblem(w, http.StatusForbidden, "forbidden", fmt.Sprintf("%s at %s: %s", act.Name, target, d.Reason), reqID)
	default:
		WriteProblem(w, http.StatusForbidden, "forbidden", fmt.Sprintf("missing %s at %s", act.Name, target), reqID)
	}
}

func (a *authorizer) fail(w http.ResponseWriter, r *http.Request, err error) {
	reqID := audit.RequestIDFrom(r.Context())
	if errors.Is(err, errUnknownKind) {
		WriteProblem(w, http.StatusNotFound, "resource not found", fmt.Sprintf("%s: %q", err, r.PathValue("kind")), reqID)
		return
	}
	log.Printf("api: authorization check failed for %s %s (request %s): %v", r.Method, r.URL.Path, reqID, err)
	WriteProblem(w, http.StatusInternalServerError, "authorization check failed", "the request couldn't be authorized; retry later", reqID)
}

// filterReadable keeps the list items the caller may read. Without a
// filter in the context (a handler mounted on a plain mux, in unit tests)
// it keeps everything.
func filterReadable[S, St any](ctx context.Context, items []resource.Resource[S, St]) ([]resource.Resource[S, St], error) {
	f, ok := ctx.Value(readFilterKey{}).(readFilter)
	if !ok {
		return items, nil
	}
	out := make([]resource.Resource[S, St], 0, len(items))
	for _, it := range items {
		ok, err := f(ctx, it.Metadata.Kind, it.Metadata.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, it)
		}
	}
	return out, nil
}

// filterReadableRefs is filterReadable for graph results.
func filterReadableRefs(ctx context.Context, refs []graph.ResourceRef) ([]graph.ResourceRef, error) {
	f, ok := ctx.Value(readFilterKey{}).(readFilter)
	if !ok {
		return refs, nil
	}
	out := make([]graph.ResourceRef, 0, len(refs))
	for _, ref := range refs {
		ok, err := f(ctx, ref.Kind, ref.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, ref)
		}
	}
	return out, nil
}

// recordDeniedIn returns the denied-mutation audit writer over db.
func recordDeniedIn(db *sql.DB) dbForAudit {
	return func(ctx context.Context, kind resource.Kind, resourceID, decision string) error {
		return sqlite.RecordDenied(ctx, db, kind, resourceID, decision)
	}
}
