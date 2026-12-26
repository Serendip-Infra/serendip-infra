package reconcile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// HTTPSRef is the HTTPS setting as the engine knows it: one setting, one
// ref (spec 034 plan decision 5).
var HTTPSRef = graph.ResourceRef{Kind: resource.KindHTTPS, ID: "platform"}

// DefaultHTTPSReensure is how often the HTTPS reconciler applies a
// setting that hasn't changed: drift repair, as the gateway's foundations
// are re-ensured. Between those passes it only reads the certificates.
const DefaultHTTPSReensure = 5 * time.Minute

// Certificate events (plan decision 5), logged once per change. The
// status write that carries the change is its audited record, and
// certificateHealth alert rules notify on it (as spec 031's Node health
// events and nodeHealth rules).
const (
	EventCertificateRenewed       = "CertificateRenewed"
	EventCertificateRenewalFailed = "CertificateRenewalFailed"
	EventCertificateExpiring      = "CertificateExpiring"
	EventCertificateExpired       = "CertificateExpired"
)

// CertificateEvent is one change of a served certificate.
type CertificateEvent struct {
	// Reason is one of the Event* constants.
	Reason      string
	Certificate string
	Message     string
}

// Reasons on the HTTPS setting's conditions.
const (
	// ReasonHTTPSApplied: the step serves the setting.
	ReasonHTTPSApplied = "Applied"
	// ReasonHTTPSOff: HTTPS is off, and the step serves nothing for it.
	// What it made is removed once every step is off (the leftovers).
	ReasonHTTPSOff = "HTTPSOff"
	// ReasonHTTPSWaiting: an earlier step isn't ready, so this one didn't
	// run (nothing later runs on a failed step).
	ReasonHTTPSWaiting = "Waiting"
	// ReasonHTTPSFailed: the step's call failed; the message says how.
	ReasonHTTPSFailed = "Failed"
	// ReasonHTTPSNotSupported: the capability behind the step can't serve
	// HTTPS (yet).
	ReasonHTTPSNotSupported = "NotSupported"
	// ReasonHTTPSStagedNotWritten: what setup took couldn't be written.
	ReasonHTTPSStagedNotWritten = "StagedNotWritten"
	// ReasonHTTPSCredentialsMissing: the ACME source's DNS credentials
	// aren't stored: setup's are lost with a restart (RP-314).
	ReasonHTTPSCredentialsMissing = "CredentialsMissing"
	// ReasonHTTPSIssuerNotReady: the issuer for the source isn't there.
	ReasonHTTPSIssuerNotReady = "IssuerNotReady"
	// ReasonHTTPSInvalidSetting: the Certificates provider refused the
	// setting itself; it won't pass until the setting changes.
	ReasonHTTPSInvalidSetting = "InvalidSetting"
	// ReasonHTTPSIssuing: a certificate the setting needs is being issued.
	ReasonHTTPSIssuing = "Issuing"
	// ReasonHTTPSCertificateNotReady: a certificate the setting needs
	// isn't served, and isn't being issued.
	ReasonHTTPSCertificateNotReady = "CertificateNotReady"
	// ReasonHTTPSConsoleBackendUnknown: where the console's TLS listener
	// is, for the gateway to pass connections through to, isn't known.
	ReasonHTTPSConsoleBackendUnknown = "ConsoleBackendUnknown"
	// ReasonHTTPSAddressName and ReasonHTTPSOwnName are PublicDNSName's.
	ReasonHTTPSAddressName = "AddressName"
	ReasonHTTPSOwnName     = "OwnName"
	// ReasonHTTPSOneMachine and ReasonHTTPSOneNode are
	// SingleNodeEndpoints'.
	ReasonHTTPSOneMachine = "OneMachine"
	ReasonHTTPSOneNode    = "OneNode"
)

// Reasons on one certificate's conditions.
const (
	ReasonCertServed       = "Served"
	ReasonCertPending      = "Pending"
	ReasonCertNotReady     = "NotReady"
	ReasonCertApplyFailed  = "ApplyFailed"
	ReasonCertUnreadable   = "Unreadable"
	ReasonCertIssuing      = "Issuing"
	ReasonCertNotIssuing   = "NotIssuing"
	ReasonCertNotRenewed   = "NotRenewed"
	ReasonCertRefused      = "IssuerRefused"
	ReasonCertChallenge    = "ChallengeFailing"
	ReasonCertNotFailing   = "NotFailing"
	ReasonCertExpiring     = "Expiring"
	ReasonCertExpired      = "Expired"
	ReasonCertInDate       = "InDate"
	ReasonKeyPairMissing   = "KeyPairMissing"
	ReasonKeyPairNotRecord = "KeyPairNotOnRecord"
)

// GatewayHTTPS is the gateway's part of HTTPS (plan decision 7):
// GatewayProvider.EnsureHTTPS.
type GatewayHTTPS interface {
	EnsureHTTPS(ctx context.Context, tls GatewayTLS) (ready bool, reason, message string, err error)
}

// ApplicationHTTPS is the application platform's part of HTTPS (plan
// decision 8): apps' routes and the URLs reported for them.
type ApplicationHTTPS interface {
	// EnsureAppsHTTPS makes apps' routes and reported URLs https under
	// domain, or plain HTTP as installed with "", and reports whether they
	// are. The provider keeps domain, so its own re-ensure doesn't undo
	// it. It answers within the reconciler's bound.
	EnsureAppsHTTPS(ctx context.Context, domain string) (ready bool, reason, message string, err error)
}

