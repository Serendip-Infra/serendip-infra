package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/registry"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

// NewServer assembles the full HTTP API: one ResourceHandler per resource
// kind (14 instantiations below, mirroring core/store/sqlite.Store[S,St]'s
// per-kind pattern), the graph read endpoints (GraphHandler, T013 --
// wired in here even though tasks.md's T013 didn't list server.go as a
// file it touches, since otherwise GraphHandler would be dead code once
// assembled: nothing else in this package ever calls NewServeMux + graph
// wiring, so leaving it unwired would mean the graph endpoints exist but
// are unreachable through the actual running server -- same reasoning as
// T003's Interface-bundling call), the registry default-provider endpoint
// (RegistryHandler -- specs/002-http-api/spec.md Scope-IN item 2, closed
// as a T019 final-review gap fix; no task on paper ever built it and the
// drop went undisclosed until contract-guardian's holistic pass caught
// it), the middleware chain (request ID -> auth -> mux,
// specs/002-http-api/plan.md), and a GET /healthz that needs no token.
//
// apiKeys and authn are AuthMiddleware's two ways to resolve a caller: the
// static token-to-actor map, and the Identity capability's Authenticator
// (nil when no identity provider is wired) -- see its doc comment.
//
// secretReconciler is nil when SERENDIP_KUBECONFIG is unset
// (cmd/serendipd's wireKubernetes never ran) -- in that case the
// "secrets" capability has no real provider behind it yet, so
// /v1/secrets isn't registered at all (404, not a nil-pointer panic
// on first use). Every other resource kind's handler only ever needs
// a store.Store, built independently of any cluster -- Secret is the
// first kind whose API surface is genuinely unavailable without one,
// since SecretHandler's value routes have nothing underneath them to
// call (specs/009-secrets-capability/plan.md resolution 6).
//
// providers is the live capability registry whose readiness GET
// /v1/readiness reports (specs/014-reconciliation-hardening plan.md
// decision 4); nil reports no capabilities.
//
// console, when non-nil, adds the web console and its browser login
// (specs/016-ui-mvp, ADR 0013): the built files and /auth/* on the outer
// mux, the session cookie as a credential, and GET /v1/session. Nil keeps
// the API exactly as it was.
//
// Every /v1 route is authorized (specs/017-authorization): it's registered
// through an authorizing mux that refuses, at startup, any route without a
// rule in api/authz.go's route table, and decides each request against the
// role assignments. Each API key with no assignment yet is made Owner at
// "/", so existing keys keep their full access (plan.md decision 7).
func NewServer(db *sql.DB, bus event.Bus, apiKeys map[string]string, authn identity.Authenticator, secretReconciler *reconcile.SecretReconciler, providers *provider.Registry, console *Console, opts ...ServerOption) *http.Server {
	var o serverOptions
	for _, opt := range opts {
		opt(&o)
	}
	authn = o.access.Guard(authn)
	engine, stopPolicy := o.policy, func() {}
	if engine == nil {
		engine, stopPolicy = NewPolicyEngine(db, bus)
	}
	// Removing the assignments of keys no longer configured deletes, so
	// while paused after a restore it waits for the resume (spec 038):
	// the person may set the backup's keys first.
	removeStale := !o.pause.Paused()
	migrateAPIKeys(engine, db, bus, apiKeys, removeStale)
	if !removeStale {
		o.pause.BeforeResume(func() { removeStaleAPIKeys(engine, db, bus, apiKeys) })
	}
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus)
	apiMux := &authzMux{mux: http.NewServeMux(), a: newAuthorizer(engine, graph.NewSQLiteGraph(db), recordDeniedIn(db), approvals, resourceExistsIn(db), singletonIn(db), versionIDIn(templateVersionStore(db, nil)))}
	o.investigations = investigationWriter(db, bus, o.investigations)
	o.runs = newRunSessions(o.investigations, investigationStore(db, bus))
	o.runs.access = o.access
	stopAccess := o.access.Watch(func(person string) {
		if console != nil {
			console.Sessions.removePerson(person)
		}
		o.runs.endPerson(person)
		if o.terminals != nil {
			o.terminals.Recheck(person)
		}
	})
	apiMux.pause = o.pause
	apiMux.setup = o.setupGate
	o.inner = apiMux.mux
	o.agent = newAgentChannel(db, bus, o.agentChannel)
	// One HTTPS handler serves its routes within sign-in and the CA without
	// (spec 034); setup's check and confirm use its parts.
	o.httpsH = newHTTPSHandler(db, o.https)
	// One setup handler serves GET /v1/setup outside sign-in and the code's
	// routes within; registerAPI gives it its stores.
	o.setupH = newSetupHandler(db, providers, o)
	registerAPI(apiMux, db, bus, engine, approvals, secretReconciler, providers, console, o)

	topMux := http.NewServeMux()
	topMux.HandleFunc("GET /healthz", healthzHandler(instanceIDOf(db)))
	// The agent channel is served on its own listener only (spec 031 plan
	// decision 6), never on this one, whatever the console's catch-all
	// would make of the path.
	topMux.HandleFunc("/agent/", notFoundHandler)
	topMux.HandleFunc("/v1/agent/", notFoundHandler)
	// The console's origin on a request's listener: the plain one's, or
	// https://<domain> over TLS (spec 034 T015), so a client that came over
	// TLS is told to sign in to the resource it reached; "" when unknown.
	originOf := func(*http.Request) string { return "" }
	if console != nil {
		originOf = func(r *http.Request) string {
			if u := console.originFor(r); u != nil {
				return u.String()
			}
			return ""
		}
	}
	var metadataURL func(*http.Request) string
	if o.metadata != nil {
		topMux.HandleFunc("GET "+resourceMetadataPath, resourceMetadataHandler(*o.metadata, originOf))
		metadataURL = resourceMetadataURL(originOf)
	}
	// Everything under /v1/ requires a resolved actor; /healthz doesn't
	// go through AuthMiddleware at all -- it's mounted directly on
	// topMux, not apiMux, so there's no bypass logic to get wrong inside
	// a shared handler.
	v1 := apiHardening(authMiddleware(apiKeys, authn, console, sqlite.NewPrincipalRegistry(db), sponsorLookup(engine), o.runs, nodeCredentialsIn(db), o.setup, recordDeniedIn(db), o.members, o.access)(apiMux.mux))
	topMux.Handle("/v1/", v1)
	// Whether setup is awaited, without sign-in (spec 033): the console
	// asks before it knows how to sign in. With a credential, it's v1's,
	// and a Reader at "/" also gets what setup chose.
	topMux.Handle("GET /v1/setup", o.setupH.stateHandler(v1, console))
	// The internal CA's certificate, without sign-in: clients are asked to
	// trust it before they can sign in (spec 034 plan decision 12).
	topMux.Handle("GET /v1/platform/https/ca", apiHardening(http.HandlerFunc(o.httpsH.ca)))
	if o.local != nil {
		o.local.v1, o.local.inner, o.local.members = v1, apiMux.mux, o.members
	}
	if o.agentChannel != nil {
		o.agentChannel.handler, o.agentChannel.ch = o.agent.handler(v1), o.agent
	}
	if o.mcp {
		// Without resource metadata a 401 names no document to read.
		topMux.Handle(MCPPath, mcpEndpoint(v1, apiKeys, authn, o.runs, metadataURL))
	}
	if console != nil {
		// The console shell, its assets and /auth/* need no credential:
		// after the cross-site return from login the browser withholds the
		// Strict session cookie from the document request, so the shell
		// must load without it (spec 016 T001 spike finding 6).
		console.init(authn, o.access)
		console.register(topMux)
	} else {
		// Same reasoning as apiMux's catch-all, for paths outside /v1/ and
		// /healthz entirely (e.g. a bare "/" or a typo'd top-level path).
		topMux.HandleFunc("/", notFoundHandler)
	}

	srv := &http.Server{
		Handler:           hstsOverTLS(RequestIDMiddleware(topMux)),
		ReadHeaderTimeout: ReadHeaderTimeout,
		ReadTimeout:       ReadTimeout,
		WriteTimeout:      WriteTimeout,
		IdleTimeout:       IdleTimeout,
		MaxHeaderBytes:    MaxHeaderBytes,
	}
	srv.RegisterOnShutdown(stopPolicy)
	srv.RegisterOnShutdown(stopAccess)
	return srv
}

