package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// fakeCerts is the Certificates provider as the HTTPS reconciler sees it.
// An apply that changes nothing isn't counted as a change, as server-side
// apply stores nothing then.
type fakeCerts struct {
	w       *httpsWorld
	issuer  *reconcile.IssuerSpec
	applied map[string]reconcile.CertificateSpec
	obs     map[string]reconcile.CertificateObservation
	changes int
	// issuerErr, ensureErr, readErr and removeErr fail those calls.
	issuerErr, ensureErr, readErr, removeErr error
}

func (f *fakeCerts) EnsureIssuer(_ context.Context, spec reconcile.IssuerSpec) error {
	f.w.log("issuer:" + string(spec.Source))
	if f.issuerErr != nil {
		return f.issuerErr
	}
	if f.issuer == nil || !reflect.DeepEqual(*f.issuer, spec) {
		f.changes++
	}
	f.issuer = &spec
	return nil
}

func (f *fakeCerts) EnsureCertificate(_ context.Context, spec reconcile.CertificateSpec) error {
	f.w.log("ensure:" + spec.Name)
	if f.ensureErr != nil {
		return f.ensureErr
	}
	if was, ok := f.applied[spec.Name]; !ok || !reflect.DeepEqual(was, spec) {
		f.changes++
	}
	f.applied[spec.Name] = spec
	return nil
}

func (f *fakeCerts) RemoveCertificate(_ context.Context, name string) error {
	f.w.log("remove:" + name)
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.applied, name)
	delete(f.obs, name)
	return nil
}

func (f *fakeCerts) Certificate(_ context.Context, name string) (reconcile.CertificateObservation, error) {
	if f.readErr != nil {
		return reconcile.CertificateObservation{}, f.readErr
	}
	return f.obs[name], nil
}

func (f *fakeCerts) SecretRef(name string) reconcile.SecretRef {
	return reconcile.SecretRef{Namespace: "serendip-system", Name: name}
}

func (f *fakeCerts) CACertificate(context.Context) ([]byte, error) { return nil, nil }

// serve marks name as issued and served until notAfter.
func (f *fakeCerts) serve(name, sha string, notAfter time.Time) {
	nb, rt := notAfter.Add(-90*24*time.Hour), notAfter.Add(-30*24*time.Hour)
	f.obs[name] = reconcile.CertificateObservation{Found: true, SHA256: sha, Issuer: "CN=Test CA", Ready: true, ReadyReason: "Ready",
		DNSNames: f.applied[name].DNSNames, IPAddresses: f.applied[name].IPAddresses, NotBefore: &nb, NotAfter: &notAfter, RenewalTime: &rt}
}

// fakeStep is one of the later steps: the console listener, the gateway,
// apps or identity. It records what it was asked.
type fakeStep struct {
	w      *httpsWorld
	name   string
	asked  []string
	ready  bool
	reason string
	err    error
	issuer string
}

func (f *fakeStep) answer(arg string) (bool, string, string, error) {
	f.w.log(f.name + ":" + arg)
	f.asked = append(f.asked, arg)
	if f.err != nil {
		return false, "", "", f.err
	}
	if !f.ready {
		return false, f.reason, f.name + " isn't there yet", nil
	}
	return true, "", "", nil
}

func (f *fakeStep) EnsureConsoleTLS(_ context.Context, domain string, ref reconcile.SecretRef) (bool, string, string, error) {
	return f.answer(domain + "|" + ref.Name)
}

func (f *fakeStep) EnsureHTTPS(_ context.Context, tls reconcile.GatewayTLS) (bool, string, string, error) {
	arg := fmt.Sprintf("%s|%s|%s:%d", tls.Domain, tls.Wildcard.Name, tls.Console.Address, tls.Console.Port)
	if len(tls.Addresses) > 0 {
		arg += "|" + strings.Join(tls.Addresses, ",")
	}
	return f.answer(arg)
}

func (f *fakeStep) EnsureAppsHTTPS(_ context.Context, domain string) (bool, string, string, error) {
	return f.answer(domain)
}

func (f *fakeStep) EnsureIdentityHTTPS(_ context.Context, domain, previous string) (string, bool, string, string, error) {
	ready, reason, msg, err := f.answer(domain + "|" + previous)
	issuer := "http://identity.localhost:30080"
	if domain != "" {
		issuer = "https://identity." + domain
	}
	f.issuer = issuer
	return issuer, ready, reason, msg, err
}

// countingStore counts the reconciler's status writes.
type countingStore struct {
	store.HTTPSStore
	sets, changed int
	failSet       error
}

func (c *countingStore) SetHTTPSStatus(ctx context.Context, st resource.HTTPSStatus) (bool, error) {
	c.sets++
	if c.failSet != nil {
		return false, c.failSet
	}
	ch, err := c.HTTPSStore.SetHTTPSStatus(ctx, st)
	if ch {
		c.changed++
	}
	return ch, err
}

type httpsWorld struct {
	t                                *testing.T
	ctx                              context.Context
	settings                         *reconcile.HTTPSSettings
	material                         *fakeMaterial
	store                            *countingStore
	certs                            *fakeCerts
	gateway, apps, identity, console *fakeStep
	events                           []reconcile.CertificateEvent
	order                            []string
	now                              time.Time
	nodes                            int
	r                                *reconcile.HTTPSReconciler
}

func (w *httpsWorld) log(s string) { w.order = append(w.order, s) }

func newHTTPSWorld(t *testing.T, opts ...func(*reconcile.HTTPSReconcilerOptions)) *httpsWorld {
	t.Helper()
	settings, m, st := newSettings(t)
	w := &httpsWorld{t: t, ctx: audit.WithActor(context.Background(), "system:reconciler"), settings: settings, material: m,
		store: &countingStore{HTTPSStore: st}, now: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC), nodes: 1}
	w.certs = &fakeCerts{w: w, applied: map[string]reconcile.CertificateSpec{}, obs: map[string]reconcile.CertificateObservation{}}
	w.gateway, w.apps = &fakeStep{w: w, name: "gateway", ready: true}, &fakeStep{w: w, name: "apps", ready: true}
	w.identity, w.console = &fakeStep{w: w, name: "identity", ready: true}, &fakeStep{w: w, name: "console", ready: true}
	o := reconcile.HTTPSReconcilerOptions{
		Store: w.store, Settings: settings, Certificates: w.certs, Material: m,
		Gateway: w.gateway, Apps: w.apps, Identity: w.identity, Console: w.console,
		ConsoleBackend: func(context.Context) (reconcile.ConsoleBackend, error) {
			return reconcile.ConsoleBackend{Address: "192.168.65.254", Port: 8443}, nil
		},
		Nodes:  func(context.Context) (int, error) { return w.nodes, nil },
		Events: func(_ context.Context, e reconcile.CertificateEvent) { w.events = append(w.events, e) },
		Now:    func() time.Time { return w.now },
	}
	for _, f := range opts {
		f(&o)
	}
	w.r = reconcile.NewHTTPSReconciler(o)
	return w
}

