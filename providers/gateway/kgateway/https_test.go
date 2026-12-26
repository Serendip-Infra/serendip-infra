package kgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func onTLS() reconcile.GatewayTLS {
	return reconcile.GatewayTLS{
		Domain:   "t034.test",
		Wildcard: reconcile.SecretRef{Namespace: "serendip-system", Name: "serendip-wildcard"},
		Console:  reconcile.ConsoleBackend{Address: "192.168.65.254", Port: 8443},
	}
}

// statusWorld reports every object as the controller would once it has
// taken it: the Gateway programmed with each listener accepted, resolved
// and programmed, each route accepted on its parents. tweak changes a
// status before it's served, for the not-ready cases.
type statusWorld struct {
	tweak func(path string, st map[string]any)
}

func cond(typ, status, reason string, gen int64) map[string]any {
	return map[string]any{"type": typ, "status": status, "reason": reason, "message": reason + " message", "observedGeneration": gen}
}

func (s *statusWorld) onGet(path string, obj *kubernetes.Object) {
	gen := obj.Metadata.Generation
	var st map[string]any
	switch {
	case strings.HasPrefix(path, gatewaysPath):
		var spec gatewaySpec
		json.Unmarshal(obj.Spec, &spec)
		var ls []any
		for _, l := range spec.Listeners {
			ls = append(ls, map[string]any{"name": l.Name, "conditions": []any{
				cond("Accepted", "True", "Accepted", gen), cond("ResolvedRefs", "True", "ResolvedRefs", gen),
				cond("Programmed", "True", "Programmed", gen), cond("Conflicted", "False", "NoConflicts", gen)}})
		}
		st = map[string]any{"conditions": []any{cond("Programmed", "True", "Programmed", gen)}, "listeners": ls}
	case strings.HasPrefix(path, tlsRoutesPath), strings.HasPrefix(path, httpRoutesPath):
		var spec struct {
			ParentRefs []parentRef `json:"parentRefs"`
		}
		json.Unmarshal(obj.Spec, &spec)
		var parents []any
		for _, p := range spec.ParentRefs {
			parents = append(parents, map[string]any{
				"parentRef":  map[string]any{"name": p.Name, "namespace": Namespace, "sectionName": p.SectionName},
				"conditions": []any{cond("Accepted", "True", "Accepted", gen), cond("ResolvedRefs", "True", "ResolvedRefs", gen)}})
		}
		st = map[string]any{"parents": parents}
	default:
		return
	}
	if s.tweak != nil {
		s.tweak(path, st)
	}
	obj.Status, _ = json.Marshal(st)
}

func httpsProvider(t *testing.T) (*fakeAPI, *statusWorld, *Provider) {
	t.Helper()
	api, sw := newFakeAPI(), &statusWorld{}
	api.onGet = sw.onGet
	// kgateway's Service, given an address by the load balancer.
	api.objects[servicesPath+"/"+GatewayName] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: GatewayName},
		Spec: json.RawMessage(`{"type":"LoadBalancer"}`), Status: json.RawMessage(`{"loadBalancer":{"ingress":[{"ip":"172.17.0.2"}]}}`)}
	return api, sw, testProvider(t, api)
}