// IdentityHTTPS is the identity provider's part of HTTPS (plan decision
// 10): its issuer and the console's redirects.
type IdentityHTTPS interface {
	// EnsureIdentityHTTPS makes the issuer https under domain (sign-in at
	// the identity name under it), or the install's issuer with "", the
	// console's redirects at the new origin registered first. previous is
	// the issuer the last pass made current ("" for the install's), to
	// sign in to the provider under while it switches. It answers the
	// issuer now current. Long work (a rollout) runs in the background,
	// reported not ready until it's done: it answers within the
	// reconciler's bound.
	EnsureIdentityHTTPS(ctx context.Context, domain, previous string) (issuer string, ready bool, reason, message string, err error)
}

// ConsoleTLS is serendipd's console listener's part of HTTPS (plan
// decision 11).
type ConsoleTLS interface {
	// EnsureConsoleTLS serves the console over TLS for domain with the
	// key pair at keyPair, or stops serving it over TLS with "", and
	// reports whether it listens as asked.
	EnsureConsoleTLS(ctx context.Context, domain string, keyPair SecretRef) (ready bool, reason, message string, err error)
}

// HTTPSReconcilerOptions are NewHTTPSReconciler's parts.
type HTTPSReconcilerOptions struct {
	Store store.HTTPSStore
	// Settings holds what setup staged and the change lock; nil stages
	// nothing and removes no orphaned secret.
	Settings     *HTTPSSettings
	Certificates CertificateProvider
	// Material is the Certificates provider's, to see that the DNS
	// credentials are stored.
	Material CertificateMaterial
	Gateway  GatewayHTTPS
	// Apps, Identity and Console are nil until their capability serves
	// HTTPS: a setting that turns HTTPS on stops at the first nil one
	// (NotSupported), and with HTTPS off a nil one has nothing to undo.
	Apps     ApplicationHTTPS
	Identity IdentityHTTPS
	Console  ConsoleTLS
	// ConsoleBackend says where the gateway reaches the console's TLS
	// listener, asked on each pass that applies with HTTPS on: it's
	// found in the cluster (where serendipd runs), not configured. Nil,
	// an error or an answer without an address and port is unknown, and
	// the error's text is the condition's message.
	ConsoleBackend func(context.Context) (ConsoleBackend, error)
	// GatewayAddresses answers the primary Node's addresses that domain's
	// records name (RecordAddresses), for GatewayTLS.Addresses; asked on
	// each pass that applies with HTTPS on, so a record moved to another
	// of the Node's addresses is followed at the next re-ensure. A failed
	// answer keeps the last one for the same domain. Nil adds none.
	GatewayAddresses func(ctx context.Context, domain string) ([]string, error)
	// AgentChannel is the agent channel's address (an IP address, or a
	// name), whose certificate comes from the internal CA whatever the
	// setting (plan decision 9); "" issues none.
	AgentChannel string
	// Nodes counts the Nodes in the cluster, for SingleNodeEndpoints; nil
	// leaves it out.
	Nodes func(context.Context) (int, error)
	// Events receives each certificate event; nil logs it. It runs on the
	// engine's goroutine, so it must not block.
	Events func(context.Context, CertificateEvent)
	Now    func() time.Time
	// Reensure is how often an unchanged setting is applied again; zero
	// is DefaultHTTPSReensure.
	Reensure time.Duration
}

// HTTPSReconciler applies the HTTPS setting (spec 034 plan decision 5):
// the issuer for its source, the certificates, the console's TLS
// listener, the gateway, apps and identity, in that order, then removes
// what nothing uses any more. A step that isn't ready sets its condition,
// and nothing after it runs; the next pass tries again.
//
// It applies on a new generation, after a pass that didn't finish, and
// every Reensure; the passes between (the engine's resync) only read the
// certificates, so a pass with nothing changed applies nothing and writes
// nothing. A certificate that's no longer served makes it apply at once.
// Engine-only: one goroutine, so its memory needs no lock.
type HTTPSReconciler struct {
	o    HTTPSReconcilerOptions
	last httpsApplied
	// issuer is the identity issuer the identity step last answered in
	// this process, or the stored one: newer than the stored status's
	// when that status's write failed after a switch.
	issuer string
	// addrs is GatewayAddresses' last answer, for addrsDomain, or the
	// stored status's (addrsSeeded); addrsErr its last failure's text,
	// logged when it changes and shown in the gateway's condition.
	addrs       []string
	addrsDomain string
	addrsErr    string
	addrsSeeded bool
}

// httpsApplied is what the last applying pass did, in this process.
type httpsApplied struct {
	generation int64
	at         time.Time
	// stepsDone says every step was ready.
	stepsDone bool
	steps     map[string]stepResult
	// cleaned is the generation whose leftovers were removed, so a
	// re-ensure doesn't ask again for what's long gone; a failed removal
	// is retried on its own on the next pass.
	cleaned    int64
	hasCleaned bool
	// cleanupErr is the last removal's failure, logged when it changes.
	cleanupErr string
	// applyFailed are the certificates that failed to apply (the agent
	// channel's, which holds nothing up), shown until the next apply.
	applyFailed map[string]error
}

// NewHTTPSReconciler returns the HTTPS setting's reconciler.
func NewHTTPSReconciler(o HTTPSReconcilerOptions) *HTTPSReconciler {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Reensure <= 0 {
		o.Reensure = DefaultHTTPSReensure
	}
	if o.Events == nil {
		o.Events = func(_ context.Context, e CertificateEvent) {
			log.Printf("serendipd: %s: certificate %s: %s", e.Reason, e.Certificate, e.Message)
		}
	}
	return &HTTPSReconciler{o: o}
}

// httpsSteps are the applying steps' conditions, in order.
var httpsSteps = []string{
	resource.HTTPSCertificatesReady,
	resource.HTTPSConsoleListening,
	resource.HTTPSGatewayReady,
	resource.HTTPSAppsReady,
	resource.HTTPSIdentityReady,
}