// pass reconciles once and says whether the pass finished (nil) or asked
// to be checked again (RequeueAfter). Any other error fails the test.
func (w *httpsWorld) pass() bool {
	w.t.Helper()
	w.order = nil
	err := w.r.Reconcile(w.ctx, reconcile.HTTPSRef)
	var requeue reconcile.RequeueAfter
	switch {
	case err == nil:
		return true
	case errors.As(err, &requeue):
		return false
	}
	w.t.Fatalf("Reconcile() = %v", err)
	return false
}

func (w *httpsWorld) setting() resource.HTTPSSetting {
	w.t.Helper()
	s, err := w.store.GetHTTPS(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *httpsWorld) cond(typ string) resource.Condition {
	w.t.Helper()
	for _, c := range w.setting().Status.Conditions {
		if c.Type == typ {
			return c
		}
	}
	w.t.Fatalf("no condition %s in %+v", typ, w.setting().Status.Conditions)
	return resource.Condition{}
}

func (w *httpsWorld) certCond(name, typ string) resource.Condition {
	w.t.Helper()
	for _, c := range w.setting().Status.Certificates {
		if c.Name != name {
			continue
		}
		for _, cc := range c.Conditions {
			if cc.Type == typ {
				return cc
			}
		}
	}
	w.t.Fatalf("no condition %s on certificate %s in %+v", typ, name, w.setting().Status.Certificates)
	return resource.Condition{}
}

func (w *httpsWorld) put(spec resource.HTTPSSpec, creds map[string][]byte) {
	w.t.Helper()
	if _, _, err := w.settings.Put(audit.WithActor(context.Background(), "person:admin"), reconcile.HTTPSChange{Spec: spec, Credentials: creds}); err != nil {
		w.t.Fatal(err)
	}
}

func wantStatus(t *testing.T, c resource.Condition, status resource.ConditionStatus, reason string) {
	t.Helper()
	if c.Status != status || c.Reason != reason {
		t.Errorf("%s = %s (%s: %s), want %s (%s)", c.Type, c.Status, c.Reason, c.Message, status, reason)
	}
}

const testDomain = "192-168-1-22.sslip.io"

func addressNameSpec() resource.HTTPSSpec {
	return resource.HTTPSSpec{DomainSource: resource.DomainAddressName, Domain: testDomain, CertificateSource: resource.CertificateInternalCA}
}

// turnOn stores the address name with the internal CA and runs passes
// until everything serves.
func (w *httpsWorld) turnOn() {
	w.t.Helper()
	w.put(addressNameSpec(), nil)
	if w.pass() {
		w.t.Fatal("the first pass finished before any certificate was issued")
	}
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, name+"-sha-1", w.now.Add(60*24*time.Hour))
	}
	if !w.pass() {
		w.t.Fatalf("not finished once issued: %+v", w.setting().Status.Conditions)
	}
}

func TestHTTPSReconciler_Localhost(t *testing.T) {
	w := newHTTPSWorld(t)
	if !w.pass() {
		t.Fatalf("localhost didn't finish: %+v", w.setting().Status.Conditions)
	}
	wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionTrue, "Ready")
	for _, typ := range []string{resource.HTTPSCertificatesReady, resource.HTTPSConsoleListening, resource.HTTPSGatewayReady,
		resource.HTTPSAppsReady, resource.HTTPSIdentityReady, resource.HTTPSSingleNodeEndpoints, resource.HTTPSPublicDNSName} {
		c := w.cond(typ)
		if c.Reason != reconcile.ReasonHTTPSOff {
			t.Errorf("%s = %+v, want reason %s", typ, c, reconcile.ReasonHTTPSOff)
		}
	}
	// HTTPS off asks the steps to undo, and removes D's certificates.
	want := []string{"issuer:", "console:|", "gateway:||:0", "apps:", "identity:|",
		"remove:" + resource.CertificateWildcard, "remove:" + resource.CertificateConsole}
	if !slices.Equal(w.order, want) {
		t.Errorf("calls = %v, want %v", w.order, want)
	}
	if got := w.setting().Status.Issuer; got != "http://identity.localhost:30080" {
		t.Errorf("issuer = %q", got)
	}
	// A second pass with nothing changed calls nothing and writes nothing.
	sets := w.store.sets
	if !w.pass() || len(w.order) != 0 || w.store.sets != sets {
		t.Errorf("second pass: calls %v, status writes %d", w.order, w.store.sets-sets)
	}
	// After the re-ensure interval it applies again, changes nothing, and
	// doesn't ask again for leftovers it removed.
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	changes := w.certs.changes
	if !w.pass() || w.certs.changes != changes || w.store.changed != 1 {
		t.Errorf("re-ensure: changes %d, status changes %d", w.certs.changes-changes, w.store.changed)
	}
	if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, "remove:") }) {
		t.Errorf("re-ensure removed again: %v", w.order)
	}
}