func gatewayOf(t *testing.T, api *fakeAPI) gatewaySpec {
	t.Helper()
	var spec gatewaySpec
	if err := json.Unmarshal(api.objects[gatewaysPath+"/"+GatewayName].Spec, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

func listenerOf(spec gatewaySpec, name string) *listener {
	for i := range spec.Listeners {
		if spec.Listeners[i].Name == name {
			return &spec.Listeners[i]
		}
	}
	return nil
}

func mustHTTPS(t *testing.T, p *Provider, tls reconcile.GatewayTLS) {
	t.Helper()
	ready, reason, message, err := p.EnsureHTTPS(context.Background(), tls)
	if err != nil || !ready {
		t.Fatalf("EnsureHTTPS() = (ready %v, %q %q, err %v), want ready", ready, reason, message, err)
	}
}

// HTTPS on: 80 admits only the gateway's own routes (the redirect), 443
// terminates *.D with the wildcard (granted across namespaces) and passes
// D through to the console's listener outside the cluster.
func TestEnsureHTTPS_OnAppliesTheShape(t *testing.T) {
	api, _, p := httpsProvider(t)
	mustHTTPS(t, p, onTLS())

	if got := string(api.objects[parametersPath+"/"+GatewayName].Spec); got !=
		`{"kube":{"service":{"type":"LoadBalancer","ports":[{"port":80,"nodePort":30080},{"port":443,"nodePort":30443}]}}}` {
		t.Errorf("parameters = %s", got)
	}
	gw := gatewayOf(t, api)
	if len(gw.Listeners) != 3 {
		t.Fatalf("listeners = %+v", gw.Listeners)
	}
	if l := listenerOf(gw, "http"); l == nil || l.Port != 80 || l.Hostname != "" || l.TLS != nil || l.AllowedRoutes.Namespaces.From != "Same" {
		t.Errorf("http listener = %+v, want 80 for the gateway's own namespace", l)
	}
	l := listenerOf(gw, "https")
	if l == nil || l.Port != 443 || l.Protocol != "HTTPS" || l.Hostname != "*.t034.test" || l.AllowedRoutes.Namespaces.From != "All" ||
		l.TLS == nil || l.TLS.Mode != "Terminate" || len(l.TLS.CertificateRefs) != 1 ||
		l.TLS.CertificateRefs[0] != (certificateRef{Kind: "Secret", Name: "serendip-wildcard", Namespace: "serendip-system"}) {
		t.Errorf("https listener = %+v", l)
	}
	l = listenerOf(gw, "console")
	if l == nil || l.Port != 443 || l.Protocol != "TLS" || l.Hostname != "t034.test" || l.TLS == nil || l.TLS.Mode != "Passthrough" ||
		len(l.TLS.CertificateRefs) != 0 || l.AllowedRoutes.Namespaces.From != "Same" ||
		len(l.AllowedRoutes.Kinds) != 1 || l.AllowedRoutes.Kinds[0].Kind != "TLSRoute" {
		t.Errorf("console listener = %+v", l)
	}

	grant := api.objects[grantsIn("serendip-system")+"/"+grantName]
	if grant.Metadata.Labels[grantLabel] != GatewayName || string(grant.Spec) !=
		`{"from":[{"group":"gateway.networking.k8s.io","kind":"Gateway","namespace":"kgateway-system"}],"to":[{"group":"","kind":"Secret","name":"serendip-wildcard"}]}` {
		t.Errorf("grant = %+v %s", grant.Metadata, grant.Spec)
	}
	if got := string(api.objects[servicesPath+"/"+consoleName].Spec); got != `{"ports":[{"name":"tls","protocol":"TCP","port":8443,"targetPort":8443}]}` {
		t.Errorf("console Service = %s, want no selector", got)
	}
	var slice endpointSlice
	json.Unmarshal(api.raw[slicesPath+"/"+consoleName], &slice)
	if slice.AddressType != "IPv4" || len(slice.Endpoints) != 1 || slice.Endpoints[0].Addresses[0] != "192.168.65.254" ||
		slice.Ports[0].Port != 8443 || slice.Metadata.Labels["kubernetes.io/service-name"] != consoleName ||
		slice.Metadata.Labels["endpointslice.kubernetes.io/managed-by"] != "serendip" {
		t.Errorf("console EndpointSlice = %s", api.raw[slicesPath+"/"+consoleName])
	}
	if got := string(api.objects[tlsRoutesPath+"/"+consoleName].Spec); got !=
		`{"parentRefs":[{"name":"serendip-external","sectionName":"console"}],"hostnames":["t034.test"],"rules":[{"backendRefs":[{"name":"serendip-console","port":8443}]}]}` {
		t.Errorf("console TLSRoute = %s", got)
	}
	if got := string(api.objects[httpRoutesPath+"/"+redirectName].Spec); got !=
		`{"parentRefs":[{"name":"serendip-external","sectionName":"http"}],"hostnames":["t034.test","*.t034.test"],"rules":[{"filters":[{"type":"RequestRedirect","requestRedirect":{"scheme":"https","statusCode":301}}]}]}` {
		t.Errorf("redirect HTTPRoute = %s", got)
	}

	// Asked again with nothing changed: nothing stored.
	api.writes = 0
	mustHTTPS(t, p, onTLS())
	if api.writes != 0 {
		t.Errorf("writes on an unchanged EnsureHTTPS = %d, want 0", api.writes)
	}
}

// On kind the Service stays a NodePort, with 443 on its own node port; an
// IPv6 console address makes an IPv6 EndpointSlice.
func TestEnsureHTTPS_NodePortAndIPv6(t *testing.T) {
	api, _, p := httpsProvider(t)
	p.WithHTTPSExposure(HTTPSExposure{ServiceType: ServiceNodePort, TLSNodePort: 31443})
	tls := onTLS()
	tls.Console.Address = "fd00::5"
	mustHTTPS(t, p, tls)
	if got := string(api.objects[parametersPath+"/"+GatewayName].Spec); got !=
		`{"kube":{"service":{"type":"NodePort","ports":[{"port":80,"nodePort":30080},{"port":443,"nodePort":31443}]}}}` {
		t.Errorf("parameters = %s", got)
	}
	var slice endpointSlice
	json.Unmarshal(api.raw[slicesPath+"/"+consoleName], &slice)
	if slice.AddressType != "IPv6" || slice.Endpoints[0].Addresses[0] != "fd00::5" {
		t.Errorf("slice = %s", api.raw[slicesPath+"/"+consoleName])
	}
}

// Back to plain HTTP: the gateway's shape as before HTTPS, and what HTTPS
// added is removed.
func TestEnsureHTTPS_OffRemovesWhatOnMade(t *testing.T) {
	api, _, p := httpsProvider(t)
	if _, _, _, _, err := p.EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	plainParams, plainGateway := string(api.objects[parametersPath+"/"+GatewayName].Spec), string(api.objects[gatewaysPath+"/"+GatewayName].Spec)
	mustHTTPS(t, p, onTLS())

	mustHTTPS(t, p, reconcile.GatewayTLS{})
	if got := string(api.objects[parametersPath+"/"+GatewayName].Spec); got != plainParams {
		t.Errorf("parameters = %s, want %s", got, plainParams)
	}
	if got := string(api.objects[gatewaysPath+"/"+GatewayName].Spec); got != plainGateway {
		t.Errorf("gateway = %s, want %s", got, plainGateway)
	}
	for _, path := range []string{httpRoutesPath + "/" + redirectName, tlsRoutesPath + "/" + consoleName, slicesPath + "/" + consoleName,
		servicesPath + "/" + consoleName, grantsIn("serendip-system") + "/" + grantName} {
		if _, ok := api.objects[path]; ok {
			t.Errorf("%s is still there", path)
		}
	}
	// Nothing left to remove: still ready, nothing written, and nothing
	// asked to be removed again.
	api.writes = 0
	deletes := api.count(http.MethodDelete)
	mustHTTPS(t, p, reconcile.GatewayTLS{})
	if api.writes != 0 || api.count(http.MethodDelete) != deletes {
		t.Errorf("writes = %d, deletes %d; want none", api.writes, api.count(http.MethodDelete)-deletes)
	}
	// After a restart it removes once more: it can't know what's left.
	restarted := testProvider(t, api)
	mustHTTPS(t, restarted, reconcile.GatewayTLS{})
	if api.count(http.MethodDelete) == deletes {
		t.Error("a restart's first off pass removed nothing")
	}
}

// An EndpointSlice's addressType can't change: the console's slice is
// removed and made again when its address changes family, by this process
// or across a restart, and read only when the family may have changed.
func TestEnsureHTTPS_ConsoleAddressChangesFamily(t *testing.T) {
	api, _, p := httpsProvider(t)
	mustHTTPS(t, p, onTLS())
	sliceReads := func() int {
		n := 0
		for _, c := range api.calls {
			if c == "GET "+slicesPath+"/"+consoleName {
				n++
			}
		}
		return n
	}
	reads := sliceReads()
	mustHTTPS(t, p, onTLS())
	if api.count(http.MethodDelete) != 0 || sliceReads() != reads {
		t.Fatalf("with nothing changed the slice was read %d times, removed %d", sliceReads()-reads, api.count(http.MethodDelete))
	}

	six := onTLS()
	six.Console.Address = "fd00::5"
	mustHTTPS(t, p, six)
	restarted := testProvider(t, api)
	mustHTTPS(t, restarted, onTLS())
	var deletes []string
	for _, c := range api.calls {
		if strings.HasPrefix(c, "DELETE ") {
			deletes = append(deletes, c)
		}
	}
	if len(deletes) != 2 || deletes[0] != "DELETE "+slicesPath+"/"+consoleName || deletes[1] != deletes[0] {
		t.Errorf("deletes = %v, want the slice twice (IPv4 to IPv6, then back after a restart)", deletes)
	}
	var slice endpointSlice
	json.Unmarshal(api.raw[slicesPath+"/"+consoleName], &slice)
	if slice.AddressType != "IPv4" {
		t.Errorf("slice = %s", api.raw[slicesPath+"/"+consoleName])
	}
}

// The foundations loop's EnsureGateway and the HTTPS reconciler's
// EnsureHTTPS run on different goroutines: whatever the interleaving, the
// stored shape is the one EnsureHTTPS was last asked for.
func TestEnsureHTTPS_ConcurrentWithEnsureGateway(t *testing.T) {
	api, _, p := httpsProvider(t)
	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			if _, _, _, _, err := p.EnsureGateway(ctx); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for i := 0; i < 10; i++ {
		tls := onTLS()
		if i%2 == 1 {
			tls = reconcile.GatewayTLS{}
		}
		if _, _, _, err := p.EnsureHTTPS(ctx, tls); err != nil {
			t.Fatal(err)
		}
	}
	mustHTTPS(t, p, onTLS())
	<-done
	if listenerOf(gatewayOf(t, api), "console") == nil || !strings.Contains(string(api.objects[parametersPath+"/"+GatewayName].Spec), `"port":443`) {
		t.Errorf("the last shape asked for isn't the stored one: %s %s", api.objects[gatewaysPath+"/"+GatewayName].Spec, api.objects[parametersPath+"/"+GatewayName].Spec)
	}
}

// A wait for the other apply gives up with the caller's context.
func TestEnsureHTTPS_LockHonoursTheContext(t *testing.T) {
	_, _, p := httpsProvider(t)
	if err := p.lock(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, _, err := p.EnsureHTTPS(ctx, onTLS()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("EnsureHTTPS() = %v, want the context's deadline", err)
	}
	p.unlock()
}

// The foundations loop's EnsureGateway keeps the HTTPS shape it was given.
func TestEnsureGateway_KeepsTheHTTPSShape(t *testing.T) {
	api, _, p := httpsProvider(t)
	mustHTTPS(t, p, onTLS())
	api.writes = 0
	if _, ready, _, _, err := p.EnsureGateway(context.Background()); err != nil || !ready {
		t.Fatalf("EnsureGateway() = (%v, %v)", ready, err)
	}
	if api.writes != 0 || listenerOf(gatewayOf(t, api), "console") == nil {
		t.Errorf("EnsureGateway changed the HTTPS shape: %d writes, %s", api.writes, api.objects[gatewaysPath+"/"+GatewayName].Spec)
	}
}

// After a restart, a Gateway that serves HTTPS is left as it is until the
// HTTPS reconciler says what it wants; one that doesn't is applied as
// before, and a fresh install's is made.
func TestEnsureGateway_AfterARestartLeavesHTTPSAlone(t *testing.T) {
	api, _, p := httpsProvider(t)
	mustHTTPS(t, p, onTLS())

	restarted := testProvider(t, api)
	api.writes, api.applies = 0, nil
	if _, ready, _, _, err := restarted.EnsureGateway(context.Background()); err != nil || !ready {
		t.Fatalf("EnsureGateway() = (%v, %v)", ready, err)
	}
	if len(api.applies) != 0 || listenerOf(gatewayOf(t, api), "console") == nil {
		t.Errorf("a restart's EnsureGateway applied %d objects over the HTTPS shape", len(api.applies))
	}
	// Told HTTPS is off now, it applies the plain shape, and later
	// EnsureGateway calls keep it.
	mustHTTPS(t, restarted, reconcile.GatewayTLS{})
	if listenerOf(gatewayOf(t, api), "console") != nil {
		t.Fatal("the console listener is still there")
	}
	if _, _, _, _, err := restarted.EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(gatewayOf(t, api).Listeners) != 1 {
		t.Errorf("listeners = %+v", gatewayOf(t, api).Listeners)
	}

	// A restart over a plain Gateway applies as before (a drifted one is
	// restored).
	gw := api.objects[gatewaysPath+"/"+GatewayName]
	gw.Spec = json.RawMessage(`{"gatewayClassName":"kgateway","listeners":[]}`)
	api.objects[gatewaysPath+"/"+GatewayName] = gw
	if _, _, _, _, err := testProvider(t, api).EnsureGateway(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l := listenerOf(gatewayOf(t, api), "http"); l == nil || l.AllowedRoutes.Namespaces.From != "All" {
		t.Errorf("a drifted plain Gateway wasn't restored: %s", api.objects[gatewaysPath+"/"+GatewayName].Spec)
	}
}

// The grant follows the key pair: none when it's in the gateway's own
// namespace, and one left in another namespace is removed.
func TestEnsureHTTPS_GrantFollowsTheKeyPair(t *testing.T) {
	api, _, p := httpsProvider(t)
	api.objects[grantsIn("old-ns")+"/"+grantName] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: grantName, Namespace: "old-ns",
		Labels: map[string]string{grantLabel: GatewayName}}}
	api.objects[grantsIn("old-ns")+"/someone-elses"] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "someone-elses", Namespace: "old-ns"}}

	tls := onTLS()
	tls.Wildcard.Namespace = Namespace
	mustHTTPS(t, p, tls)
	if _, ok := api.objects[grantsIn("old-ns")+"/"+grantName]; ok {
		t.Error("the old grant is still there")
	}
	if _, ok := api.objects[grantsIn("old-ns")+"/someone-elses"]; !ok {
		t.Error("a grant this provider didn't make was removed")
	}
	if _, ok := api.objects[grantsIn(Namespace)+"/"+grantName]; ok {
		t.Error("a grant was made for the gateway's own namespace")
	}
	if ref := listenerOf(gatewayOf(t, api), "https").TLS.CertificateRefs[0]; ref.Namespace != "" {
		t.Errorf("certificateRef = %+v, want no namespace", ref)
	}
}

