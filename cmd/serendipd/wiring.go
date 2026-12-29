package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	coreidentity "github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/investigate"
	"github.com/serendip-infra/serendip-infra/providers/ai/llamacpp"
	"github.com/serendip-infra/serendip-infra/providers/ai/openaicompat"
	"github.com/serendip-infra/serendip-infra/providers/application/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/backup/restic"
	buildplane "github.com/serendip-infra/serendip-infra/providers/build/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	computekube "github.com/serendip-infra/serendip-infra/providers/compute/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/networking/cilium"
	obsplane "github.com/serendip-infra/serendip-infra/providers/observability/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
	"github.com/serendip-infra/serendip-infra/providers/storage/localpath"
	"github.com/serendip-infra/serendip-infra/providers/storage/longhorn"
)

// defaultReensureInterval is how often the gateway and application
// platform foundations are re-ensured (plan.md decision 2): drift repair,
// not convergence, so minutes.
const defaultReensureInterval = 5 * time.Minute

// kubeWiring is the Kubernetes-facing half of serendipd: reconcilers wired
// to lazy provider handles, and the background plan that sets the real
// providers up.
type kubeWiring struct {
	// client and deployments are what backups run on (spec 032).
	client *kubernetes.Client
	// clusterIdentity is who client is to the cluster (spec 035).
	clusterIdentity reconcile.ClusterIdentity
	deployments     reconcile.DeploymentProvider
	// platform is the application platform, whose releases a platform
	// backup saves (spec 038).
	platform         reconcile.ReleaseKeeper
	volumes          *reconcile.VolumeReconciler
	secretReconciler *reconcile.SecretReconciler
	// secrets is the Secrets capability's handle, for its encryption at
	// rest report (spec 026).
	secrets *lazySecrets
	// secretEnvChanged reconciles a Component's Deployments when its
	// secret variables change (spec 026).
	secretEnvChanged func(ctx context.Context, componentID string)
	// cleaners are the platform's clean-ups for removed Deployments,
	// Environments and Projects (spec 020), run by the approval reconciler.
	cleaners map[resource.Kind]reconcile.CleanupFunc
	// packages are the optional packages offered (spec 020).
	packages reconcile.Catalogue
	// hardware is the nodes' hardware for the AI tier, and models the
	// inference provider's factory, reaching the local-model package
	// through the port-forward (spec 029).
	hardware *hardwareCache
	models   func(baseURL, apiKey string) ai.ChatModel
	// runtime reads what Deployments run as, once the platform is ready.
	runtime *lazyRuntime
	// terminals opens terminals in them (spec 035), once it's ready too.
	terminals *lazyTerminals
	// schemas checks configuration, once the platform is ready.
	schemas *lazySchemas
	// platformView describes the platform, once it's ready.
	platformView *lazyPlatformView
	// builds runs builds while the builds package is Ready (spec 022).
	builds *lazyBuilds
	// observability reads stored logs and metrics while the observability
	// package is Ready (spec 023).
	observability *lazyObservability
	authn         *lazyAuthenticator
	// identityCredential is serendipd's own at the identity provider, for
	// platform backups (spec 040).
	identityCredential func(ctx context.Context) (string, error)
	// compute is the Compute capability (spec 031): the node reconcilers
	// and the node routes read and drain machines through it (T018-T021).
	compute reconcile.NodeCluster
	// copies is the replicated storage package's, for drains and removals.
	copies reconcile.VolumeCopies
	login  *lazyLogin
	// tlsLogin is the console's login over TLS, under https://<domain>
	// (spec 034 T012).
	tlsLogin *lazyLogin
	// confirm has a person enter their password again (spec 035 T054).
	confirm   *confirms
	directory *lazyDirectory
	// members says which groups a person is in, by ID (spec 040).
	members *coreidentity.Memberships
	// access says who is blocked or was signed out everywhere (spec 040).
	access *coreidentity.Access
	// identityHTTPS is the identity provider's part of HTTPS (spec 034
	// T012).
	identityHTTPS *thunderid.HTTPS
	// issuer is the human issuer once identity is set up, or "".
	issuer func() string
	plan   setupPlan
	// adminSubject is the identity provider's bootstrap administrator,
	// made Owner at "/" on first start (spec 017).
	adminSubject string
	// firstAdmin is the Identity provider's first administrator, which
	// setup's confirm sets before the provider installs (spec 033).
	firstAdmin *thunderid.Deployer
	// certificates is the Certificates provider (spec 034).
	certificates *certmanager.Provider
	// gatewayHTTPS is the gateway's HTTPS part once its setup finished,
	// for the HTTPS reconciler (spec 034).
	gatewayHTTPS *lazyGatewayHTTPS
	// consoleBackend finds where the gateway reaches the console's TLS
	// listener, and apps is the application platform's part of HTTPS
	// (spec 034 T010).
	consoleBackend func(context.Context) (reconcile.ConsoleBackend, error)
	// gatewayAddresses are this machine's addresses D's records name, for
	// the gateway's Service (spec 034 T019); nil when serendipd runs
	// outside the cluster (SERENDIP_CONSOLE_BACKEND_ADDR set, as on kind).
	gatewayAddresses func(context.Context, string) ([]string, error)
	apps             reconcile.ApplicationHTTPS
	// keyPairs reads a key pair from its Secret, for the console's TLS
	// listener (spec 034 T011).
	keyPairs func(context.Context, reconcile.SecretRef) (keyPairSecret, error)
	// clusterRanges reads the cluster's own address ranges, which
	// notifications never reach (spec 024), with the network layer's pod
	// ranges (spec 025).
	clusterRanges func(context.Context) ([]netip.Prefix, error)
	// network is the networking capability's cached facts (spec 025).
	network *networkState
	// tracing reads traces while the tracing package is Ready (spec 025).
	tracing *lazyTracing
	// costs samples what the nodes hold every 5 minutes (spec 030).
	costs *reconcile.CostCollector
}

// consoleURIs are the console's login callback and post-logout page,
// registered with the identity provider (specs/016-ui-mvp plan.md
// decision 7). Empty when no console is served.
type consoleURIs struct {
	callback, postLogout string
}