func TestHTTPSReconciler_TurnOn(t *testing.T) {
	w := newHTTPSWorld(t)
	w.put(addressNameSpec(), nil)
	if w.pass() {
		t.Fatal("finished before the certificates were issued")
	}
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonHTTPSCertificateNotReady)
	wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionFalse, resource.HTTPSCertificatesReady)
	for _, typ := range []string{resource.HTTPSConsoleListening, resource.HTTPSGatewayReady, resource.HTTPSAppsReady, resource.HTTPSIdentityReady} {
		wantStatus(t, w.cond(typ), resource.ConditionUnknown, reconcile.ReasonHTTPSWaiting)
	}
	if want := []string{"issuer:internalCA", "ensure:" + resource.CertificateWildcard, "ensure:" + resource.CertificateConsole}; !slices.Equal(w.order, want) {
		t.Errorf("calls = %v, want %v (the issuer first, nothing after the certificates)", w.order, want)
	}
	if got := w.certs.applied[resource.CertificateWildcard].DNSNames; !slices.Equal(got, []string{"*." + testDomain}) {
		t.Errorf("wildcard names = %v", got)
	}
	if got := w.certs.applied[resource.CertificateConsole]; !slices.Equal(got.DNSNames, []string{testDomain}) || got.Issuer != reconcile.IssuerPlatform {
		t.Errorf("console certificate = %+v", got)
	}
	if got := w.certCond(resource.CertificateWildcard, resource.CertificateReady); got.Reason != reconcile.ReasonCertPending {
		t.Errorf("wildcard Ready = %+v", got)
	}

	// While one is issuing, the step says so.
	w.certs.obs[resource.CertificateWildcard] = reconcile.CertificateObservation{Found: true, Issuing: true, IssuingSince: &w.now, ReadyReason: "DoesNotExist", ReadyMessage: "Issuing certificate as Secret does not exist"}
	w.pass()
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonHTTPSIssuing)

	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, name+"-sha-1", w.now.Add(60*24*time.Hour))
	}
	if !w.pass() {
		t.Fatalf("not finished: %+v", w.setting().Status.Conditions)
	}
	want := []string{"issuer:internalCA", "ensure:" + resource.CertificateWildcard, "ensure:" + resource.CertificateConsole,
		"console:" + testDomain + "|" + resource.CertificateConsole,
		"gateway:" + testDomain + "|" + resource.CertificateWildcard + "|192.168.65.254:8443",
		"apps:" + testDomain, "identity:" + testDomain + "|"} // no issuer made current before
	if !slices.Equal(w.order, want) {
		t.Errorf("calls = %v\nwant %v", w.order, want)
	}
	s := w.setting()
	if s.Status.ObservedGeneration != s.Generation || s.Status.Issuer != "https://identity."+testDomain {
		t.Errorf("status: observed %d of %d, issuer %q", s.Status.ObservedGeneration, s.Generation, s.Status.Issuer)
	}
	wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionTrue, "Ready")
	wantStatus(t, w.cond(resource.HTTPSPublicDNSName), resource.ConditionTrue, reconcile.ReasonHTTPSAddressName)
	wantStatus(t, w.cond(resource.HTTPSSingleNodeEndpoints), resource.ConditionFalse, reconcile.ReasonHTTPSOneNode)
	if len(s.Status.Certificates) != 2 || s.Status.Certificates[0].Source != resource.CertificateInternalCA ||
		s.Status.Certificates[0].Issuer != "CN=Test CA" {
		t.Errorf("certificates = %+v, want the internal CA's, with the leaf's issuer", s.Status.Certificates)
	}

	// A second pass with nothing changed applies nothing and writes no
	// status: only the certificates are read.
	before, sets := w.setting().Status, w.store.sets
	if !w.pass() || len(w.order) != 0 || w.store.sets != sets {
		t.Errorf("second pass: calls %v, status writes %d", w.order, w.store.sets-sets)
	}
	if after := w.setting().Status; !reflect.DeepEqual(before, after) {
		t.Errorf("status moved:\n%+v\n%+v", before, after)
	}
	// The re-ensure applies again; nothing changes, nothing is written.
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	changes := w.certs.changes
	if !w.pass() || len(w.order) == 0 || w.certs.changes != changes || w.store.sets != sets {
		t.Errorf("re-ensure: calls %v, changes %d, status writes %d", w.order, w.certs.changes-changes, w.store.sets-sets)
	}

	// A second Node: the names still point at one machine.
	w.nodes = 2
	w.pass()
	wantStatus(t, w.cond(resource.HTTPSSingleNodeEndpoints), resource.ConditionTrue, reconcile.ReasonHTTPSOneMachine)
}

// A certificate that stops being served makes the next resync apply at
// once, without waiting for the re-ensure.
func TestHTTPSReconciler_LostCertificateApplies(t *testing.T) {
	w := newHTTPSWorld(t)
	w.turnOn()
	delete(w.certs.obs, resource.CertificateConsole)
	delete(w.certs.applied, resource.CertificateConsole)
	if w.pass() {
		t.Error("finished with the console's certificate gone")
	}
	if !slices.Contains(w.order, "ensure:"+resource.CertificateConsole) {
		t.Errorf("calls = %v: the certificate wasn't applied again", w.order)
	}
}

// A failed step sets its condition, and nothing after it runs.
func TestHTTPSReconciler_FailedStepStops(t *testing.T) {
	tests := []struct {
		name     string
		fail     func(w *httpsWorld)
		step     string
		reason   string
		notAsked []string
	}{
		{"issuer", func(w *httpsWorld) { w.certs.issuerErr = errors.New("Issuer serendip-internal-ca isn't ready") },
			resource.HTTPSCertificatesReady, reconcile.ReasonHTTPSIssuerNotReady, []string{"ensure:", "console:", "gateway:", "apps:", "identity:"}},
		{"certificate", func(w *httpsWorld) { w.certs.ensureErr = errors.New("apply refused") },
			resource.HTTPSCertificatesReady, reconcile.ReasonHTTPSFailed, []string{"console:", "gateway:", "apps:", "identity:"}},
		{"provider not ready", func(w *httpsWorld) { w.certs.issuerErr = reconcile.ErrProviderNotReady },
			resource.HTTPSCertificatesReady, reconcile.ReasonProviderNotReady, []string{"console:", "gateway:"}},
		{"console", func(w *httpsWorld) { w.console.ready, w.console.reason = false, "NoKeyPair" },
			resource.HTTPSConsoleListening, "NoKeyPair", []string{"gateway:", "apps:", "identity:"}},
		{"gateway", func(w *httpsWorld) { w.gateway.err = errors.New("apply Gateway: conflict") },
			resource.HTTPSGatewayReady, reconcile.ReasonHTTPSFailed, []string{"apps:", "identity:"}},
		{"gateway not programmed", func(w *httpsWorld) { w.gateway.ready, w.gateway.reason = false, "Pending" },
			resource.HTTPSGatewayReady, "Pending", []string{"apps:", "identity:"}},
		{"apps", func(w *httpsWorld) { w.apps.err = errors.New("DataPlane refused") },
			resource.HTTPSAppsReady, reconcile.ReasonHTTPSFailed, []string{"identity:"}},
		{"identity rolling out", func(w *httpsWorld) { w.identity.ready, w.identity.reason = false, "RollingOut" },
			resource.HTTPSIdentityReady, "RollingOut", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newHTTPSWorld(t)
			w.put(addressNameSpec(), nil)
			w.pass()
			for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
				w.certs.serve(name, name+"-sha", w.now.Add(60*24*time.Hour))
			}
			tt.fail(w)
			if w.pass() {
				t.Fatal("finished with a step failing")
			}
			wantStatus(t, w.cond(tt.step), resource.ConditionFalse, tt.reason)
			wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionFalse, tt.step)
			after := false
			for _, step := range []string{resource.HTTPSCertificatesReady, resource.HTTPSConsoleListening, resource.HTTPSGatewayReady, resource.HTTPSAppsReady, resource.HTTPSIdentityReady} {
				if after {
					wantStatus(t, w.cond(step), resource.ConditionUnknown, reconcile.ReasonHTTPSWaiting)
				}
				after = after || step == tt.step
			}
			for _, prefix := range tt.notAsked {
				if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, prefix) }) {
					t.Errorf("calls %v: %s ran after the failed step", w.order, prefix)
				}
			}
			// Nothing was cleaned up on a pass that didn't finish.
			if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, "remove:") }) {
				t.Errorf("calls %v: removed on a failed pass", w.order)
			}
		})
	}
}