// stepResult is one condition as a step left it.
type stepResult struct {
	status          resource.ConditionStatus
	reason, message string
}

func (s stepResult) ready() bool { return s.status == resource.ConditionTrue }

func stepTrue(reason, message string) stepResult {
	return stepResult{status: resource.ConditionTrue, reason: reason, message: message}
}

func stepFalse(reason, message string) stepResult {
	return stepResult{status: resource.ConditionFalse, reason: reason, message: message}
}

// stepError is a step's failed call as its condition.
func stepError(capability string, err error) stepResult {
	if errors.Is(err, ErrProviderNotReady) {
		return stepFalse(ReasonProviderNotReady, providerNotReadyMessage(capability))
	}
	return stepFalse(ReasonHTTPSFailed, err.Error())
}

// stepAnswer is a provider's ready/reason/message answer as a condition.
func stepAnswer(capability string, ready bool, reason, message string, err error, on bool, done string) stepResult {
	switch {
	case err != nil:
		return stepError(capability, err)
	case !ready:
		if reason == "" {
			reason = ReasonHTTPSNotSupported
		}
		return stepFalse(reason, message)
	case on:
		return stepTrue(ReasonHTTPSApplied, done)
	}
	return stepTrue(ReasonHTTPSOff, "HTTPS is off")
}

// servedCert is a certificate the setting serves.
type servedCert struct {
	name   string
	source resource.CertificateSource
	// spec is what's issued; nil for the uploaded key pair, which isn't.
	spec *CertificateSpec
	// gating says the later steps need it: D's certificates. The agent
	// channel's isn't one of them.
	gating bool
}

// served are the certificates s serves, the agent channel's last.
func (r *HTTPSReconciler) served(s resource.HTTPSSetting) []servedCert {
	var out []servedCert
	if s.Spec.On() {
		console, _, wildcard := resource.PlatformNames(s.Spec.Domain)
		switch s.Spec.CertificateSource {
		case resource.CertificateImported:
			out = append(out, servedCert{name: resource.CertificateImportedKeyPair, source: resource.CertificateImported, gating: true})
		default:
			for _, c := range []struct{ name, dns string }{{resource.CertificateWildcard, wildcard}, {resource.CertificateConsole, console}} {
				out = append(out, servedCert{name: c.name, source: s.Spec.CertificateSource, gating: true,
					spec: &CertificateSpec{Name: c.name, DNSNames: []string{c.dns}, Issuer: IssuerPlatform}})
			}
		}
	}
	if a := r.o.AgentChannel; a != "" {
		spec := &CertificateSpec{Name: resource.CertificateAgentChannel, Issuer: IssuerInternalCA}
		if ip, err := netip.ParseAddr(a); err == nil {
			spec.IPAddresses = []string{ip.String()}
		} else {
			spec.DNSNames = []string{a}
		}
		out = append(out, servedCert{name: resource.CertificateAgentChannel, source: resource.CertificateInternalCA, spec: spec})
	}
	return out
}

// due says whether this pass applies.
func (r *HTTPSReconciler) due(s resource.HTTPSSetting, now time.Time) bool {
	return !r.last.stepsDone || r.last.generation != s.Generation || now.Sub(r.last.at) >= r.o.Reensure
}

// Reconcile applies or observes the setting, then writes its status when
// it changed, and the certificate events that go with it.
func (r *HTTPSReconciler) Reconcile(ctx context.Context, _ graph.ResourceRef) error {
	now := r.o.Now().UTC()
	var wrote bool
	var stagedErr error
	if r.o.Settings != nil {
		wrote, stagedErr = r.o.Settings.WriteStaged(ctx)
	}
	s, err := r.o.Store.GetHTTPS(ctx)
	if err != nil {
		return fmt.Errorf("https: read the setting: %w", err)
	}
	if r.issuer == "" {
		r.issuer = s.Status.Issuer
	}
	if !r.addrsSeeded {
		r.addrs, r.addrsDomain, r.addrsSeeded = s.Status.GatewayAddresses, s.Status.GatewayDomain, true
	}
	apply := wrote || stagedErr != nil || r.due(s, now)
	var steps map[string]stepResult
	var certs []resource.CertificateStatus
	if !apply {
		res, observed := r.observe(ctx, s, r.last.applyFailed, now)
		if res.ready() {
			steps = maps.Clone(r.last.steps)
			steps[resource.HTTPSCertificatesReady] = res
			certs = observed
		} else {
			// A certificate stopped being served: apply at once.
			apply = true
		}
	}
	if apply {
		var done bool
		var failed map[string]error
		steps, certs, failed, done = r.apply(ctx, s, stagedErr, now)
		last := r.last
		r.last = httpsApplied{generation: s.Generation, at: now, stepsDone: done, steps: steps,
			cleaned: last.cleaned, hasCleaned: last.hasCleaned, cleanupErr: last.cleanupErr, applyFailed: failed}
	}
	complete := r.last.stepsDone
	if complete && (!r.last.hasCleaned || r.last.cleaned != s.Generation) {
		// Every step has moved off the leftovers; a failed removal is
		// retried alone, not with every step again.
		if err := r.cleanup(ctx, s); err != nil {
			if err.Error() != r.last.cleanupErr {
				log.Printf("serendipd: https: remove what nothing uses (retried): %v", err)
			}
			r.last.cleanupErr, complete = err.Error(), false
		} else {
			r.last.cleaned, r.last.hasCleaned, r.last.cleanupErr = s.Generation, true, ""
		}
	}

	// A change stored during this pass has a newer generation: this
	// status is about the older one (ObservedGeneration says so), and
	// the change's own wake-up runs the next pass.
	st := resource.HTTPSStatus{ObservedGeneration: s.Generation, Certificates: certs, Issuer: r.issuer,
		GatewayAddresses: r.addrs, GatewayDomain: r.addrsDomain}
	st.Conditions = r.conditions(ctx, s, steps, now)
	same, err := sameHTTPSStatus(st, s.Status)
	if err != nil {
		return err
	}
	if !same {
		changed, err := r.o.Store.SetHTTPSStatus(ctx, st)
		if err != nil {
			return fmt.Errorf("https: write status: %w", err)
		}
		if changed {
			for _, e := range certificateEvents(s.Status.Certificates, st.Certificates) {
				r.o.Events(ctx, e)
			}
			if c := findCondition(st.Conditions, resource.HTTPSReady); c != nil && c.Status != resource.ConditionTrue {
				log.Printf("serendipd: https: not ready (%s): %s", c.Reason, c.Message)
			}
		}
	}
	if !complete {
		return RequeueAfter{}
	}
	return nil
}