// wireKubernetes conditionally sets up Kubernetes access. If kubeconfigPath
// is empty, no Kubernetes-facing providers are active -- a supported,
// non-fatal startup state, since not every Serendip install has a cluster
// at first boot -- and it returns nil.
//
// Otherwise it fails fast only on configuration errors (an unreadable
// kubeconfig, a missing helm binary, an invalid setting), registers the
// Volume, Secret, Application, and Component reconcilers against lazy
// provider handles, and returns the setup plan that installs and connects
// the real providers in the background (specs/014-reconciliation-hardening
// plan.md decision 4). A slow or unreachable cluster then degrades
// serendipd -- API up, resources reporting ProviderNotReady, setup retried
// -- instead of stopping it. The Lookup + type-assert pattern from earlier
// specs is gone: each setup step hands its concrete provider to the
// matching lazy handle directly, and registers it for completeness.
func wireKubernetes(kubeconfigPath string, registry *provider.Registry, db *sql.DB, bus event.Bus, engine *reconcile.Engine, authz *policy.Engine, console consoleURIs, isAgentIssuer func(string) bool) (*kubeWiring, error) {
	if kubeconfigPath == "" {
		log.Print("serendipd: SERENDIP_KUBECONFIG not set, no Kubernetes-facing providers active")
		return nil, nil
	}

	cfg, err := kubernetes.LoadConfig(kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig %s: %w", kubeconfigPath, err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("build client: %w", err)
	}
	names, err := sqlite.LoadPlatformNames(context.Background(), db)
	if err != nil {
		return nil, err
	}
	compute := newCompute(client, registry)
	nodePort, err := parseNodePort(os.Getenv("SERENDIP_GATEWAY_NODE_PORT"))
	if err != nil {
		return nil, err
	}
	reensureEvery, err := parseReensureInterval(os.Getenv("SERENDIP_REENSURE_INTERVAL"))
	if err != nil {
		return nil, err
	}
	rollupAfter, err := parseCostRollupAfter(os.Getenv("SERENDIP_COST_ROLLUP_AFTER"))
	if err != nil {
		return nil, err
	}
	// Both deployers check that helm is on PATH: a broken install, not a
	// slow cluster, so it fails startup.
	gatewayDeployer, err := kgateway.NewDeployer(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("gateway: %w", err)
	}
	platformDeployer, err := openchoreo.NewDeployer(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("openchoreo: %w", err)
	}
	identityDeployer, err := thunderid.NewDeployer(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	buildInstaller, err := buildplane.NewInstaller(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("builds: %w", err)
	}
	obsInstaller, err := obsplane.NewInstaller(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	tracingInstaller, err := obsplane.NewTracingInstaller(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("tracing: %w", err)
	}
	filesInstaller, err := openbao.NewFilesInstaller(client, kubeconfigPath)
	if err != nil {
		return nil, fmt.Errorf("secret files: %w", err)
	}
	replicatedInstaller, err := longhorn.NewInstaller(client, kubeconfigPath, linkSpeeds(sqlite.NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode)))
	if err != nil {
		return nil, fmt.Errorf("replicated storage: %w", err)
	}
	// Workloads are given the trace endpoint while the tracing package's
	// ProviderInstance exists, known before the application provider's
	// first pass (plan decision 11 as amended in T007).
	endpoint := &traceEndpoint{}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	exists, err := capabilityInstalled(sctx, db, capTracing)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("tracing: %w", err)
	}
	if exists {
		endpoint.set(obsplane.OTLPEndpoint)
	}
	network := newNetworkState(registry, func(ctx context.Context) (detectedNetwork, error) { return detectNetwork(ctx, client) }, reensureEvery)
	network.setFlowSource = obsInstaller.SetFlowSource
	network.record = func(ctx context.Context, kind, id string, after json.RawMessage) error {
		return sqlite.RecordExternalChange(ctx, db, kind, id, after)
	}
	identityDeployer.RecordCredential(func(ctx context.Context, done bool) error {
		ctx = audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName)
		return sqlite.RecordIdentityCredential(ctx, db, thunderid.CredentialSecretName, done)
	})
	identityDeployer.SetConsoleRedirects(thunderid.ConsoleRedirects{Callback: console.callback, PostLogout: console.postLogout})
	// The issuer depends on the gateway's endpoint, known only once the
	// gateway is up, but a malformed override is a config error: fail now.
	issuerOverride := os.Getenv("SERENDIP_IDENTITY_ISSUER")
	if issuerOverride != "" {
		if _, err := thunderid.Issuer(reconcile.GatewayEndpoint{}, issuerOverride, ""); err != nil {
			return nil, fmt.Errorf("SERENDIP_IDENTITY_ISSUER: %w", err)
		}
	}
	exposure, err := gatewayExposure(os.Getenv("SERENDIP_GATEWAY_SERVICE"), os.Getenv("SERENDIP_GATEWAY_TLS_NODE_PORT"), nodePort)
	if err != nil {
		return nil, err
	}
	tlsPort, err := consoleTLSPort(os.Getenv("SERENDIP_TLS_ADDR"))
	if err != nil {
		return nil, err
	}
	findConsole, err := consoleBackend(compute.Nodes, localAddresses, os.Getenv("SERENDIP_CONSOLE_BACKEND_ADDR"), tlsPort)
	if err != nil {
		return nil, err
	}
	gwAddresses := gatewayAddresses(os.Getenv("SERENDIP_CONSOLE_BACKEND_ADDR"), localAddresses, systemLookup)
	gateway := kgateway.NewProvider(client, envOr("SERENDIP_GATEWAY_HOST", "localhost"), nodePort, openchoreo.GatewayProxyLabels()).
		WithHTTPSExposure(exposure)
	// The one DataPlane: the foundations apply it, and the HTTPS
	// reconciler moves apps to https through it (spec 034 T010).
	dataPlane := openchoreo.NewDataPlane(client)
	// Spec 034: the Certificates capability. cert-manager comes with the
	// application platform's setup (RP-302), so its calls fail until then,
	// and the HTTPS reconciler retries them.
	certificates, err := newCertificates(os.Getenv("SERENDIP_ACME_CA_FILE"), client)
	if err != nil {
		return nil, err
	}
	registry.Register(reconcile.CapabilityCertificates, certificates)
	credentialsPath := envOr("SERENDIP_OPENBAO_CREDENTIALS_PATH", defaultOpenBaoCredentialsPath)

	storage, secrets, platform, authn := &lazyStorage{}, &lazySecrets{}, &lazyPlatform{}, &lazyAuthenticator{}
	deployments, runtime, schemas, platformView := &lazyDeployments{}, &lazyRuntime{}, &lazySchemas{}, &lazyPlatformView{}
	terminals := &lazyTerminals{}
	directory := &lazyDirectory{}
	members := coreidentity.NewMemberships(directory.GroupsOf)
	groups := &groupIDs{db: db, bus: bus, members: members, directory: directory.get}
	access, err := newPersonAccess(context.Background(), db, bus, engine, directory)
	if err != nil {
		return nil, err
	}
	gatewayHTTPS := &lazyGatewayHTTPS{}
	login, tlsLogin := &lazyLogin{}, &lazyLogin{}
	builds := &lazyBuilds{}
	observability := &lazyObservability{}
	tracing := &lazyTracing{}
	// verifier is the identity setup's token verifier, shared with the
	// console's relying party (one key cache).
	var verifier atomic.Pointer[oidc.Verifier]
	// checkIssuer refuses a human issuer that is also an agent issuer,
	// which would let people's tokens be routed as agents, or the reverse.
	checkIssuer := func(issuer string) error {
		if isAgentIssuer != nil && isAgentIssuer(issuer) {
			return fmt.Errorf("identity issuer %s is also listed in SERENDIP_AGENT_ISSUERS; an issuer is for people or for agents, not both", issuer)
		}
		return nil
	}
	// consoleTLS are the console's URIs over TLS under domain (spec 034
	// plan decision 10), when a console is served.
	var consoleTLS func(domain string) thunderid.ConsoleRedirects
	if console.callback != "" {
		consoleTLS = func(domain string) thunderid.ConsoleRedirects {
			return thunderid.ConsoleRedirects{Callback: "https://" + domain + "/auth/callback", PostLogout: "https://" + domain + "/"}
		}
	}
	// identityHTTPS moves sign-in to https and back (spec 034 T012); set
	// below, once useIssuer exists.
	var identityHTTPS *thunderid.HTTPS
	confirm := newConfirms(client, db, console.callback, func(ctx context.Context, issuer, callback string) (bool, error) {
		return identityHTTPS.EnsureConfirm(ctx, issuer, callback)
	})
	// registerFailedAt is when registering the console's URIs last failed
	// (UnixNano, 0 for never): a management sign-in through the
	// port-forward, tried again at most once a minute.
	var registerFailedAt atomic.Int64
	// ensureConsoleLogin makes the console's login (on the plain listener)
	// sign in under issuer: its URIs registered with the provider, then
	// the relying party. Its failure never blocks API authentication; the
	// foundations loop retries it.
	ensureConsoleLogin := func(ctx context.Context, issuer string) {
		v := verifier.Load()
		if console.callback == "" || v == nil {
			return
		}
		if rp, ok := login.client().(interface{ Issuer() string }); ok && rp.Issuer() == issuer {
			return
		}
		// Another issuer's login would send browsers where sign-in isn't.
		login.clear()
		err := thunderid.EnsureClientRedirects(ctx, client, console.callback, console.postLogout)
		if errors.Is(err, thunderid.ErrRedirectsMissing) {
			// An install from before the console (or a changed public URL):
			// registered through the port-forward, which replaces the
			// manual step in identity.md (spec 034 T012).
			if at := registerFailedAt.Load(); at != 0 && time.Since(time.Unix(0, at)) < time.Minute {
				return // the last try failed moments ago, and said why
			}
			err = identityHTTPS.AddRedirects(ctx, issuer, thunderid.Redirects{Callback: []string{console.callback}, PostLogout: []string{console.postLogout}})
			if err != nil {
				registerFailedAt.Store(time.Now().UnixNano())
			} else {
				registerFailedAt.Store(0)
				log.Printf("serendipd: registered the console's URIs (%s, %s) with the identity provider", console.callback, console.postLogout)
			}
		}
		if err != nil {
			log.Printf("serendipd: console login not available yet: %v", err)
			return
		}
		rp, err := oidc.NewRelyingParty(oidc.RPConfig{
			Issuer: issuer, BackChannelURL: thunderid.ProxyBaseURL(client), ClientID: thunderid.ClientID,
			RedirectURL: console.callback, PostLogoutRedirectURL: console.postLogout,
			Verifier: v, HTTPClient: client.HTTPClient(),
		})
		if err != nil {
			log.Printf("serendipd: console login: %v", err)
			return
		}
		login.set(rp)
		log.Printf("serendipd: console login enabled (callback %s, issuer %s)", console.callback, issuer)
	}
	// ensureSignInDesign gives the sign-in page Serendip's look, once per
	// start (spec 035 plan decision 33). Sign-in works without it, so a
	// failure is only logged, and tried again at most every five minutes.
	var (
		designMu sync.Mutex
		designAt time.Time
		designed bool
		unnoted  bool // written, but its audit row isn't yet
	)
	ensureSignInDesign := func(ctx context.Context, issuer string) {
		designMu.Lock()
		defer designMu.Unlock()
		if designed || time.Since(designAt) < 5*time.Minute {
			return
		}
		designAt = time.Now()
		wrote, err := identityHTTPS.EnsureDesign(ctx, issuer)
		if err != nil {
			log.Printf("serendipd: the sign-in page keeps its old look for now: %v", err)
			return
		}
		if wrote {
			log.Print("serendipd: gave the identity provider's sign-in page Serendip's theme, layout and words")
			unnoted = true
		}
		if unnoted {
			ctx := audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName)
			if err := sqlite.RecordSignInPage(ctx, db, thunderid.Design()); err != nil {
				log.Printf("serendipd: the sign-in page's new look isn't in Activity yet: %v", err)
				return
			}
			unnoted = false
		}
		designed = true
	}
	setup := newIdentitySetup(db, func(ctx context.Context, issuer string, want thunderid.SetupWanted, record thunderid.SetupRecorder) error {
		return identityHTTPS.EnsureSetup(ctx, issuer, want, record)
	})
	// useIssuer makes serendipd take issuer, once the provider serves it:
	// the token verifier (tokens under another issuer are refused from
	// here on, RP-306), the console's logins (over TLS under domain, ""
	// for none) and the directory. Everything that can fail comes first,
	// so a failure changes nothing and the switch is tried again whole.
	useIssuer := func(ctx context.Context, issuer, domain string) error {
		if err := checkIssuer(issuer); err != nil {
			return err
		}
		// Keys come through the Service proxy; the issuer check is still
		// against the public issuer URL tokens carry (plan.md decision 9).
		v, err := oidc.NewVerifier(oidc.Config{
			Issuer:   issuer,
			Audience: thunderid.ClientID,
			// A person's AI assistant, through token exchange (spec 021).
			DelegateClients:  []string{thunderid.DelegateClientID},
			SignInStampClaim: thunderid.SignInStampClaim,
			JWKSURL:          thunderid.JWKSProxyURL(client),
			HTTPClient:       client.HTTPClient(),
		})
		if err != nil {
			return err
		}
		if err := v.Warm(ctx); err != nil {
			return fmt.Errorf("signing keys: %w", err)
		}
		var tlsRP *oidc.RelyingParty
		var tls thunderid.ConsoleRedirects
		if domain != "" && consoleTLS != nil {
			tls = consoleTLS(domain)
			if tlsRP, err = oidc.NewRelyingParty(oidc.RPConfig{
				Issuer: issuer, BackChannelURL: thunderid.ProxyBaseURL(client), ClientID: thunderid.ClientID,
				RedirectURL: tls.Callback, PostLogoutRedirectURL: tls.PostLogout,
				Verifier: v, HTTPClient: client.HTTPClient(),
			}); err != nil {
				return fmt.Errorf("console login over TLS: %w", err)
			}
		}
		// Before anyone is let in: who they are to the policy depends on it.
		directory.set(thunderid.NewDirectory(client, identityDeployer.Credential(), issuer))
		groups.ensure(ctx)
		registry.Register(capIdentity, v)
		authn.set(v)
		verifier.Store(v)
		// Its failure never fails the switch: the foundations loop retries.
		ensureConsoleLogin(ctx, issuer)
		if tlsRP == nil {
			tlsLogin.clear()
			confirm.serveTLS("")
		} else {
			tlsLogin.set(tlsRP)
			confirm.serveTLS(tls.Callback)
			log.Printf("serendipd: console login over TLS enabled (callback %s, issuer %s)", tls.Callback, issuer)
		}
		confirm.follow(ctx, issuer)
		return nil
	}
	identityHTTPS = thunderid.NewHTTPS(identityDeployer, thunderid.HTTPSOptions{
		Override: issuerOverride, Console: consoleTLS, Use: useIssuer, Check: checkIssuer,
	})
	signInSettings := sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](db, resource.KindSignInSettings).SetBus(bus)
	engine.Register(resource.KindSignInSettings, reconcile.NewSignInSettingsReconciler(signInSettings,
		newSignInPage(db, setup, identityHTTPS.Current, identityHTTPS.EnsureSignInLinks)), lister(signInSettings, resource.KindSignInSettings))
	// Spec 036: a workload identity that's turned off or deleted loses its
	// access and its role assignments (plan decision 8).
	revoke := reconcile.IdentityRevoker(secrets, func(ctx context.Context, principalID, reason string) (int, error) {
		return sqlite.DeleteAssignmentsToPrincipal(ctx, db, bus, resource.PrincipalWorkload, principalID, reason)
	})
	secretReconciler, volumeReconciler := registerKubernetesReconcilers(db, bus, engine, storage, secrets, platform, deployments, builds, authz, revoke)

	// baoProvider is the Secrets provider once its setup succeeded, for the
	// certificate reload that follows it.
	var baoProvider *openbao.Provider
	plan := setupPlan{
		storage: func(ctx context.Context) error {
			p, err := localpath.NewProvider(ctx, client)
			if err != nil {
				return err
			}
			registry.Register(capStorage, p)
			storage.set(p)
			log.Print("serendipd: kubernetes: storage provider (local-path) active")
			return nil
		},
		secrets: func(ctx context.Context, waiting func(string)) error {
			// On Cilium, a network policy keeps pods without an identity
			// from reaching OpenBao (spec 036 plan decision 7). Asked
			// here, not from the networking loop's cache, which may not
			// have read the cluster yet: one GET at setup.
			onCilium, err := cilium.Detect(ctx, client)
			if err != nil {
				return fmt.Errorf("network layer: %w", err)
			}
			deployer := openbao.NewDeployer(client).WithWaiting(waiting).WithCiliumPolicy(onCilium)
			if err := deployer.Ensure(ctx); err != nil {
				return fmt.Errorf("deploy: %w", err)
			}
			ca, err := deployer.CACert(ctx)
			if err != nil {
				return err
			}
			// TLS only (spec 036): the API server opens TLS to OpenBao.
			baoClient := openbao.NewClient(client.HTTPSProxyURL(openbao.Namespace, openbao.ServiceName, openbao.ListenPort), client.HTTPClient())
			if err := openbao.Bootstrap(ctx, baoClient, credentialsPath); err != nil {
				return fmt.Errorf("bootstrap: %w", err)
			}
			// WithUnseal: OpenBao comes back sealed after its pod restarts
			// (spec 026 plan decision 13).
			p := openbao.NewProvider(baoClient).WithCluster(client).WithUnseal(credentialsPath)
			p.SetCACert(ca)
			baoProvider = p
			registry.Register(capSecrets, p)
			secrets.set(p)
			log.Print("serendipd: kubernetes: secrets provider (openbao) active")
			return nil
		},
		// Runs after the secrets setup, in its goroutine, so baoProvider
		// is set.
		secretsWatch: func(ctx context.Context, report func(error)) {
			// A changed CA reaches new sign-ins, and the secret-files
			// package's provider (spec 036 T008).
			onCA := func(ca string) {
				baoProvider.SetCACert(ca)
				filesInstaller.CAChanged(ca)
			}
			openbao.NewCertReloader(client, onCA).WithReport(func(err error) {
				if err != nil {
					err = fmt.Errorf("OpenBao's TLS certificate check is failing; it keeps serving its current certificate until that ends: %w", err)
				}
				report(err)
			}).Run(ctx, openbao.CertCheckInterval)
		},
		gateway: func(ctx context.Context) (reconcile.GatewayEndpoint, error) {
			if err := gatewayDeployer.Ensure(ctx); err != nil {
				return reconcile.GatewayEndpoint{}, fmt.Errorf("deploy: %w", err)
			}
			ep, err := ensureGatewayReady(ctx, gateway)
			if err != nil {
				return reconcile.GatewayEndpoint{}, err
			}
			registry.Register(capGateway, gateway)
			gatewayHTTPS.set(gateway)
			log.Printf("serendipd: kubernetes: gateway provider (kgateway) active, external routes on %s:%d", ep.Host, ep.Port)
			return ep, nil
		},
		platform: func(ctx context.Context, ep reconcile.GatewayEndpoint) error {
			if err := platformDeployer.Ensure(ctx); err != nil {
				return fmt.Errorf("deploy: %w", err)
			}
			if err := ensurePlatformFoundations(ctx, client, dataPlane, ep); err != nil {
				return err
			}
			if err := openchoreo.CheckReady(ctx, client); err != nil {
				return fmt.Errorf("readiness: %w", err)
			}
			p := openchoreo.NewProvider(client, ep).UseNames(names)
			endpoint.attach(p)
			registry.Register(capAppPlatform, p)
			platform.set(p)
			deployments.set(p)
			runtime.set(p)
			terminals.set(p)
			schemas.set(p)
			platformView.set(p)
			network.platformReady(p)
			log.Print("serendipd: kubernetes: application platform provider (openchoreo) active")
			return nil
		},
		identity: func(ctx context.Context, ep reconcile.GatewayEndpoint) error {
			// The install's issuer, or the https one a switch left the chart
			// with (spec 034 T012): only the HTTPS reconciler moves it. The
			// console's sign-in over TLS comes back with it, under the
			// domain that switch registered.
			issuer, domain, err := identityHTTPS.SetupIssuer(ctx, ep)
			if err != nil {
				return err
			}
			if err := checkIssuer(issuer); err != nil {
				return err
			}
			if err := identityDeployer.Ensure(ctx, issuer); err != nil {
				return fmt.Errorf("deploy: %w", err)
			}
			if err := thunderid.CheckReady(ctx, client); err != nil {
				return err
			}
			if err := thunderid.EnsureRoute(ctx, client, ep, issuer); err != nil {
				return err
			}
			if err := useIssuer(ctx, issuer, domain); err != nil {
				return err
			}
			identityHTTPS.SetUp(ctx, ep, issuer, domain)
			ensureSignInDesign(ctx, issuer)
			setup.keep(ctx, issuer)
			// The directory is optional: if a read fails, lookups fall back to
			// principals seen at sign-in, and later calls retry. One read in
			// the background reports whether it works, without holding up
			// setup.
			go func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
				defer cancel()
				if groups, err := directory.Groups(ctx, ""); err != nil {
					log.Printf("serendipd: identity directory not reachable yet (lookups fall back to signed-in principals): %v", err)
				} else {
					log.Printf("serendipd: identity directory reachable through the API server's port-forward (%d groups)", len(groups.Items))
				}
			}()
			log.Printf("serendipd: kubernetes: identity provider (thunderid) active, issuer %s, client %q; admin user %q, the password it was installed with in Secret %s/%s (nobody's after a restore)",
				issuer, thunderid.ClientID, identityDeployer.AdminUsername(), thunderid.Namespace, thunderid.AdminSecretName)
			return nil
		},
		identityFoundations: func(ctx context.Context, ep reconcile.GatewayEndpoint) error {
			// Under the current issuer, which a switch may have moved.
			return identityHTTPS.Foundations(ctx, func(ctx context.Context, issuer string) {
				ensureConsoleLogin(ctx, issuer)
				ensureSignInDesign(ctx, issuer)
				setup.keep(ctx, issuer)
				groups.ensure(ctx)
				confirm.follow(ctx, issuer)
			})
		},
		gatewayFoundations: func(ctx context.Context) error {
			// The CRDs are the gateway's foundation; ensuring them here
			// (not via the Helm deployer) keeps a no-drift pass to reads.
			if err := openchoreo.EnsureGatewayAPICRDs(ctx, client); err != nil {
				return err
			}
			_, err := ensureGatewayReady(ctx, gateway)
			return err
		},
		platformFoundations: func(ctx context.Context, ep reconcile.GatewayEndpoint) error {
			return ensurePlatformFoundations(ctx, client, dataPlane, ep)
		},
		networking:    network.run,
		reensureEvery: reensureEvery,
	}
	issuer := func() string {
		if v := verifier.Load(); v != nil {
			return v.Issuer()
		}
		return ""
	}
	cleaners := map[resource.Kind]reconcile.CleanupFunc{
		resource.KindDeployment: reconcile.FreeAddresses(sqlite.NewAppAddresses(db), reconcile.UndeployCleanup(deployments, revoke)),
		resource.KindEnvironment: reconcile.EnvironmentCleanup(deployments, sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).SetBus(bus),
			sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)),
		resource.KindProject: reconcile.PipelineCleanup(deployments),
		// A restore into it stops first (spec 032).
		resource.KindVolume: reconcile.RestoreCleanup(restic.NewRunner(client), reconcile.VolumeCleanup(storage, deployments)),
	}
	// A Build's run is removed with the provider itself, not the lazy
	// handle: removal is idempotent, and must still work once the package
	// is gone, or deleting a built Component would wait for ever.
	buildProvider := buildplane.NewBuilds(client)
	cleaners[resource.KindBuild] = reconcile.BuildCleanup(buildProvider)
	// A backup's run goes with its record (spec 032). Removing one reaches
	// the cluster only, so it needs no way to the vault.
	cleaners[resource.KindRecoveryPoint] = reconcile.BackupCleanup(restic.NewRunner(client))
	cleaners[resource.KindPlatformRecoveryPoint] = reconcile.PlatformBackupCleanup(restic.NewRunner(client))
	// People, groups and memberships are removed at the identity provider (spec
	// 040, ADR 0037).
	maps.Copy(cleaners, reconcile.DirectoryCleanups(func() (coreidentity.PeopleManager, coreidentity.GroupManager, error) {
		pm, gm, err := directory.managers()
		if err != nil {
			return nil, nil, err
		}
		return pm, members.Managing(gm), nil
	}))
	// The observability package's removal takes the trace collector with
	// it, and holds tracing's installs off meanwhile.
	obsRemoving := new(atomic.Bool)
	tracingOps := newOpLock()
	obsPackage := &observabilityPackage{Installer: obsInstaller, flowSource: network.waitFlowSource, removing: obsRemoving,
		removeTracing: tracingInstaller.RemoveCollector, tracingOps: tracingOps}
	tracingPkg := &tracingPackage{TracingInstaller: tracingInstaller, setEndpoint: endpoint.set, obsRemoving: obsRemoving, ops: tracingOps}
	hardware := &hardwareCache{client: client}
	warnTierOverride()
	localModel := &localModelPackage{Installer: llamacpp.NewInstaller(client),
		conns: sqlite.NewStore[resource.AIConnectionSpec, resource.AIConnectionStatus](db, resource.KindAIConnection).SetBus(bus)}
	packages := packageCatalogue(buildInstaller, obsPackage, tracingPkg, localModel, filesInstaller, hardware.fits)
	replicatedClaims := longhorn.NewClaims(client)
	packages[capReplicatedStorage] = replicatedStoragePackage(replicatedInstaller, replicatedInstaller.Fits)
	obsProvider := obsplane.NewProvider(client).UseNames(names.Of).WithDiskUsage(obsInstaller, obsplane.Requirements.Disk.BudgetMiB).WithRequestMetrics(network.RequestMetrics)
	workloads := graph.NewSQLiteGraph(db)
	cleaners[resource.KindProviderInstance] = registerPackages(db, bus, engine, registry, packages, onReadiness{
		capBuild:             buildHandle(registry, builds, buildProvider),
		capObservability:     observabilityHandle(registry, observability, obsProvider),
		capTracing:           tracingHandle(registry, tracing, obsplane.NewTracing(client).UseNames(names.Of)),
		capReplicatedStorage: packageHandle[claimMaker](registry, capReplicatedStorage, "longhorn", &storage.replicated, replicatedClaims),
	})
	return &kubeWiring{client: client, clusterIdentity: kubernetes.NewClusterIdentity(client, cfg, kubeconfigPath), deployments: deployments, platform: platform, volumes: volumeReconciler, secretReconciler: secretReconciler, secrets: secrets, secretEnvChanged: enqueueComponentDeployments(workloads, engine.Enqueue), cleaners: cleaners, packages: packages, builds: builds, observability: observability, runtime: runtime, terminals: terminals, schemas: schemas, platformView: platformView, authn: authn, login: login, tlsLogin: tlsLogin, confirm: confirm, directory: directory, members: members, access: access, identityHTTPS: identityHTTPS, plan: plan, adminSubject: thunderid.AdminSubject, firstAdmin: identityDeployer, identityCredential: identityDeployer.WorkingCredential, certificates: certificates, gatewayHTTPS: gatewayHTTPS, consoleBackend: findConsole, gatewayAddresses: gwAddresses, keyPairs: kubeKeyPairs(client), apps: dataPlane, issuer: issuer,
		clusterRanges: network.clusterRanges(client.ClusterRanges), network: network, tracing: tracing,
		hardware: hardware, models: chatModels(client), costs: wireCostCollector(db, client, names, observability, rollupAfter), compute: compute, copies: replicatedClaims}, nil
}