// PolicyRebuildInterval is how often the policy index reloads, which picks
// up assignments written by another process (the break-glass command).
// Set it before NewServer; tests shorten it.
var PolicyRebuildInterval = 30 * time.Second

// NewPolicyEngine returns the policy engine over db's role assignments and
// definitions, kept current by bus events and a periodic rebuild, and the
// function that stops both. NewServer makes its own unless given one
// (WithPolicyEngine).
func NewPolicyEngine(db *sql.DB, bus event.Bus) (*policy.Engine, func()) {
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus)
	definitions := sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](db, resource.KindRoleDefinition).SetBus(bus)
	engine := policy.NewEngine(assignments, definitions, graph.NewSQLiteGraph(db).Owners)
	stopWatch := engine.Watch(bus)
	ctx, cancel := context.WithCancel(context.Background())
	go engine.Run(ctx, PolicyRebuildInterval)
	return engine, func() { cancel(); stopWatch() }
}

// apiKeyMigration describes the Owner assignment an unscoped API key gets.
const apiKeyMigration = "migrated from unscoped API key (spec 017)"

// migrateAPIKeys makes each API key that has never had a role assignment
// Owner at "/", so keys from before authorization keep working (plan.md
// decision 7). A key that has, or ever had, an assignment is left alone, so
// an operator can narrow it, or revoke it entirely, and a restart doesn't
// undo that. Failures are logged: the key then has no access, which is the
// safe direction.
//
// A key no longer configured loses its assignments, unless one of them is
// the last Owner at "/": that one stays, with a warning, so removing a key
// can't lock everyone out.
func migrateAPIKeys(engine *policy.Engine, db *sql.DB, bus event.Bus, apiKeys map[string]string, removeStale bool) {
	ctx := audit.WithInterface(audit.WithActor(context.Background(), "serendipd"), "bootstrap")
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus)
	actors := slices.Compact(slices.Sorted(maps.Values(apiKeys)))
	unlock := engine.LockAssignments()
	defer unlock()
	if removeStale {
		removeStaleKeyAssignments(ctx, engine, assignments, actors)
	}
	for _, actor := range actors {
		ref := resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: actor}
		has, err := engine.HasAssignment(ctx, ref)
		if err == nil && !has {
			has, err = sqlite.EverAssigned(ctx, db, ref.Type, ref.ID)
		}
		if err != nil {
			log.Printf("api: check API key %q's role assignments: %v", actor, err)
			continue
		}
		if has {
			continue
		}
		_, err = assignments.Create(ctx, resource.RoleAssignment{
			Metadata: resource.Metadata{Name: "apikey-" + actor + "-owner"},
			Spec: resource.RoleAssignmentSpec{Principal: ref, RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope,
				Description: apiKeyMigration},
		})
		if err != nil {
			log.Printf("api: make API key %q Owner at \"/\": %v", actor, err)
			continue
		}
		log.Printf("api: API key %q had no role assignment; it is now Owner at \"/\" (%s)", actor, apiKeyMigration)
	}
	// Belt and braces: the store's events have already marked the index
	// stale.
	engine.Invalidate()
}

// removeStaleAPIKeys is migrateAPIKeys' removal alone, for a start that
// held it back while paused.
func removeStaleAPIKeys(engine *policy.Engine, db *sql.DB, bus event.Bus, apiKeys map[string]string) {
	ctx := audit.WithInterface(audit.WithActor(context.Background(), "serendipd"), "bootstrap")
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus)
	unlock := engine.LockAssignments()
	defer unlock()
	removeStaleKeyAssignments(ctx, engine, assignments, slices.Compact(slices.Sorted(maps.Values(apiKeys))))
	engine.Invalidate()
}

// removeStaleKeyAssignments deletes the assignments of API keys that are no
// longer configured, keeping the last Owner at "/".
func removeStaleKeyAssignments(ctx context.Context, engine *policy.Engine, assignments store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus], configured []string) {
	all, err := engine.Assignments(ctx)
	if err != nil {
		log.Printf("api: list role assignments to clean up removed API keys: %v", err)
		return
	}
	for _, a := range all {
		p := a.Spec.Principal
		if p.Type != resource.PrincipalAPIKey || slices.Contains(configured, p.ID) {
			continue
		}
		last, err := engine.IsLastRootOwner(ctx, a.Metadata.ID)
		if err != nil {
			log.Printf("api: API key %q is no longer configured; keeping its assignment %s, since checking for the last Owner failed: %v", p.ID, a.Metadata.ID, err)
			continue
		}
		if last {
			log.Printf("api: WARNING: API key %q is no longer configured, but its assignment %s is the last Owner at \"/\"; keeping it", p.ID, a.Metadata.ID)
			continue
		}
		if err := assignments.Delete(store.WithApproval(ctx, configApproval(ctx, a.Metadata.ID, p.ID)), a.Metadata.ID, false); err != nil {
			log.Printf("api: remove assignment %s of removed API key %q: %v", a.Metadata.ID, p.ID, err)
			continue
		}
		log.Printf("api: API key %q is no longer configured; removed its assignment %s", p.ID, a.Metadata.ID)
	}
}

