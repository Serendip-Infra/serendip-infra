package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/httpscheck"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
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
// too. plain is SERENDIP_ADDR: a change that turns HTTPS on is refused
// while it isn't loopback (plan decision 11).
func wireHTTPS(db *sql.DB, certs *certmanager.Provider, caFile, plain string) (httpsWiring, error) {
	o := reconcile.HTTPSSettingsOptions{Store: sqlite.NewHTTPS(db), CanServe: plainListenerLoopback(plain)}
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

// plainListenerLoopback answers why HTTPS can't be on while the plain
// listener (SERENDIP_ADDR, addr) reaches other machines.
func plainListenerLoopback(addr string) func() error {
	return func() error {
		if !loopbackAddr(addr) {
			return errors.New(plainNotLoopback(addr))
		}
		return nil
	}
}

// registerHTTPS registers the HTTPS reconciler (spec 034 T009) with the
// engine: one setting, one ref. A change through the API or setup wakes
// it, and so does the engine's start. Before the engine runs. The
// console's TLS listener (T011), the gateway and apps (T010), identity
// (T012) and the agent channel's certificate (T013, agentChannel: the
// name it carries, "" with the channel off) are wired.
func registerHTTPS(engine *reconcile.Engine, db *sql.DB, settings *reconcile.HTTPSSettings, kube *kubeWiring,
	nodes store.Store[resource.NodeSpec, resource.NodeStatus], console reconcile.ConsoleTLS, agentChannel string) {
	r := reconcile.NewHTTPSReconciler(reconcile.HTTPSReconcilerOptions{
		Store:            sqlite.NewHTTPS(db),
		Settings:         settings,
		Certificates:     kube.certificates,
		Material:         kube.certificates,
		Console:          console,
		Gateway:          kube.gatewayHTTPS,
		ConsoleBackend:   kube.consoleBackend,
		GatewayAddresses: kube.gatewayAddresses,
		Apps:             kube.apps,
		Identity:         kube.identityHTTPS,
		AgentChannel:     agentChannel,
		Nodes:            joinedNodes(nodes),
		Reensure:         kube.plan.reensureEvery,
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

// defaultTLSAddr is where serendipd's console listens over TLS (plan
// decision 11): every interface, since the gateway's proxy reaches it
// from the cluster.
const defaultTLSAddr = ":8443"

// consoleTLSPort is the port of SERENDIP_TLS_ADDR (default :8443), the
// console's TLS listener that the gateway passes D through to.
func consoleTLSPort(raw string) (int32, error) {
	if raw == "" {
		raw = defaultTLSAddr
	}
	_, port, err := net.SplitHostPort(raw)
	if err != nil {
		return 0, fmt.Errorf("SERENDIP_TLS_ADDR=%q: want host:port, such as :8443: %w", raw, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("SERENDIP_TLS_ADDR=%q: %q isn't a port", raw, port)
	}
	return int32(n), nil
}

// gatewayExposure reads how the gateway is exposed with HTTPS on (plan
// decision 7): SERENDIP_GATEWAY_SERVICE, LoadBalancer (the default: K3s's
// ServiceLB holds 80 and 443 on every node) or NodePort (kind, which maps
// the host's ports to node ports), and SERENDIP_GATEWAY_TLS_NODE_PORT,
// 443's node port (default 30443), which must differ from 80's.
func gatewayExposure(service, tlsNodePort string, nodePort int32) (kgateway.HTTPSExposure, error) {
	e := kgateway.HTTPSExposure{ServiceType: kgateway.ServiceLoadBalancer, TLSNodePort: kgateway.DefaultTLSNodePort}
	switch {
	case service == "":
	case strings.EqualFold(service, kgateway.ServiceLoadBalancer):
	case strings.EqualFold(service, kgateway.ServiceNodePort):
		e.ServiceType = kgateway.ServiceNodePort
	default:
		return e, fmt.Errorf("SERENDIP_GATEWAY_SERVICE=%q: want %s or %s", service, kgateway.ServiceLoadBalancer, kgateway.ServiceNodePort)
	}
	if tlsNodePort != "" {
		n, err := strconv.Atoi(tlsNodePort)
		if err != nil || n < 30000 || n > 32767 {
			return e, fmt.Errorf("SERENDIP_GATEWAY_TLS_NODE_PORT=%q: must be a port in the NodePort range 30000-32767", tlsNodePort)
		}
		e.TLSNodePort = int32(n)
	}
	if e.TLSNodePort == nodePort {
		return e, fmt.Errorf("SERENDIP_GATEWAY_TLS_NODE_PORT and SERENDIP_GATEWAY_NODE_PORT are both %d: 80 and 443 need their own node ports", nodePort)
	}
	return e, nil
}

// consoleBackend finds where the gateway reaches the console's TLS
// listener on port (plan decision 7): override
// (SERENDIP_CONSOLE_BACKEND_ADDR, an IP address) if set, or else the
// address of the cluster Node serendipd runs on, the one whose address is
// one of this machine's. Asked on each pass that applies, so a Node that
// joins or changes address is seen. On kind serendipd runs outside the
// cluster, so there it's set (Docker Desktop's host address,
// 192.168.65.254).
func consoleBackend(nodes func(context.Context) ([]reconcile.ClusterNode, error), local func() ([]netip.Addr, error),
	override string, port int32) (func(context.Context) (reconcile.ConsoleBackend, error), error) {
	if override != "" {
		a, err := netip.ParseAddr(override)
		if err != nil {
			return nil, fmt.Errorf("SERENDIP_CONSOLE_BACKEND_ADDR=%q: want an IP address: %w", override, err)
		}
		b := reconcile.ConsoleBackend{Address: a.Unmap().String(), Port: port}
		return func(context.Context) (reconcile.ConsoleBackend, error) { return b, nil }, nil
	}
	return func(ctx context.Context) (reconcile.ConsoleBackend, error) {
		mine, err := local()
		if err != nil {
			return reconcile.ConsoleBackend{}, fmt.Errorf("read this machine's addresses: %w", err)
		}
		list, err := nodes(ctx)
		if err != nil {
			return reconcile.ConsoleBackend{}, fmt.Errorf("read the cluster's Nodes: %w", err)
		}
		for _, n := range list {
			// The Compute provider lists a Node's InternalIP addresses
			// before its ExternalIP ones: what the cluster's own traffic
			// uses comes first.
			for _, s := range n.Addresses {
				a, err := netip.ParseAddr(s)
				if err == nil && slices.Contains(mine, a.Unmap()) {
					return reconcile.ConsoleBackend{Address: a.Unmap().String(), Port: port}, nil
				}
			}
		}
		return reconcile.ConsoleBackend{}, errors.New("no cluster Node has one of this machine's addresses (serendipd runs outside the cluster, as on kind): " +
			"set SERENDIP_CONSOLE_BACKEND_ADDR to the address the cluster reaches this machine at")
	}, nil
}

// gatewayAddresses answers which of this machine's addresses domain's
// records name (reconcile.RecordAddresses), for the gateway's Service
// (spec 034 T019): serendipd runs on the primary Node, so they're the
// Node's. Nil when serendipd runs outside the cluster (override, which is
// SERENDIP_CONSOLE_BACKEND_ADDR, is set: kind's node is a container, so
// this machine's addresses aren't its).
func gatewayAddresses(override string, local func() ([]netip.Addr, error),
	lookup func(context.Context, string) ([]netip.Addr, error)) func(context.Context, string) ([]string, error) {
	if override != "" {
		return nil
	}
	return func(ctx context.Context, domain string) ([]string, error) {
		mine, err := local()
		if err != nil {
			return nil, fmt.Errorf("read this machine's addresses: %w", err)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return reconcile.RecordAddresses(ctx, lookup, mine, domain)
	}
}

// systemLookup resolves host through this machine's resolver.
func systemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// localAddresses are this machine's interfaces' addresses.
func localAddresses() ([]netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out, nil
}