// wireBudgets adds the budget evaluator (spec 030 T022) to the cost
// collector: after each hour closes it evaluates every budget, and sends
// a threshold crossed through the alerts' delivery loop. Before the
// collector runs.
func wireBudgets(db *sql.DB, bus event.Bus, costs *reconcile.CostCollector, delivery *reconcile.DeliveryLoop) {
	budgets := reconcile.NewBudgetEvaluator(reconcile.BudgetStores{
		Budgets:  sqlite.NewStore[resource.BudgetSpec, resource.BudgetStatus](db, resource.KindBudget).SetBus(bus),
		Settings: sqlite.NewStore[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus](db, resource.KindInsightsSettings),
		Expenses: sqlite.NewStore[resource.ExpenseSpec, resource.ExpenseStatus](db, resource.KindExpense),
		Projects: sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
		Costs:    sqlite.NewCosts(db),
	}, delivery, time.Now)
	costs.OnApplied(budgets.OnApplied)
}

// platformPackages maps each namespace whose pods and claims are the
// platform's (specs/030 plan decision 7) to the packages it belongs to, as
// the availability report names it (spec 031): kube-system, Serendip's
// own, and every package's, whether installed or not. ProviderInstances
// don't record namespaces, and a namespace of a package that isn't
// installed holds nothing (spec 030 T009's kind run: builds and AI add
// four). A new package adds its namespaces here, or its pods show as
// unattributed (RP-153) and its workloads are missing from availability.
func platformPackages() map[string][]string {
	m := map[string][]string{}
	for _, p := range []struct {
		pkg string
		nss []string
	}{
		{"cluster", []string{"kube-system"}},
		{capSecrets, []string{openbao.Namespace}},
		{capStorage, []string{localpath.Namespace}},
		{capIdentity, []string{thunderid.Namespace}},
		{capGateway, []string{kgateway.Namespace}},
		{capAppPlatform, []string{openchoreo.CertManagerNamespace, openchoreo.ControlPlaneNamespace, openchoreo.DataPlaneNamespace}},
		{capObservability, []string{obsplane.PlaneNamespace}}, // observability and tracing
		{capBuild, []string{buildplane.PlaneNamespace, buildplane.BuildsNamespace, buildplane.RunNamespace}},
		{"local-model", []string{llamacpp.Namespace}},
		{capSecretFiles, []string{openbao.FilesNamespace}},
		{capReplicatedStorage, []string{longhorn.Namespace}},
	} {
		// Two packages may share a namespace (secrets and storage do).
		for _, ns := range p.nss {
			m[ns] = append(m[ns], p.pkg)
		}
	}
	return m
}