// Going back to localhost undoes each step and removes what was made:
// D's certificates, the ACME issuer, and the DNS credentials.
func TestHTTPSReconciler_BackToLocalhost(t *testing.T) {
	w := newHTTPSWorld(t)
	w.put(cloudflare("lab.example.com"), map[string][]byte{"apiToken": []byte("cf-token")})
	w.pass()
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, name+"-sha", w.now.Add(60*24*time.Hour))
	}
	if !w.pass() {
		t.Fatalf("ACME didn't finish: %+v", w.setting().Status.Conditions)
	}
	if w.certs.issuer.Source != resource.CertificateACME || w.certs.issuer.ACME == nil {
		t.Fatalf("issuer = %+v", w.certs.issuer)
	}
	w.put(resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}, nil)
	if !w.pass() {
		t.Fatalf("going back didn't finish: %+v", w.setting().Status.Conditions)
	}
	want := []string{"issuer:", "console:|", "gateway:||:0", "apps:", "identity:|https://identity.lab.example.com",
		"remove:" + resource.CertificateWildcard, "remove:" + resource.CertificateConsole}
	if !slices.Equal(w.order, want) {
		t.Errorf("calls = %v\nwant %v", w.order, want)
	}
	if len(w.certs.applied) != 0 || len(w.certs.obs) != 0 || w.certs.issuer.Source != resource.CertificateNone {
		t.Errorf("left: certificates %v, issuer %+v", w.certs.applied, w.certs.issuer)
	}
	if _, ok := w.material.creds[resource.CertificateDNSCredentials]; ok {
		t.Error("the DNS credentials were left behind")
	}
	s := w.setting()
	if len(s.Status.Certificates) != 0 || s.Status.Issuer != "http://identity.localhost:30080" {
		t.Errorf("status: certificates %+v, issuer %q", s.Status.Certificates, s.Status.Issuer)
	}
	wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionTrue, "Ready")
}

// Moving to an uploaded certificate serves it for both names, removes D's
// issued certificates only once nothing uses them, and checks the served
// key pair against the record.
func TestHTTPSReconciler_Imported(t *testing.T) {
	w := newHTTPSWorld(t)
	w.turnOn()
	certPEM, keyPEM := selfSigned(t, 90, testDomain, "*."+testDomain)
	if _, err := w.settings.Import(w.ctx, certPEM, keyPEM, nil); err != nil {
		t.Fatal(err)
	}
	rec := w.setting().Imported
	spec := addressNameSpec()
	spec.DomainSource, spec.Domain, spec.CertificateSource = resource.DomainOwn, testDomain, resource.CertificateImported
	w.put(spec, nil)

	// The key pair isn't there: the person is sent to upload it again.
	if w.pass() {
		t.Fatal("finished with the key pair missing")
	}
	wantStatus(t, w.certCond(resource.CertificateImportedKeyPair, resource.CertificateReady), resource.ConditionFalse, reconcile.ReasonKeyPairMissing)
	if !strings.Contains(w.cond(resource.HTTPSCertificatesReady).Message, "upload it again") {
		t.Errorf("CertificatesReady = %+v", w.cond(resource.HTTPSCertificatesReady))
	}
	if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, "remove:") }) {
		t.Errorf("calls %v: removed the issued certificates while nothing else serves", w.order)
	}

	// Another key pair than the record's.
	end := rec.NotAfter
	w.certs.obs[resource.CertificateImportedKeyPair] = reconcile.CertificateObservation{Found: true, Ready: true, SHA256: strings.Repeat("ab", 32), NotAfter: &end}
	w.pass()
	wantStatus(t, w.certCond(resource.CertificateImportedKeyPair, resource.CertificateReady), resource.ConditionFalse, reconcile.ReasonKeyPairNotRecord)

	// The record's own.
	w.certs.obs[resource.CertificateImportedKeyPair] = reconcile.CertificateObservation{Found: true, Ready: true, SHA256: rec.SHA256, NotAfter: &end, DNSNames: rec.Names}
	if !w.pass() {
		t.Fatalf("not finished: %+v", w.setting().Status.Conditions)
	}
	if !slices.Contains(w.order, "console:"+testDomain+"|"+resource.CertificateImportedKeyPair) ||
		!slices.Contains(w.order, "gateway:"+testDomain+"|"+resource.CertificateImportedKeyPair+"|192.168.65.254:8443") {
		t.Errorf("calls = %v: the uploaded key pair isn't served for both names", w.order)
	}
	if !slices.Contains(w.order, "remove:"+resource.CertificateWildcard) || !slices.Contains(w.order, "remove:"+resource.CertificateConsole) {
		t.Errorf("calls = %v: the issued certificates were left", w.order)
	}
	if slices.Contains(w.order, "ensure:"+resource.CertificateWildcard) {
		t.Errorf("calls = %v: an imported source issues nothing", w.order)
	}
	wantStatus(t, w.certCond(resource.CertificateImportedKeyPair, resource.CertificateRenewing), resource.ConditionFalse, reconcile.ReasonCertNotRenewed)
}

