package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func addrs(ss ...string) []netip.Addr {
	out := make([]netip.Addr, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

// lookupTable answers names from a table; a name it lacks doesn't resolve.
func lookupTable(m map[string][]netip.Addr) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if a, ok := m[host]; ok {
			return a, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
}

// The addresses the records name, kept when they're the Node's own and can
// be a gateway's: sorted, each once, IPv4-mapped ones as IPv4.
func TestRecordAddresses(t *testing.T) {
	node := addrs("192.168.1.22", "100.64.0.53", "10.42.0.214", "127.0.0.1", "fe80::1", "fd7a:115c:a1e0::1", "2001:db8::22")
	for _, c := range []struct {
		name    string
		records map[string][]netip.Addr
		want    []string
	}{
		{"the VPN address alone", map[string][]netip.Addr{
			"lab.example.test": addrs("100.64.0.53"), "identity.lab.example.test": addrs("100.64.0.53")}, []string{"100.64.0.53"}},
		{"both families, sorted, each once", map[string][]netip.Addr{
			"lab.example.test":          addrs("2001:db8::22", "192.168.1.22"),
			"identity.lab.example.test": addrs("::ffff:192.168.1.22", "fd7a:115c:a1e0::1")},
			[]string{"192.168.1.22", "2001:db8::22", "fd7a:115c:a1e0::1"}},
		{"a name and its wildcard on different addresses: both", map[string][]netip.Addr{
			"lab.example.test": addrs("192.168.1.22"), "identity.lab.example.test": addrs("100.64.0.53")},
			[]string{"100.64.0.53", "192.168.1.22"}},
		{"another machine's address, loopback and link-local: none", map[string][]netip.Addr{
			"lab.example.test": addrs("203.0.113.9", "127.0.0.1"), "identity.lab.example.test": addrs("fe80::1")}, []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := reconcile.RecordAddresses(context.Background(), lookupTable(c.records), node, "lab.example.test")
			if err != nil || !slices.Equal(got, c.want) {
				t.Errorf("RecordAddresses() = %q, %v; want %q", got, err, c.want)
			}
		})
	}
	// A name that doesn't resolve is an error, saying which.
	_, err := reconcile.RecordAddresses(context.Background(), lookupTable(map[string][]netip.Addr{"lab.example.test": addrs("192.168.1.22")}),
		node, "lab.example.test")
	if err == nil || !strings.Contains(err.Error(), "identity.lab.example.test") {
		t.Errorf("unresolved wildcard: err = %v, want one naming identity.lab.example.test", err)
	}
}

// The gateway step passes the addresses the records name; a failed answer
// keeps the last one for the same domain, and gives none for another.
// A resolver that doesn't answer gets a short bound of its own, inside the
// reconcile's: the gateway is still applied and the status written with
// the context alive (T022's review).
func TestHTTPSReconciler_ASilentResolverLeavesTimeForTheRest(t *testing.T) {
	defer reconcile.SetGatewayLookupTimeout(50 * time.Millisecond)()
	w := newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) {
		o.GatewayAddresses = func(ctx context.Context, domain string) ([]string, error) {
			<-ctx.Done()
			return nil, &net.DNSError{Name: domain, IsTimeout: true, Err: "i/o timeout"}
		}
	})
	ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
	defer cancel()
	w.ctx = ctx
	start := time.Now()
	w.turnOn()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the pass took %s, want the look cut short", took)
	}
	if ctx.Err() != nil {
		t.Fatal("the reconcile's context ran out")
	}
	if len(w.gateway.asked) == 0 || w.gateway.asked[len(w.gateway.asked)-1] != testDomain+"|serendip-wildcard|192.168.65.254:8443" {
		t.Errorf("gateway asked %q, want it applied without addresses", w.gateway.asked)
	}
	if c := w.cond(resource.HTTPSGatewayReady); !strings.Contains(c.Message, "up timed out") {
		t.Errorf("GatewayReady = %q, want the timeout said", c.Message)
	}
}