// costPlatformNamespaces are platformPackages' namespaces, sorted, for
// the cost sampler.
func costPlatformNamespaces() []string {
	return slices.Sorted(maps.Keys(platformPackages()))
}

// The availability report's Component counts and a drain preview's pods
// come from the Compute provider (nodeClusterView): a compile error, not a
// silent "unknown", if it ever stops providing them.
var (
	_ componentCounter = (*computekube.Provider)(nil)
	_ podLister        = (*computekube.Provider)(nil)
)

// newCompute is the Compute capability's default provider (spec 031 plan
// decision 15). It installs nothing, so it's registered at once.
func newCompute(client *kubernetes.Client, registry *provider.Registry) *computekube.Provider {
	c := computekube.NewProvider(client, computekube.Config{
		PlatformNamespaces: platformPackages(),
		ManagedLabels:      openchoreo.ManagedLabels,
		ComponentLabel:     openchoreo.ComponentLabel,
	})
	registry.Register(capCompute, c)
	return c
}

// wireCostCollector builds the cost collector (spec 030): the platform's
// sampler over the cluster, the cost store, holder snapshots from the
// resource stores, the use fill, and the daily rollup and retention pass
// (rollupAfter 0 is the default 35 days).
func wireCostCollector(db *sql.DB, client *kubernetes.Client, names openchoreo.Names, use reconcile.UsageReader, rollupAfter time.Duration) *reconcile.CostCollector {
	deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	listDeployments := func(ctx context.Context) ([]resource.Deployment, error) {
		return deployments.List(ctx, store.ListOptions{})
	}
	holders := reconcile.StoreCostHolders{
		Deployments:  deployments,
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		Applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		Projects:     sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
	}
	sampler := openchoreo.NewSampler(client, listDeployments, costPlatformNamespaces()).UseNames(names)
	costs := sqlite.NewCosts(db)
	return reconcile.NewCostCollector(sampler, costs, holders, time.Now).
		OnApplied(reconcile.NewCostUse(use, costs, time.Now).OnApplied).
		Retention(reconcile.CostRetention{RollupAfter: rollupAfter, PurgeDeliveries: sqlite.NewDeliveries(db).Purge})
}