// An uploaded key pair with no record is removed, once nothing serves it.
func TestHTTPSReconciler_OrphanedKeyPair(t *testing.T) {
	w := newHTTPSWorld(t)
	certPEM, keyPEM := selfSigned(t, 90, testDomain, "*."+testDomain)
	w.material.pairs[resource.CertificateImportedKeyPair] = [2][]byte{certPEM, keyPEM}
	w.material.creds[resource.CertificateDNSCredentials] = map[string][]byte{"apiToken": []byte("old")}
	if !w.pass() {
		t.Fatal("localhost didn't finish")
	}
	if _, ok := w.material.pairs[resource.CertificateImportedKeyPair]; ok {
		t.Error("the orphaned key pair was left")
	}
	if _, ok := w.material.creds[resource.CertificateDNSCredentials]; ok {
		t.Error("the orphaned DNS credentials were left")
	}
}

// What setup staged is written first; failing to write it stops the pass
// before anything reads it.
func TestHTTPSReconciler_Staged(t *testing.T) {
	w := newHTTPSWorld(t)
	w.put(cloudflare("lab.example.com"), map[string][]byte{"apiToken": []byte("first")})
	delete(w.material.creds, resource.CertificateDNSCredentials) // lost, as with a restart
	w.settings.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("from-setup")}})
	w.material.err = errors.New("the API server is away")
	w.pass()
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonHTTPSStagedNotWritten)
	if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, "issuer:") }) {
		t.Errorf("calls %v: the issuer was applied before its credentials", w.order)
	}
	w.material.err = nil
	w.pass()
	if got := string(w.material.creds[resource.CertificateDNSCredentials]["apiToken"]); got != "from-setup" {
		t.Errorf("credentials = %q", got)
	}
	if !slices.Contains(w.order, "issuer:acme") {
		t.Errorf("calls %v: no issuer once written", w.order)
	}
}

// ACME credentials named but not stored (setup's lost with a restart):
// the person is sent to Settings, and the issuer isn't applied.
func TestHTTPSReconciler_CredentialsMissing(t *testing.T) {
	w := newHTTPSWorld(t)
	w.put(cloudflare("lab.example.com"), map[string][]byte{"apiToken": []byte("t")})
	delete(w.material.creds, resource.CertificateDNSCredentials)
	w.pass()
	c := w.cond(resource.HTTPSCertificatesReady)
	wantStatus(t, c, resource.ConditionFalse, reconcile.ReasonHTTPSCredentialsMissing)
	if !strings.Contains(c.Message, "Settings") {
		t.Errorf("message %q doesn't send the person to Settings", c.Message)
	}
	if slices.ContainsFunc(w.order, func(s string) bool { return strings.HasPrefix(s, "issuer:") }) {
		t.Errorf("calls %v: the issuer was applied", w.order)
	}
}

// Steps whose capability can't serve HTTPS yet stop a setting that turns
// it on, and have nothing to undo with it off.
func TestHTTPSReconciler_NotSupported(t *testing.T) {
	w := newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) { o.Apps, o.Identity, o.Console = nil, nil, nil })
	if !w.pass() {
		t.Fatal("localhost didn't finish without the later steps")
	}
	w.put(addressNameSpec(), nil)
	w.pass()
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, "sha", w.now.Add(60*24*time.Hour))
	}
	if w.pass() {
		t.Fatal("finished without a console listener")
	}
	wantStatus(t, w.cond(resource.HTTPSConsoleListening), resource.ConditionFalse, reconcile.ReasonHTTPSNotSupported)

	// Where the console's listener is: not found, a lookup's failure (its
	// text is the message), an answer without a port.
	for _, c := range []struct {
		name string
		find func(context.Context) (reconcile.ConsoleBackend, error)
		want string
	}{
		{"none", nil, "nothing finds it"},
		{"failed", func(context.Context) (reconcile.ConsoleBackend, error) {
			return reconcile.ConsoleBackend{}, errors.New("no Node has this machine's address")
		}, "no Node has this machine's address"},
		{"no port", func(context.Context) (reconcile.ConsoleBackend, error) {
			return reconcile.ConsoleBackend{Address: "10.0.0.5"}, nil
		}, "no address or port"},
	} {
		w = newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) { o.ConsoleBackend = c.find })
		w.turnOnUntil(resource.HTTPSGatewayReady)
		got := w.cond(resource.HTTPSGatewayReady)
		wantStatus(t, got, resource.ConditionFalse, reconcile.ReasonHTTPSConsoleBackendUnknown)
		if !strings.HasSuffix(got.Message, ": "+c.want) {
			t.Errorf("%s: message = %q, want it to end with %q", c.name, got.Message, c.want)
		}
		for _, a := range w.gateway.asked {
			if !strings.HasPrefix(a, "|") {
				t.Errorf("%s: the gateway was asked for %q without a backend", c.name, a)
			}
		}
	}
}

// turnOnUntil stores the address name and runs until the passes stop at
// step.
func (w *httpsWorld) turnOnUntil(step string) {
	w.t.Helper()
	w.put(addressNameSpec(), nil)
	w.pass()
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, "sha", w.now.Add(60*24*time.Hour))
	}
	if w.pass() {
		w.t.Fatalf("finished; wanted a stop at %s", step)
	}
}

// The agent channel's certificate comes from the internal CA whatever the
// setting, HTTPS off included, and doesn't hold the other steps up.
func TestHTTPSReconciler_AgentChannel(t *testing.T) {
	w := newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) { o.AgentChannel = "192.168.65.254" })
	if !w.pass() {
		t.Fatalf("localhost didn't finish with the agent channel's certificate pending: %+v", w.setting().Status.Conditions)
	}
	got := w.certs.applied[resource.CertificateAgentChannel]
	if got.Issuer != reconcile.IssuerInternalCA || !slices.Equal(got.IPAddresses, []string{"192.168.65.254"}) || len(got.DNSNames) != 0 {
		t.Errorf("agent channel certificate = %+v", got)
	}
	wantStatus(t, w.certCond(resource.CertificateAgentChannel, resource.CertificateReady), resource.ConditionFalse, reconcile.ReasonCertPending)
	w.certs.serve(resource.CertificateAgentChannel, "agent-sha", w.now.Add(90*24*time.Hour))
	w.pass()
	s := w.setting()
	if len(s.Status.Certificates) != 1 || s.Status.Certificates[0].Source != resource.CertificateInternalCA {
		t.Errorf("certificates = %+v", s.Status.Certificates)
	}
	wantStatus(t, w.certCond(resource.CertificateAgentChannel, resource.CertificateReady), resource.ConditionTrue, reconcile.ReasonCertServed)

	// A name works too.
	w = newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) { o.AgentChannel = "serendip-l480" })
	w.pass()
	if got := w.certs.applied[resource.CertificateAgentChannel]; !slices.Equal(got.DNSNames, []string{"serendip-l480"}) {
		t.Errorf("agent channel certificate by name = %+v", got)
	}
}

