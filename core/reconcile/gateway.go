package reconcile

import "context"

// GatewayEndpoint identifies the platform's shared external gateway: what
// routes attach to, and where clients reach it. Produced by a
// GatewayProvider and handed (by the composition root) to whichever
// provider renders routes, so the two capabilities never import each
// other.
type GatewayEndpoint struct {
	// Name and Namespace identify the gateway object routes attach to.
	Name      string
	Namespace string
	// Host is the base host external routes are published under.
	Host string
	// Port is the port clients connect to.
	Port int32
}

// GatewayTLS is the gateway's HTTPS shape (spec 034 plan decision 7). The
// zero value is HTTPS off: plain HTTP on the gateway's node port only.
type GatewayTLS struct {
	// Domain is the platform domain D. With it the gateway listens on 443
	// for *.D (terminated with Wildcard's key pair) and for D (passed
	// through to Console), and on 80 for a redirect to https only; apps'
	// routes can't attach to 80.
	Domain string
	// Wildcard is where the key pair for *.D is.
	Wildcard SecretRef
	// Console is where connections for D are passed through to, unopened:
	// the console's own TLS listener, which holds D's key.
	Console ConsoleBackend
	// Addresses are the primary Node's addresses that D's records name
	// (RecordAddresses), as IP address strings, sorted. The gateway takes
	// connections for 80 and 443 on each of them itself, whatever the
	// cluster's load balancer does: a load balancer that relies on host
	// ports the pod network doesn't serve reaches the Node's own cluster
	// address only, so a record naming another of its addresses (a VPN's)
	// reached nothing (spec 034 T019, RP-332). Empty adds none.
	Addresses []string
}

// On says whether g turns HTTPS on.
func (g GatewayTLS) On() bool { return g.Domain != "" }

// ConsoleBackend is the console's TLS listener as the gateway reaches it.
type ConsoleBackend struct {
	// Address is an IP address of the machine serendipd runs on, as the
	// gateway reaches it.
	Address string
	Port    int32
}

// GatewayProvider is the Gateway capability's interface: one shared
// external entry point into the cluster.
type GatewayProvider interface {
	// EnsureGateway makes the shared external gateway exist and reports
	// whether it is ready to accept routes. reason/message explain a
	// not-ready result.
	EnsureGateway(ctx context.Context) (ep GatewayEndpoint, ready bool, reason, message string, err error)
	// EnsureHTTPS makes the gateway's listeners and Serendip's own routes
	// match tls, and reports whether they're programmed. The provider
	// keeps tls, so a later EnsureGateway doesn't undo it. The zero
	// GatewayTLS removes what an earlier call made.
	EnsureHTTPS(ctx context.Context, tls GatewayTLS) (ready bool, reason, message string, err error)
}