// capabilityInstalled reports whether a ProviderInstance for capability
// exists in the store.
func capabilityInstalled(ctx context.Context, db *sql.DB, capability string) (bool, error) {
	insts, err := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance).List(ctx, store.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("list ProviderInstances: %w", err)
	}
	for _, i := range insts {
		if i.Spec.CapabilityID == capability {
			return true, nil
		}
	}
	return false, nil
}

// ensureGatewayReady ensures the shared gateway and treats "not programmed
// within the provider's wait" as a failed attempt, so setup retries it.
func ensureGatewayReady(ctx context.Context, gp reconcile.GatewayProvider) (reconcile.GatewayEndpoint, error) {
	ep, ready, reason, message, err := gp.EnsureGateway(ctx)
	if err != nil {
		return reconcile.GatewayEndpoint{}, err
	}
	if !ready {
		return reconcile.GatewayEndpoint{}, fmt.Errorf("gateway %s/%s not ready: %s: %s (if NodePort %d is already in use, set SERENDIP_GATEWAY_NODE_PORT)",
			ep.Namespace, ep.Name, reason, message, ep.Port)
	}
	return ep, nil
}

// ensurePlatformFoundations ensures what Applications and Components deploy
// through: the DataPlane (with its gateway wiring) and the platform
// defaults. All server-side applies, so a no-drift pass stores nothing. The
// Gateway API CRDs the platform's routes need belong to the gateway's
// foundations, which always run first.
func ensurePlatformFoundations(ctx context.Context, client *kubernetes.Client, dataPlane *openchoreo.DataPlane, ep reconcile.GatewayEndpoint) error {
	if err := dataPlane.Ensure(ctx, ep); err != nil {
		return fmt.Errorf("data plane: %w", err)
	}
	if err := openchoreo.EnsurePlatformDefaults(ctx, client); err != nil {
		return fmt.Errorf("platform defaults: %w", err)
	}
	return nil
}