// Each change of a certificate's condition emits one event, and a pass
// with no change emits none.
func TestHTTPSReconciler_CertificateEvents(t *testing.T) {
	type step struct {
		name  string
		edit  func(w *httpsWorld, o *reconcile.CertificateObservation)
		after time.Duration
		want  []string // event reasons
		cond  string   // a condition that's True after it
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"renewed", []step{
			{name: "renewing", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				o.Issuing, o.IssuingSince = true, &w.now
			}, cond: resource.CertificateRenewing},
			{name: "same", edit: func(*httpsWorld, *reconcile.CertificateObservation) {}},
			{name: "new leaf", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				end := w.now.Add(90 * 24 * time.Hour)
				o.Issuing, o.IssuingSince, o.SHA256, o.NotAfter = false, nil, "sha-2", &end
			}, want: []string{reconcile.EventCertificateRenewed}},
			{name: "after", edit: func(*httpsWorld, *reconcile.CertificateObservation) {}},
		}},
		{"re-issued for new names isn't a renewal", []step{
			{name: "new names", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				o.SHA256, o.DNSNames = "sha-2", []string{"*.other.example.com"}
			}},
		}},
		{"refused by the CA", []step{
			{name: "refused", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				o.LastFailure, o.FailedAttempts, o.FailureMessage = &w.now, 1, "rateLimited"
			}, want: []string{reconcile.EventCertificateRenewalFailed}, cond: resource.CertificateRenewalFailed},
			{name: "still refused", edit: func(*httpsWorld, *reconcile.CertificateObservation) {}},
		}},
		{"DNS challenge failing", []step{
			{name: "pending", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				since := w.now
				o.Issuing, o.IssuingSince, o.ChallengeReason = true, &since, "DNS update failed: dns: bad authentication"
			}, cond: resource.CertificateRenewing},
			{name: "nine minutes", after: 9 * time.Minute, edit: func(*httpsWorld, *reconcile.CertificateObservation) {}},
			{name: "ten minutes", after: time.Minute, edit: func(*httpsWorld, *reconcile.CertificateObservation) {},
				want: []string{reconcile.EventCertificateRenewalFailed}, cond: resource.CertificateRenewalFailed},
			{name: "fixed", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				end := w.now.Add(90 * 24 * time.Hour)
				o.Issuing, o.IssuingSince, o.ChallengeReason, o.SHA256, o.NotAfter = false, nil, "", "sha-2", &end
			}, want: []string{reconcile.EventCertificateRenewed}},
		}},
		{"expiring, then expired", []step{
			{name: "22 days, renewal overdue", edit: func(w *httpsWorld, o *reconcile.CertificateObservation) {
				end, due := w.now.Add(22*24*time.Hour), w.now.Add(-8*24*time.Hour)
				o.NotAfter, o.RenewalTime = &end, &due
			}},
			{name: "under 21 days", after: 24*time.Hour + time.Minute, edit: func(*httpsWorld, *reconcile.CertificateObservation) {},
				want: []string{reconcile.EventCertificateExpiring}, cond: resource.CertificateExpiring},
			{name: "a day on", after: 24 * time.Hour, edit: func(*httpsWorld, *reconcile.CertificateObservation) {}},
			// The provider still says Ready: an ended certificate isn't.
			{name: "ended", after: 21 * 24 * time.Hour, edit: func(*httpsWorld, *reconcile.CertificateObservation) {},
				want: []string{reconcile.EventCertificateExpired}, cond: resource.CertificateExpired},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newHTTPSWorld(t)
			w.turnOn()
			w.events = nil
			for _, s := range tt.steps {
				w.now = w.now.Add(s.after)
				o := w.certs.obs[resource.CertificateWildcard]
				s.edit(w, &o)
				w.certs.obs[resource.CertificateWildcard] = o
				w.events = nil
				w.pass()
				var got []string
				for _, e := range w.events {
					got = append(got, e.Reason)
					if e.Certificate != resource.CertificateWildcard || e.Message == "" {
						t.Errorf("%s: event %+v", s.name, e)
					}
				}
				if !slices.Equal(got, s.want) {
					t.Errorf("%s: events %v, want %v", s.name, got, s.want)
				}
				if s.cond != "" {
					if c := w.certCond(resource.CertificateWildcard, s.cond); c.Status != resource.ConditionTrue {
						t.Errorf("%s: %s = %+v, want True", s.name, s.cond, c)
					}
				}
			}
		})
	}
	// Renewing near the end isn't Expiring.
	w := newHTTPSWorld(t)
	w.turnOn()
	end := w.now.Add(10 * 24 * time.Hour)
	o := w.certs.obs[resource.CertificateWildcard]
	o.NotAfter, o.Issuing, o.IssuingSince = &end, true, &w.now
	w.certs.obs[resource.CertificateWildcard] = o
	w.pass()
	wantStatus(t, w.certCond(resource.CertificateWildcard, resource.CertificateExpiring), resource.ConditionFalse, reconcile.ReasonCertInDate)
	wantStatus(t, w.certCond(resource.CertificateWildcard, resource.CertificateRenewing), resource.ConditionTrue, reconcile.ReasonCertIssuing)
}

// An ended certificate isn't Ready, whatever the provider says, and a
// short-lived one isn't Expiring before its renewal is due.
func TestHTTPSReconciler_CertificateDates(t *testing.T) {
	w := newHTTPSWorld(t)
	w.turnOn()
	o := w.certs.obs[resource.CertificateWildcard]
	end := w.now.Add(-time.Minute)
	o.NotAfter = &end
	w.certs.obs[resource.CertificateWildcard] = o
	if w.pass() {
		t.Error("finished with the wildcard ended")
	}
	wantStatus(t, w.certCond(resource.CertificateWildcard, resource.CertificateReady), resource.ConditionFalse, reconcile.ReasonCertExpired)
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonHTTPSCertificateNotReady)

	w = newHTTPSWorld(t)
	w.turnOn()
	o = w.certs.obs[resource.CertificateWildcard]
	end, due := w.now.Add(10*24*time.Hour), w.now.Add(3*24*time.Hour) // a 15-day certificate
	o.NotAfter, o.RenewalTime = &end, &due
	w.certs.obs[resource.CertificateWildcard] = o
	w.pass()
	wantStatus(t, w.certCond(resource.CertificateWildcard, resource.CertificateExpiring), resource.ConditionFalse, reconcile.ReasonCertInDate)
	w.now = w.now.Add(4 * 24 * time.Hour) // the renewal is due and didn't start
	w.pass()
	wantStatus(t, w.certCond(resource.CertificateWildcard, resource.CertificateExpiring), resource.ConditionTrue, reconcile.ReasonCertExpiring)
}

