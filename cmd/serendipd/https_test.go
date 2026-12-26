package main

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
)

func TestConsoleTLSPort(t *testing.T) {
	for raw, want := range map[string]int32{"": 8443, ":9443": 9443, "0.0.0.0:443": 443, "[::]:8443": 8443} {
		if got, err := consoleTLSPort(raw); err != nil || got != want {
			t.Errorf("consoleTLSPort(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"8443", ":0", ":70000", ":https", "host"} {
		if _, err := consoleTLSPort(raw); err == nil || !strings.Contains(err.Error(), "SERENDIP_TLS_ADDR") {
			t.Errorf("consoleTLSPort(%q) = %v, want an error naming SERENDIP_TLS_ADDR", raw, err)
		}
	}
}

func TestGatewayExposure(t *testing.T) {
	for _, c := range []struct {
		service, port string
		want          kgateway.HTTPSExposure
	}{
		{"", "", kgateway.HTTPSExposure{ServiceType: kgateway.ServiceLoadBalancer, TLSNodePort: 30443}},
		{"LoadBalancer", "", kgateway.HTTPSExposure{ServiceType: kgateway.ServiceLoadBalancer, TLSNodePort: 30443}},
		{"nodeport", "31443", kgateway.HTTPSExposure{ServiceType: kgateway.ServiceNodePort, TLSNodePort: 31443}},
	} {
		if got, err := gatewayExposure(c.service, c.port, 30080); err != nil || got != c.want {
			t.Errorf("gatewayExposure(%q, %q) = %+v, %v; want %+v", c.service, c.port, got, err, c.want)
		}
	}
	for _, c := range []struct{ service, port, want string }{
		{"ClusterIP", "", "SERENDIP_GATEWAY_SERVICE"},
		{"", "443", "SERENDIP_GATEWAY_TLS_NODE_PORT"},
		{"", "30080", "both 30080"},
	} {
		if _, err := gatewayExposure(c.service, c.port, 30080); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("gatewayExposure(%q, %q) = %v, want an error with %q", c.service, c.port, err, c.want)
		}
	}
}

// The console's backend: the override as given, or the address of the
// Node this machine is (InternalIP first), or an error saying what to
// set.
func TestConsoleBackend(t *testing.T) {
	ctx := context.Background()
	nodes := func(context.Context) ([]reconcile.ClusterNode, error) {
		return []reconcile.ClusterNode{
			{Name: "worker", Addresses: []string{"10.0.0.6"}},
			{Name: "primary", Addresses: []string{"10.0.0.5", "203.0.113.7"}},
		}, nil
	}
	local := func(addrs ...string) func() ([]netip.Addr, error) {
		return func() ([]netip.Addr, error) {
			var out []netip.Addr
			for _, a := range addrs {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		}
	}

	find, err := consoleBackend(nodes, local("127.0.0.1"), "192.168.65.254", 8443)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := find(ctx); err != nil || b != (reconcile.ConsoleBackend{Address: "192.168.65.254", Port: 8443}) {
		t.Errorf("override: = %+v, %v", b, err)
	}
	if _, err := consoleBackend(nodes, local(), "host.docker.internal", 8443); err == nil || !strings.Contains(err.Error(), "SERENDIP_CONSOLE_BACKEND_ADDR") {
		t.Errorf("a name as the override: err = %v", err)
	}

	for name, c := range map[string]struct {
		mine []string
		want string
	}{
		"internal address":       {[]string{"127.0.0.1", "100.64.0.53", "10.0.0.5"}, "10.0.0.5"},
		"only the external":      {[]string{"203.0.113.7"}, "203.0.113.7"},
		"internal before extern": {[]string{"203.0.113.7", "10.0.0.5"}, "10.0.0.5"},
	} {
		find, _ := consoleBackend(nodes, local(c.mine...), "", 9443)
		if b, err := find(ctx); err != nil || b != (reconcile.ConsoleBackend{Address: c.want, Port: 9443}) {
			t.Errorf("%s: = %+v, %v; want %s", name, b, err, c.want)
		}
	}

	find, _ = consoleBackend(nodes, local("192.168.1.30"), "", 8443)
	if _, err := find(ctx); err == nil || !strings.Contains(err.Error(), "SERENDIP_CONSOLE_BACKEND_ADDR") {
		t.Errorf("outside the cluster: err = %v, want one naming SERENDIP_CONSOLE_BACKEND_ADDR", err)
	}
	failing := func(context.Context) ([]reconcile.ClusterNode, error) { return nil, errors.New("API down") }
	find, _ = consoleBackend(failing, local("10.0.0.5"), "", 8443)
	if _, err := find(ctx); err == nil || !strings.Contains(err.Error(), "API down") {
		t.Errorf("Nodes failing: err = %v", err)
	}
}

// The gateway's addresses are this machine's that the records name (T019),
// and none when serendipd runs outside the cluster (as on kind).
func TestGatewayAddresses(t *testing.T) {
	local := func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.22"), netip.MustParseAddr("100.64.0.53"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	lookup := func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "lab.example.test", "identity.lab.example.test":
			return []netip.Addr{netip.MustParseAddr("100.64.0.53")}, nil
		case "t034.test", "identity.t034.test":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, errors.New("no such host")
	}
	if f := gatewayAddresses("192.168.65.254", local, lookup); f != nil {
		t.Error("outside the cluster (override set): want no addresses at all")
	}
	f := gatewayAddresses("", local, lookup)
	for domain, want := range map[string][]string{"lab.example.test": {"100.64.0.53"}, "t034.test": {}} {
		got, err := f(context.Background(), domain)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: = %q, %v; want %q", domain, got, err, want)
		}
	}
	if _, err := f(context.Background(), "gone.example.test"); err == nil {
		t.Error("a domain that doesn't resolve: want an error (the reconciler keeps its last answer)")
	}
}