// registerKubernetesReconcilers wires every Kubernetes-backed kind into
// engine against the given (lazy) providers, and returns the
// SecretReconciler api.SecretHandler needs and the VolumeReconciler that
// registerBackups gives its restores. Must run before engine.Run.
func registerKubernetesReconcilers(db *sql.DB, bus event.Bus, engine *reconcile.Engine,
	storage reconcile.StorageProvider, secrets reconcile.SecretsProvider, platform reconcile.ApplicationPlatformProvider, deployments reconcile.DeploymentProvider,
	builds reconcile.BuildProvider, authz *policy.Engine, revoke reconcile.RevokeIdentityFunc,
) (*reconcile.SecretReconciler, *reconcile.VolumeReconciler) {
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).SetUniqueKey(resource.VolumeKey)
	secretStore := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey).SetBus(bus)
	secretReconciler := reconcile.NewSecretReconciler(secretStore, secrets)
	// A value written reaches the Deployments whose secret variables or
	// files use it without waiting for resync (spec 026 plan decision 4,
	// spec 036 plan decision 5).
	users := graph.NewSQLiteGraph(db)
	secretReconciler.OnValueWritten(func(ctx context.Context, id string) {
		// The write is done: the wake-up mustn't end with the request.
		reconcile.EnqueueSecretUsers(context.WithoutCancel(ctx), users, engine.Enqueue, id)
	})
	engine.Register(resource.KindSecret, secretReconciler, lister(secretStore, resource.KindSecret))
	// Spec 036: the Secrets provider's opt-in audit follows the settings.
	secretsSettings := sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](db, resource.KindSecretsSettings).SetBus(bus)
	engine.Register(resource.KindSecretsSettings, reconcile.NewSecretsSettingsReconciler(secretsSettings, secrets),
		lister(secretsSettings, resource.KindSecretsSettings))

	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication).SetBus(bus)
	components := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent).SetBus(bus)
	engine.Register(resource.KindApplication, reconcile.NewApplicationReconciler(apps, platform), lister(apps, resource.KindApplication))
	// Spec 038: after a restore, a source Component's apps wait for its
	// image, which is built again if it didn't come back.
	restoredImages := reconcile.NewRestoredImages(sqlite.RestoredImages{DB: db})
	// Its releases come back from the backup before its apps run.
	restoredReleases := reconcile.NewRestoredReleases(sqlite.RestoredReleases{DB: db})
	componentReconciler := reconcile.NewComponentReconciler(components, apps, platform).UseRestoredImages(restoredImages).
		UseRestoredReleases(restoredReleases)
	engine.Register(resource.KindComponent, componentReconciler, lister(components, resource.KindComponent))
	// Spec 022: source Components' images come from Builds, whose
	// credentials are read through the Secrets capability.
	registerBuilds(db, bus, engine, componentReconciler, components, apps, builds, secretReconciler)
	// Spec 020: Deployments run Components in Environments, and Projects
	// carry their promotion pipelines.
	deploymentStore := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment).SetBus(bus)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment).SetBus(bus)
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).SetBus(bus)
	// Spec 030: each pass advances the delivery record the API opened.
	tracker := reconcile.NewDeliveryTracker(sqlite.NewDeliveries(db),
		reconcile.InsightsDeadline(sqlite.NewStore[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus](db, resource.KindInsightsSettings)), time.Now).
		WithBuilds(sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](db, resource.KindBuild))
	deploymentReconciler := reconcile.NewDeploymentReconciler(deploymentStore, envs, components, apps, deployments).
		UseSecrets(secretStore, secrets).TrackDeliveries(tracker).UseVolumes(volumes).
		// Spec 032: it starts an app again after the backup that stopped it.
		UseBackups(sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint), time.Now).
		// Spec 036: secret files need the secret-files package.
		UseSecretFiles(secretFilesSupport(sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance))).
		UseRestoredImages(restoredImages).UseRestoredReleases(restoredReleases).
		NumberReleases(sqlite.NewReleaseNumbers(db)).
		// Spec 035 T040: each app gets an address of its own.
		UseAddresses(sqlite.NewAppAddresses(db), projects, openchoreo.PlatformLabel)
	if authz != nil {
		deploymentReconciler.UseIdentity(authz, revoke)
		// Spec 036: a value that moved without a write through Serendip,
		// on a Secret some identity may write, is labelled a workload's.
		secretReconciler.UseWorkloadWriters(deploymentReconciler.WorkloadMayWrite)
		// Spec 036: a role assignment or a Secret coming or going changes
		// what identities reach; their Deployments are reconciled now. For
		// the life of the process, like the engine's own subscription.
		deploymentReconciler.WatchAccess(bus, engine.Enqueue, authz.Invalidate)
	}
	volumeReconciler := reconcile.NewVolumeReconciler(volumes, storage).
		UseBackups(sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint),
			sqlite.NewStore[resource.BackupPolicySpec, resource.BackupPolicyStatus](db, resource.KindBackupPolicy), time.Now)
	if placer, ok := deployments.(reconcile.VolumePlacer); ok {
		volumeReconciler.UseApps(components, envs, placer)
	}
	engine.Register(resource.KindVolume, volumeReconciler, lister(volumes, resource.KindVolume))
	engine.Register(resource.KindDeployment, deploymentReconciler, lister(deploymentStore, resource.KindDeployment))
	engine.Register(resource.KindProject, reconcile.NewProjectReconciler(projects, deployments).DropDeletedStages(envs), lister(projects, resource.KindProject))

	return secretReconciler, volumeReconciler
}