// A failed removal of what nothing uses is retried alone, then not again.
func TestHTTPSReconciler_CleanupRetried(t *testing.T) {
	w := newHTTPSWorld(t)
	w.certs.removeErr = errors.New("the API server is away")
	if w.pass() {
		t.Fatal("finished with the removal failing")
	}
	wantStatus(t, w.cond(resource.HTTPSReady), resource.ConditionTrue, "Ready") // every step serves
	if w.pass() {
		t.Fatal("finished with the removal still failing")
	}
	for _, call := range w.order {
		if !strings.HasPrefix(call, "remove:") {
			t.Errorf("calls %v: the retry ran the steps again", w.order)
			break
		}
	}
	w.certs.removeErr = nil
	if !w.pass() {
		t.Fatal("not finished once the removal works")
	}
	if !w.pass() || len(w.order) != 0 {
		t.Errorf("calls %v after the removal", w.order)
	}
}

// The Certificates provider refusing the setting itself is said as such.
func TestHTTPSReconciler_InvalidSetting(t *testing.T) {
	w := newHTTPSWorld(t)
	w.certs.issuerErr = fmt.Errorf("%w: acme.dns.provider: unknown", resource.ErrValidation)
	w.put(addressNameSpec(), nil)
	w.pass()
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonHTTPSInvalidSetting)
}

// The issuer identity made current is kept for the next switch even when
// the status that carried it wasn't written.
func TestHTTPSReconciler_IssuerKeptOverAFailedWrite(t *testing.T) {
	w := newHTTPSWorld(t)
	w.pass() // localhost: the install's issuer
	w.put(addressNameSpec(), nil)
	w.pass()
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, "sha", w.now.Add(60*24*time.Hour))
	}
	w.store.failSet = errors.New("disk I/O error")
	if err := w.r.Reconcile(w.ctx, reconcile.HTTPSRef); err == nil {
		t.Fatal("Reconcile() = nil with the status write failing")
	}
	if got := w.setting().Status.Issuer; got != "http://identity.localhost:30080" {
		t.Fatalf("stored issuer = %q", got)
	}
	// Switching back before any status carried the https issuer: the
	// identity step is told the issuer it made current, not the stored one.
	w.put(resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}, nil)
	w.store.failSet = nil
	w.identity.asked = nil
	w.pass()
	if want := []string{"|https://identity." + testDomain}; !slices.Equal(w.identity.asked, want) {
		t.Errorf("identity asked %v, want %v (the issuer it made current)", w.identity.asked, want)
	}
	if got := w.setting().Status.Issuer; got != "http://identity.localhost:30080" {
		t.Errorf("stored issuer = %q", got)
	}
}

// The agent channel's certificate failing to apply shows in its status.
func TestHTTPSReconciler_AgentChannelFails(t *testing.T) {
	w := newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) { o.AgentChannel = "192.168.65.254" })
	w.certs.ensureErr = errors.New("the internal CA isn't ready")
	w.pass()
	c := w.certCond(resource.CertificateAgentChannel, resource.CertificateReady)
	if c.Reason != reconcile.ReasonCertApplyFailed || !strings.Contains(c.Message, "the internal CA isn't ready") {
		t.Errorf("Ready = %+v", c)
	}
	// The passes between applies keep saying so, and write nothing.
	sets := w.store.sets
	if !w.pass() || w.store.sets != sets {
		t.Errorf("observe-only pass wrote the status %d times", w.store.sets-sets)
	}
	if got := w.certCond(resource.CertificateAgentChannel, resource.CertificateReady); got.Reason != reconcile.ReasonCertApplyFailed {
		t.Errorf("Ready after an observe-only pass = %+v", got)
	}
	// Once it applies and is served, the failure is gone.
	w.certs.ensureErr = nil
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	w.pass()
	w.certs.serve(resource.CertificateAgentChannel, "agent-sha", w.now.Add(90*24*time.Hour))
	w.pass()
	wantStatus(t, w.certCond(resource.CertificateAgentChannel, resource.CertificateReady), resource.ConditionTrue, reconcile.ReasonCertServed)
}

// Leaving an uploaded certificate for ACME keeps its key pair while its
// record stays, and removes nothing the new source serves.
func TestHTTPSReconciler_ImportedToACMEKeepsTheUpload(t *testing.T) {
	w := newHTTPSWorld(t)
	certPEM, keyPEM := selfSigned(t, 90, "lab.example.com", "*.lab.example.com")
	if _, err := w.settings.Import(w.ctx, certPEM, keyPEM, nil); err != nil {
		t.Fatal(err)
	}
	w.put(cloudflare("lab.example.com"), map[string][]byte{"apiToken": []byte("t")})
	w.pass()
	for _, name := range []string{resource.CertificateWildcard, resource.CertificateConsole} {
		w.certs.serve(name, "sha", w.now.Add(60*24*time.Hour))
	}
	if !w.pass() {
		t.Fatalf("not finished: %+v", w.setting().Status.Conditions)
	}
	if _, ok := w.material.pairs[resource.CertificateImportedKeyPair]; !ok {
		t.Error("the uploaded key pair was removed while its record stays")
	}
	if slices.Contains(w.order, "remove:"+resource.CertificateWildcard) || slices.Contains(w.order, "remove:"+resource.CertificateConsole) {
		t.Errorf("calls %v: removed a certificate the source serves", w.order)
	}
}

