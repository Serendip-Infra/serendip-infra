package kgateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// GatewayName names both the shared Gateway and its GatewayParameters.
	GatewayName = "serendip-external"

	// DefaultNodePort is where the gateway is exposed on every node. A
	// NodePort never contends with K3s's Traefik/ServiceLB for 80/443
	// (ADR 0011).
	DefaultNodePort int32 = 30080

	// DefaultTLSNodePort is 443's node port with HTTPS on (plan decision
	// 7): what kind maps the host's 443 to, and what a LoadBalancer
	// Service keeps, so it doesn't move.
	DefaultTLSNodePort int32 = 30443

	// ServiceLoadBalancer and ServiceNodePort are how the gateway's
	// Service is exposed with HTTPS on: through the cluster's load
	// balancer (K3s's ServiceLB holds 80 and 443 on every node, RP-303),
	// or on node ports only (kind, whose cluster maps the host's 80 and
	// 443 to them).
	ServiceLoadBalancer = "LoadBalancer"
	ServiceNodePort     = "NodePort"

	gatewayClassName = "kgateway"
	listenerName     = "http"
	listenerPort     = 80
	httpsListener    = "https"
	consoleListener  = "console"
	tlsPort          = 443

	gatewaysPath   = "/apis/gateway.networking.k8s.io/v1/namespaces/" + Namespace + "/gateways"
	parametersPath = "/apis/gateway.kgateway.dev/v1alpha1/namespaces/" + Namespace + "/gatewayparameters"
)

// Provider implements reconcile.GatewayProvider with one shared kgateway
// Gateway.
type Provider struct {
	client      *kubernetes.Client
	host        string
	nodePort    int32
	proxyLabels map[string]string
	exposure    HTTPSExposure

	// applying (a one-slot semaphore, so a wait honours the caller's
	// context) serializes the applies of EnsureGateway (the foundations
	// loop) and EnsureHTTPS (the HTTPS reconciler), and guards what's
	// below: one reads the shape and applies it while the other can't
	// change it, so an older shape never lands after a newer one.
	applying chan struct{}
	// tls is the shape EnsureHTTPS last asked for, kept even when its
	// apply failed (the caller asked for it after the steps before it
	// were ready, so the foundations loop may apply it too); told says it
	// has been asked since this process started.
	tls  reconcile.GatewayTLS
	told bool
	// cleared says what an HTTPS shape adds was removed since HTTPS last
	// went off, so a re-ensure with HTTPS off doesn't remove it again.
	cleared bool
	// sliceFamily is the console EndpointSlice's address family as last
	// applied by this process; "" is unknown.
	sliceFamily string

	pollInterval time.Duration
	timeout      time.Duration
}

// HTTPSExposure is how the gateway's Service is exposed with HTTPS on
// (plan decision 7). With HTTPS off it's a NodePort for 80 only, as
// before.
type HTTPSExposure struct {
	// ServiceType is ServiceLoadBalancer or ServiceNodePort.
	ServiceType string
	// TLSNodePort is 443's node port; 80's is the provider's node port.
	TLSNodePort int32
}

// WithHTTPSExposure sets how the gateway is exposed with HTTPS on; the
// default is a LoadBalancer with 443 on DefaultTLSNodePort. Before the
// first Ensure call.
func (p *Provider) WithHTTPSExposure(e HTTPSExposure) *Provider {
	if e.ServiceType == "" {
		e.ServiceType = ServiceLoadBalancer
	}
	if e.TLSNodePort == 0 {
		e.TLSNodePort = DefaultTLSNodePort
	}
	p.exposure = e
	return p
}

// NewProvider returns a Provider publishing routes under host, reachable
// on nodePort. proxyLabels are stamped on the gateway's proxy Pods: route
// renderers that lock workloads down with NetworkPolicies admit gateway
// traffic by pod label, and the composition root supplies whichever labels
// the configured renderer requires, so this provider never names it.
func NewProvider(client *kubernetes.Client, host string, nodePort int32, proxyLabels map[string]string) *Provider {
	return &Provider{client: client, host: host, nodePort: nodePort, proxyLabels: proxyLabels,
		exposure:     HTTPSExposure{ServiceType: ServiceLoadBalancer, TLSNodePort: DefaultTLSNodePort},
		applying:     make(chan struct{}, 1),
		pollInterval: 2 * time.Second, timeout: 2 * time.Minute}
}

var _ reconcile.GatewayProvider = (*Provider)(nil)

type servicePort struct {
	Port     int32 `json:"port"`
	NodePort int32 `json:"nodePort"`
}

type parametersSpec struct {
	Kube struct {
		Service struct {
			Type  string        `json:"type"`
			Ports []servicePort `json:"ports"`
		} `json:"service"`
		// ServiceOverlay is merged into the Service kgateway makes
		// (strategic merge): with HTTPS on, the addresses the gateway
		// takes connections on itself (GatewayTLS.Addresses).
		ServiceOverlay *serviceOverlay `json:"serviceOverlay,omitempty"`
	} `json:"kube"`
}