// sponsorLookup names an agent's sponsor for its audit records: the
// sponsor's subject, or "" when the agent has none (no assignment, so no
// access either). A failed lookup is an error: the request is refused
// rather than audited without its sponsor.
func sponsorLookup(engine *policy.Engine) func(ctx context.Context, agentID string) (string, error) {
	return func(ctx context.Context, agentID string) (string, error) {
		s, ok, err := engine.SponsorOf(ctx, agentID)
		if err != nil || !ok {
			return "", err
		}
		return s.ID, nil
	}
}

// ServerOption sets an optional part of NewServer.
type ServerOption func(*serverOptions)

type serverOptions struct {
	// pause is Serendip's paused state after a restore (spec 038, WithPause).
	pause *reconcile.Pause
	// setupGate is whether this install still waits for its first setup
	// (spec 033, WithSetupGate).
	setupGate *reconcile.SetupGate
	// setup is the setup code's check and the state (spec 033, WithSetup).
	setup *setupCodes
	// setupSources are the machine and install data setup reads.
	setupSources SetupSources
	// firstAdmin is confirm's first administrator (spec 033).
	firstAdmin identity.FirstAdmin
	// setupRestorer is the wizard's restore (spec 033 T012).
	setupRestorer SetupRestorer
	// setupH is the one setup handler, built in NewServer.
	setupH *setupHandler
	// policy is a shared policy engine (WithPolicyEngine); nil makes one.
	policy *policy.Engine
	// activity reads the activity log (WithActivity); nil reads it through
	// the store's own connection.
	activity  store.ActivityReader
	directory identity.Directory
	// members says which groups a person is in; nil: their token does.
	members *identity.Memberships
	// access says who is blocked or was signed out everywhere; nil: nobody.
	access *identity.Access
	// managers manage people and groups (WithDirectoryManagers).
	managers reconcile.DirectoryManagers
	runtime  reconcile.RuntimeProvider
	// imagePorts reads an image's ports from its registry (WithImagePorts).
	imagePorts ImagePortsFunc
	schemas    reconcile.ConfigSchemaProvider
	platform   reconcile.PlatformViewProvider
	packages   reconcile.Catalogue
	builds     reconcile.BuildProvider
	obs        reconcile.ObservabilityProvider
	// tracing and networkFacts are spec 025's traces and network facts.
	tracing      reconcile.TracingProvider
	networkFacts NetworkFactsFunc
	metadata     *ResourceMetadata
	mcp          bool
	// notifier and notifySecrets send test notifications (spec 024).
	notifier      Notifier
	notifySecrets notify.SecretReader
	// evaluated is a rule's live evaluation time (spec 024, RP-080).
	evaluated func(id string) (time.Time, bool)
	// secretsStatus and secretEnvChanged are spec 026's: encryption at
	// rest, and the hook a Component's secret variables changing calls.
	secretsStatus    reconcile.EncryptionReporter
	secretEnvChanged func(ctx context.Context, componentID string)
	// incidentDeliver wakes the delivery loop for an Incident a person's
	// change queued notifications on (spec 028).
	incidentDeliver func(incidentID string)
	// incidents is the alert evaluator's correlator, when it runs.
	incidents *reconcile.IncidentCorrelator
	// investigations is the alert evaluator's Investigation writer, when
	// it runs (spec 029); runs are the run sessions NewServer builds.
	investigations *reconcile.InvestigationWriter
	runs           *runSessions
	// inner is the authorizing mux without the auth middleware: applying
	// a recommendation serves its operation through it as the caller.
	inner http.Handler
	// chatModels and aiHardware are spec 029's: the inference provider
	// for the connection test, and the cluster's hardware for the tier.
	chatModels ChatModelFactory
	aiHardware HardwareReader
	// builtIn is the built-in runner (T011), and local its in-process
	// door, filled by NewServer.
	builtIn BuiltInRunner
	local   *Local
	// agentChannel is the agent listener's handler to fill (spec 031),
	// and agent the channel's routes, built by NewServer.
	agentChannel *AgentChannel
	agent        *agentChannel
	// nodeCluster is the cluster's view for the node routes (spec 031).
	nodeCluster NodeCluster
	// platformBackupHealth is how Serendip's own backups are doing (spec 038).
	platformBackupHealth func(context.Context) (reconcile.PlatformBackupHealth, error)
	// https is the HTTPS routes' parts (spec 034, WithHTTPS), and httpsH
	// their one handler, built in NewServer: setup's check and confirm
	// share it.
	https  HTTPSOptions
	httpsH *httpsHandler
	// protectionChanged wakes the protection reconciler (spec 035).
	protectionChanged func()
	directChanges     func(context.Context) ([]resource.DirectChange, error)
	// terminals opens terminals in running apps (spec 035, WithTerminals).
	terminals *terminal.Manager
}

// WithInvestigations makes the API change Investigations through the
// alert evaluator's writer (AlertEvaluator.Investigations), so the API and
// the reaper share one lock. Without it the API uses a writer of its own.
func WithInvestigations(w *reconcile.InvestigationWriter) ServerOption {
	return func(o *serverOptions) { o.investigations = w }
}

func investigationStore(db *sql.DB, bus event.Bus) *sqlite.Store[resource.InvestigationSpec, resource.InvestigationStatus] {
	return sqlite.NewStore[resource.InvestigationSpec, resource.InvestigationStatus](db, resource.KindInvestigation).SetBus(bus)
}

// investigationWriter is w, or a writer of the API's own over the store.
func investigationWriter(db *sql.DB, bus event.Bus, w *reconcile.InvestigationWriter) *reconcile.InvestigationWriter {
	if w != nil {
		return w
	}
	return reconcile.NewInvestigationWriter(reconcile.InvestigationWriterOptions{Investigations: investigationStore(db, bus)})
}

// WithIncidentCorrelator makes the API use the alert evaluator's
// correlator, so an Alert being placed and a person adding it to an
// Incident take the same lock and can't land in two Incidents.
func WithIncidentCorrelator(c *reconcile.IncidentCorrelator) ServerOption {
	return func(o *serverOptions) { o.incidents = c }
}

