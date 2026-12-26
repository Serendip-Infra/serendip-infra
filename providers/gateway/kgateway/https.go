package kgateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// What the HTTPS shape adds beside the Gateway (spec 034 plan decision 7),
// all in the gateway's namespace except the ReferenceGrant, which sits
// with the wildcard key pair.
const (
	// redirectName is the HTTPRoute on port 80 that sends D and *.D to
	// https.
	redirectName = "serendip-https-redirect"
	// consoleName names the console's TLSRoute, and the Service without a
	// selector and the EndpointSlice it routes to: serendipd's TLS
	// listener, outside the cluster.
	consoleName = "serendip-console"
	// grantName is the ReferenceGrant that lets the Gateway read the
	// wildcard key pair in its namespace; grantLabel marks it, so one
	// left in another namespace is found.
	grantName  = "serendip-external-certificates"
	grantLabel = "gateway.serendip.dev/grant"

	httpRoutesPath = "/apis/gateway.networking.k8s.io/v1/namespaces/" + Namespace + "/httproutes"
	tlsRoutesPath  = "/apis/gateway.networking.k8s.io/v1/namespaces/" + Namespace + "/tlsroutes"
	servicesPath   = "/api/v1/namespaces/" + Namespace + "/services"
	slicesPath     = "/apis/discovery.k8s.io/v1/namespaces/" + Namespace + "/endpointslices"
	grantsPath     = "/apis/gateway.networking.k8s.io/v1/referencegrants"

	// ReasonInvalidHTTPS is EnsureHTTPS's answer to a shape it can't
	// apply.
	ReasonInvalidHTTPS = "InvalidHTTPS"
	// ReasonNotProgrammed is EnsureHTTPS's answer while the gateway or a
	// route hasn't reported the current shape yet.
	ReasonNotProgrammed = "NotProgrammed"
	// ReasonAddressNotAssigned is its answer while the LoadBalancer
	// Service has no address (Gateway API's reason for the same).
	ReasonAddressNotAssigned = "AddressNotAssigned"
)

func grantsIn(namespace string) string {
	return "/apis/gateway.networking.k8s.io/v1/namespaces/" + url.PathEscape(namespace) + "/referencegrants"
}

// grantNamespace is the wildcard key pair's namespace as the listener's
// certificateRef names it: empty when it's the gateway's own, which needs
// no grant.
func grantNamespace(tls reconcile.GatewayTLS) string {
	if tls.Wildcard.Namespace == Namespace {
		return ""
	}
	return tls.Wildcard.Namespace
}

// EnsureHTTPS makes the gateway's listeners and Serendip's own routes match
// tls (plan decision 7), keeps tls for EnsureGateway, and reports whether
// the gateway and the routes have taken it. It doesn't wait: a shape not
// reported yet is not ready, and the caller asks again. The zero tls
// goes back to plain HTTP on 80 and removes what an earlier call made.
func (p *Provider) EnsureHTTPS(ctx context.Context, tls reconcile.GatewayTLS) (bool, string, string, error) {
	if tls.On() {
		if msg := invalidHTTPS(tls); msg != "" {
			return false, ReasonInvalidHTTPS, msg, nil
		}
	}
	if err := p.lock(ctx); err != nil {
		return false, "", "", err
	}
	err := p.ensureHTTPSLocked(ctx, tls)
	p.unlock()
	if err != nil {
		return false, "", "", err
	}
	return p.httpsReady(ctx, tls)
}