// A shape that can't be applied is refused before anything is applied.
func TestEnsureHTTPS_Invalid(t *testing.T) {
	for name, change := range map[string]func(*reconcile.GatewayTLS){
		"no key pair":                func(tls *reconcile.GatewayTLS) { tls.Wildcard.Name = "" },
		"a name":                     func(tls *reconcile.GatewayTLS) { tls.Console.Address = "host.docker.internal" },
		"no port":                    func(tls *reconcile.GatewayTLS) { tls.Console.Port = 0 },
		"too high port":              func(tls *reconcile.GatewayTLS) { tls.Console.Port = 70000 },
		"a loopback gateway address": func(tls *reconcile.GatewayTLS) { tls.Addresses = []string{"127.0.0.1"} },
		"a name for an address":      func(tls *reconcile.GatewayTLS) { tls.Addresses = []string{"lab.example.test"} },
	} {
		api, _, p := httpsProvider(t)
		tls := onTLS()
		change(&tls)
		ready, reason, message, err := p.EnsureHTTPS(context.Background(), tls)
		if err != nil || ready || reason != ReasonInvalidHTTPS || message == "" {
			t.Errorf("%s: = (%v, %q, %q, %v), want not ready, %s", name, ready, reason, message, err, ReasonInvalidHTTPS)
		}
		if len(api.applies) != 0 {
			t.Errorf("%s: %d objects applied", name, len(api.applies))
		}
	}
}