// WithIncidentDelivery wakes the alert delivery loop when a person's
// change to an Incident (resolving, reopening, a higher severity) queues
// notifications.
func WithIncidentDelivery(f func(incidentID string)) ServerOption {
	return func(o *serverOptions) { o.incidentDeliver = f }
}

// WithSecretsStatus lets GET /v1/secrets/status say whether the cluster
// encrypts Secrets at rest (spec 026). Without it the route answers not
// ready, unknown. When r is also a reconcile.PodAccessReporter, and
// WithNetworking's facts say policies are enforced, the answer says
// whether pods without a workload identity are kept out (spec 036).
func WithSecretsStatus(r reconcile.EncryptionReporter) ServerOption {
	return func(o *serverOptions) { o.secretsStatus = r }
}

// WithSecretEnvChanged sets f to be told, after a Component update is
// stored, that its secret variables changed, so its Deployments can be
// reconciled without waiting for resync (spec 026 plan decision 4). f must
// be quick.
func WithSecretEnvChanged(f func(ctx context.Context, componentID string)) ServerOption {
	return func(o *serverOptions) { o.secretEnvChanged = f }
}

// WithPolicyEngine makes the server decide with e (from NewPolicyEngine),
// shared with the reconcilers that work out workload identities' grants
// (spec 036), instead of making its own. The caller stops it.
func WithPolicyEngine(e *policy.Engine) ServerOption {
	return func(o *serverOptions) { o.policy = e }
}

// WithActivity reads the activity log through log, on a connection of its own
// (spec 035 plan decision 9), so a long read doesn't hold up writes.
func WithActivity(log store.ActivityReader) ServerOption {
	return func(o *serverOptions) { o.activity = log }
}

// WithDirectory lets the authorization routes read the identity provider's
// directory live (specs/018-agent-manager-poc plan.md decision 5). Without
// it they answer from the principals seen at sign-in.
func WithDirectory(d identity.Directory) ServerOption {
	return func(o *serverOptions) { o.directory = d }
}

// WithMemberships has m say which groups a person is in (spec 040). Without
// it, the names in their token do.
func WithMemberships(m *identity.Memberships) ServerOption {
	return func(o *serverOptions) { o.members = m }
}

// WithPersonAccess has a refuse people who are blocked and sign-ins that were
// ended (spec 040): their requests, console sessions, runs, streams and
// terminals. Without it, a sign-in lasts as long as its token.
func WithPersonAccess(a *identity.Access) ServerOption {
	return func(o *serverOptions) { o.access = a }
}

// WithDirectoryManagers lets the API manage people and groups at the identity
// provider (spec 040, ADR 0037). Without it, those routes say they're managed
// elsewhere.
func WithDirectoryManagers(m reconcile.DirectoryManagers) ServerOption {
	return func(o *serverOptions) { o.managers = m }
}

// WithConfigSchemas lets Deployments' configuration be checked against
// the platform's schemas, and serves them (spec 020). Without it,
// configuration is refused (503) and the schema route answers 503.
func WithConfigSchemas(s reconcile.ConfigSchemaProvider) ServerOption {
	return func(o *serverOptions) { o.schemas = s }
}

// WithPackages offers the optional packages in c (spec 020): GET
// /v1/packages lists them, and a ProviderInstance must name one of them,
// one per capability. Without it, ProviderInstances stay unchecked
// records nothing installs.
func WithPackages(c reconcile.Catalogue) ServerOption {
	return func(o *serverOptions) { o.packages = c }
}

// WithBuilds serves build runs' logs and events from the build capability
// (spec 022). Without it they answer 503; runs are still read from the
// store, and triggering still needs the capability ready.
func WithBuilds(b reconcile.BuildProvider) ServerOption {
	return func(o *serverOptions) { o.builds = b }
}

// WithObservability serves stored logs and metrics from the observability
// capability (spec 023), and finished builds' logs once their pods are
// gone. Without it those routes answer 503 and expired build logs 410.
func WithObservability(p reconcile.ObservabilityProvider) ServerOption {
	return func(o *serverOptions) { o.obs = p }
}

// WithPlatformView serves GET /v1/platform from the application platform
// (spec 020). Without it the route answers 503.
func WithPlatformView(p reconcile.PlatformViewProvider) ServerOption {
	return func(o *serverOptions) { o.platform = p }
}

// WithRuntime lets the runtime routes read what Deployments run as, live
// from the application platform (spec 020). Without it they answer 503.
func WithRuntime(rt reconcile.RuntimeProvider) ServerOption {
	return func(o *serverOptions) { o.runtime = rt }
}

