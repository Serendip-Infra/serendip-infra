// Command serendipd is the Serendip control-plane daemon: the HTTP API
// (api package) over core/. See specs/002-http-api/plan.md.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	// Backup schedules name time zones, which Windows and slim images
	// don't carry.
	_ "time/tzdata"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/buildinfo"
	"github.com/serendip-infra/serendip-infra/cmd/serendipd/console"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/imageinfo"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/topology"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

// resyncEvery/reconcileTimeout are specs/003-reconciliation-engine/plan.md's
// chosen defaults, not yet exposed as env vars -- nothing has needed to
// tune them yet (no profile-specific override exists), unlike
// SERENDIP_ADDR/SERENDIP_DB_PATH which real deployments already need to
// vary.
const (
	resyncEvery      = 30 * time.Second
	reconcileTimeout = 10 * time.Second
)

// defaultOpenBaoCredentialsPath follows agent/identity's existing
// /var/lib/serendip/ state-root convention (spec 004) -- a new,
// Serendip-owned path, not reused from K3s's own /etc/rancher/k3s/
// (ADR 0009's open-question 2).
const defaultOpenBaoCredentialsPath = "/var/lib/serendip/secrets/openbao-init.json"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("serendipd", buildinfo.Version())
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "break-glass" {
		if err := runBreakGlass(context.Background(), os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, "serendipd break-glass:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "identity" {
		// Also when the terminal closes: the address it registered goes then.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		err := runIdentity(ctx, os.Args[2:], os.Stderr, openIdentityConsole)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "serendipd identity:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "cluster-identity" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := runClusterIdentity(ctx, os.Args[2:], os.Stdout, os.Stderr)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "serendipd cluster-identity:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "restore" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := runRestore(ctx, os.Args[2:], os.Stdin, os.Stdout, os.Stderr)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "serendipd restore:", err)
			os.Exit(1)
		}
		return
	}
	// Not the server for a command this build doesn't know: its unit runs one
	// as root before the start.
	if len(os.Args) > 1 {
		fmt.Fprintf(os.Stderr, "serendipd: unknown command %q: version, cluster-identity, identity, restore or break-glass; none runs the server\n", os.Args[1])
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "serendipd:", err)
		if errors.Is(err, errRestartAfterRestore) {
			os.Exit(exitRestartAfterRestore)
		}
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbPath := envOr("SERENDIP_DB_PATH", "serendip.db")
	addr := envOr("SERENDIP_ADDR", ":8080")
	apiKeys := parseAPIKeys(os.Getenv("SERENDIP_API_KEYS"))
	agentListen, err := agentChannelConfig(os.Getenv("SERENDIP_AGENT_ADDR"), os.Getenv("SERENDIP_AGENT_BINARIES"), addr)
	if err != nil {
		return err
	}
	agentIssuers, err := parseAgentIssuers(os.Getenv("SERENDIP_AGENT_ISSUERS"), os.Getenv("SERENDIP_IDENTITY_ISSUER"))
	if err != nil {
		return err
	}

	// One serendipd per store, and none during a restore (spec 038).
	unlock, err := lockStore(dbPath)
	if errors.Is(err, errStoreLocked) {
		return fmt.Errorf("%s: %w", dbPath, err)
	}
	if err != nil {
		return err
	}
	defer unlock()
	// A restore cut short no longer stops serendipd while the install waits
	// for setup (spec 033): restoreAtStart, below, makes it restoring.
	// Except when it stopped inside the store's move, with no store in place:
	// opening would make an empty one there, which the move's journal doesn't
	// know. Only the command finishes that (as before spec 033).
	if err := checkNoStoreMidMove(dbPath); err != nil {
		return err
	}

	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("serendipd: close db: %v", err)
		}
	}()
	if err := sqlite.Migrate(ctx, db); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// With HTTPS on, the plain listener must be loopback only (spec 034
	// plan decision 11): the console is then served to other machines over
	// TLS alone. A change that turns HTTPS on is refused before that
	// (wireHTTPS); this catches a SERENDIP_ADDR changed since, or a store
	// restored from a backup. Without a cluster nothing serves HTTPS.
	if os.Getenv("SERENDIP_KUBECONFIG") != "" {
		httpsAtStart, err := sqlite.NewHTTPS(db).GetHTTPS(ctx)
		if err != nil {
			return fmt.Errorf("read the HTTPS setting: %w", err)
		}
		if err := checkPlainListener(addr, httpsAtStart); err != nil {
			return err
		}
	}
	// After a restore Serendip starts paused (spec 038 plan decision 9):
	// the platform services start, the API answers reads, and nothing that
	// acts on apps runs until a person resumes. A store that can't say
	// whether it's paused doesn't start.
	restored, err := sqlite.PlatformRestore(ctx, db)
	if err != nil {
		return fmt.Errorf("can't tell whether this store waits for a restore's review: %w", err)
	}
	pausedAtStart := restored.Paused()
	pause := reconcile.NewPause(pausedAtStart)
	// running closes once Serendip runs: now, or once resumed. Every loop
	// below waits for it. The startup sweeps run before writes are let
	// through: now, or inside the resume itself (BeforeResume), so a write
	// made after the resume never races them.
	running := pause.Resumed()
	sweeps := func() {
		backfillDeliveries(ctx, db)
		sweepAssignmentsAtMissingScopes(ctx, db)
	}
	if pausedAtStart {
		log.Printf("serendipd: PAUSED: restored from platform backup %s, made %s. The API answers reads; nothing is deployed, deleted, backed up or sent until an Owner at / reviews the restore and resumes (GET /v1/platform/restore)",
			restored.RecoveryPoint, restored.BackupAt.UTC().Format(time.RFC3339))
		pause.BeforeResume(func() {
			sweeps()
			log.Print("serendipd: resumed after the restore's review; everything starts")
		})
	} else {
		sweeps()
	}

	bus := event.NewInProcessBus()
	// The required capabilities and their providers, as registry data
	// (spec 033): setup reads its options from there.
	if err := seedCatalogue(ctx, db, bus); err != nil {
		return err
	}
	engine := newReconcileEngine(db, bus)
	registry := provider.NewRegistry()

	// wireKubernetes runs before api.NewServer because api.SecretHandler
	// needs the *reconcile.SecretReconciler it constructs. It only wires:
	// installing and connecting the cluster-facing providers happens in the
	// background once the API is up (kube.plan.start below), so a slow or
	// unreachable cluster degrades serendipd instead of stopping it
	// (specs/014-reconciliation-hardening plan.md decision 4).
	// The console is served on the API's own origin (specs/016-ui-mvp
	// plan.md decisions 1-2); its public URL is what browsers use and what
	// the identity provider redirects back to.
	origin, err := consoleOrigin(addr)
	if err != nil {
		return err
	}
	consoleRoutes := consoleURIs{callback: origin.String() + "/auth/callback", postLogout: origin.String() + "/"}

	// One policy engine decides for the API and works out workload
	// identities' grants for the Deployment reconciler (spec 036), so both
	// see the same assignments.
	policyEngine, stopPolicy := api.NewPolicyEngine(db, bus)
	kube, err := wireKubernetes(os.Getenv("SERENDIP_KUBECONFIG"), registry, db, bus, engine, policyEngine, consoleRoutes,
		func(issuer string) bool { return isAgentIssuer(agentIssuers, issuer) })
	if err != nil {
		return fmt.Errorf("kubernetes: %w", err)
	}
	// A new install waits for its first setup (spec 033 plan decisions 2
	// and 3): nothing installs or acts until a person confirms. running
	// then closes only once the setup gate opens too.
	var hasAdmin clusterHasAdmin
	if kube != nil {
		hasAdmin = func(ctx context.Context) (bool, error) { return thunderid.AdminSecretExists(ctx, kube.client) }
	}
	setupState, err := decideSetup(ctx, db, hasAdmin)
	if err != nil {
		return err
	}
	// A restore through the wizard, cut short, waits for the kit again.
	if setupState, err = restoreAtStart(ctx, db, setupState, dbPath, kube != nil); err != nil {
		return err
	}
	setupState, setupCode, err := ensureSetupCode(ctx, db, setupState, setupCodePath(dbPath))
	if err != nil {
		return err
	}
	setup := &setupView{}
	setup.set(setupState)
	// Setup's own goroutines write the store: shutdown waits for them.
	setupJobs := &storeJobs{}
	defer func() {
		stop() // they end with ctx, on every way out of run
		setupJobs.wait()
	}()
	// Setup is done on its own 24 h after it's installed, if nobody finishes.
	if setupState != nil && setupState.State != resource.SetupDone {
		setupJobs.goRun(func() { finishLater(ctx, db, setup, time.Now) })
	}
	// The chosen administrator's name, for an install confirmed before this
	// start: the identity setup, its sign-in and the directory use it.
	if kube != nil && setupState != nil && setupState.Choices != nil && setupState.Choices.AdminUsername != "" {
		if err := kube.firstAdmin.SetAdminUsername(setupState.Choices.AdminUsername); err != nil {
			return fmt.Errorf("setup: the chosen administrator: %w", err)
		}
	}
	setupGate := reconcile.NewSetupGate(!setupHeldBack(setupState))
	running = bothUntil(ctx, running, setupGate.Opened())
	if setupGate.Shut() {
		log.Print("serendipd: NOT SET UP: this install waits for its first setup; nothing is installed until a person confirms it (GET /v1/setup)")
		logSetupCode(origin.String(), setupCodePath(dbPath), setupCode)
	}
	var secretReconciler *reconcile.SecretReconciler
	// authn stays a nil interface (not a typed nil) without a cluster, so
	// the API falls back to API keys alone.
	var authn identity.Authenticator
	if kube != nil {
		secretReconciler = kube.secretReconciler
		authn = kube.authn
	}
	var platformCleaners map[resource.Kind]reconcile.CleanupFunc
	// deleteGuards are the API's delete guards, for deletes approved later.
	deleteGuards := map[resource.Kind]sqlite.DeleteGuard{resource.KindEnvironment: sqlite.EnvironmentDeleteGuard, resource.KindVolume: sqlite.VolumeDeleteGuard, resource.KindBackupVault: sqlite.BackupVaultDeleteGuard,
		resource.KindRecoveryPoint: sqlite.RecoveryPointDeleteGuard}
	if kube != nil {
		platformCleaners = kube.cleaners
		deleteGuards[resource.KindProviderInstance] = kube.packages.RemovalGuard()
	}
	// Spec 031: the Node reconciler and the agent channel share the
	// in-memory heartbeats (RP-178) and the join tokens' state.
	heartbeats := reconcile.NewNodeHeartbeats()
	var compute reconcile.NodeCluster
	if kube != nil {
		compute = kube.compute
	}
	// The agent channel: its own listener, off unless set, over TLS from
	// the internal CA (spec 034 T013).
	var channel *api.AgentChannel
	var channelTLS *agentTLS
	if agentListen != nil {
		if kube != nil {
			channelTLS = newAgentTLS(agentListen.host, kube.certificates.SecretRef(resource.CertificateAgentChannel), kube.keyPairs, kube.certificates.CACertificate)
		} else {
			channelTLS = newAgentTLS(agentListen.host, reconcile.SecretRef{}, nil, nil)
		}
		channel = &api.AgentChannel{Addr: agentListen.addr, Binaries: agentListen.binaries, Heartbeats: heartbeats,
			Trust: channelTLS.Trust, Readiness: channelTLS.Readiness}
	}
	nodeStores := sqlite.NewNodeStores(db, bus)
	var copies reconcile.VolumeCopies
	if kube != nil {
		copies = kube.copies
	}
	volumes := localVolumes(nodeStores.Nodes, compute, copies)
	approvals := registerApprovals(db, bus, engine, secretReconciler, platformCleaners, deleteGuards, nodeStores, volumes)
	if err := registerNodes(ctx, db, bus, engine, nodeStores, compute, copies, volumes, heartbeats, channel); err != nil {
		return err
	}
	if len(agentIssuers) > 0 {
		agents, err := agentVerifiers(ctx, agentIssuers)
		if err != nil {
			return err
		}
		// Tokens are routed by issuer: an agent issuer's only ever become
		// agents, everything else goes to the human issuer's verifier.
		authn = oidc.NewIssuerRouter(authn, agents)
	}

	// Before the API starts, so the administrator can act from the first
	// request (spec 017 plan.md decision 7).
	if kube != nil {
		if err := bootstrapAdmin(ctx, db, bus, kube.adminSubject); err != nil {
			return err
		}
	}

	webConsole := &api.Console{Handler: console.Handler(), Origin: origin, Sessions: api.NewSessions(api.SessionConfig{})}
	if kube != nil {
		webConsole.Login = kube.login.client
		webConsole.TLSLogin = kube.tlsLogin.client
		webConsole.Confirm, webConsole.TLSConfirm = kube.confirm.plain.client, kube.confirm.tls.client
	}
	var serverOpts []api.ServerOption
	// Alerts (spec 024), built before the API so test sends share their
	// sender; started below with the other loops.
	var alerts *alerting
	if kube != nil {
		alerts = wireAlerting(db, bus, kube.observability, secretReconciler, publicConsoleURL(webConsole), kube.clusterRanges, kube.network.RequestMetrics, kube.tracing, nodeStores.Nodes)
		// A backup deleted by name is deleted from its vault too.
		forgetBackup, forgetPlatform, platformBackups := registerBackups(db, dbPath, bus, engine, alerts, kube)
		approvals.UseTargetCleanup(resource.KindRecoveryPoint, forgetBackup)
		approvals.UseTargetCleanup(resource.KindPlatformRecoveryPoint, forgetPlatform)
		// However run ends: one under way has services stopped, and writes
		// the store.
		defer platformBackups.Close()
		// Budgets (spec 030) notify through the alerts' delivery loop.
		wireBudgets(db, bus, kube.costs, alerts.delivery)
		serverOpts = append(serverOpts, api.WithNotifier(alerts.client, alerts.secrets), api.WithRuleEvaluated(alerts.evaluator.LastEvaluated),
			api.WithIncidentDelivery(alerts.delivery.EnqueueIncident), api.WithIncidentCorrelator(alerts.evaluator.Incidents()),
			api.WithInvestigations(alerts.evaluator.Investigations()),
			// The alerts' check is kept told of the cluster's own addresses.
			api.WithImagePorts(imageinfo.New(alerts.client.Check).Ports))
	}
	if kube != nil {
		serverOpts = append(serverOpts, api.WithDirectory(kube.directory), api.WithMemberships(kube.members), api.WithPersonAccess(kube.access), api.WithDirectoryManagers(kube.directory.managers), api.WithRuntime(kube.runtime), api.WithConfigSchemas(kube.schemas), api.WithPlatformView(kube.platformView), api.WithPackages(kube.packages), api.WithBuilds(kube.builds), api.WithObservability(kube.observability), api.WithTracing(kube.tracing), api.WithNetworking(kube.network.Facts), api.WithSecretsStatus(kube.secrets), api.WithSecretEnvChanged(kube.secretEnvChanged), api.WithResourceMetadata(api.ResourceMetadata{
			Issuer: kube.issuer, CLIClient: thunderid.ClientID, AssistantClient: thunderid.DelegateClientID, ConfirmClient: thunderid.ConfirmClientID,
		}), api.WithMCP())
	}
	// The inference capability (spec 029): the connection test reaches the
	// endpoint through the OpenAI-compatible provider.
	models := openAICompatible
	if kube != nil {
		models = kube.models
		serverOpts = append(serverOpts, api.WithAIHardware(kube.hardware.hardware))
	}
	serverOpts = append(serverOpts, api.WithChatModels(models))
	// The built-in runner (spec 029 T011) needs the Secrets capability:
	// a run is never sent unmasked.
	var runner *builtInRunner
	if kube != nil {
		runner = wireBuiltInRunner(bus, models)
		serverOpts = append(serverOpts, runner.serverOptions()...)
	}
	// The node routes read the cluster through the Compute provider (spec
	// 031): a remove's local volumes, a drain preview's pods, and the
	// availability report's platform workloads and Component counts
	// (T023). Without a cluster those are named unknown.
	// Spec 038: how the platform's own backups are doing.
	serverOpts = append(serverOpts, api.WithPlatformBackupHealth(platformBackupHealth(db)))
	serverOpts = append(serverOpts, api.WithNodeCluster(nodeClusterView(nodeStores.Nodes, compute, volumes)))
	if channel != nil {
		serverOpts = append(serverOpts, api.WithAgentChannel(channel))
	}
	activityDB, err := sqlite.OpenReader(ctx, dbPath)
	if err != nil {
		return err
	}
	defer activityDB.Close()
	serverOpts = append(serverOpts, api.WithActivity(sqlite.NewActivity(activityDB)), api.WithPolicyEngine(policyEngine), api.WithPause(pause), api.WithSetupGate(setupGate), api.WithSetup(setup.access()))
	// Spec 033: what the wizard reads of the machines (T009).
	var detect func(context.Context) (detectedNetwork, error)
	if kube != nil {
		detect = kube.network.detect
	}
	sources, err := setupSources(compute, detect)
	if err != nil {
		return err
	}
	serverOpts = append(serverOpts, api.WithSetupSources(sources))
	// Spec 034: the HTTPS setting and certificates. The HTTPS reconciler
	// (T009) shares https.settings: it writes what setup stages.
	var certs *certmanager.Provider
	if kube != nil {
		certs = kube.certificates
	}
	https, err := wireHTTPS(db, certs, os.Getenv("SERENDIP_ACME_CA_FILE"), addr)
	if err != nil {
		return err
	}
	if kube != nil {
		// The pod network's addresses on the Node aren't for a record
		// (T019 found one offered).
		https.options.ClusterRanges = kube.clusterRanges
	}
	serverOpts = append(serverOpts, api.WithHTTPS(https.options))
	serverOpts = append(serverOpts, registerProtection(engine, db, kube)...)
	// Terminals in running apps (spec 035). They end before the server is
	// asked to stop, which waits for their streams, and before db closes.
	endTerminals := func() {}
	recoverTerminals := func() {}
	if kube != nil {
		terminals := newTerminals(db, kube.terminals, policyEngine)
		serverOpts = append(serverOpts, api.WithTerminals(terminals))
		endTerminals = sync.OnceFunc(func() { stopTerminals(terminals) })
		recoverTerminals = func() {
			if err := terminals.Recover(ctx); err != nil && ctx.Err() == nil {
				log.Printf("serendipd: terminals left open by the last stop: %v", err)
			}
		}
	}
	defer endTerminals()
	// The wizard's restore (spec 033 T012): wizardRestored is closed once its
	// store is in place, and serendipd then stops to start on it.
	var wizardRestored <-chan struct{}
	if kube != nil {
		serverOpts = append(serverOpts, api.WithFirstAdmin(kube.firstAdmin))
		wr, err := newWizardRestore(ctx, db, setup, dbPath, os.Getenv("SERENDIP_KUBECONFIG"),
			envOr("SERENDIP_OPENBAO_CREDENTIALS_PATH", defaultOpenBaoCredentialsPath))
		if err != nil {
			return err
		}
		serverOpts = append(serverOpts, api.WithSetupRestorer(wr))
		wizardRestored = wr.restored
	}
	var restartAfterRestore atomic.Bool
	go func() {
		select {
		case <-wizardRestored:
			restartAfterRestore.Store(true)
			stop()
		case <-ctx.Done():
		}
	}()
	srv := api.NewServer(db, bus, apiKeys, authn, secretReconciler, registry, webConsole, serverOpts...)
	srv.RegisterOnShutdown(stopPolicy)
	srv.Addr = addr
	// The console over TLS (spec 034 T011): the same handler on
	// SERENDIP_TLS_ADDR, opened by the HTTPS reconciler's console step, and
	// at startup from the stored setting so a restart doesn't take the
	// console off its domain until the engine runs.
	var consoleTLS *consoleListener
	if kube != nil {
		consoleTLS = newConsoleListener(os.Getenv("SERENDIP_TLS_ADDR"), addr, srv.Handler, webConsole, kube.keyPairs)
		defer consoleTLS.Close()
		registerHTTPS(engine, db, https.settings, kube, nodeStores.Nodes, consoleTLS, agentListen.certificateName())
		httpsStore := sqlite.NewHTTPS(db)
		go consoleTLS.serveStored(ctx, httpsStore.GetHTTPS, func(s resource.HTTPSSetting) reconcile.SecretRef {
			return reconcile.HTTPSKeyPair(s, resource.CertificateConsole, kube.certificates)
		})
	}
	var agentSrv *http.Server
	var agentLn net.Listener
	if channel != nil {
		// Bound now, so a taken port stops startup rather than a running
		// serendipd.
		if agentLn, err = net.Listen("tcp", agentListen.addr); err != nil {
			return fmt.Errorf("agent channel: %w", err)
		}
		agentSrv = &http.Server{
			Addr:              agentListen.addr,
			Handler:           channel.Handler(),
			ReadHeaderTimeout: api.ReadHeaderTimeout,
			ReadTimeout:       api.ReadTimeout,
			WriteTimeout:      api.WriteTimeout,
			IdleTimeout:       api.IdleTimeout,
			MaxHeaderBytes:    api.MaxHeaderBytes,
		}
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("serendipd: listening on %s (db: %s)", addr, dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		close(errCh)
	}()
	agentErrCh := make(chan error, 1)
	if agentSrv != nil {
		go func() {
			// While paused, and until its key pair is read, the port is
			// bound but nothing is served: an agent waits, as for a stopped
			// serendipd. GET /v1/readiness says why.
			if !afterResume(ctx, running) {
				agentLn.Close()
				return
			}
			go channelTLS.watch(ctx)
			if !channelTLS.canServe() {
				// No cluster, no certificate: refuse connections at once
				// rather than leave agents waiting on a bound port.
				log.Printf("serendipd: the agent channel on %s doesn't serve: its certificate comes from the cluster's internal CA, and serendipd runs without a cluster", agentSrv.Addr)
				agentLn.Close()
				return
			}
			select {
			case <-channelTLS.served():
			case <-ctx.Done():
				agentLn.Close()
				return
			}
			log.Printf("serendipd: agent channel listening on %s over TLS; plain HTTP only for joined agents' own node routes", agentSrv.Addr)
			if err := agentSrv.Serve(newSniffListener(agentLn, channelTLS.config(), sniffTimeout)); err != nil && !errors.Is(err, http.ErrServerClosed) {
				agentErrCh <- err
			}
		}()
	}

	// engineDone always closes once Run returns, regardless of why --
	// used below to make sure no reconcile call is still in flight
	// before db.Close() runs. engineErrCh, in contrast, only ever
	// receives a value for a genuine crash (never for a plain ctx
	// cancellation): if it reacted to ctx cancellation the same way
	// ctx.Done() itself does, Go's select below could race and pick
	// this case instead of the ctx.Done() shutdown branch, skipping
	// srv.Shutdown() entirely -- errCh above avoids the same race only
	// because it's closed downstream of Shutdown() being called, not in
	// direct, parallel reaction to ctx.
	engineDone := make(chan struct{})
	engineErrCh := make(chan error, 1)
	go func() {
		defer close(engineDone)
		if !afterResume(ctx, running) {
			return
		}
		log.Print("serendipd: reconcile engine starting")
		if err := engine.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			engineErrCh <- err
		}
	}()

	// alertsDone closes when the alert loops have stopped; without a
	// cluster there are none.
	stopped := make(chan struct{})
	close(stopped)
	var alertsDone <-chan struct{} = stopped
	// runnerStarted closes once the built-in runner was started, or never
	// will be: shutdown waits for it before waiting for the runner.
	var runnerStarted <-chan struct{} = stopped
	if kube != nil {
		// Alerts (spec 024): the evaluator and delivery loop write the
		// store, so they stop with ctx before it closes.
		// Each waits for running: none runs while paused.
		alertsDone = held(ctx, running, func() { <-alerts.run(ctx) })
		// Serendip's own credential is kept valid, paused or not set up
		// included; its audit rows wait for running.
		alertsDone = bothDone(alertsDone, keepClusterIdentity(ctx, running, db, kube.clusterIdentity))
		// The networking loop writes audit rows, so it's waited for too.
		alertsDone = bothDone(alertsDone, kube.network.done)
		// The cost collector (spec 030) writes the cost tables.
		alertsDone = bothDone(alertsDone, held(ctx, running, func() { kube.costs.Run(ctx) }))
		// Setup goroutines touch only the cluster API and the registry,
		// never the store, so shutdown doesn't wait for them; the move to
		// installed, which writes the store, runs in setupJobs. The platform
		// services start while paused, but not the networking loop, which
		// acts on apps' traffic; it still closes network.done when ctx ends.
		if networking := kube.plan.networking; networking != nil {
			kube.plan.networking = func(ctx context.Context) {
				// Called even when ctx ended while paused: run returns at
				// once then, and closes network.done, which shutdown waits for.
				afterResume(ctx, running)
				networking(ctx)
			}
		}
		platformCaps := []string{capStorage, capSecrets, capGateway, capAppPlatform, capIdentity}
		startPlatform := func() {
			t := newTracker(registry, setupBackoff, platformCaps...)
			// Spec 033: an install being set up is installed once all are ready.
			t.onAllReady = func() {
				setupJobs.goRun(func() { markInstalled(ctx, db, setup, setupCodePath(dbPath), time.Now) })
			}
			kube.plan.start(ctx, t)
		}
		if setupGate.Shut() {
			// The platform services install once setup is confirmed.
			for _, c := range platformCaps {
				registry.SetReadiness(c, provider.Readiness{Reason: readinessNotSetUp, Message: "waiting for setup"})
			}
			go func() {
				select {
				case <-setupGate.Opened():
					startPlatform()
				case <-ctx.Done():
				}
			}()
		} else {
			startPlatform()
		}
		runnerStarted = held(ctx, running, func() { runner.runner.Start(ctx) })
	} else {
		log.Print("serendipd: all capabilities ready")
	}

	// Older activity is filled in beside everything else (spec 035). It
	// writes the store, so shutdown waits for it as for the alert loops.
	alertsDone = bothDone(alertsDone, held(ctx, running, func() { fillActivity(ctx, db) }))
	// What a crash left open in apps is ended (spec 035). It writes the store.
	alertsDone = bothDone(alertsDone, held(ctx, running, recoverTerminals))

	select {
	case <-ctx.Done():
		log.Print("serendipd: shutdown signal received")
		endTerminals()
		// The agent channel stops first: no node writes while the loops
		// drain.
		if agentSrv != nil {
			agentCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := agentSrv.Shutdown(agentCtx); err != nil {
				log.Printf("serendipd: agent channel shutdown: %v", err)
			}
			cancel()
		}
		<-engineDone
		waitAlerts(alertsDone)
		<-runnerStarted
		if runner != nil {
			runner.waitIdle()
		}
		if consoleTLS != nil {
			consoleTLS.Close()
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			// A client that stopped reading holds its answer open for up to
			// its write deadline. A request still under way is cut off.
			log.Printf("serendipd: closing the connections still open: %v", err)
			srv.Close()
		} else {
			log.Print("serendipd: shut down cleanly")
		}
		if restartAfterRestore.Load() {
			return errRestartAfterRestore
		}
		return nil
	case err := <-errCh:
		stop()
		<-engineDone
		waitAlerts(alertsDone)
		<-runnerStarted
		if runner != nil {
			runner.waitIdle()
		}
		if err != nil {
			return fmt.Errorf("serve: %w", err)
		}
		return nil
	case err := <-agentErrCh:
		stop()
		<-engineDone
		waitAlerts(alertsDone)
		<-runnerStarted
		if runner != nil {
			runner.waitIdle()
		}
		return fmt.Errorf("agent channel: %w", err)
	case err := <-engineErrCh:
		stop()
		waitAlerts(alertsDone)
		<-runnerStarted
		if runner != nil {
			runner.waitIdle()
		}
		return fmt.Errorf("reconcile engine: %w", err)
	}
}