// Not ready until the gateway and both routes report the current shape:
// the answer names what's missing and the controller's reason.
func TestEnsureHTTPS_Readiness(t *testing.T) {
	setListener := func(name, typ, status, reason string, gen int64) func(string, map[string]any) {
		return func(path string, st map[string]any) {
			if !strings.HasPrefix(path, gatewaysPath) {
				return
			}
			for _, l := range st["listeners"].([]any) {
				l := l.(map[string]any)
				if l["name"] != name {
					continue
				}
				conds := l["conditions"].([]any)
				for i, c := range conds {
					if c.(map[string]any)["type"] == typ {
						conds[i] = cond(typ, status, reason, gen)
					}
				}
			}
		}
	}
	for _, c := range []struct {
		name        string
		tweak       func(string, map[string]any)
		wantReason  string
		wantMessage string
	}{
		{"gateway not programmed", func(path string, st map[string]any) {
			if strings.HasPrefix(path, gatewaysPath) {
				st["conditions"] = []any{cond("Programmed", "False", "AddressNotAssigned", 3)}
			}
		}, "AddressNotAssigned", "the gateway: Programmed is False"},
		{"gateway's status from before", func(path string, st map[string]any) {
			if strings.HasPrefix(path, gatewaysPath) {
				st["conditions"] = []any{cond("Programmed", "True", "Programmed", 2)}
			}
		}, ReasonNotProgrammed, "the gateway hasn't reported Programmed"},
		{"key pair not granted", setListener("https", "ResolvedRefs", "False", "RefNotPermitted", 3),
			"RefNotPermitted", "the gateway's https listener: ResolvedRefs is False"},
		{"listener conflicts", setListener("console", "Conflicted", "True", "HostnameConflict", 3),
			"HostnameConflict", "the gateway's console listener conflicts"},
		{"listener's status from before", setListener("console", "Programmed", "True", "Programmed", 2),
			ReasonNotProgrammed, "the gateway's console listener hasn't reported Programmed"},
		{"listener's status for no generation", setListener("https", "Accepted", "True", "Accepted", 0),
			ReasonNotProgrammed, "the gateway's https listener hasn't reported Accepted"},
		{"listener not reported", func(path string, st map[string]any) {
			if strings.HasPrefix(path, gatewaysPath) {
				st["listeners"] = st["listeners"].([]any)[:1]
			}
		}, ReasonNotProgrammed, "hasn't reported its https listener"},
		{"console route refused", func(path string, st map[string]any) {
			if strings.HasPrefix(path, tlsRoutesPath) {
				st["parents"].([]any)[0].(map[string]any)["conditions"] = []any{cond("Accepted", "False", "NotAllowedByListeners", 1)}
			}
		}, "NotAllowedByListeners", "the console's route: Accepted is False"},
		{"redirect not reported", func(path string, st map[string]any) {
			if strings.HasPrefix(path, httpRoutesPath) {
				st["parents"] = []any{}
			}
		}, ReasonNotProgrammed, "the redirect to https hasn't been reported"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, sw, p := httpsProvider(t)
			// On, off and on again: the Gateway is at generation 3, the
			// routes (made again) at 1.
			mustHTTPS(t, p, onTLS())
			mustHTTPS(t, p, reconcile.GatewayTLS{})
			sw.tweak = c.tweak
			ready, reason, message, err := p.EnsureHTTPS(context.Background(), onTLS())
			if err != nil || ready {
				t.Fatalf("= (ready %v, err %v), want not ready", ready, err)
			}
			if reason != c.wantReason || !strings.Contains(message, c.wantMessage) {
				t.Errorf("= %q %q, want %q and %q in it", reason, message, c.wantReason, c.wantMessage)
			}
		})
	}
}