// apply runs the steps in order; failed are the certificates that failed
// to apply without holding anything up, and done says every step is
// ready.
func (r *HTTPSReconciler) apply(ctx context.Context, s resource.HTTPSSetting, stagedErr error, now time.Time) (map[string]stepResult, []resource.CertificateStatus, map[string]error, bool) {
	steps := map[string]stepResult{}
	var certs []resource.CertificateStatus
	var failed map[string]error
	if stagedErr != nil {
		// Read only: what the issuers read may be missing.
		_, certs = r.observe(ctx, s, r.last.applyFailed, now)
		failed = r.last.applyFailed
		steps[resource.HTTPSCertificatesReady] = stepFalse(ReasonHTTPSStagedNotWritten,
			"what setup took (the DNS credentials or the uploaded key pair) isn't written yet: "+stagedErr.Error())
	} else {
		steps[resource.HTTPSCertificatesReady], certs, failed = r.certificates(ctx, s, now)
	}
	runs := []func() stepResult{
		func() stepResult { return r.console(ctx, s) },
		func() stepResult { return r.gateway(ctx, s) },
		func() stepResult { return r.apps(ctx, s) },
		func() stepResult { return r.identity(ctx, s) },
	}
	blocked := ""
	if !steps[resource.HTTPSCertificatesReady].ready() {
		blocked = resource.HTTPSCertificatesReady
	}
	for i, run := range runs {
		name := httpsSteps[i+1]
		if blocked != "" {
			steps[name] = stepResult{status: resource.ConditionUnknown, reason: ReasonHTTPSWaiting, message: "waits for " + blocked}
			continue
		}
		steps[name] = run()
		if !steps[name].ready() {
			blocked = name
		}
	}
	return steps, certs, failed, blocked == ""
}

// certificates applies the issuer and the certificates, then observes
// them. The issuer comes first on every applying pass: the provider holds
// which issuer is the platform's (T007).
func (r *HTTPSReconciler) certificates(ctx context.Context, s resource.HTTPSSetting, now time.Time) (stepResult, []resource.CertificateStatus, map[string]error) {
	served := r.served(s)
	if r.o.Certificates == nil {
		// D's certificates, if any, aren't ready (ProviderNotReady); with
		// HTTPS off the later steps still undo.
		res, certs := r.observe(ctx, s, nil, now)
		return res, certs, nil
	}
	// The agent channel's comes from the internal CA, whose issuer is the
	// Secrets capability's setup's, apart from the platform's: nothing
	// below holds it up, and its failure shows in its own status.
	failed := map[string]error{}
	for _, c := range served {
		if !c.gating && c.spec != nil {
			if err := r.o.Certificates.EnsureCertificate(ctx, *c.spec); err != nil {
				failed[c.name] = err
			}
		}
	}
	if res, ok := r.ensureIssued(ctx, s, served); !ok {
		_, certs := r.observe(ctx, s, failed, now)
		return res, certs, failed
	}
	res, certs := r.observe(ctx, s, failed, now)
	return res, certs, failed
}

// ensureIssued applies the issuer and D's certificates; ok is false, with
// the reason, when one of them failed.
func (r *HTTPSReconciler) ensureIssued(ctx context.Context, s resource.HTTPSSetting, served []servedCert) (stepResult, bool) {
	if a := s.Spec.ACME; a != nil && a.DNS.CredentialsSecret != "" {
		if r.o.Material == nil {
			return stepError(CapabilityCertificates, ErrProviderNotReady), false
		}
		has, err := r.o.Material.HasMaterial(ctx, a.DNS.CredentialsSecret)
		if err != nil {
			return stepError(CapabilityCertificates, err), false
		}
		if !has {
			return stepFalse(ReasonHTTPSCredentialsMissing, "the DNS provider's credentials aren't stored (what setup took is lost if serendipd restarts before applying it): "+
				"enter them again in Settings › Domain and certificates"), false
		}
	}
	if err := r.o.Certificates.EnsureIssuer(ctx, IssuerSpec{Source: s.Spec.CertificateSource, ACME: s.Spec.ACME}); err != nil {
		switch {
		case errors.Is(err, ErrProviderNotReady):
			return stepError(CapabilityCertificates, err), false
		case errors.Is(err, resource.ErrValidation):
			return stepFalse(ReasonHTTPSInvalidSetting, err.Error()), false
		}
		return stepFalse(ReasonHTTPSIssuerNotReady, err.Error()), false
	}
	for _, c := range served {
		if c.gating && c.spec != nil {
			if err := r.o.Certificates.EnsureCertificate(ctx, *c.spec); err != nil {
				return stepError(CapabilityCertificates, fmt.Errorf("certificate %s: %w", c.name, err)), false
			}
		}
	}
	return stepResult{}, true
}