// ensureHTTPSLocked applies tls; the caller holds the lock.
func (p *Provider) ensureHTTPSLocked(ctx context.Context, tls reconcile.GatewayTLS) error {
	p.tls, p.told = tls, true
	if !tls.On() {
		// The listeners go first, so nothing is routed to what's removed;
		// what's removed stays removed, so a re-ensure doesn't ask again.
		if err := p.applyGateway(ctx); err != nil {
			return err
		}
		if p.cleared {
			return nil
		}
		if err := p.removeHTTPS(ctx); err != nil {
			return err
		}
		p.cleared = true
		return nil
	}
	p.cleared = false
	// What the listeners and routes refer to comes before them. The
	// redirect can attach to 80 before 80 closes to apps: their routes
	// name a host, which wins over one that names D's.
	if err := p.ensureGrant(ctx, tls); err != nil {
		return err
	}
	if err := p.applyConsole(ctx, tls); err != nil {
		return err
	}
	if err := p.applyRedirect(ctx, tls); err != nil {
		return err
	}
	return p.applyGateway(ctx)
}

// invalidHTTPS says what's wrong with an HTTPS shape, or "".
func invalidHTTPS(tls reconcile.GatewayTLS) string {
	switch {
	case tls.Wildcard.Name == "":
		return "no key pair for *." + tls.Domain
	case tls.Console.Port <= 0 || tls.Console.Port > 65535:
		return fmt.Sprintf("the console's port %d isn't a port", tls.Console.Port)
	}
	if _, err := netip.ParseAddr(tls.Console.Address); err != nil {
		return fmt.Sprintf("the console's address %q isn't an IP address", tls.Console.Address)
	}
	for _, a := range tls.Addresses {
		if ip, err := netip.ParseAddr(a); err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
			return fmt.Sprintf("the gateway's address %q isn't one it can take connections on", a)
		}
	}
	return ""
}

type referenceGrantSpec struct {
	From []grantFrom `json:"from"`
	To   []grantTo   `json:"to"`
}

type grantFrom struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
}

// grantTo's Group is required and "" for the core group.
type grantTo struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

// ensureGrant lets the Gateway read the wildcard key pair where it is,
// and removes a grant this provider left anywhere else.
func (p *Provider) ensureGrant(ctx context.Context, tls reconcile.GatewayTLS) error {
	ns := grantNamespace(tls)
	if ns != "" {
		raw, err := json.Marshal(referenceGrantSpec{
			From: []grantFrom{{Group: "gateway.networking.k8s.io", Kind: "Gateway", Namespace: Namespace}},
			To:   []grantTo{{Group: "", Kind: "Secret", Name: tls.Wildcard.Name}},
		})
		if err != nil {
			return fmt.Errorf("kgateway: marshal ReferenceGrant: %w", err)
		}
		_, err = p.client.Apply(ctx, grantsIn(ns)+"/"+grantName, kubernetes.Object{
			APIVersion: "gateway.networking.k8s.io/v1", Kind: "ReferenceGrant",
			Metadata: kubernetes.ObjectMeta{Name: grantName, Namespace: ns, Labels: map[string]string{grantLabel: GatewayName}},
			Spec:     raw,
		}, kubernetes.FieldManager)
		if err != nil {
			return fmt.Errorf("kgateway: apply ReferenceGrant %s/%s: %w", ns, grantName, err)
		}
	}
	return p.removeGrants(ctx, ns)
}

// removeGrants removes this provider's grants in every namespace but
// keep's.
func (p *Provider) removeGrants(ctx context.Context, keep string) error {
	grants, err := p.client.List(ctx, grantsPath+"?labelSelector="+url.QueryEscape(grantLabel+"="+GatewayName))
	if err != nil {
		return fmt.Errorf("kgateway: list ReferenceGrants: %w", err)
	}
	for _, g := range grants {
		if g.Metadata.Namespace == keep && g.Metadata.Name == grantName {
			continue
		}
		if err := deleteObject(ctx, p.client, grantsIn(g.Metadata.Namespace)+"/"+g.Metadata.Name); err != nil {
			return err
		}
	}
	return nil
}

type servicePortSpec struct {
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Port       int32  `json:"port"`
	TargetPort int32  `json:"targetPort"`
}