// registerAPI registers every /v1 route on mux. NewServer passes its
// authorizing mux; the fail-closed test passes a recorder to enumerate them.
func registerAPI(apiMux Mux, db *sql.DB, bus event.Bus, engine *policy.Engine, approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus], secretReconciler *reconcile.SecretReconciler, providers *provider.Registry, console *Console, opts serverOptions) {
	// 14 explicit instantiations, deliberately not abstracted further
	// (specs/002-http-api/plan.md Risks: "each line is trivial and
	// independently readable" -- a loop over a slice of type-erased
	// descriptors would need reflection or code generation to recover
	// the per-kind generic type parameters, which is worse).
	mountResource[resource.OrganizationSpec, resource.OrganizationStatus](apiMux, db, bus, resource.KindOrganization, "organizations")
	mountResource[resource.TeamSpec, resource.TeamStatus](apiMux, db, bus, resource.KindTeam, "teams")
	envStore := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).SetBus(bus).SetDeleteGuard(sqlite.EnvironmentDeleteGuard)
	projectStore := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).SetBus(bus)
	appStore := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication).SetBus(bus)
	// A Project's pipeline names only its own Environments (spec 020).
	NewResourceHandler[resource.ProjectSpec, resource.ProjectStatus](projectStore, "projects").WithValidate(projectValidator(envStore)).Register(apiMux)
	// An Environment's availability is the server's (spec 031 T023,
	// constitution 6): a client can't claim ha.
	NewResourceHandler[resource.EnvironmentSpec, resource.EnvironmentStatus](envStore, "environments").WithServerStatus().
		WithAuthorize(resource.KindEnvironment, func(ctx context.Context, kind resource.Kind, resourceID, decision string) error {
			return sqlite.RecordDenied(ctx, db, kind, resourceID, decision)
		}, environmentTerminals).Register(apiMux)
	mountResource[resource.SiteSpec, resource.SiteStatus](apiMux, db, bus, resource.KindSite, "sites")
	mountResource[resource.ClusterSpec, resource.ClusterStatus](apiMux, db, bus, resource.KindCluster, "clusters")
	// Nodes, invitations, plans and availability (spec 031).
	nodeStores := sqlite.NewNodeStores(db, bus)
	newNodeHandler(db, bus, nodeStores).Register(apiMux)
	newInvitationHandler(nodeStores, time.Now, opts.agentChannel).Register(apiMux)
	(&PlanHandler{NewResourceHandler[resource.TopologyPlanSpec, resource.TopologyPlanStatus](nodeStores.Plans, "topologyplans")}).Register(apiMux)
	(&AvailabilityHandler{nodes: nodeStores.Nodes, cluster: opts.nodeCluster, platformBackup: opts.platformBackupHealth}).Register(apiMux)
	// The agent channel's routes (spec 031), served on its listener only.
	opts.agent.register(apiMux)
	// The HTTPS setting and certificates (spec 034).
	opts.httpsH.Register(apiMux)
	newProtectionHandler(db, opts).Register(apiMux)
	// An Application's createdFrom is the server's (spec 027).
	NewResourceHandler[resource.ApplicationSpec, resource.ApplicationStatus](appStore, "applications").
		WithServerFields(applicationCreatedFrom).Register(apiMux)
	compStore := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).SetBus(bus).SetResourceUniqueKey(resource.ComponentKey)
	// Components (spec 020 T009): their own Create and Update keep declared
	// dependencies coherent; plus dependencies and an Application's topology.
	buildReady := buildReadiness(providers, opts.packages)
	// Secret variables (spec 026) are checked on Components and
	// Deployments alike.
	workloadGraph := graph.NewSQLiteGraph(db)
	secretEnv := secretEnvChecker{}
	// One lock for Component and Deployment writes: each checks the
	// other's variables.
	workloadWrites := &sync.Mutex{}
	deployStore := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).SetBus(bus)
	// What Component and Deployment admission reads (spec 027 plan
	// decision 7); a template's create layers its pending batch on it.
	volumeStore := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).
		SetUniqueKey(resource.VolumeKey).SetDeleteGuard(sqlite.VolumeDeleteGuard)
	workloads := storedView{comps: compStore, apps: appStore, deploys: deployStore, vols: volumeStore,
		existsIn: resourceExistsIn(db), ancestorsOf: workloadGraph.Ancestors}
	comps := &ComponentHandler{
		ResourceHandler:  NewResourceHandler[resource.ComponentSpec, resource.ComponentStatus](compStore, "components"),
		comps:            compStore,
		apps:             appStore,
		recordDenied:     recordDeniedIn(db),
		source:           sourceChecker{ready: buildReady},
		secretEnv:        secretEnv,
		deployments:      deployStore,
		view:             workloads,
		dependents:       workloadGraph.Dependents,
		secretEnvChanged: opts.secretEnvChanged,
		mu:               workloadWrites,
	}
	comps.Register(apiMux)
	(&PlatformHandler{platform: opts.platform}).Register(apiMux)
	// Deployments (spec 020): their own Create, Update and Promote. A
	// person's write opens a delivery record in its transaction (spec 030).
	deliveries := sqlite.NewDeliveries(db)
	var _ deploymentTx = deployStore // writes in a delivery's transaction
	deploys := &DeploymentHandler{
		ResourceHandler: NewResourceHandler[resource.DeploymentSpec, resource.DeploymentStatus](deployStore, "deployments"),
		deployments:     deployStore, envs: envStore, comps: compStore,
		apps:         appStore,
		projects:     projectStore,
		schemas:      opts.schemas,
		recordDenied: recordDeniedIn(db),
		secretEnv:    secretEnv,
		view:         workloads,
		mu:           workloadWrites,
		atomic:       sqlite.NewDB(db),
		deplTx:       deployStore,
		deliveries:   deliveries,
	}
	deploys.Register(apiMux)
	(&SchemaHandler{comps: compStore, schemas: opts.schemas}).Register(apiMux)
	// Templates and their versions (spec 027), and creating from them:
	// the Component and Deployment handlers' admission over the pending
	// batch, written in one transaction.
	templates := NewTemplateHandler(sqlite.NewStore[resource.TemplateSpec, resource.TemplateStatus](db, resource.KindTemplate).SetBus(bus),
		templateVersionStore(db, bus))
	templates.use = &templateUse{
		comps: comps, deploys: deploys, view: workloads,
		atomic: sqlite.NewDB(db), apps: appStore, compsTx: compStore, deplTx: deployStore,
		deliveries:   deliveries,
		packages:     map[string]func() error{"builds": buildReady},
		recordDenied: recordDeniedIn(db),
		mu:           workloadWrites,
		now:          time.Now,
	}
	templates.Register(apiMux)
	runtime := NewRuntimeHandler(deployStore, envStore, opts.runtime)
	runtime.Register(apiMux)
	newTerminalHandler(opts.terminals, opts.members, recordDeniedIn(db), console).Register(apiMux)
	// Builds (spec 022): triggered and cancelled through the store; logs
	// share the Deployment logs' caps.
	(&BuildHandler{
		builds:   sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](db, resource.KindBuild).SetBus(bus),
		comps:    compStore,
		provider: opts.builds,
		ready:    buildReady,
		streams:  &runtime.streams, recent: &runtime.recent,
		idle: streamIdle, max: streamMax,
		stored: opts.obs, storedReady: observabilityReadiness(providers, opts.packages),
	}).Register(apiMux)
	// Stored logs and metrics (spec 023), scoped before the provider is
	// asked.
	obsHandler := newObservabilityHandler(deployStore, envStore, compStore, appStore, opts.obs, providers, opts.packages)
	obsHandler.facts = opts.networkFacts
	// Spec 036: a Secret's access log, from the Secrets provider's audit.
	if secretReconciler != nil {
		obsHandler.secretAccess = secretReconciler.ReadAccessLog
	}
	obsHandler.workload = func(ctx context.Context, principalID string) (sqlite.WorkloadPrincipal, error) {
		return sqlite.LookupWorkload(ctx, db, principalID)
	}
	obsHandler.auditState = auditStateFrom(sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](db, resource.KindSecretsSettings))
	obsHandler.Register(apiMux)
	// Networking facts, flows, traffic and traces (spec 025).
	(&NetworkingHandler{facts: opts.networkFacts}).Register(apiMux)
	newTracesHandler(obsHandler, opts.tracing, providers, opts.packages).Register(apiMux)
	// Capability's store is shared with RegistryHandler below (T019 gap
	// fix -- specs/002-http-api/spec.md Scope-IN item 2, "get/set a
	// capability's default provider", was never wired up) rather than
	// going through mountResource's private per-call store construction.
	capStore := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability).SetBus(bus)
	NewResourceHandler[resource.CapabilitySpec, resource.CapabilityStatus](capStore, "capabilities").Register(apiMux)
	mountResource[resource.ProviderSpec, resource.ProviderStatus](apiMux, db, bus, resource.KindProvider, "providers")
	// The key backs packageValidator's one-per-capability check, which two
	// simultaneous installs could both pass (RP-033).
	instStore := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance).
		SetBus(bus).SetUniqueKey(resource.ProviderInstanceKey)
	instances := NewResourceHandler[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](instStore, "provider-instances").
		WithMetadataCheck(platformWide)
	if opts.packages != nil {
		instances.WithValidate(packageValidator(opts.packages, instStore))
		// A package with users can't be removed (spec 036 plan decision
		// 6); the approval executor's store has the same guard.
		instStore.SetDeleteGuard(opts.packages.RemovalGuard())
	}
	instances.Register(apiMux)
	(&PackageHandler{catalogue: opts.packages, instances: instStore, db: db}).Register(apiMux)
	// Alerting (spec 024). Alerts are written only by serendipd, so they
	// get only reads and acknowledge; the heartbeat is a singleton with its
	// own routes. Status is the server's on every alerting kind: a rule's
	// silence changes only through its own action.
	channelStore := sqlite.NewStore[resource.NotificationChannelSpec, resource.NotificationChannelStatus](db, resource.KindNotificationChannel).SetBus(bus)
	ruleStore := sqlite.NewStore[resource.AlertRuleSpec, resource.AlertRuleStatus](db, resource.KindAlertRule).SetBus(bus)
	smtpStore := sqlite.NewStore[resource.SMTPServerSpec, resource.SMTPServerStatus](db, resource.KindSMTPServer).SetBus(bus)
	notifications := &notificationsHandler{
		channels:     channelStore,
		smtp:         smtpStore,
		heartbeats:   sqlite.NewStore[resource.HeartbeatSpec, resource.HeartbeatStatus](db, resource.KindHeartbeat).SetBus(bus).SetUniqueKey(resource.HeartbeatKey),
		secrets:      sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey),
		notifier:     opts.notifier,
		read:         opts.notifySecrets,
		recordDenied: recordDeniedIn(db),
		// UTC, as every other stored time is (spec 024 T010 F4).
		now:     func() time.Time { return time.Now().UTC() },
		sending: make(chan struct{}, maxTestSends),
	}
	NewResourceHandler[resource.AlertRuleSpec, resource.AlertRuleStatus](ruleStore, "alertrules").
		WithServerStatus().
		WithView(liveRuleView(opts.evaluated)).
		WithValidate(builtInKept(ruleStore)).
		WithPrepare(prepareAlertRule).
		WithAuthorize(resource.KindAlertRule, recordDeniedIn(db), channelUse{channels: channelStore}.check).Register(apiMux)
	notifications.registerChannels(apiMux, NewResourceHandler[resource.NotificationChannelSpec, resource.NotificationChannelStatus](channelStore, "notificationchannels").
		WithServerStatus().
		WithPrepare(prepareNotificationChannel).
		WithAuthorize(resource.KindNotificationChannel, recordDeniedIn(db), notifications.channelAuthorize).
		WithView(notifications.channelView))
	NewResourceHandler[resource.SMTPServerSpec, resource.SMTPServerStatus](smtpStore, "smtpservers").
		WithServerStatus().
		WithValidate(notifications.checkSMTP).
		WithPrepare(prepareSMTPServer).
		WithAuthorize(resource.KindSMTPServer, recordDeniedIn(db), smtpSecrets).
		WithView(notifications.smtpView).Register(apiMux)
	notifications.registerHeartbeat(apiMux)
	alertStore := sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](db, resource.KindAlert).SetBus(bus)
	// Incidents (spec 028): numbered once for the install, with their
	// comments beneath them.
	incidentStore := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident).
		SetBus(bus).SetResourceUniqueKey(resource.IncidentNumberKey)
	(&incidentsHandler{
		incidents: incidentStore,
		comments:  sqlite.NewStore[resource.IncidentCommentSpec, resource.IncidentCommentStatus](db, resource.KindIncidentComment).SetBus(bus),
		alerts:    alertStore,
		work: cmp.Or(opts.incidents, incidentCorrelator(incidentStore, alertStore, ruleStore, channelStore, graph.NewSQLiteGraph(db),
			func(ctx context.Context) (int64, error) {
				return sqlite.NextSequence(ctx, db, resource.IncidentSequence)
			})),
		recordDenied:   recordDeniedIn(db),
		now:            time.Now,
		deliver:        opts.incidentDeliver,
		tree:           graph.NewSQLiteGraph(db),
		investigations: investigationStore(db, bus),
		auditRows: func(ctx context.Context, kind, id string, from, to time.Time, limit int) ([]audit.Record, error) {
			return sqlite.AuditRowsFor(ctx, db, kind, id, from, to, limit)
		},
	}).Register(apiMux)
	(&alertsHandler{
		alerts: alertStore,
		rules:  ruleStore,
		comps:  compStore,
		apps:   appStore,
		now:    time.Now,
		// The rule actions' answers show the live time too (RP-080).
		evaluated: opts.evaluated,
	}).register(apiMux)
	// An app's Volume is made by the server (spec 032); one made here is
	// spec 007's.
	(&VolumeHandler{NewResourceHandler[resource.VolumeSpec, resource.VolumeStatus](volumeStore, "volumes").
		WithServerStatus().WithServerFields(volumeServerFields)}).Register(apiMux)
	// Not mountResource -- SecretHandler isn't the generic
	// ResourceHandler[S,St] (its Delete and value routes need
	// secretReconciler, not just a store.Store), and is skipped
	// entirely when secretReconciler is nil (see this func's own doc
	// comment).
	secretStore := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey).SetBus(bus)
	aiSettingsStore := sqlite.NewStore[resource.AISettingsSpec, resource.AISettingsStatus](db, resource.KindAISettings).SetBus(bus)
	runSecretsFor := runSecrets{ids: func(ctx context.Context) ([]string, error) {
		all, err := secretStore.List(ctx, store.ListOptions{})
		ids := make([]string, 0, len(all))
		for _, s := range all {
			ids = append(ids, s.Metadata.ID)
		}
		return ids, err
	}, names: func(ctx context.Context, id string) (string, bool) {
		sec, err := secretStore.Get(ctx, id)
		return sec.Metadata.Name, err == nil
	}, classes: maskClassesFrom(aiSettingsStore)}
	if secretReconciler != nil {
		NewSecretHandler(secretStore, secretReconciler, func(ctx context.Context, id string) error {
			return sqlite.RecordRead(ctx, db, resource.KindSecret, id)
		}).Register(apiMux)
		runSecretsFor.values = secretReconciler
	}
	// Investigation runs (spec 029): claimed, renewed, released and
	// submitted through run sessions, masked with the Secrets' values.
	(&runHandler{sessions: opts.runs, incidents: incidentStore, secrets: runSecretsFor, action: preparedAction}).Register(apiMux)
	// Investigations for people, past causes (spec 029).
	(&investigationsHandler{incidents: incidentStore, invs: investigationStore(db, bus), writer: opts.investigations,
		inner: opts.inner, builtIn: opts.builtIn, now: time.Now}).Register(apiMux)
	// The AI connection, the watchers' poll and the tier (spec 029).
	if opts.runs == nil { // registering alone, as a route test does
		opts.runs = newRunSessions(opts.investigations, investigationStore(db, bus))
	}
	aiH := &aiHandler{
		conns:     sqlite.NewStore[resource.AIConnectionSpec, resource.AIConnectionStatus](db, resource.KindAIConnection).SetBus(bus),
		settings:  aiSettingsStore,
		invs:      investigationStore(db, bus),
		incidents: incidentStore,
		models:    opts.chatModels,
		hardware:  opts.aiHardware,
		bus:       bus,
		watchers:  &watchers{},
		turns:     opts.runs.turns,
		now:       func() time.Time { return time.Now().UTC() },
	}
	if runSecretsFor.values != nil {
		aiH.secrets = runSecretsFor.values
	}
	aiH.Register(apiMux)
	registerInsights(apiMux, db, bus, channelStore)
	registerCosts(apiMux, db)
	registerDeliveries(apiMux, db)
	if opts.activity == nil {
		opts.activity = sqlite.NewActivity(db)
	}
	newActivityHandler(opts.activity, engine).Register(apiMux)
	registerProjectOverview(apiMux, db)
	(&imagePortsHandler{read: opts.imagePorts}).Register(apiMux)
	// The Incident chat card (spec 029 plan decision 16): conversations
	// private to their owner, answered by a runner through the turn hub.
	msgStore := sqlite.NewStore[resource.IncidentMessageSpec, resource.IncidentMessageStatus](db, resource.KindIncidentMessage).SetBus(bus)
	if opts.local != nil {
		opts.local.fill(investigationStore(db, bus), incidentStore, msgStore, aiH)
	}
	(&chatHandler{
		incidents: incidentStore,
		convs:     sqlite.NewStore[resource.IncidentConversationSpec, resource.IncidentConversationStatus](db, resource.KindIncidentConversation).SetBus(bus),
		msgs:      msgStore,
		atomic:    sqlite.NewDB(db),
		msgsTx:    msgStore,
		sessions:  opts.runs,
		secrets:   runSecretsFor,
		watchers:  aiH.watchers,
		builtIn:   opts.builtIn,
		action:    preparedAction,
		inner:     opts.inner,
		now:       func() time.Time { return time.Now().UTC() },
	}).Register(apiMux)
	vaultStore := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault).SetBus(bus).SetDeleteGuard(sqlite.BackupVaultDeleteGuard)
	recovery := &recoveryPointsHandler{
		points:       sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint).SetBus(bus).SetDeleteGuard(sqlite.RecoveryPointDeleteGuard),
		vaultInUse:   func(ctx context.Context, id string) error { return sqlite.VaultHoldsBackups(ctx, db, id) },
		volumes:      sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume),
		vaults:       vaultStore,
		environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		recordDenied: recordDeniedIn(db), now: time.Now,
	}
	recovery.Register(apiMux)
	(&restoreHandler{recoveryPointsHandler: recovery,
		newVolumes:   sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).SetUniqueKey(resource.VolumeKey),
		components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
	}).Register(apiMux)
	policyStore := sqlite.NewStore[resource.BackupPolicySpec, resource.BackupPolicyStatus](db, resource.KindBackupPolicy).SetBus(bus).SetResourceUniqueKey(resource.BackupPolicyVolume)
	(&backupPoliciesHandler{
		ResourceHandler: NewResourceHandler(policyStore, "backuppolicies").WithAuthorize(resource.KindBackupPolicy, recordDeniedIn(db), nil),
		policies:        policyStore, backups: recovery, now: time.Now,
	}).Register(apiMux)
	(&backupVaultsHandler{
		ResourceHandler: NewResourceHandler[resource.BackupVaultSpec, resource.BackupVaultStatus](vaultStore, "backupvaults").
			WithServerStatus().
			WithPrepare(prepareBackupVault).
			WithView(vaultView).
			WithAuthorize(resource.KindBackupVault, recordDeniedIn(db), recovery.vaultAuthorize),
		vaults: vaultStore, secrets: secretStore, values: secretReconciler, now: time.Now,
		projects: sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
	}).Register(apiMux)
	(&platformBackupsHandler{
		policies: sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](db, resource.KindPlatformBackupPolicy).
			SetBus(bus).SetUniqueKey(resource.PlatformBackupPolicyKey),
		points: sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint).
			SetBus(bus).SetDeleteGuard(sqlite.PlatformRecoveryPointDeleteGuard),
		backups: recovery, secrets: secretStore, values: secretReconciler,
		install:      func(ctx context.Context) (string, error) { return sqlite.InstanceID(ctx, db) },
		recordDenied: recordDeniedIn(db), now: time.Now,
	}).Register(apiMux)
	if opts.setupH == nil {
		opts.setupH = newSetupHandler(db, providers, opts)
	}
	opts.setupH.caps, opts.setupH.instances = capStore, instStore
	opts.setupH.provs = sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider)
	opts.setupH.Register(apiMux)
	(&platformRestoreHandler{
		db: db, pause: opts.pause,
		approvals:   approvals,
		nodes:       sqlite.NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode),
		volumes:     sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus),
		points:      sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint),
		components:  sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		deployments: sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		builds:      sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](db, resource.KindBuild),
		now:         time.Now,
	}).Register(apiMux)
	// Registered with or without a Secrets capability: it says which.
	secretsStatusHandler{reporter: opts.secretsStatus, facts: opts.networkFacts}.Register(apiMux)
	(&secretsSettingsHandler{
		settings: sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](db, resource.KindSecretsSettings).SetBus(bus),
		mu:       &sync.Mutex{},
	}).Register(apiMux)

	NewGraphHandler(graph.NewSQLiteGraph(db)).Register(apiMux)
	(&ApprovalHandler{
		approvals: approvals,
		query: func(ctx context.Context, q sqlite.ApprovalQuery) ([]resource.Approval, error) {
			return sqlite.ListApprovals(ctx, db, q)
		},
		tree: graph.NewSQLiteGraph(db),
		head: func(ctx context.Context, kind resource.Kind, id string) (string, int64, error) {
			return sqlite.ResourceHead(ctx, db, kind, id)
		},
		now: time.Now,
		nodes: &approvalNodes{nodes: nodeStores.Nodes, plans: nodeStores.Plans, cluster: opts.nodeCluster,
			points:       sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint),
			volumes:      sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume),
			components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
			environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)},
	}).Register(apiMux)
	NewRegistryHandler(registry.NewCapabilityRegistry(capStore).WithProviders(sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider))).Register(apiMux)
	readiness := NewReadinessHandler(providers)
	readiness.inference = aiH.readiness
	if opts.agentChannel != nil {
		readiness.agentChannel = opts.agentChannel.Readiness
	}
	readiness.Register(apiMux)
	signInSettings := &signInSettingsHandler{
		settings: sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](db, resource.KindSignInSettings).SetBus(bus),
		mu:       &sync.Mutex{},
	}
	signInSettings.Register(apiMux)
	az := &AuthorizationHandler{
		engine:       engine,
		assignments:  sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus),
		definitions:  sqlite.NewStore[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus](db, resource.KindRoleDefinition).SetBus(bus),
		principals:   sqlite.NewPrincipalRegistry(db),
		directory:    opts.directory,
		members:      opts.members,
		recordDenied: recordDeniedIn(db),
		exists:       resourceExistsIn(db),
		workload: func(ctx context.Context, principalID string) (sqlite.WorkloadPrincipal, error) {
			return sqlite.LookupWorkload(ctx, db, principalID)
		},
		workloads: func(ctx context.Context) ([]sqlite.WorkloadPrincipal, error) {
			return sqlite.ListWorkloadPrincipals(ctx, db)
		},
		ancestors: graph.NewSQLiteGraph(db).Ancestors,
	}
	people := newDirectoryAdmin(db, bus, az, opts)
	az.Register(apiMux)
	peopleHandler{people}.Register(apiMux)
	groupsHandler{people}.Register(apiMux)
	accountHandler{people, console}.Register(apiMux)
	apiMux.HandleFunc("GET /v1/session", console.sessionHandler(signInSettings.links))
	// Catch-all for anything under /v1/ that doesn't match a registered
	// kind/graph/registry route -- without this, an unmatched /v1/ path
	// falls through to Go's default plain-text 404, violating acceptance
	// criterion 4's literal "every error response is valid ... problem+json"
	// (T019 final-review gap fix, contract-guardian non-blocking finding).
	apiMux.HandleFunc("/", notFoundHandler)
}