// Each apply's failure is an error naming what failed, and nothing after
// it is applied; the next try applies the shape.
func TestEnsureHTTPS_APIErrorPropagates(t *testing.T) {
	order := []string{grantsIn("serendip-system"), servicesPath, slicesPath, tlsRoutesPath, httpRoutesPath, parametersPath, gatewaysPath}
	for i, c := range []struct{ path, want string }{
		{grantsIn("serendip-system"), "ReferenceGrant"},
		{servicesPath, "Service"},
		{slicesPath, "EndpointSlice"},
		{tlsRoutesPath, "TLSRoute"},
		{httpRoutesPath, "HTTPRoute"},
		{parametersPath, "GatewayParameters"},
		{gatewaysPath, "Gateway"},
	} {
		api, _, p := httpsProvider(t)
		api.failPath = c.path
		if _, _, _, err := p.EnsureHTTPS(context.Background(), onTLS()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("failing %s: EnsureHTTPS() = %v, want an error naming the %s", c.path, err, c.want)
		}
		for _, later := range order[i+1:] {
			for path := range api.applies {
				if strings.HasPrefix(path, later) {
					t.Errorf("failing %s: %s was applied after it", c.path, path)
				}
			}
		}
		api.failPath = ""
		mustHTTPS(t, p, onTLS())
	}
}