// serviceOverlay sets the Service's external IPs: kube-proxy (or the pod
// network's replacement for it) sends connections to each, on the
// Service's ports, to the gateway's proxy, whatever the cluster's load
// balancer does. On K3s with Cilium and no kube-proxy replacement,
// ServiceLB's host ports don't work, so only the Node's InternalIP (the
// LoadBalancer's address) was reached (spec 034 T019). Deprecated in
// Kubernetes 1.36 (KEP-5707; RP-332).
type serviceOverlay struct {
	Spec struct {
		ExternalIPs []string `json:"externalIPs"`
	} `json:"spec"`
}

type parametersRef struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

type allowedRoutes struct {
	Namespaces struct {
		From string `json:"from"`
	} `json:"namespaces"`
	Kinds []routeKind `json:"kinds,omitempty"`
}

type routeKind struct {
	Kind string `json:"kind"`
}

type listener struct {
	Name          string        `json:"name"`
	Hostname      string        `json:"hostname,omitempty"`
	Protocol      string        `json:"protocol"`
	Port          int32         `json:"port"`
	TLS           *listenerTLS  `json:"tls,omitempty"`
	AllowedRoutes allowedRoutes `json:"allowedRoutes"`
}

type listenerTLS struct {
	Mode            string           `json:"mode"`
	CertificateRefs []certificateRef `json:"certificateRefs,omitempty"`
}

type certificateRef struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
}

// gatewaySpec models only the Gateway fields this provider owns.
type gatewaySpec struct {
	GatewayClassName string `json:"gatewayClassName"`
	Infrastructure   struct {
		Labels        map[string]string `json:"labels,omitempty"`
		ParametersRef parametersRef     `json:"parametersRef"`
	} `json:"infrastructure"`
	Listeners []listener `json:"listeners"`
}

type condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	ObservedGeneration int64  `json:"observedGeneration"`
}

// desiredParameters is the Service's shape: 80 on the node port, and
// with HTTPS on 443 too, exposed as HTTPSExposure says.
func (p *Provider) desiredParameters(tls reconcile.GatewayTLS) parametersSpec {
	var s parametersSpec
	s.Kube.Service.Type = ServiceNodePort
	s.Kube.Service.Ports = []servicePort{{Port: listenerPort, NodePort: p.nodePort}}
	if tls.On() {
		s.Kube.Service.Type = p.exposure.ServiceType
		s.Kube.Service.Ports = append(s.Kube.Service.Ports, servicePort{Port: tlsPort, NodePort: p.exposure.TLSNodePort})
		if len(tls.Addresses) > 0 {
			s.Kube.ServiceOverlay = &serviceOverlay{}
			s.Kube.ServiceOverlay.Spec.ExternalIPs = slices.Clone(tls.Addresses)
		}
	}
	return s
}

// desiredGateway is the Gateway's shape. With HTTPS off: one HTTP
// listener on 80 for every namespace's routes. With HTTPS on (plan
// decision 7): 80 admits routes from the gateway's own namespace only,
// so only the redirect to https attaches (an app's route, which names
// no listener, can't be served in clear); 443 terminates *.D with the
// wildcard key pair for every namespace's routes, and passes D through,
// unopened, to the console's TLSRoute.
func (p *Provider) desiredGateway(tls reconcile.GatewayTLS) gatewaySpec {
	var s gatewaySpec
	s.GatewayClassName = gatewayClassName
	if len(p.proxyLabels) > 0 {
		s.Infrastructure.Labels = p.proxyLabels
	}
	s.Infrastructure.ParametersRef = parametersRef{Group: "gateway.kgateway.dev", Kind: "GatewayParameters", Name: GatewayName}
	l := listener{Name: listenerName, Protocol: "HTTP", Port: listenerPort}
	// Routes live in per-application namespaces, not the gateway's.
	l.AllowedRoutes.Namespaces.From = "All"
	if !tls.On() {
		s.Listeners = []listener{l}
		return s
	}
	l.AllowedRoutes.Namespaces.From = "Same"
	https := listener{Name: httpsListener, Hostname: "*." + tls.Domain, Protocol: "HTTPS", Port: tlsPort,
		TLS: &listenerTLS{Mode: "Terminate", CertificateRefs: []certificateRef{{Kind: "Secret", Name: tls.Wildcard.Name, Namespace: grantNamespace(tls)}}}}
	https.AllowedRoutes.Namespaces.From = "All"
	console := listener{Name: consoleListener, Hostname: tls.Domain, Protocol: "TLS", Port: tlsPort, TLS: &listenerTLS{Mode: "Passthrough"}}
	console.AllowedRoutes.Namespaces.From = "Same"
	console.AllowedRoutes.Kinds = []routeKind{{Kind: "TLSRoute"}}
	s.Listeners = []listener{l, https, console}
	return s
}