// newReconcileEngine constructs the Engine and registers its one
// Reconciler (spec 003: Cluster health, no other kind yet). Not started
// here -- the caller runs engine.Run(ctx) itself so it can share the same
// shutdown-signal ctx the HTTP server already uses.
func newReconcileEngine(db *sql.DB, bus event.Bus) *reconcile.Engine {
	clusters := sqlite.NewStore[resource.ClusterSpec, resource.ClusterStatus](db, resource.KindCluster)
	providers := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider)

	engine := reconcile.NewEngine(bus, resyncEvery, reconcileTimeout)
	engine.Register(resource.KindCluster, reconcile.NewClusterReconciler(clusters, providers, reconcile.TCPHealthChecker{}),
		func(ctx context.Context) ([]graph.ResourceRef, error) {
			list, err := clusters.List(ctx, store.ListOptions{})
			if err != nil {
				return nil, err
			}
			refs := make([]graph.ResourceRef, len(list))
			for i, c := range list {
				refs[i] = graph.ResourceRef{Kind: resource.KindCluster, ID: c.Metadata.ID}
			}
			return refs, nil
		})
	return engine
}

// registerNodes wires the Node reconciler (spec 031 T018): health, the
// cordon and settings drift, joins (T019), drains and removals (T021),
// read through the Compute capability (compute nil: no cluster, so what
// the cluster says stays Unknown, and volumes nil refuses every removal).
func registerNodes(ctx context.Context, db *sql.DB, bus event.Bus, engine *reconcile.Engine, nodes sqlite.NodeStores, compute reconcile.NodeCluster,
	copies reconcile.VolumeCopies, volumes reconcile.LocalVolumesFunc, heartbeats *reconcile.NodeHeartbeats, channel *api.AgentChannel) error {
	opsFor := func(ctx context.Context, nodeID string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error) {
		return sqlite.NodeOperationsFor(ctx, db, nodeID, phases...)
	}
	instance, err := sqlite.InstanceID(ctx, db)
	if err != nil {
		return fmt.Errorf("nodes: %w", err)
	}
	join := reconcile.NodeJoin{
		Approvals: sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus),
		ApprovalsFor: func(ctx context.Context, targetID string) ([]resource.Approval, error) {
			return sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{TargetID: targetID})
		},
		RevokeCredential: func(ctx context.Context, nodeID string) (bool, error) {
			return sqlite.RevokeNodeCredential(ctx, db, nodeID)
		},
		InstanceID:     instance,
		Requirements:   joinRequirements,
		ClusterAPIPort: clusterAPIPort,
		LocalVolumes:   volumes,
		Copies:         copies,
	}
	if channel != nil {
		join.TokenHeld = channel.JoinTokenHeld
	}
	engine.Register(resource.KindNode, reconcile.NewNodeReconciler(nodes.Nodes, nodes.Operations, opsFor, compute, heartbeats).WithJoin(join),
		lister(nodes.Nodes, resource.KindNode))
	// The topology planner and the plan runner (spec 031 T020).
	engine.Register(resource.KindTopologyPlan, reconcile.NewTopologyReconciler(reconcile.TopologyConfig{
		Plans: nodes.Plans, Nodes: nodes.Nodes, Operations: nodes.Operations, OpsFor: opsFor,
		Approvals: join.Approvals, ApprovalsFor: join.ApprovalsFor, Cluster: compute,
		TokenHeld: join.TokenHeld, ClusterAPIPort: clusterAPIPort, Copies: copies,
		ReplicatedStorage: packageInstalled(sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance), capReplicatedStorage),
	}), reconcile.TopologyLister(nodes.Plans))
	// Every Environment's availability, from the Nodes (spec 031 T023):
	// single-instance with its reason, rechecked on the engine's resync.
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).SetBus(bus)
	engine.Register(resource.KindEnvironment, reconcile.NewEnvironmentReconciler(envs, nodes.Nodes), lister(envs, resource.KindEnvironment))
	return nil
}