// enqueueComponentDeployments is the API's hook for a Component whose
// secret variables changed: its Deployments (its depends-on dependents)
// are reconciled now. Errors are dropped: resync reaches them anyway.
func enqueueComponentDeployments(g reconcile.DependentsLister, enqueue func(graph.ResourceRef)) func(ctx context.Context, componentID string) {
	return func(ctx context.Context, componentID string) {
		users, err := g.Dependents(ctx, graph.ResourceRef{Kind: resource.KindComponent, ID: componentID})
		if err != nil {
			log.Printf("serendipd: Component %s's Deployments wait for resync: %v", componentID, err)
			return
		}
		for _, u := range users {
			if u.Kind == resource.KindDeployment {
				enqueue(u)
			}
		}
	}
}

// registerApprovals wires the approval reconciler (spec 019): it executes
// approved deletes through any kind's store, erases a deleted Secret's
// value from the approval's record, and verifies. secrets is nil without a
// cluster; a Secret's clean-up then waits, honestly not ready, until one is
// configured. Must run before engine.Run.
func registerApprovals(db *sql.DB, bus event.Bus, engine *reconcile.Engine, secrets *reconcile.SecretReconciler, platformCleaners map[resource.Kind]reconcile.CleanupFunc,
	guards map[resource.Kind]sqlite.DeleteGuard, nodes sqlite.NodeStores, volumes reconcile.LocalVolumesFunc) *reconcile.ApprovalReconciler {
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus)
	// The store's delete is kind-agnostic below its type parameters, so one
	// raw store per call serves every kind. A kind's guard is the API's
	// own (a package with users, spec 036), so a removal approved later is
	// refused the same way.
	del := func(ctx context.Context, kind resource.Kind, id string, cascade bool) error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](db, kind).SetBus(bus).SetDeleteGuard(guards[kind]).Delete(ctx, id, cascade)
	}
	eraseSecret := func(ctx context.Context, ref resource.ApprovalRef) error {
		if secrets == nil {
			return reconcile.ErrProviderNotReady
		}
		return secrets.EraseValue(ctx, ref)
	}
	exists := func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
		return sqlite.ResourceExists(ctx, db, kind, id)
	}
	cleaners := map[resource.Kind]reconcile.CleanupFunc{
		resource.KindSecret: eraseSecret,
		// A deleted Incident's Alerts stay, no longer naming it (spec 028).
		resource.KindIncident: reconcile.IncidentAlertsCleanup(sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](db, resource.KindAlert).SetBus(bus)),
	}
	maps.Copy(cleaners, platformCleaners)
	r := reconcile.NewApprovalReconciler(approvals, del, cleaners, exists, time.Now)
	// The node verbs (spec 031) write desired state; the Node reconciler
	// carries it out.
	r.WithNodeVerbs(reconcile.NodeVerbs{Atomic: sqlite.NewDB(db), Approvals: approvals, Nodes: nodes.Nodes, Plans: nodes.Plans, LocalVolumes: volumes,
		Volumes: sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume).SetBus(bus).SetUniqueKey(resource.VolumeKey),
		Points:  sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint)})
	// Resync revisits only unsettled approvals, by their index: approvals
	// only grow, so listing them all every resync would too.
	engine.Register(resource.KindApproval, r, func(ctx context.Context) ([]graph.ResourceRef, error) {
		open, err := sqlite.ListApprovals(ctx, db, sqlite.ApprovalQuery{Unsettled: true})
		if err != nil {
			return nil, err
		}
		refs := make([]graph.ResourceRef, len(open))
		for i, a := range open {
			refs[i] = graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID}
		}
		return refs, nil
	})
	return r
}