// observe reads every served certificate into its status, and answers
// whether D's are all served. A certificate that couldn't be read keeps
// its last status. failed are certificates whose apply failed this pass.
func (r *HTTPSReconciler) observe(ctx context.Context, s resource.HTTPSSetting, failed map[string]error, now time.Time) (stepResult, []resource.CertificateStatus) {
	served := r.served(s)
	var out []resource.CertificateStatus
	var issuing bool
	var problems []string
	firstReason := ""
	for _, c := range served {
		prev := findCertificate(s.Status.Certificates, c.name)
		var st resource.CertificateStatus
		if r.o.Certificates == nil {
			if prev != nil {
				out = append(out, *prev)
			}
			if c.gating {
				problems, firstReason = append(problems, c.name+": "+providerNotReadyMessage(CapabilityCertificates)), ReasonProviderNotReady
			}
			continue
		}
		obs, err := r.o.Certificates.Certificate(ctx, c.name)
		if err != nil {
			if prev != nil {
				out = append(out, *prev)
			}
			if c.gating {
				if firstReason == "" {
					firstReason = ReasonCertUnreadable
					if errors.Is(err, ErrProviderNotReady) {
						firstReason = ReasonProviderNotReady
					}
				}
				problems = append(problems, fmt.Sprintf("%s: can't be read: %v", c.name, err))
			}
			continue
		}
		st = certificateStatus(c, obs, s.Imported, prev, failed[c.name], now)
		out = append(out, st)
		if !c.gating {
			continue
		}
		ready := findCondition(st.Conditions, resource.CertificateReady)
		if ready.Status == resource.ConditionTrue {
			continue
		}
		if obs.Issuing {
			issuing = true
		}
		if firstReason == "" {
			firstReason = ready.Reason
		}
		problems = append(problems, fmt.Sprintf("%s: %s", c.name, ready.Message))
	}
	switch {
	case len(problems) > 0 && issuing:
		return stepFalse(ReasonHTTPSIssuing, strings.Join(problems, "; ")), out
	case len(problems) > 0:
		reason := ReasonHTTPSCertificateNotReady
		if firstReason == ReasonProviderNotReady || firstReason == ReasonCertUnreadable {
			reason = firstReason
		}
		return stepFalse(reason, strings.Join(problems, "; ")), out
	case !s.Spec.On():
		return stepTrue(ReasonHTTPSOff, "HTTPS is off: no certificates for a domain"), out
	case s.Spec.CertificateSource == resource.CertificateImported:
		return stepTrue(ReasonHTTPSApplied, "the uploaded certificate is served for "+s.Spec.Domain+" and *."+s.Spec.Domain), out
	}
	return stepTrue(ReasonHTTPSApplied, "the certificates for "+s.Spec.Domain+" and *."+s.Spec.Domain+" are issued"), out
}

// keyPair is where the key pair for name's names is.
func (r *HTTPSReconciler) keyPair(s resource.HTTPSSetting, name string) SecretRef {
	return HTTPSKeyPair(s, name, r.o.Certificates)
}

// HTTPSKeyPair is where s serves the key pair for the platform certificate
// name (resource.CertificateConsole or CertificateWildcard): the uploaded
// one serves both with the imported source. serendipd's console listener
// reads it as it starts, before the reconciler's first pass.
func HTTPSKeyPair(s resource.HTTPSSetting, name string, certs CertificateProvider) SecretRef {
	if s.Spec.CertificateSource == resource.CertificateImported {
		name = resource.CertificateImportedKeyPair
	}
	return certs.SecretRef(name)
}

// console is the console listener's step.
func (r *HTTPSReconciler) console(ctx context.Context, s resource.HTTPSSetting) stepResult {
	on := s.Spec.On()
	if r.o.Console == nil {
		if on {
			return stepFalse(ReasonHTTPSNotSupported, "serendipd's console doesn't listen over TLS yet")
		}
		return stepTrue(ReasonHTTPSOff, "HTTPS is off")
	}
	domain, ref := "", SecretRef{}
	if on {
		domain, ref = s.Spec.Domain, r.keyPair(s, resource.CertificateConsole)
	}
	ready, reason, message, err := r.o.Console.EnsureConsoleTLS(ctx, domain, ref)
	return stepAnswer("console", ready, reason, message, err, on, "the console listens over TLS for "+s.Spec.Domain)
}

// gateway is the gateway's step.
func (r *HTTPSReconciler) gateway(ctx context.Context, s resource.HTTPSSetting) stepResult {
	on := s.Spec.On()
	tls := GatewayTLS{}
	if on {
		backend, why := r.consoleBackend(ctx)
		if why != "" {
			return stepFalse(ReasonHTTPSConsoleBackendUnknown, "where the gateway reaches the console's TLS listener isn't known: "+why)
		}
		tls = GatewayTLS{Domain: s.Spec.Domain, Wildcard: r.keyPair(s, resource.CertificateWildcard), Console: backend,
			Addresses: r.gatewayAddresses(ctx, s.Spec.Domain)}
	} else {
		r.addrs, r.addrsDomain, r.addrsErr = nil, "", ""
	}
	if r.o.Gateway == nil {
		return stepError("gateway", ErrProviderNotReady)
	}
	ready, reason, message, err := r.o.Gateway.EnsureHTTPS(ctx, tls)
	return stepAnswer("gateway", ready, reason, message, err, on, "the gateway serves https on 443 and redirects 80"+r.addressesNote(s.Spec.Domain))
}