// clusterAPIPort is the cluster's API port on its control-plane members
// (K3s, like Kubernetes, serves it on 6443).
const clusterAPIPort = "6443"

// joinRequirements are what the cluster's components need of a joining
// machine (spec 031 plan decision 9): the CNI's minimum kernel.
var joinRequirements = topology.Requirements{MinKernel: "5.10"}

// componentCounter and podLister are Compute provider reads only the
// node and availability routes make (not part of reconcile.NodeCluster).
type (
	componentCounter interface {
		ComponentWorkloads(ctx context.Context) (localVolume, singleReplica int, err error)
	}
	podLister interface {
		PodsOn(ctx context.Context, name string) ([]string, error)
	}
)

// nodeClusterView is what the node and availability routes read from the
// cluster: nil fields without one.
func nodeClusterView(nodes store.Store[resource.NodeSpec, resource.NodeStatus], compute reconcile.NodeCluster, volumes reconcile.LocalVolumesFunc) api.NodeCluster {
	v := api.NodeCluster{LocalVolumes: volumes}
	if compute == nil {
		return v
	}
	v.PlatformWorkloads = compute.PlatformWorkloads
	if c, ok := compute.(componentCounter); ok {
		v.Workloads = c.ComponentWorkloads
	}
	if c, ok := compute.(podLister); ok {
		// By the Node's cluster name. One not in the cluster yet runs
		// nothing there; a joined one whose name isn't recorded yet is
		// unknown, never "none".
		v.Pods = func(ctx context.Context, nodeID string) ([]string, error) {
			n, err := nodes.Get(ctx, nodeID)
			if err != nil {
				return nil, err
			}
			if n.Status.ClusterName == "" {
				if n.Status.Phase == resource.NodeJoined || n.Status.Phase == resource.NodeDraining {
					return nil, fmt.Errorf("node %s: the cluster's name for it isn't recorded yet", n.Metadata.Name)
				}
				return nil, nil
			}
			return c.PodsOn(ctx, n.Status.ClusterName)
		}
	}
	return v
}