func TestHTTPSReconciler_GatewayAddresses(t *testing.T) {
	answer, fail := []string{"100.64.0.53"}, error(nil)
	asked := []string{}
	var opts *reconcile.HTTPSReconcilerOptions
	w := newHTTPSWorld(t, func(o *reconcile.HTTPSReconcilerOptions) {
		o.GatewayAddresses = func(_ context.Context, domain string) ([]string, error) {
			asked = append(asked, domain)
			return answer, fail
		}
		opts = o
	})
	w.turnOn()
	last := func() string { return w.gateway.asked[len(w.gateway.asked)-1] }
	if !strings.HasSuffix(last(), "|100.64.0.53") || !slices.Contains(asked, testDomain) {
		t.Fatalf("gateway asked %q (addresses asked for %v), want the record's address", last(), asked)
	}
	if c := w.cond(resource.HTTPSGatewayReady); !strings.Contains(c.Message, "it takes connections on 100.64.0.53 itself") {
		t.Errorf("GatewayReady = %q, want the address named", c.Message)
	}
	if st := w.setting().Status; !slices.Equal(st.GatewayAddresses, []string{"100.64.0.53"}) || st.GatewayDomain != testDomain {
		t.Errorf("status addresses = %q for %q", st.GatewayAddresses, st.GatewayDomain)
	}

	// The records move: followed at the next re-ensure.
	answer = []string{"192.168.1.22"}
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	w.pass()
	if !strings.HasSuffix(last(), "|192.168.1.22") {
		t.Errorf("after the records moved: gateway asked %q", last())
	}

	// The resolver fails: the last answer is kept.
	timeout := func(port int) error {
		return fmt.Errorf("resolve %s: %w", testDomain, &net.DNSError{Name: testDomain, IsTimeout: true,
			Err: fmt.Sprintf("read udp 127.0.0.1:%d->127.0.0.53:53: i/o timeout", port)})
	}
	answer, fail = nil, timeout(54321)
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	w.pass()
	if !strings.HasSuffix(last(), "|192.168.1.22") {
		t.Errorf("resolver failed: gateway asked %q, want the last answer kept", last())
	}
	want := "couldn't be read (looking " + testDomain + " up timed out), so it keeps 192.168.1.22"
	if c := w.cond(resource.HTTPSGatewayReady); !strings.Contains(c.Message, want) {
		t.Errorf("GatewayReady = %q, want %q", c.Message, want)
	}
	// The same trouble again, from another source port: nothing new written.
	changed := w.store.changed
	fail = timeout(40001)
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	w.pass()
	if w.store.changed != changed {
		t.Errorf("a second timeout from another port changed the status %d times, want none", w.store.changed-changed)
	}
	// Any other error is shown as it is.
	if got := reconcile.LookupTroubleForTest(errors.New("read this machine's addresses: boom")); got != "read this machine's addresses: boom" {
		t.Errorf("lookupTrouble(other) = %q", got)
	}
	if got := reconcile.LookupTroubleForTest(&net.DNSError{Name: "x.test", IsNotFound: true, Err: "no such host"}); got != "x.test doesn't resolve" {
		t.Errorf("lookupTrouble(not found) = %q", got)
	}

	// After a restart the memory is empty: the stored status's addresses
	// are kept through a failed look, not taken off the gateway.
	w.r = reconcile.NewHTTPSReconciler(*opts)
	w.pass()
	if !strings.HasSuffix(last(), "|192.168.1.22") {
		t.Errorf("restarted, resolver failing: gateway asked %q, want the stored addresses", last())
	}
	// A look that answers none of the Node's addresses: none are passed, and the condition says so.
	fail, answer = nil, []string{}
	w.now = w.now.Add(reconcile.DefaultHTTPSReensure)
	w.pass()
	if last() != testDomain+"|serendip-wildcard|192.168.65.254:8443" {
		t.Errorf("the records name none of the Node's addresses: gateway asked %q", last())
	}
	if c := w.cond(resource.HTTPSGatewayReady); !strings.Contains(c.Message, "name none of this machine's addresses") {
		t.Errorf("GatewayReady = %q, want it said none are named", c.Message)
	}

	// HTTPS off: no addresses are asked for or passed.
	n := len(asked)
	w.put(resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}, nil)
	w.pass()
	if last() != "||:0" || len(asked) != n {
		t.Errorf("HTTPS off: gateway asked %q, addresses asked %d more times", last(), len(asked)-n)
	}
	if st := w.setting().Status; len(st.GatewayAddresses) != 0 || st.GatewayDomain != "" {
		t.Errorf("HTTPS off: status addresses = %q for %q, want none", st.GatewayAddresses, st.GatewayDomain)
	}
}