// lookupTrouble is a failed look's text for the gateway's condition:
// stable across retries of the same trouble (a resolver's timeout names a
// new source port each time, which would rewrite the status and its audit
// on every pass), so a resolver error says only which name and what kind
// of failure.
func lookupTrouble(err error) string {
	var d *net.DNSError
	if !errors.As(err, &d) {
		return err.Error()
	}
	switch {
	case d.IsNotFound:
		return d.Name + " doesn't resolve"
	case d.IsTimeout:
		return "looking " + d.Name + " up timed out"
	}
	return "looking " + d.Name + " up failed"
}

// addressesNote says, for the gateway's condition, which addresses it
// takes connections on itself, or why none: so a record that moved, and a
// look that keeps failing, show in the status (and its audit) and not
// only in the log.
func (r *HTTPSReconciler) addressesNote(domain string) string {
	if r.o.GatewayAddresses == nil {
		return ""
	}
	kept := "none"
	if len(r.addrs) > 0 {
		kept = strings.Join(r.addrs, ", ")
	}
	switch {
	case r.addrsErr != "":
		return fmt.Sprintf("; the addresses %s's records name couldn't be read (%s), so it keeps %s", domain, r.addrsErr, kept)
	case len(r.addrs) == 0:
		return fmt.Sprintf("; %s's records name none of this machine's addresses, so it's reached at its load balancer's addresses only", domain)
	}
	return "; it takes connections on " + kept + " itself"
}

// gatewayLookupTimeout bounds gatewayAddresses' look, well inside a
// reconcile's own bound, so a resolver that doesn't answer leaves time for
// the gateway, the later steps and the status (T022's review).
var gatewayLookupTimeout = 3 * time.Second

// gatewayAddresses asks which of the primary Node's addresses domain's
// records name. A failed answer keeps the last one for the same domain (a
// resolver's hiccup mustn't take the addresses off the gateway), logged
// when its text changes; for another domain it's none.
func (r *HTTPSReconciler) gatewayAddresses(ctx context.Context, domain string) []string {
	if r.o.GatewayAddresses == nil {
		return nil
	}
	lctx, cancel := context.WithTimeout(ctx, gatewayLookupTimeout)
	defer cancel()
	got, err := r.o.GatewayAddresses(lctx, domain)
	if err != nil {
		if r.addrsDomain != domain {
			r.addrs, r.addrsDomain = nil, domain
		}
		if msg := lookupTrouble(err); msg != r.addrsErr {
			r.addrsErr = msg
			log.Printf("serendipd: https: the addresses %s's records name: %v (the gateway keeps %v)", domain, err, r.addrs)
		}
		return r.addrs
	}
	r.addrs, r.addrsDomain, r.addrsErr = got, domain, ""
	return got
}

// consoleBackend asks where the console's TLS listener is; why is set
// when it isn't known.
func (r *HTTPSReconciler) consoleBackend(ctx context.Context) (b ConsoleBackend, why string) {
	if r.o.ConsoleBackend == nil {
		return b, "nothing finds it"
	}
	b, err := r.o.ConsoleBackend(ctx)
	switch {
	case err != nil:
		return b, err.Error()
	case b.Address == "" || b.Port == 0:
		return b, "no address or port"
	}
	return b, ""
}

// apps is the application platform's step.
func (r *HTTPSReconciler) apps(ctx context.Context, s resource.HTTPSSetting) stepResult {
	on := s.Spec.On()
	if r.o.Apps == nil {
		if on {
			return stepFalse(ReasonHTTPSNotSupported, "the application platform doesn't serve apps over HTTPS yet")
		}
		return stepTrue(ReasonHTTPSOff, "HTTPS is off")
	}
	domain := ""
	if on {
		domain = s.Spec.Domain
	}
	ready, reason, message, err := r.o.Apps.EnsureAppsHTTPS(ctx, domain)
	return stepAnswer("application platform", ready, reason, message, err, on, "apps are served over https under "+s.Spec.Domain)
}

// identity is the identity provider's step. The issuer it answers as
// current is kept, for the status and for the next switch.
func (r *HTTPSReconciler) identity(ctx context.Context, s resource.HTTPSSetting) stepResult {
	on := s.Spec.On()
	if r.o.Identity == nil {
		if on {
			return stepFalse(ReasonHTTPSNotSupported, "the identity provider doesn't sign in over HTTPS yet")
		}
		return stepTrue(ReasonHTTPSOff, "HTTPS is off")
	}
	domain := ""
	if on {
		domain = s.Spec.Domain
	}
	issuer, ready, reason, message, err := r.o.Identity.EnsureIdentityHTTPS(ctx, domain, r.issuer)
	if issuer != "" {
		r.issuer = issuer
	}
	return stepAnswer("identity", ready, reason, message, err, on, "sign-in is at "+r.issuer)
}

// cleanup removes what nothing uses now that every step has moved off
// it: D's certificates when HTTPS is off or the key pair is uploaded,
// the uploaded key pair with no record, and the DNS credentials when the
// source isn't ACME.
func (r *HTTPSReconciler) cleanup(ctx context.Context, s resource.HTTPSSetting) error {
	var errs []error
	if r.o.Certificates != nil {
		needed := map[string]bool{}
		for _, c := range r.served(s) {
			needed[c.name] = true
		}
		for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
			if needed[name] {
				continue
			}
			if err := r.o.Certificates.RemoveCertificate(ctx, name); err != nil {
				errs = append(errs, fmt.Errorf("certificate %s: %w", name, err))
			}
		}
	}
	if r.o.Settings != nil {
		if err := r.o.Settings.RemoveOrphans(ctx); err != nil {
			errs = append(errs, fmt.Errorf("secrets no setting uses: %w", err))
		}
	}
	return errors.Join(errs...)
}

