package reconcile

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
)

// RecordAddresses answers which of node's addresses domain's records name
// (GatewayTLS.Addresses): the addresses domain and identity.<domain> (a
// name under it, standing for *.domain's record) resolve to, kept when
// they're one of node's and can be a gateway's own address (not loopback,
// link-local, multicast or unspecified). Sorted, without repeats. A name
// that doesn't resolve is an error, so a caller can keep its last answer
// through a resolver's failure.
func RecordAddresses(ctx context.Context, lookup func(ctx context.Context, host string) ([]netip.Addr, error),
	node []netip.Addr, domain string) ([]string, error) {
	mine := make(map[netip.Addr]bool, len(node))
	for _, a := range node {
		mine[a.Unmap()] = true
	}
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	for _, name := range []string{domain, "identity." + domain} {
		got, err := lookup(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", name, err)
		}
		for _, a := range got {
			a = a.Unmap()
			if !mine[a] || seen[a] || !gatewayAddress(a) {
				continue
			}
			seen[a] = true
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b netip.Addr) int { return a.Compare(b) })
	strs := make([]string, len(out))
	for i, a := range out {
		strs[i] = a.String()
	}
	return strs, nil
}

// gatewayAddress says whether a can be one the gateway takes connections
// on for other machines.
func gatewayAddress(a netip.Addr) bool {
	return a.IsValid() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsLinkLocalMulticast() &&
		!a.IsMulticast() && !a.IsUnspecified() && !a.IsInterfaceLocalMulticast()
}