// With a LoadBalancer, the gateway serves once the Service has an address:
// kgateway reports the Gateway programmed before (T010, on K3s).
func TestEnsureHTTPS_WaitsForTheLoadBalancer(t *testing.T) {
	for name, c := range map[string]struct {
		svc  *kubernetes.Object
		want string
	}{
		"no Service":       {nil, "isn't there yet"},
		"still a NodePort": {&kubernetes.Object{Spec: json.RawMessage(`{"type":"NodePort"}`)}, "isn't a LoadBalancer yet"},
		"no address":       {&kubernetes.Object{Spec: json.RawMessage(`{"type":"LoadBalancer"}`), Status: json.RawMessage(`{"loadBalancer":{}}`)}, "has no address yet"},
	} {
		api, _, p := httpsProvider(t)
		delete(api.objects, servicesPath+"/"+GatewayName)
		if c.svc != nil {
			api.objects[servicesPath+"/"+GatewayName] = *c.svc
		}
		ready, reason, message, err := p.EnsureHTTPS(context.Background(), onTLS())
		if err != nil || ready || reason != ReasonAddressNotAssigned || !strings.Contains(message, c.want) {
			t.Errorf("%s: = (%v, %q, %q, %v), want not ready, %s, %q", name, ready, reason, message, err, ReasonAddressNotAssigned, c.want)
		}
	}
	// On node ports there's nothing to wait for.
	api, _, p := httpsProvider(t)
	delete(api.objects, servicesPath+"/"+GatewayName)
	p.WithHTTPSExposure(HTTPSExposure{ServiceType: ServiceNodePort})
	mustHTTPS(t, p, onTLS())
}

