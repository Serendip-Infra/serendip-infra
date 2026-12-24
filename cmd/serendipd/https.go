package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"net/http"
	"os"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/httpscheck"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
)

// addressNameZone is the wildcard DNS service the address names are in
// (spec 034 plan decision 4; RP-308: it's public DNS).
const addressNameZone = "sslip.io"

// acmeDirectories are the ACME directories the form offers: Let's
// Encrypt's production first (the default), and its staging, which
// a person tries first (plan decision 2). Any https directory is taken.
var acmeDirectories = []api.ACMEDirectoryOption{
	{Name: "Let's Encrypt", URL: "https://acme-v02.api.letsencrypt.org/directory"},
	{Name: "Let's Encrypt (staging)", URL: "https://acme-staging-v02.api.letsencrypt.org/directory", Staging: true},
}

// httpsWiring is the HTTPS setting's parts (spec 034): the settings
// service the API and the HTTPS reconciler share (it holds what setup
// stages), and the API's options.
type httpsWiring struct {
	settings *reconcile.HTTPSSettings
	options  api.HTTPSOptions
}

// wireHTTPS builds the HTTPS parts. certs is the Certificates provider,
// nil without a cluster: then a change that writes a secret answers 503,
// and the check can't try DNS credentials. caFile is
// SERENDIP_ACME_CA_FILE, a test-only CA the check's directory fetch trusts
// too.
func wireHTTPS(db *sql.DB, certs *certmanager.Provider, caFile string) (httpsWiring, error) {
	o := reconcile.HTTPSSettingsOptions{Store: sqlite.NewHTTPS(db)}
	opts := api.HTTPSOptions{AddressNameZone: addressNameZone, ACMEDirectories: acmeDirectories,
		Checker: httpscheck.Checker{Resolver: httpscheck.SystemResolver{}}}
	if certs != nil {
		o.Material, o.DNS = certs, certs
		opts.Checker.DNS = certs
		opts.CA = certs.CACertificate
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	var clientOpts []httpscheck.ClientOption
	if caFile != "" {
		// The test bed's CA is reached through a port-forward on this
		// machine (test only).
		clientOpts = append(clientOpts, httpscheck.AllowLoopback())
		caPEM, err := os.ReadFile(caFile)
		if err != nil {
			return httpsWiring{}, fmt.Errorf("SERENDIP_ACME_CA_FILE: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return httpsWiring{}, fmt.Errorf("SERENDIP_ACME_CA_FILE=%q: no PEM certificate in it", caFile)
		}
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		transport.TLSClientConfig.RootCAs = pool
	}
	opts.Checker.HTTP = httpscheck.NewHTTPClient(transport, clientOpts...)
	w := httpsWiring{settings: reconcile.NewHTTPSSettings(o)}
	opts.Settings = w.settings
	w.options = opts
	return w, nil
}

// registerHTTPS registers the HTTPS reconciler (spec 034 T009) with the
// engine: one setting, one ref. A change through the API or setup wakes
// it, and so does the engine's start. Before the engine runs. The
// console's TLS listener, apps and identity join as T010 to T013 build
// them; until then a setting that turns HTTPS on stops at the first step
// that can't serve it (NotSupported).
func registerHTTPS(engine *reconcile.Engine, db *sql.DB, settings *reconcile.HTTPSSettings, kube *kubeWiring,
	nodes store.Store[resource.NodeSpec, resource.NodeStatus]) {
	r := reconcile.NewHTTPSReconciler(reconcile.HTTPSReconcilerOptions{
		Store:        sqlite.NewHTTPS(db),
		Settings:     settings,
		Certificates: kube.certificates,
		Material:     kube.certificates,
		Gateway:      kube.gatewayHTTPS,
		Nodes:        joinedNodes(nodes),
		Reensure:     kube.plan.reensureEvery,
	})
	engine.Register(resource.KindHTTPS, r, func(context.Context) ([]graph.ResourceRef, error) {
		return []graph.ResourceRef{reconcile.HTTPSRef}, nil
	})
	settings.OnChange(func() { engine.Enqueue(reconcile.HTTPSRef) })
	// Queued until the engine runs: its first pass comes as it starts,
	// not a resync later (setup's confirm stored the choice before).
	engine.Enqueue(reconcile.HTTPSRef)
}

// joinedNodes counts the Nodes in the cluster: joined, or joined and
// draining. Nil without a Node store.
func joinedNodes(nodes store.Store[resource.NodeSpec, resource.NodeStatus]) func(context.Context) (int, error) {
	if nodes == nil {
		return nil
	}
	return func(ctx context.Context) (int, error) {
		list, err := nodes.List(ctx, store.ListOptions{})
		if err != nil {
			return 0, err
		}
		n := 0
		for _, node := range list {
			if p := node.Status.Phase; p == resource.NodeJoined || p == resource.NodeDraining {
				n++
			}
		}
		return n, nil
	}
}
