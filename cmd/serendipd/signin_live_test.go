package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestSignInLinks_Live sets and clears the privacy and terms links and looks
// at a throwaway ThunderID's sign-in page in a real browser (spec 040
// criterion 16). It needs node and Chrome. SERENDIP_SHOTS is a directory for
// pictures.
//
//	SERENDIP_SIGNIN_LIVE=1 SERENDIP_KUBECONFIG=... go test ./cmd/serendipd -run TestSignInLinks_Live -v
func TestSignInLinks_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_SIGNIN_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_SIGNIN_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	must("kubeconfig", err)
	client, err := kubernetes.NewClient(cfg)
	must("client", err)
	d, err := thunderid.NewDeployer(client, kubeconfig)
	must("deployer", err)
	issuer, err := d.InstalledIssuer(ctx)
	must("issuer", err)
	db, _ := openStore(t)
	https := thunderid.NewHTTPS(d, thunderid.HTTPSOptions{})
	setup := newIdentitySetup(db, https.EnsureSetup)
	setup.keep(ctx, issuer)
	_, err = https.EnsureDesign(ctx, issuer)
	must("the page's look", err)

	// The page, on this machine: the cluster's own address may be another's.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must("listen", err)
	port := ln.Addr().(*net.TCPAddr).Port
	private, err := thunderid.NewConsole(ctx, d, port, recordIdentitySetup(db))
	must("tunnel", err)
	srv := &http.Server{Handler: private, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()
	base, err := url.Parse(private.URL())
	must("tunnel", err)
	base.Path = "/oauth2/authorize"
	base.RawQuery = url.Values{"response_type": {"code"}, "client_id": {thunderid.ClientID}, "redirect_uri": {thunderid.LoopbackRedirectURI}, "scope": {"openid"},
		"state": {"x"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "code_challenge_method": {"S256"}}.Encode()

	settings := sqlite.NewStore[resource.SignInSettingsSpec, resource.SignInSettingsStatus](db, resource.KindSignInSettings)
	r := reconcile.NewSignInSettingsReconciler(settings, newSignInPage(db, setup, func() string { return issuer }, https.EnsureSignInLinks))
	s, err := settings.Create(ctx, resource.SignInSettings{Metadata: resource.Metadata{Name: "signin", Kind: resource.KindSignInSettings}})
	must("settings", err)
	// Whatever happens, the page is left without them.
	defer https.EnsureSignInLinks(context.WithoutCancel(ctx), issuer, resource.SignInSettingsSpec{}, recordIdentitySetup(db))

	const privacy, terms = "https://example.com/privacy?lang=en&for='staff'#top", "https://example.com/terms"
	type link struct{ Text, Href, Target, Rel string }
	for _, step := range []struct {
		name string
		spec resource.SignInSettingsSpec
		want []link
	}{
		{"both", resource.SignInSettingsSpec{PrivacyURL: privacy, TermsURL: terms},
			[]link{{"Privacy", "https://example.com/privacy?lang=en&for=%27staff%27#top", "_blank", "noopener noreferrer"}, {"Terms", terms, "_blank", "noopener noreferrer"}}},
		{"terms", resource.SignInSettingsSpec{TermsURL: terms}, []link{{"Terms", terms, "_blank", "noopener noreferrer"}}},
		{"none", resource.SignInSettingsSpec{}, []link{}},
	} {
		s.Spec = step.spec
		s, err = settings.Update(ctx, s)
		must("set "+step.name, err)
		must("reconcile "+step.name, r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindSignInSettings, ID: s.Metadata.ID}))
		s, err = settings.Get(ctx, s.Metadata.ID)
		must("read "+step.name, err)
		if c := s.Status.Conditions; len(c) != 1 || c[0].Status != resource.ConditionTrue {
			t.Fatalf("%s: %+v", step.name, s.Status)
		}
		// The hourly look agrees with it, and so writes nothing.
		must("the keeper", https.EnsureSetup(ctx, issuer, thunderid.SetupWanted{Links: step.spec}, func(_ context.Context, what string, _ bool) error {
			if what != thunderid.SetupConsoleAddress { // this test's own tunnel
				t.Errorf("%s: the keeper changes %s", step.name, what)
			}
			return nil
		}))
		out, err := exec.CommandContext(ctx, "node", "../../specs/040-people-and-sign-in/testdata/t013/links.mjs", base.String(), os.Getenv("SERENDIP_SHOTS"), step.name).Output()
		if err != nil {
			t.Fatalf("%s: the browser: %v\n%s", step.name, err, out)
		}
		var got []link
		must("the browser's answer", json.Unmarshal(out, &got))
		if !slices.Equal(got, step.want) {
			t.Errorf("%s: the page has %+v, want %+v", step.name, got, step.want)
		} else {
			t.Logf("ok: %s: %+v", step.name, got)
		}
	}
}