// conditions are the setting's conditions in a fixed order: Ready, the
// steps', then the two informational ones, each keeping its transition
// time while its status holds.
func (r *HTTPSReconciler) conditions(ctx context.Context, s resource.HTTPSSetting, steps map[string]stepResult, now time.Time) []resource.Condition {
	prev := s.Status.Conditions
	var out []resource.Condition
	add := func(typ string, res stepResult) {
		c := resource.Condition{Type: typ, Status: res.status, Reason: res.reason, Message: res.message, LastTransitionTime: now}
		out = append(out, keepTransitionTime(prev, c))
	}
	ready := stepTrue("Ready", "HTTPS is off: plain HTTP on the gateway's node port, as installed")
	if s.Spec.On() {
		ready.message = "https://" + s.Spec.Domain + "/ is served"
	}
	for _, name := range httpsSteps {
		if res, ok := steps[name]; ok && !res.ready() {
			ready = stepFalse(name, res.message)
			break
		}
	}
	add(resource.HTTPSReady, ready)
	for _, name := range httpsSteps {
		res, ok := steps[name]
		if !ok {
			res = stepResult{status: resource.ConditionUnknown, reason: ReasonHTTPSWaiting, message: "not checked yet"}
		}
		add(name, res)
	}
	if single, ok := r.singleNode(ctx, s, prev); ok {
		add(resource.HTTPSSingleNodeEndpoints, single)
	}
	add(resource.HTTPSPublicDNSName, publicDNSName(s))
	return out
}

// singleNode is SingleNodeEndpoints (RP-309): more than one Node, while
// D's records point at one machine. ok is false without a way to count
// Nodes; a failed count keeps the last answer.
func (r *HTTPSReconciler) singleNode(ctx context.Context, s resource.HTTPSSetting, prev []resource.Condition) (stepResult, bool) {
	if r.o.Nodes == nil {
		return stepResult{}, false
	}
	if !s.Spec.On() {
		return stepFalse(ReasonHTTPSOff, "HTTPS is off"), true
	}
	n, err := r.o.Nodes(ctx)
	if err != nil {
		log.Printf("serendipd: https: count Nodes: %v", err)
		if c := findCondition(prev, resource.HTTPSSingleNodeEndpoints); c != nil {
			return stepResult{status: c.Status, reason: c.Reason, message: c.Message}, true
		}
		return stepResult{status: resource.ConditionUnknown, reason: ReasonHTTPSFailed, message: "the Nodes couldn't be counted"}, true
	}
	if n > 1 {
		return stepTrue(ReasonHTTPSOneMachine, fmt.Sprintf("%d Nodes run, but %s and *.%s point at one machine's address: if it stops, so does HTTPS (no failover)",
			n, s.Spec.Domain, s.Spec.Domain)), true
	}
	return stepFalse(ReasonHTTPSOneNode, "one Node runs"), true
}

// publicDNSName is PublicDNSName (RP-308).
func publicDNSName(s resource.HTTPSSetting) stepResult {
	switch s.Spec.DomainSource {
	case resource.DomainAddressName:
		return stepTrue(ReasonHTTPSAddressName, s.Spec.Domain+" is an address name: it resolves through a public wildcard DNS service, "+
			"and stops working if the address changes")
	case resource.DomainOwn:
		return stepFalse(ReasonHTTPSOwnName, s.Spec.Domain+" is a name the operator controls")
	}
	return stepFalse(ReasonHTTPSOff, "HTTPS is off")
}