// newDirectoryAdmin makes what manages people and groups, and has az ask it
// before roles change.
func newDirectoryAdmin(db *sql.DB, bus event.Bus, az *AuthorizationHandler, opts serverOptions) *directoryAdmin {
	access := opts.access
	if access == nil {
		access = identity.NewAccess(false) // nobody asks it: blocking needs WithPersonAccess
	}
	accesses := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess).SetBus(bus)
	h := &directoryAdmin{az: az, managers: opts.managers, access: access, accesses: accesses, writer: reconcile.NewPersonAccessWriter(accesses, access),
		atomic: sqlite.NewDB(db), records: sqlite.NewDirectoryRecords(db, bus), now: time.Now}
	if opts.metadata != nil {
		h.issuer = opts.metadata.Issuer
	}
	az.blocked = access.Blocked
	if opts.managers != nil {
		az.cancelLinks, az.ownersRemain, az.removing = h.cancelLinks, h.ownersRemain, h.removing
	}
	return h
}

func notFoundHandler(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, http.StatusNotFound, "not found", "no route matches "+r.Method+" "+r.URL.Path, audit.RequestIDFrom(r.Context()))
}

// mountResource constructs a Store[S, St] for kind (wired to bus) and
// registers its 5 REST routes onto mux at the given path segment.
func mountResource[S, St any](mux Mux, db *sql.DB, bus event.Bus, kind resource.Kind, path string) {
	s := sqlite.NewStore[S, St](db, kind).SetBus(bus)
	NewResourceHandler[S, St](s, path).Register(mux)
}