// localVolumes answers the bound volumes whose only copy is on a Node, by
// the cluster's name for the machine: those on its own disk, and the
// replicated ones with no other usable copy now (copies may be nil). A Node the cluster has no name for
// holds none there. Nil without a cluster: every remove is then refused.
func localVolumes(nodes store.Store[resource.NodeSpec, resource.NodeStatus], compute reconcile.NodeCluster, copies reconcile.VolumeCopies) reconcile.LocalVolumesFunc {
	if compute == nil {
		return nil
	}
	return func(ctx context.Context, nodeID string) ([]reconcile.VolumeRef, error) {
		n, err := nodes.Get(ctx, nodeID)
		if err != nil {
			return nil, err
		}
		if n.Status.ClusterName == "" {
			return nil, nil
		}
		// A machine the cluster no longer lists can still have volumes
		// pinned to it: an error here refuses the remove, never hides them.
		local, err := compute.LocalVolumes(ctx, n.Status.ClusterName)
		if err != nil || copies == nil {
			return local, err
		}
		last, err := copies.LastCopies(ctx, n.Status.ClusterName)
		if err != nil {
			return nil, err
		}
		return append(local, last...), nil
	}
}

// consoleOrigin is the console's public origin: SERENDIP_PUBLIC_URL, or
// http://localhost:<port of addr>. A non-localhost http origin needs
// SERENDIP_ALLOW_INSECURE_ORIGIN=1, since the session cookie would cross a
// network in clear (until HTTPS exists).
func consoleOrigin(addr string) (*url.URL, error) {
	raw := os.Getenv("SERENDIP_PUBLIC_URL")
	if raw == "" {
		_, port, err := net.SplitHostPort(addr)
		if err != nil || port == "" {
			return nil, fmt.Errorf("SERENDIP_ADDR %q: can't derive the console's public URL; set SERENDIP_PUBLIC_URL", addr)
		}
		raw = "http://localhost:" + port
	}
	origin, err := api.ParseOrigin(raw, os.Getenv("SERENDIP_ALLOW_INSECURE_ORIGIN") == "1")
	if err != nil {
		return nil, fmt.Errorf("SERENDIP_PUBLIC_URL: %w", err)
	}
	return origin, nil
}