// certificateStatus turns an observation into a certificate's status and
// its conditions (plan decision 5). imported is the uploaded
// certificate's record, which the served key pair must be; applyErr is
// this pass's failure to apply it, shown while it isn't served.
func certificateStatus(c servedCert, obs CertificateObservation, imported *resource.ImportedCertificate, prev *resource.CertificateStatus, applyErr error, now time.Time) resource.CertificateStatus {
	st := resource.CertificateStatus{
		Name: c.name, Source: c.source, SHA256: obs.SHA256, Issuer: obs.Issuer,
		DNSNames: obs.DNSNames, IPAddresses: obs.IPAddresses,
		NotBefore: utc(obs.NotBefore), NotAfter: utc(obs.NotAfter), RenewalTime: utc(obs.RenewalTime),
	}
	if !obs.Found && c.spec != nil {
		st.DNSNames, st.IPAddresses = c.spec.DNSNames, c.spec.IPAddresses
	}
	var conds []resource.Condition
	if prev != nil {
		conds = slices.Clone(prev.Conditions)
	}
	set := func(typ string, status resource.ConditionStatus, reason, message string) {
		conds = setCondition(conds, typ, status, reason, message, now)
	}
	isImported := c.source == resource.CertificateImported
	expired := st.NotAfter != nil && !now.Before(*st.NotAfter)
	switch {
	case !obs.Ready && applyErr != nil:
		set(resource.CertificateReady, resource.ConditionFalse, ReasonCertApplyFailed, "applying it failed: "+applyErr.Error())
	case !obs.Found && isImported:
		set(resource.CertificateReady, resource.ConditionFalse, ReasonKeyPairMissing,
			"the uploaded key pair isn't there (setup's is lost if serendipd restarts before applying it): upload it again in Settings › Domain and certificates")
	case !obs.Found:
		set(resource.CertificateReady, resource.ConditionFalse, ReasonCertPending, "not issued yet")
	case isImported && imported != nil && obs.SHA256 != imported.SHA256:
		set(resource.CertificateReady, resource.ConditionFalse, ReasonKeyPairNotRecord,
			fmt.Sprintf("the served key pair (sha256 %s) isn't the uploaded certificate on record (sha256 %s): upload it again", short(obs.SHA256), short(imported.SHA256)))
	case expired:
		// Whatever the provider says: an ended certificate isn't served
		// as valid, so the steps that need it wait.
		set(resource.CertificateReady, resource.ConditionFalse, ReasonCertExpired, "ended "+stamp(*st.NotAfter))
	case obs.Ready:
		set(resource.CertificateReady, resource.ConditionTrue, ReasonCertServed, "served")
	default:
		reason, message := obs.ReadyReason, obs.ReadyMessage
		if reason == "" {
			reason = ReasonCertNotReady
		}
		if message == "" {
			message = "not served yet"
		}
		set(resource.CertificateReady, resource.ConditionFalse, reason, message)
	}
	switch {
	case isImported:
		set(resource.CertificateRenewing, resource.ConditionFalse, ReasonCertNotRenewed, "Serendip doesn't renew an uploaded certificate")
	case obs.Issuing && obs.IssuingSince != nil:
		set(resource.CertificateRenewing, resource.ConditionTrue, ReasonCertIssuing, "issuing since "+stamp(*obs.IssuingSince))
	case obs.Issuing:
		set(resource.CertificateRenewing, resource.ConditionTrue, ReasonCertIssuing, "issuing")
	default:
		set(resource.CertificateRenewing, resource.ConditionFalse, ReasonCertNotIssuing, "not issuing")
	}
	switch {
	case obs.LastFailure != nil:
		msg := fmt.Sprintf("the CA refused it at %s (attempt %d)", stamp(*obs.LastFailure), obs.FailedAttempts)
		if obs.FailureMessage != "" {
			msg += ": " + obs.FailureMessage
		}
		set(resource.CertificateRenewalFailed, resource.ConditionTrue, ReasonCertRefused, msg+"; it's retried")
	case obs.Issuing && obs.IssuingSince != nil && obs.ChallengeReason != "" && now.Sub(*obs.IssuingSince) >= resource.CertificateRenewalFailedAfter:
		set(resource.CertificateRenewalFailed, resource.ConditionTrue, ReasonCertChallenge,
			"issuing since "+stamp(*obs.IssuingSince)+", and the DNS challenge fails: "+obs.ChallengeReason+"; it's retried, and finishes once that's fixed")
	default:
		set(resource.CertificateRenewalFailed, resource.ConditionFalse, ReasonCertNotFailing, "no failure")
	}
	renewing := findCondition(conds, resource.CertificateRenewing).Status == resource.ConditionTrue
	// A renewal that isn't due yet isn't late: a short-lived certificate
	// has under 21 days left well before its renewal time.
	renewalDue := st.RenewalTime == nil || !now.Before(*st.RenewalTime)
	switch {
	case expired:
		set(resource.CertificateExpired, resource.ConditionTrue, ReasonCertExpired, "ended "+stamp(*st.NotAfter))
	default:
		set(resource.CertificateExpired, resource.ConditionFalse, ReasonCertInDate, "in date")
	}
	switch {
	case !expired && st.NotAfter != nil && st.NotAfter.Sub(now) < resource.CertificateExpiringWithin && !renewing && renewalDue:
		msg := "ends " + stamp(*st.NotAfter) + " and isn't being renewed"
		if isImported {
			msg = "ends " + stamp(*st.NotAfter) + ", and Serendip doesn't renew an uploaded certificate: upload a new one"
		}
		set(resource.CertificateExpiring, resource.ConditionTrue, ReasonCertExpiring, msg)
	default:
		set(resource.CertificateExpiring, resource.ConditionFalse, ReasonCertInDate, "not near its end")
	}
	st.Conditions = conds
	return st
}

// certificateEvents are the events between two observations of the
// served certificates: a renewal (a new leaf for the same names where one
// was served; a change of names is a new certificate, not a renewal), and
// RenewalFailed, Expiring or Expired turning True.
func certificateEvents(before, after []resource.CertificateStatus) []CertificateEvent {
	var out []CertificateEvent
	for _, cur := range after {
		prev := findCertificate(before, cur.Name)
		if prev != nil && prev.SHA256 != "" && cur.SHA256 != "" && prev.SHA256 != cur.SHA256 &&
			slices.Equal(prev.DNSNames, cur.DNSNames) && slices.Equal(prev.IPAddresses, cur.IPAddresses) {
			msg := "a new certificate is served"
			if cur.NotAfter != nil {
				msg += ", until " + stamp(*cur.NotAfter)
			}
			out = append(out, CertificateEvent{Reason: EventCertificateRenewed, Certificate: cur.Name, Message: msg})
		}
		for _, e := range []struct{ cond, reason string }{
			{resource.CertificateRenewalFailed, EventCertificateRenewalFailed},
			{resource.CertificateExpiring, EventCertificateExpiring},
			{resource.CertificateExpired, EventCertificateExpired},
		} {
			now := findCondition(cur.Conditions, e.cond)
			if now == nil || now.Status != resource.ConditionTrue {
				continue
			}
			if prev != nil {
				if was := findCondition(prev.Conditions, e.cond); was != nil && was.Status == resource.ConditionTrue {
					continue
				}
			}
			out = append(out, CertificateEvent{Reason: e.reason, Certificate: cur.Name, Message: now.Message})
		}
	}
	return out
}

// sameHTTPSStatus compares two statuses as the store keeps them.
func sameHTTPSStatus(a, b resource.HTTPSStatus) (bool, error) {
	x, err := json.Marshal(a)
	if err != nil {
		return false, fmt.Errorf("https: status: %w", err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		return false, fmt.Errorf("https: status: %w", err)
	}
	return bytes.Equal(x, y), nil
}

func findCertificate(cs []resource.CertificateStatus, name string) *resource.CertificateStatus {
	for i := range cs {
		if cs[i].Name == name {
			return &cs[i]
		}
	}
	return nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// short is a fingerprint's first 16 digits, enough to tell two apart.
func short(sha string) string {
	if len(sha) > 16 {
		return sha[:16]
	}
	return sha
}