// lister returns the engine's resync lister for one kind's store.
func lister[S, St any](s store.Store[S, St], kind resource.Kind) func(context.Context) ([]graph.ResourceRef, error) {
	return func(ctx context.Context) ([]graph.ResourceRef, error) {
		list, err := s.List(ctx, store.ListOptions{})
		if err != nil {
			return nil, err
		}
		refs := make([]graph.ResourceRef, len(list))
		for i, r := range list {
			refs[i] = graph.ResourceRef{Kind: kind, ID: r.Metadata.ID}
		}
		return refs, nil
	}
}

// parseNodePort parses SERENDIP_GATEWAY_NODE_PORT; empty means the default.
// Kubernetes only allocates NodePorts from 30000-32767 by default.
func parseNodePort(raw string) (int32, error) {
	if raw == "" {
		return kgateway.DefaultNodePort, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 30000 || n > 32767 {
		return 0, fmt.Errorf("SERENDIP_GATEWAY_NODE_PORT=%q: must be a port in the NodePort range 30000-32767", raw)
	}
	return int32(n), nil
}

// newCertificates is the Certificates provider. caFile is
// SERENDIP_ACME_CA_FILE, a test-only setting (spec 034's kind bed): the PEM
// root of a test ACME CA (Pebble) that the ACME Issuer trusts. Unset for a
// public CA.
func newCertificates(caFile string, client *kubernetes.Client) (*certmanager.Provider, error) {
	p := certmanager.NewProvider(client)
	if caFile == "" {
		return p, nil
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("SERENDIP_ACME_CA_FILE: %w", err)
	}
	if !x509.NewCertPool().AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("SERENDIP_ACME_CA_FILE=%q: no PEM certificate in it (test only; unset for a public ACME CA)", caFile)
	}
	log.Printf("serendipd: the ACME Issuer trusts the test CA in %s (SERENDIP_ACME_CA_FILE, test only)", caFile)
	return p.WithACMECABundle(caPEM), nil
}

// parseCostRollupAfter reads SERENDIP_COST_ROLLUP_AFTER, a test-only
// setting (spec 030 T012's kind check) that shortens how long hourly cost
// rows are kept before they're rolled up into days. Unset is the default,
// 35 days.
func parseCostRollupAfter(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("SERENDIP_COST_ROLLUP_AFTER=%q: must be a positive duration such as 1h (test only; unset is 35 days)", raw)
	}
	return d, nil
}

// parseReensureInterval parses SERENDIP_REENSURE_INTERVAL (a Go duration,
// e.g. "5m", "30s"); empty means the default.
func parseReensureInterval(raw string) (time.Duration, error) {
	if raw == "" {
		return defaultReensureInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("SERENDIP_REENSURE_INTERVAL=%q: must be a positive duration such as 5m or 30s", raw)
	}
	return d, nil
}

// builtInRunner is the built-in investigation runner (spec 029 plan
// decision 8) and its in-process door to the API.
type builtInRunner struct {
	runner *investigate.Runner
	local  *api.Local
	stop   func()
}

// wireBuiltInRunner builds the built-in runner over the AI connection
// (read through the API, its key through the Secrets capability) and the
// OpenAI-compatible provider. It holds no goroutine until the connection
// is enabled and there's work: a new or reset Investigation, or a change
// to the connection, only makes it look.
func wireBuiltInRunner(bus event.Bus, models investigate.ModelFactory) *builtInRunner {
	local := api.NewLocal()
	r := investigate.New(investigate.Config{API: local, Models: models, Bus: bus})
	stopInv := bus.Subscribe(resource.KindInvestigation, func(e event.Event) {
		if e.Type != event.EventDeleted {
			r.Kick()
		}
	})
	stopConn := bus.Subscribe(resource.KindAIConnection, func(event.Event) { r.ConnectionChanged() })
	return &builtInRunner{runner: r, local: local, stop: func() { stopInv(); stopConn() }}
}

// openAICompatible is the inference provider's factory.
func openAICompatible(baseURL, apiKey string) ai.ChatModel {
	return openaicompat.New(openaicompat.Options{BaseURL: baseURL, APIKey: apiKey})
}

// serverOptions are the options that hand the runner to the API.
func (b *builtInRunner) serverOptions() []api.ServerOption {
	return []api.ServerOption{api.WithLocal(b.local), api.WithBuiltInRunner(b.runner)}
}

// waitIdle waits for a job under way to stop after ctx was cancelled,
// before the store closes.
func (b *builtInRunner) waitIdle() {
	b.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := b.runner.Idle(ctx); err != nil {
		log.Print("serendipd: the built-in runner is still running after 15 s; closing anyway")
	}
}

// backfillDeliveries rebuilds earlier deploys' delivery records from the
// audit log, once (spec 030 T016). A failure is logged, not fatal: the
// pass isn't marked done, so the next start tries again.
func backfillDeliveries(ctx context.Context, db *sql.DB) {
	start := time.Now()
	added, ran, err := sqlite.BackfillDeliveries(ctx, db)
	switch {
	case err != nil:
		log.Printf("serendipd: delivery backfill: %v (tried again at the next start)", err)
	case ran:
		log.Printf("serendipd: delivery backfill: %d earlier deploys rebuilt from the audit log in %v", added, time.Since(start).Round(time.Millisecond))
	}
}

// fillActivity gives audit rows from before spec 035 what the activity log
// is read by. It runs beside everything else and can stop anywhere: the next
// start goes on with what's left.
func fillActivity(ctx context.Context, db *sql.DB) {
	start := time.Now()
	n, err := sqlite.FillActivity(ctx, db)
	switch {
	case ctx.Err() != nil:
	case err != nil:
		log.Printf("serendipd: older activity: %v (%d entries done; the next start goes on)", err, n)
	case n > 0:
		log.Printf("serendipd: older activity: %d entries filled in, in %v", n, time.Since(start).Round(time.Millisecond))
	}
}

// sweepAssignmentsAtMissingScopes removes the role assignments an earlier
// delete left at a scope that's gone (bug #549), before the authorizer
// first reads them. A failure is logged, not fatal: they grant nothing,
// and the next start tries again.
func sweepAssignmentsAtMissingScopes(ctx context.Context, db *sql.DB) {
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "startup")
	n, err := sqlite.SweepAssignmentsAtMissingScopes(ctx, db, nil)
	switch {
	case err != nil:
		log.Printf("serendipd: assignments at deleted scopes: %v (tried again at the next start)", err)
	case n > 0:
		log.Printf("serendipd: removed %d role assignment(s) at deleted scopes", n)
	}
}
