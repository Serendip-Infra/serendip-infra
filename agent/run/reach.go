package run

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

// ClusterAPIPort is the port the primary's cluster API answers on.
const ClusterAPIPort = "6443"

// reachTimeout bounds each dial: the check runs with every heartbeat.
const reachTimeout = 2 * time.Second

// maxReachDials bounds the addresses dialled from (the report holds
// at most maxAddresses).
const maxReachDials = 8

// ReachesPrimary is the compatibility check's "reaches the primary"
// (spec 031 plan, Compatibility): it dials the primary's cluster API
// from each of the machine's addresses, in parallel, and reports
// which answered, keyed by the bare address dialled from. The primary
// is the agent channel's host: serendipd runs on the primary (the
// modular-monolith decision), so the address an agent reaches it at is
// the primary's. A TCP connection is all it checks. Nil when the
// server's URL has no host, or no address could be tried.
func ReachesPrimary(ctx context.Context, server string, addresses []string) map[string]bool {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	target := net.JoinHostPort(u.Hostname(), ClusterAPIPort)
	var from []netip.Addr
	for _, s := range addresses {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		a := p.Addr()
		if a.IsLoopback() || a.IsLinkLocalUnicast() || a.Zone() != "" {
			continue
		}
		from = append(from, a)
		if len(from) == maxReachDials {
			break
		}
	}
	if len(from) == 0 {
		return nil
	}
	out := make(map[string]bool, len(from))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range from {
		wg.Go(func() {
			d := net.Dialer{Timeout: reachTimeout, LocalAddr: &net.TCPAddr{IP: a.AsSlice()}}
			ok := false
			if c, err := d.DialContext(ctx, "tcp", target); err == nil {
				c.Close()
				ok = true
			}
			mu.Lock()
			out[a.String()] = ok
			mu.Unlock()
		})
	}
	wg.Wait()
	return out
}