// agentListenConfig is the agent channel's listener (spec 031 plan
// decision 6).
type agentListenConfig struct {
	addr, binaries string
	// host is addr's host, which the channel's certificate names.
	host string
}

// certificateName is the name the agent channel's certificate carries,
// "" with the channel off (spec 034 plan decision 9).
func (c *agentListenConfig) certificateName() string {
	if c == nil {
		return ""
	}
	return c.host
}

// agentChannelConfig reads SERENDIP_AGENT_ADDR (host:port; empty leaves
// the channel off) and SERENDIP_AGENT_BINARIES (a directory, optional:
// without it no binary is served). The channel never shares the
// console's address, and its host is the one new machines reach: since
// spec 034 its TLS certificate names it, so every address (0.0.0.0, ::,
// none) is refused.
func agentChannelConfig(addr, binaries, consoleAddr string) (*agentListenConfig, error) {
	if addr == "" {
		if binaries != "" {
			return nil, errors.New("SERENDIP_AGENT_BINARIES is set but SERENDIP_AGENT_ADDR isn't: the binaries are served only on the agent channel")
		}
		return nil, nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return nil, fmt.Errorf("SERENDIP_AGENT_ADDR %q: want host:port, such as 192.168.1.22:8089", addr)
	}
	if ip, err := netip.ParseAddr(host); host == "" || (err == nil && (ip.IsUnspecified() || ip.Zone() != "")) {
		return nil, fmt.Errorf("SERENDIP_AGENT_ADDR %q: name the address new machines reach, such as 192.168.1.22:8089: "+
			"the agent channel's TLS certificate names it (spec 034), so it can't listen on every address", addr)
	}
	if addr == consoleAddr {
		return nil, fmt.Errorf("SERENDIP_AGENT_ADDR %q is the console's own address (SERENDIP_ADDR); the agent channel needs its own", addr)
	}
	if binaries != "" {
		fi, err := os.Stat(binaries)
		if err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("SERENDIP_AGENT_BINARIES %q: not a directory", binaries)
		}
	}
	return &agentListenConfig{addr: addr, binaries: binaries, host: host}, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// parseAPIKeys parses SERENDIP_API_KEYS, format "token1:actor1,token2:actor2"