// templateVersionStore is the versions' store, a label unique within its
// Template. bus may be nil for a store that only reads.
func templateVersionStore(db *sql.DB, bus event.Bus) *sqlite.Store[resource.TemplateVersionSpec, resource.TemplateVersionStatus] {
	s := sqlite.NewStore[resource.TemplateVersionSpec, resource.TemplateVersionStatus](db, resource.KindTemplateVersion).SetUniqueKey(resource.TemplateVersionKey)
	if bus != nil {
		s.SetBus(bus)
	}
	return s
}

// healthzHandler answers 200 with this control plane's instance ID, so
// an agent on the same machine can tell it runs beside serendipd (spec
// 031 plan decision 9). It needs no token: the ID is no credential, and
// only matching it to an approved Node means anything.
func healthzHandler(instance string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "instance": instance})
	}
}

// instanceIDOf reads the store's instance ID; if it can't, this process
// gets a random one for its life (logged), so liveness never depends on
// it.
func instanceIDOf(db *sql.DB) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	instance, err := sqlite.InstanceID(ctx, db)
	if err != nil {
		log.Printf("api: instance id unreadable, using one for this process only: %v", err)
		return "process-" + id.New()
	}
	return instance
}

// singletonIn finds a singleton kind's one resource (the heartbeat), for
// targetSingleton routes. The uploaded certificate is found by its
// fingerprint in the HTTPS setting (spec 034).
func singletonIn(db *sql.DB) func(ctx context.Context, kind resource.Kind) (string, bool, error) {
	return func(ctx context.Context, kind resource.Kind) (string, bool, error) {
		if kind == resource.KindImportedCertificate {
			s, err := sqlite.NewHTTPS(db).GetHTTPS(ctx)
			if err != nil || s.Imported == nil {
				return "", false, err
			}
			return s.Imported.SHA256, true, nil
		}
		list, err := sqlite.NewStore[json.RawMessage, json.RawMessage](db, kind).List(ctx, store.ListOptions{})
		if err != nil || len(list) == 0 {
			return "", false, err
		}
		return list[0].Metadata.ID, true, nil
	}
}

// resourceExistsIn says whether a resource of any kind exists in db.
func resourceExistsIn(db *sql.DB) func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
	return func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, db, kind, id)
	}
}
