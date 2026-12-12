package run

import (
	"context"
	"net"
	"testing"
)

// TestReachesPrimary dials the cluster API's port on the agent channel's
// host from each usable address (spec 031 T026: the agent reported no
// check, so every join was refused as unable to reach the primary).
func TestReachesPrimary(t *testing.T) {
	ctx := context.Background()

	// Loopback is skipped as a source, so a host on 127.0.0.1 is dialled
	// from no address: nil, not a false "can't reach".
	if got := ReachesPrimary(ctx, "http://127.0.0.1:8089", []string{"127.0.0.1/8", "fe80::1%eth0/64"}); got != nil {
		t.Errorf("loopback and zoned sources = %v, want nil", got)
	}
	if got := ReachesPrimary(ctx, "not a url\x7f", []string{"10.0.0.4/24"}); got != nil {
		t.Errorf("a bad server URL = %v, want nil", got)
	}
	if got := ReachesPrimary(ctx, "http://127.0.0.1:8089", nil); got != nil {
		t.Errorf("no addresses = %v, want nil", got)
	}
	// 192.0.2.1 (TEST-NET-1) isn't this host's: binding to it fails, so
	// it's reported unreachable, keyed by the bare address.
	got := ReachesPrimary(ctx, "http://127.0.0.1:8089", []string{"192.0.2.1/24"})
	if ok, found := got["192.0.2.1"]; !found || ok {
		t.Errorf("a foreign source = %v, want 192.0.2.1 false", got)
	}
}

// TestReachesPrimaryAnswers checks a reachable primary through a source
// the host has: the loopback check's own rule is bypassed by dialling a
// non-loopback local address when the host has one.
func TestReachesPrimaryAnswers(t *testing.T) {
	var local net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			local = n.IP
			break
		}
	}
	if local == nil {
		t.Skip("no non-loopback IPv4 address here")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(local.String(), ClusterAPIPort))
	if err != nil {
		t.Skipf("port %s is busy here: %v", ClusterAPIPort, err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	got := ReachesPrimary(context.Background(), "http://"+local.String()+":8089", []string{local.String() + "/24"})
	if !got[local.String()] {
		t.Errorf("reaches = %v, want %s true", got, local)
	}
}