// (see api.AuthMiddleware's doc comment; logged-in people come from the
// identity provider instead). Malformed
// entries are skipped with a warning rather than failing startup; an
// empty/unset env var means every request gets 401, which is a safe
// default, not a silent open door.
func parseAPIKeys(raw string) map[string]string {
	keys := make(map[string]string)
	if raw == "" {
		return keys
	}
	for _, pair := range strings.Split(raw, ",") {
		token, actor, ok := strings.Cut(pair, ":")
		if !ok || token == "" || actor == "" {
			log.Printf("serendipd: skipping malformed SERENDIP_API_KEYS entry %q", pair)
			continue
		}
		// Names of authenticated people and agents (core/identity.Actor) and
		// of Serendip itself: an API key may not claim to be one.
		if audit.ReservedActor(actor) {
			log.Printf("serendipd: skipping SERENDIP_API_KEYS entry for actor %q: \"serendipd\" and the prefixes \"person:\", \"agent:\", \"system:\" and \"node:\" are reserved", actor)
			continue
		}
		keys[token] = actor
	}
	return keys
}

// waitAlerts waits, at most 30 s, for the alert loops to stop, so the
// store isn't closed under one of their writes (their sends are bounded
// by the sender's own timeouts).
func waitAlerts(done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		log.Print("serendipd: alert loops still running after 30 s; closing anyway")
	}
}

// afterResume waits until running closes, and reports false if ctx ended
// first, or meanwhile: a select picks either when both are ready.
func afterResume(ctx context.Context, running <-chan struct{}) bool {
	select {
	case <-running:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// held runs fn once running closes, unless ctx ends first. The answer
// closes when fn has returned, or was skipped.
func held(ctx context.Context, running <-chan struct{}, fn func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if afterResume(ctx, running) {
			fn()
		}
	}()
	return done
}

// bothDone closes once a and b have.
func bothDone(a, b <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() { <-a; <-b; close(done) }()
	return done
}

// bothUntil closes once a and b have, unless ctx ends first: then it never
// closes, and its goroutine is gone.
func bothUntil(ctx context.Context, a, b <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		for _, c := range []<-chan struct{}{a, b} {
			select {
			case <-c:
			case <-ctx.Done():
				return
			}
		}
		close(done)
	}()
	return done
}