// endpointSlice is applied whole: its fields are top-level.
type endpointSlice struct {
	APIVersion  string                `json:"apiVersion"`
	Kind        string                `json:"kind"`
	Metadata    kubernetes.ObjectMeta `json:"metadata"`
	AddressType string                `json:"addressType"`
	Ports       []slicePort           `json:"ports"`
	Endpoints   []sliceEndpoint       `json:"endpoints"`
}

type slicePort struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Port     int32  `json:"port"`
}

type sliceEndpoint struct {
	Addresses []string `json:"addresses"`
}

type parentRef struct {
	Name        string `json:"name"`
	SectionName string `json:"sectionName"`
}

type backendRef struct {
	Name string `json:"name"`
	Port int32  `json:"port"`
}

type tlsRouteSpec struct {
	ParentRefs []parentRef `json:"parentRefs"`
	Hostnames  []string    `json:"hostnames"`
	Rules      []struct {
		BackendRefs []backendRef `json:"backendRefs"`
	} `json:"rules"`
}

// applyConsole points D's passthrough at serendipd's TLS listener: a
// Service without a selector, its EndpointSlice with the console's
// address, and the TLSRoute on the console listener.
func (p *Provider) applyConsole(ctx context.Context, tls reconcile.GatewayTLS) error {
	port := tls.Console.Port
	svc, err := json.Marshal(map[string]any{"ports": []servicePortSpec{{Name: "tls", Protocol: "TCP", Port: port, TargetPort: port}}})
	if err != nil {
		return fmt.Errorf("kgateway: marshal Service: %w", err)
	}
	if _, err := p.client.Apply(ctx, servicesPath+"/"+consoleName, kubernetes.Object{
		APIVersion: "v1", Kind: "Service",
		Metadata: kubernetes.ObjectMeta{Name: consoleName, Namespace: Namespace},
		Spec:     svc,
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("kgateway: apply Service %s: %w", consoleName, err)
	}

	addr := netip.MustParseAddr(tls.Console.Address) // invalidHTTPS checked it
	family := "IPv4"
	if addr.Is6() && !addr.Is4In6() {
		family = "IPv6"
	}
	if err := p.replaceSlice(ctx, family); err != nil {
		return err
	}
	if err := p.client.ApplyRaw(ctx, slicesPath+"/"+consoleName, endpointSlice{
		APIVersion: "discovery.k8s.io/v1", Kind: "EndpointSlice",
		Metadata: kubernetes.ObjectMeta{Name: consoleName, Namespace: Namespace, Labels: map[string]string{
			"kubernetes.io/service-name": consoleName,
			// Not the cluster's EndpointSlice controller's: a Service
			// without a selector has none.
			"endpointslice.kubernetes.io/managed-by": "serendip",
		}},
		AddressType: family,
		Ports:       []slicePort{{Name: "tls", Protocol: "TCP", Port: port}},
		Endpoints:   []sliceEndpoint{{Addresses: []string{addr.Unmap().String()}}},
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("kgateway: apply EndpointSlice %s: %w", consoleName, err)
	}
	p.sliceFamily = family

	route := tlsRouteSpec{ParentRefs: []parentRef{{Name: GatewayName, SectionName: consoleListener}}, Hostnames: []string{tls.Domain}}
	route.Rules = append(route.Rules, struct {
		BackendRefs []backendRef `json:"backendRefs"`
	}{BackendRefs: []backendRef{{Name: consoleName, Port: port}}})
	raw, err := json.Marshal(route)
	if err != nil {
		return fmt.Errorf("kgateway: marshal TLSRoute: %w", err)
	}
	if _, err := p.client.Apply(ctx, tlsRoutesPath+"/"+consoleName, kubernetes.Object{
		APIVersion: "gateway.networking.k8s.io/v1", Kind: "TLSRoute",
		Metadata: kubernetes.ObjectMeta{Name: consoleName, Namespace: Namespace},
		Spec:     raw,
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("kgateway: apply TLSRoute %s: %w", consoleName, err)
	}
	return nil
}

// replaceSlice removes the console's EndpointSlice when it holds the
// other address family: an EndpointSlice's addressType can't change, so
// an apply over it would be refused on every pass. Read once a process,
// and when the family changes.
func (p *Provider) replaceSlice(ctx context.Context, family string) error {
	if p.sliceFamily == family {
		return nil
	}
	raw, err := p.client.GetRaw(ctx, slicesPath+"/"+consoleName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("kgateway: get EndpointSlice %s: %w", consoleName, err)
	}
	var have struct {
		AddressType string `json:"addressType"`
	}
	if err := json.Unmarshal(raw, &have); err != nil {
		return fmt.Errorf("kgateway: decode EndpointSlice %s: %w", consoleName, err)
	}
	if have.AddressType == family {
		return nil
	}
	return deleteObject(ctx, p.client, slicesPath+"/"+consoleName)
}

type redirectSpec struct {
	ParentRefs []parentRef `json:"parentRefs"`
	Hostnames  []string    `json:"hostnames"`
	Rules      []struct {
		Filters []redirectFilter `json:"filters"`
	} `json:"rules"`
}

type redirectFilter struct {
	Type            string `json:"type"`
	RequestRedirect struct {
		Scheme     string `json:"scheme"`
		StatusCode int    `json:"statusCode"`
	} `json:"requestRedirect"`
}

// applyRedirect makes port 80 answer D and *.D with a permanent
// redirect to the same URL over https.
func (p *Provider) applyRedirect(ctx context.Context, tls reconcile.GatewayTLS) error {
	f := redirectFilter{Type: "RequestRedirect"}
	f.RequestRedirect.Scheme, f.RequestRedirect.StatusCode = "https", 301
	spec := redirectSpec{ParentRefs: []parentRef{{Name: GatewayName, SectionName: listenerName}}, Hostnames: []string{tls.Domain, "*." + tls.Domain}}
	spec.Rules = append(spec.Rules, struct {
		Filters []redirectFilter `json:"filters"`
	}{Filters: []redirectFilter{f}})
	raw, err := json.Marshal(spec)
	if err != nil {
		return fmt.Errorf("kgateway: marshal HTTPRoute: %w", err)
	}
	if _, err := p.client.Apply(ctx, httpRoutesPath+"/"+redirectName, kubernetes.Object{
		APIVersion: "gateway.networking.k8s.io/v1", Kind: "HTTPRoute",
		Metadata: kubernetes.ObjectMeta{Name: redirectName, Namespace: Namespace},
		Spec:     raw,
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("kgateway: apply HTTPRoute %s: %w", redirectName, err)
	}
	return nil
}

// removeHTTPS removes what the HTTPS shape added; what's gone already is
// fine. The grants are found by label across namespaces, so the
// provider's identity lists ReferenceGrants cluster-wide.
func (p *Provider) removeHTTPS(ctx context.Context) error {
	for _, path := range []string{
		httpRoutesPath + "/" + redirectName,
		tlsRoutesPath + "/" + consoleName,
		slicesPath + "/" + consoleName,
		servicesPath + "/" + consoleName,
	} {
		if err := deleteObject(ctx, p.client, path); err != nil {
			return err
		}
	}
	p.sliceFamily = ""
	return p.removeGrants(ctx, "")
}

func deleteObject(ctx context.Context, client *kubernetes.Client, path string) error {
	if err := client.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("kgateway: delete %s: %w", path, err)
	}
	return nil
}

type listenerStatus struct {
	Name       string      `json:"name"`
	Conditions []condition `json:"conditions"`
}

type routeParent struct {
	ParentRef struct {
		Name        string `json:"name"`
		Namespace   string `json:"namespace"`
		SectionName string `json:"sectionName"`
	} `json:"parentRef"`
	Conditions []condition `json:"conditions"`
}

// current finds condition typ reported for generation gen or later. A
// condition without an observed generation isn't known to be about this
// shape (kgateway 2.4.6 sets it on each, VERSIONS.md).
func current(conds []condition, typ string, gen int64) *condition {
	for i := range conds {
		c := &conds[i]
		if c.Type == typ && c.ObservedGeneration >= gen {
			return c
		}
	}
	return nil
}

// httpsReady reads, without waiting, whether the Gateway is programmed
// with tls's listeners, each accepted, its references resolved and in no
// conflict, and with HTTPS on whether the console's route and the
// redirect are accepted on their listeners.
func (p *Provider) httpsReady(ctx context.Context, tls reconcile.GatewayTLS) (bool, string, string, error) {
	gw, err := p.client.Get(ctx, gatewaysPath+"/"+GatewayName)
	if err != nil {
		return false, "", "", fmt.Errorf("kgateway: get Gateway %s: %w", GatewayName, err)
	}
	var st struct {
		Conditions []condition      `json:"conditions"`
		Listeners  []listenerStatus `json:"listeners"`
	}
	if len(gw.Status) > 0 {
		if err := json.Unmarshal(gw.Status, &st); err != nil {
			return false, "", "", fmt.Errorf("kgateway: decode Gateway %s status: %w", GatewayName, err)
		}
	}
	gen := gw.Metadata.Generation
	if ok, reason, msg := conditionsTrue("the gateway", st.Conditions, gen, "Programmed"); !ok {
		return false, reason, msg, nil
	}
	want := []string{listenerName}
	if tls.On() {
		want = append(want, httpsListener, consoleListener)
	}
	for _, name := range want {
		var ls *listenerStatus
		for i := range st.Listeners {
			if st.Listeners[i].Name == name {
				ls = &st.Listeners[i]
			}
		}
		if ls == nil {
			return false, ReasonNotProgrammed, fmt.Sprintf("the gateway hasn't reported its %s listener yet", name), nil
		}
		what := "the gateway's " + name + " listener"
		if ok, reason, msg := conditionsTrue(what, ls.Conditions, gen, "Accepted", "ResolvedRefs", "Programmed"); !ok {
			return false, reason, msg, nil
		}
		if c := current(ls.Conditions, "Conflicted", gen); c != nil && c.Status == "True" {
			return false, c.Reason, fmt.Sprintf("%s conflicts with another: %s", what, c.Message), nil
		}
	}
	if !tls.On() {
		// What HTTPS added to the Service must be gone too.
		if ok, msg, err := p.externalAddresses(ctx, nil); err != nil || !ok {
			return false, ReasonNotProgrammed, msg, err
		}
		return true, "", "", nil
	}
	if p.exposure.ServiceType == ServiceLoadBalancer {
		// kgateway reports the Gateway programmed before the load
		// balancer serves 80 and 443 (on K3s, ServiceLB's pods take a
		// while to start: T010).
		if ok, msg, err := p.loadBalanced(ctx); err != nil || !ok {
			return false, ReasonAddressNotAssigned, msg, err
		}
	}
	if ok, msg, err := p.externalAddresses(ctx, tls.Addresses); err != nil || !ok {
		return false, ReasonNotProgrammed, msg, err
	}
	for _, r := range []struct{ path, what, section string }{
		{tlsRoutesPath + "/" + consoleName, "the console's route", consoleListener},
		{httpRoutesPath + "/" + redirectName, "the redirect to https", listenerName},
	} {
		ok, reason, msg, err := p.routeAccepted(ctx, r.path, r.what, r.section)
		if err != nil || !ok {
			return false, reason, msg, err
		}
	}
	return true, "", "", nil
}

// loadBalanced reads whether the gateway's Service (kgateway names it
// after the Gateway) is a LoadBalancer with an address.
func (p *Provider) loadBalanced(ctx context.Context) (bool, string, error) {
	svc, err := p.client.Get(ctx, servicesPath+"/"+GatewayName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, "the gateway's Service isn't there yet", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("kgateway: get Service %s: %w", GatewayName, err)
	}
	var spec struct {
		Type string `json:"type"`
	}
	var st struct {
		LoadBalancer struct {
			Ingress []json.RawMessage `json:"ingress"`
		} `json:"loadBalancer"`
	}
	_ = json.Unmarshal(svc.Spec, &spec)
	_ = json.Unmarshal(svc.Status, &st)
	switch {
	case spec.Type != ServiceLoadBalancer:
		return false, "the gateway's Service isn't a LoadBalancer yet", nil
	case len(st.LoadBalancer.Ingress) == 0:
		return false, "the gateway's LoadBalancer Service has no address yet: the cluster's load balancer gives it one (on K3s, ServiceLB); a cluster without one exposes the gateway on node ports instead", nil
	}
	return true, "", nil
}

// externalAddresses reads whether kgateway has carried the addresses
// (GatewayTLS.Addresses) onto the gateway's Service as its external IPs,
// exactly: an address that's no longer named must be gone too.
func (p *Provider) externalAddresses(ctx context.Context, want []string) (bool, string, error) {
	svc, err := p.client.Get(ctx, servicesPath+"/"+GatewayName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		if len(want) == 0 {
			return true, "", nil
		}
		return false, "the gateway's Service isn't there yet", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("kgateway: get Service %s: %w", GatewayName, err)
	}
	var spec struct {
		ExternalIPs []string `json:"externalIPs"`
	}
	_ = json.Unmarshal(svc.Spec, &spec)
	got := slices.Sorted(slices.Values(spec.ExternalIPs))
	if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		if len(want) == 0 {
			return false, fmt.Sprintf("the gateway's Service still takes connections on %s", strings.Join(got, ", ")), nil
		}
		return false, fmt.Sprintf("the gateway's Service doesn't take connections on %s yet", strings.Join(want, ", ")), nil
	}
	return true, "", nil
}

// routeAccepted reads whether the route at path is accepted on the
// gateway's section listener with its references resolved.
func (p *Provider) routeAccepted(ctx context.Context, path, what, section string) (bool, string, string, error) {
	route, err := p.client.Get(ctx, path)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, ReasonNotProgrammed, what + " isn't there", nil
	}
	if err != nil {
		return false, "", "", fmt.Errorf("kgateway: get %s: %w", path, err)
	}
	var st struct {
		Parents []routeParent `json:"parents"`
	}
	if len(route.Status) > 0 {
		if err := json.Unmarshal(route.Status, &st); err != nil {
			return false, "", "", fmt.Errorf("kgateway: decode %s status: %w", path, err)
		}
	}
	for _, ps := range st.Parents {
		ref := ps.ParentRef
		if ref.Name != GatewayName || (ref.Namespace != "" && ref.Namespace != Namespace) || ref.SectionName != section {
			continue
		}
		ok, reason, msg := conditionsTrue(what, ps.Conditions, route.Metadata.Generation, "Accepted", "ResolvedRefs")
		return ok, reason, msg, nil
	}
	return false, ReasonNotProgrammed, what + " hasn't been reported on the gateway yet", nil
}

// conditionsTrue says whether each of types is True for generation gen,
// and if not, why: the first that's missing, stale or not True.
func conditionsTrue(what string, conds []condition, gen int64, types ...string) (bool, string, string) {
	for _, typ := range types {
		c := current(conds, typ, gen)
		if c == nil {
			return false, ReasonNotProgrammed, fmt.Sprintf("%s hasn't reported %s for its current shape yet", what, typ)
		}
		if c.Status != "True" {
			return false, c.Reason, fmt.Sprintf("%s: %s is %s: %s", what, typ, c.Status, c.Message)
		}
	}
	return true, "", ""
}