// EnsureGateway server-side-applies the GatewayParameters and Gateway,
// then waits, bounded, for the Gateway to be programmed. Safe to call
// repeatedly (cmd's foundations loop does): a deleted or edited object is
// restored, a proxy label no longer configured is removed, and a no-drift
// apply stores nothing.
//
// It applies the HTTPS shape EnsureHTTPS last asked for. Until that has
// been asked since this process started, a Gateway that already serves
// HTTPS (it has the console's listener) is left as it is: the HTTPS
// reconciler's first pass applies it, and the plain shape first would
// take 443 away and send every app's route through a re-render for
// nothing (spec 034 T010).
func (p *Provider) EnsureGateway(ctx context.Context) (reconcile.GatewayEndpoint, bool, string, string, error) {
	ep := reconcile.GatewayEndpoint{Name: GatewayName, Namespace: Namespace, Host: p.host, Port: p.nodePort}

	if err := p.lock(ctx); err != nil {
		return ep, false, "", "", err
	}
	err := p.ensureGatewayLocked(ctx)
	p.unlock()
	if err != nil {
		return ep, false, "", "", err
	}
	ready, reason, message, err := p.waitProgrammed(ctx)
	return ep, ready, reason, message, err
}

// lock takes the apply lock, or gives up with ctx.
func (p *Provider) lock(ctx context.Context) error {
	select {
	case p.applying <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("kgateway: wait for the gateway's other apply: %w", ctx.Err())
	}
}

func (p *Provider) unlock() { <-p.applying }

// ensureGatewayLocked is EnsureGateway's apply, under the lock: a Gateway
// serving HTTPS before this process was told anything is left alone.
func (p *Provider) ensureGatewayLocked(ctx context.Context) error {
	if !p.told {
		serving, err := p.servesHTTPS(ctx)
		if err != nil {
			return err
		}
		if serving {
			return nil
		}
	}
	return p.applyGateway(ctx)
}

// applyGateway applies the GatewayParameters and the Gateway in the
// current shape; the caller holds the lock.
func (p *Provider) applyGateway(ctx context.Context) error {
	if err := applyObject(ctx, p.client, parametersPath, "GatewayParameters", "gateway.kgateway.dev/v1alpha1", p.desiredParameters(p.tls)); err != nil {
		return err
	}
	return applyObject(ctx, p.client, gatewaysPath, "Gateway", "gateway.networking.k8s.io/v1", p.desiredGateway(p.tls))
}

// servesHTTPS says whether the Gateway has the console's listener, which
// only an HTTPS shape has.
func (p *Provider) servesHTTPS(ctx context.Context) (bool, error) {
	gw, err := p.client.Get(ctx, gatewaysPath+"/"+GatewayName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("kgateway: get Gateway %s: %w", GatewayName, err)
	}
	var spec gatewaySpec
	if err := json.Unmarshal(gw.Spec, &spec); err != nil {
		return false, fmt.Errorf("kgateway: decode Gateway %s: %w", GatewayName, err)
	}
	for _, l := range spec.Listeners {
		if l.Name == consoleListener {
			return true, nil
		}
	}
	return false, nil
}

// applyObject server-side-applies GatewayName under collection with spec,
// which carries exactly the fields this provider owns.
func applyObject(ctx context.Context, client *kubernetes.Client, collection, kind, apiVersion string, spec any) error {
	raw, err := json.Marshal(spec)
	if err != nil {
		return fmt.Errorf("kgateway: marshal %s spec: %w", kind, err)
	}
	_, err = client.Apply(ctx, collection+"/"+GatewayName, kubernetes.Object{
		APIVersion: apiVersion, Kind: kind,
		Metadata: kubernetes.ObjectMeta{Name: GatewayName, Namespace: Namespace},
		Spec:     raw,
	}, kubernetes.FieldManager)
	if err != nil {
		return fmt.Errorf("kgateway: apply %s %s: %w", kind, GatewayName, err)
	}
	return nil
}

// waitProgrammed polls the Gateway until its Programmed condition is True
// for the current generation, or the timeout passes. A timeout is reported
// as not-ready with the last upstream reason, not as an error.
func (p *Provider) waitProgrammed(ctx context.Context) (bool, string, string, error) {
	deadline := time.Now().Add(p.timeout)
	reason, message := "NotProgrammed", "gateway has not reported a Programmed condition yet"
	for {
		gw, err := p.client.Get(ctx, gatewaysPath+"/"+GatewayName)
		if err != nil {
			return false, "", "", fmt.Errorf("kgateway: get Gateway %s: %w", GatewayName, err)
		}
		var st struct {
			Conditions []condition `json:"conditions"`
		}
		if len(gw.Status) > 0 {
			if err := json.Unmarshal(gw.Status, &st); err != nil {
				return false, "", "", fmt.Errorf("kgateway: decode Gateway %s status: %w", GatewayName, err)
			}
		}
		for _, c := range st.Conditions {
			// kgateway 2.4.6 reports each condition's observed generation
			// (VERSIONS.md): one without it isn't known to be current.
			if c.Type != "Programmed" || c.ObservedGeneration < gw.Metadata.Generation {
				continue
			}
			if c.Status == "True" {
				return true, "", "", nil
			}
			reason, message = c.Reason, c.Message
		}
		if time.Now().After(deadline) {
			return false, reason, message, nil
		}
		select {
		case <-ctx.Done():
			return false, "", "", ctx.Err()
		case <-time.After(p.pollInterval):
		}
	}
}