// The addresses D's records name become the Service's external IPs through
// kgateway's Service overlay (T019): not ready until kgateway has carried
// them onto the Service, exactly; HTTPS off takes the overlay away.
func TestEnsureHTTPS_ExternalAddresses(t *testing.T) {
	api, _, p := httpsProvider(t)
	svc := servicesPath + "/" + GatewayName
	tls := onTLS()
	tls.Addresses = []string{"100.64.0.53", "192.168.1.22"}
	ready, reason, message, err := p.EnsureHTTPS(context.Background(), tls)
	if err != nil || ready || reason != ReasonNotProgrammed || !strings.Contains(message, "doesn't take connections on 100.64.0.53, 192.168.1.22 yet") {
		t.Fatalf("before kgateway carried them: = (%v, %q, %q, %v)", ready, reason, message, err)
	}
	if got := string(api.objects[parametersPath+"/"+GatewayName].Spec); got !=
		`{"kube":{"service":{"type":"LoadBalancer","ports":[{"port":80,"nodePort":30080},{"port":443,"nodePort":30443}]},`+
			`"serviceOverlay":{"spec":{"externalIPs":["100.64.0.53","192.168.1.22"]}}}}` {
		t.Errorf("parameters = %s", got)
	}
	// kgateway merges the overlay into its Service (in its own order).
	o := api.objects[svc]
	o.Spec = json.RawMessage(`{"type":"LoadBalancer","externalIPs":["192.168.1.22","100.64.0.53"]}`)
	api.objects[svc] = o
	mustHTTPS(t, p, tls)

	// The records name one address now: the other must go from the Service too.
	tls.Addresses = []string{"100.64.0.53"}
	ready, _, message, _ = p.EnsureHTTPS(context.Background(), tls)
	if ready || !strings.Contains(message, "doesn't take connections on 100.64.0.53 yet") {
		t.Errorf("one address fewer, Service not yet changed: ready %v, %q", ready, message)
	}
	// No address at all (the records name none of the Node's): the overlay
	// goes, and the Service must lose its external IPs.
	tls.Addresses = nil
	ready, _, message, _ = p.EnsureHTTPS(context.Background(), tls)
	if ready || !strings.Contains(message, "still takes connections on 100.64.0.53, 192.168.1.22") {
		t.Errorf("no addresses, Service not yet changed: ready %v, %q", ready, message)
	}
	if strings.Contains(string(api.objects[parametersPath+"/"+GatewayName].Spec), "serviceOverlay") {
		t.Errorf("parameters kept the overlay: %s", api.objects[parametersPath+"/"+GatewayName].Spec)
	}
	// HTTPS off: the shape from before HTTPS, with no overlay, and not
	// ready while the Service still has the external IPs.
	ready, _, message, _ = p.EnsureHTTPS(context.Background(), reconcile.GatewayTLS{})
	if ready || !strings.Contains(message, "still takes connections on 100.64.0.53, 192.168.1.22") {
		t.Errorf("HTTPS off, Service not yet changed: ready %v, %q", ready, message)
	}
	o = api.objects[svc]
	o.Spec = json.RawMessage(`{"type":"NodePort"}`)
	api.objects[svc] = o
	mustHTTPS(t, p, reconcile.GatewayTLS{})
	if got := string(api.objects[parametersPath+"/"+GatewayName].Spec); got != `{"kube":{"service":{"type":"NodePort","ports":[{"port":80,"nodePort":30080}]}}}` {
		t.Errorf("parameters with HTTPS off = %s", got)
	}
}