// A certificate that can't be read keeps its last status, and an unread
// certificate the steps need holds them up.
func TestHTTPSReconciler_UnreadableCertificate(t *testing.T) {
	w := newHTTPSWorld(t)
	w.turnOn()
	before := w.setting().Status.Certificates
	w.certs.readErr = errors.New("the API server is away")
	if w.pass() {
		t.Error("finished with the certificates unreadable")
	}
	wantStatus(t, w.cond(resource.HTTPSCertificatesReady), resource.ConditionFalse, reconcile.ReasonCertUnreadable)
	if got := w.setting().Status.Certificates; !reflect.DeepEqual(got, before) {
		t.Errorf("certificates moved: %+v", got)
	}
	if len(w.events) != 0 {
		t.Errorf("events %+v", w.events)
	}
}

// A change to the setting wakes the reconciler.
func TestHTTPSSettings_OnChange(t *testing.T) {
	settings, _, _ := newSettings(t)
	n := 0
	settings.OnChange(func() { n++ })
	ctx := audit.WithActor(context.Background(), "person:admin")
	if _, _, err := settings.Put(ctx, reconcile.HTTPSChange{Spec: addressNameSpec()}); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM := selfSigned(t, 90, testDomain, "*."+testDomain)
	if _, err := settings.Import(ctx, certPEM, keyPEM, nil); err != nil {
		t.Fatal(err)
	}
	settings.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("t")}})
	if n != 3 {
		t.Errorf("OnChange ran %d times, want 3", n)
	}
	// A refused change wakes nothing.
	if _, _, err := settings.Put(ctx, reconcile.HTTPSChange{Spec: addressNameSpec(), Generation: gen(99)}); err == nil {
		t.Fatal("a stale generation was taken")
	}
	if n != 3 {
		t.Errorf("OnChange ran for a refused change")
	}
}

// RemoveOrphans keeps what a record or the source still uses, and what's
// staged.
func TestHTTPSSettings_RemoveOrphans(t *testing.T) {
	settings, m, _ := newSettings(t)
	ctx := audit.WithActor(context.Background(), "person:admin")
	if _, _, err := settings.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}}); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM := selfSigned(t, 90, "lab.example.com", "*.lab.example.com")
	if _, err := settings.Import(ctx, certPEM, keyPEM, nil); err != nil {
		t.Fatal(err)
	}
	if err := settings.RemoveOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.removed) != 0 {
		t.Errorf("removed %v while both are in use", m.removed)
	}
	// Staged material isn't removed even when nothing uses it yet.
	if _, _, err := settings.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}}); err != nil {
		t.Fatal(err)
	}
	settings.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("t")}})
	if err := settings.RemoveOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(m.removed, resource.CertificateDNSCredentials) {
		t.Errorf("removed %v with credentials staged", m.removed)
	}
	settings.TakeStaged()
	if err := settings.RemoveOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(m.removed, resource.CertificateDNSCredentials) || slices.Contains(m.removed, resource.CertificateImportedKeyPair) {
		t.Errorf("removed %v; want the credentials only (the key pair has a record)", m.removed)
	}
	// A Secret by that name Serendip didn't store isn't its to remove:
	// nothing to do, not a failure to retry for ever (T022's review).
	m.err = fmt.Errorf("provider: %w", &reconcile.ForeignMaterialError{Secret: reconcile.SecretRef{Namespace: "serendip-system", Name: resource.CertificateDNSCredentials}})
	if err := settings.RemoveOrphans(ctx); err != nil {
		t.Errorf("a foreign Secret: %v, want nothing to do", err)
	}
}

// A certificateHealth rule fires while a served certificate failed to
// renew, is near its end or has ended, and resolves once none is.
func TestCertificateHealthAlert(t *testing.T) {
	f := newNodeAlerts(t, false)
	expiring := resource.CertificateStatus{Name: resource.CertificateWildcard, Status: resource.Status{Conditions: []resource.Condition{
		{Type: resource.CertificateReady, Status: resource.ConditionTrue},
		{Type: resource.CertificateExpiring, Status: resource.ConditionTrue, Reason: reconcile.ReasonCertExpiring},
	}}}
	fine := resource.CertificateStatus{Name: resource.CertificateConsole, Status: resource.Status{Conditions: []resource.Condition{
		{Type: resource.CertificateReady, Status: resource.ConditionTrue},
		{Type: resource.CertificateExpiring, Status: resource.ConditionFalse},
	}}}
	var certs []resource.CertificateStatus
	f.stores.Certificates = func(context.Context) ([]resource.CertificateStatus, error) { return certs, nil }
	f.installed = false // it reads Serendip's own records
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return f.installed, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	r := mustV(f.rules.Create(f.ctx, resource.AlertRule{
		Metadata: resource.Metadata{Name: "certificates"},
		Spec: resource.AlertRuleSpec{Severity: resource.SeverityWarning, Summary: "A certificate needs a look", ChannelIDs: []string{f.channel},
			Condition: resource.AlertCondition{Type: resource.ConditionTypeCertificateHealth, CertificateHealth: &resource.CertificateHealthCondition{}}},
	})).Metadata.ID
	f.tick(0)
	f.tick(time.Minute)
	if got := f.alertsOf(r); len(got) != 0 {
		t.Errorf("no certificates fired: %+v", got)
	}
	certs = []resource.CertificateStatus{expiring, fine}
	f.tick(time.Minute)
	got := f.alertsOf(r)
	if len(got) != 1 || got[0].Status.State != resource.AlertFiring || got[0].Spec.ComponentID != "" || len(got[0].Status.Deliveries) == 0 {
		t.Fatalf("expiring: %+v; rule %+v", got, f.ruleNow(r).Status)
	}
	certs = []resource.CertificateStatus{fine}
	f.tick(time.Minute)
	if got := f.alertsOf(r); got[0].Status.State == resource.AlertFiring {
		t.Error("still firing once renewed")
	}
	if names := reconcile.CertificatesNeedingAttention([]resource.CertificateStatus{expiring, fine}); !slices.Equal(names, []string{resource.CertificateWildcard}) {
		t.Errorf("CertificatesNeedingAttention = %v", names)
	}
	f.stores.Certificates = nil
	f.e, f.d = reconcile.NewAlertEvaluator(reconcile.AlertEvaluatorOptions{
		Stores: f.stores, Provider: f.provider,
		Installed: func(context.Context) (bool, error) { return true, nil },
		Now:       func() time.Time { return f.now },
	}, reconcile.DeliveryOptions{Notifier: f.notifier, ConsoleURL: func() string { return "http://localhost:8080" }})
	f.tick(0)
	f.tick(time.Minute)
	if c := f.evaluating(r); c == nil || c.Reason != resource.ReasonConditionRefused {
		t.Errorf("without certificates: %+v", c)
	}
}
