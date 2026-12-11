package topology

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The minimums a machine needs (profiles/small-3/README.md). Memory is
// the size a machine is sold as: see hasMemory.
const (
	MinWorkerMemory       int64 = 2 << 30
	MinControlPlaneMemory int64 = 4 << 30
	MinFreeDisk           int64 = 20 << 30
)

// Finding codes: stable, for clients. Each check reports one finding,
// passed or not, so a person sees the whole list.
const (
	CodeOS               = "os"
	CodeInitSystem       = "initSystem"
	CodeArch             = "arch"
	CodeMemory           = "memory"
	CodeDisk             = "disk"
	CodeKernel           = "kernel"
	CodeClusterInstalled = "clusterInstalled"
	CodeReachesPrimary   = "reachesPrimary"
	CodeSubnet           = "subnet"
)

// Requirements are what the cluster's own components need of a machine,
// from the profile.
type Requirements struct {
	// MinKernel is the lowest kernel the cluster's network layer runs
	// on, as "major.minor". Empty: not checked.
	MinKernel string
}

// Candidate is a machine asking to join, as its agent reported it.
type Candidate struct {
	Report      resource.NodeReport
	MemoryBytes int64
	// Role is the role asked for: empty while undecided, and the checks
	// then say which roles the machine could take.
	Role resource.NodeRole
	// Address is the address it would join on: zero while undecided.
	Address netip.Addr
	// Adopting is a machine already in this cluster (the primary, or one
	// joined by hand): it isn't refused for running the cluster already,
	// and its sizes are reported, not enforced.
	Adopting bool
}

// Compatibility checks a machine against the cluster (plan decision 9).
// primary is the primary's address with its prefix, for the subnet
// check; invalid when there is no primary yet (adopting the primary).
func Compatibility(c Candidate, primary netip.Prefix, req Requirements) []resource.CompatibilityFinding {
	var out []resource.CompatibilityFinding
	add := func(code string, ok, blocking bool, format string, args ...any) {
		out = append(out, resource.CompatibilityFinding{Code: code, OK: ok, Blocking: !ok && blocking, Message: fmt.Sprintf(format, args...)})
	}
	r := c.Report

	add(CodeOS, strings.EqualFold(r.OS, "linux"), true, "operating system: %s (Linux is required)", orUnknown(r.OS))
	add(CodeInitSystem, r.InitSystem == "systemd", true, "service manager: %s (systemd is required)", orUnknown(r.InitSystem))
	add(CodeArch, archSupported(r.Arch), true, "architecture: %s (x86-64 or arm64)", orUnknown(r.Arch))

	switch {
	case !hasMemory(c.MemoryBytes, MinWorkerMemory):
		add(CodeMemory, false, !c.Adopting, "memory: %s, under the %s machine a worker needs", gb(c.MemoryBytes), gb(MinWorkerMemory))
	case c.Role == resource.NodeRoleControlPlane && !hasMemory(c.MemoryBytes, MinControlPlaneMemory):
		add(CodeMemory, false, !c.Adopting, "memory: %s, under the %s machine a control-plane member needs", gb(c.MemoryBytes), gb(MinControlPlaneMemory))
	case !hasMemory(c.MemoryBytes, MinControlPlaneMemory):
		add(CodeMemory, true, false, "memory: %s, enough for a worker; a control-plane member needs a %s machine", gb(c.MemoryBytes), gb(MinControlPlaneMemory))
	default:
		add(CodeMemory, true, false, "memory: %s", gb(c.MemoryBytes))
	}

	add(CodeDisk, r.FreeDiskBytes >= MinFreeDisk, !c.Adopting, "free disk: %s (at least %s)", gb(r.FreeDiskBytes), gb(MinFreeDisk))

	if req.MinKernel != "" {
		ok, known := kernelAtLeast(r.Kernel, req.MinKernel)
		if !known {
			add(CodeKernel, false, true, "kernel: %s can't be read (at least %s is required)", orUnknown(r.Kernel), req.MinKernel)
		} else {
			add(CodeKernel, ok, true, "kernel: %s (at least %s)", r.Kernel, req.MinKernel)
		}
	}

	switch {
	case c.Adopting:
		add(CodeClusterInstalled, true, false, "already a member of this cluster: adopted, nothing installed")
	case r.ClusterInstalled:
		add(CodeClusterInstalled, false, true, "a Kubernetes install is already on this machine: uninstall it first, or adopt the machine if it's in this cluster")
	default:
		add(CodeClusterInstalled, true, false, "no Kubernetes install present")
	}

	if !c.Adopting {
		ok, where := reaches(r.ReachesPrimary, c.Address)
		if ok {
			add(CodeReachesPrimary, true, false, "reaches the primary's cluster API from %s", where)
		} else {
			add(CodeReachesPrimary, false, true, "can't reach the primary's cluster API from %s", where)
		}
	}

	if primary.IsValid() && !c.Adopting && !subnetKnown(primary) {
		add(CodeSubnet, true, false, "the primary's address (%s) carries no subnet, as on cloud networks: whether control-plane members share one network can't be checked here, and they must", primary)
	} else if primary.IsValid() && !c.Adopting {
		addr := c.Address
		if !addr.IsValid() {
			addr = addressIn(r.Addresses, primary)
		}
		same := addr.IsValid() && primary.Masked().Contains(addr.Unmap())
		switch {
		case same:
			add(CodeSubnet, true, false, "on the primary's subnet (%s)", primary.Masked())
		case c.Role == resource.NodeRoleControlPlane:
			add(CodeSubnet, false, true, "not on the primary's subnet (%s): control-plane members must share one network", primary.Masked())
		default:
			add(CodeSubnet, false, false, "not on the primary's subnet (%s): it can join as a worker only", primary.Masked())
		}
	}
	return out
}

// Compatible reports whether no finding blocks the join.
func Compatible(fs []resource.CompatibilityFinding) bool {
	for _, f := range fs {
		if f.Blocking {
			return false
		}
	}
	return true
}

func archSupported(a string) bool {
	switch strings.ToLower(a) {
	case "amd64", "x86_64", "arm64", "aarch64":
		return true
	}
	return false
}

// kernelAtLeast compares a kernel release ("6.8.0-1015-gcp") with a
// "major.minor" minimum. known is false when the release can't be read.
func kernelAtLeast(release, min string) (ok, known bool) {
	rM, rm, ok1 := majorMinor(release)
	mM, mm, ok2 := majorMinor(min)
	if !ok1 || !ok2 {
		return false, false
	}
	return rM > mM || (rM == mM && rm >= mm), true
}

func majorMinor(v string) (int, int, bool) {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minorDigits := parts[1]
	if i := strings.IndexFunc(minorDigits, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		minorDigits = minorDigits[:i]
	}
	minor, err2 := strconv.Atoi(minorDigits)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// reaches reads the agent's preflight: from the chosen address when there
// is one, else from any address. Keys are compared as addresses, not as
// text, so "::ffff:10.0.0.4" is 10.0.0.4.
func reaches(tried map[string]bool, addr netip.Addr) (bool, string) {
	if addr.IsValid() {
		want := addr.Unmap()
		for k, ok := range tried {
			if a, err := netip.ParseAddr(k); err == nil && a.Unmap() == want {
				return ok, want.String()
			}
		}
		return false, want.String() + " (the agent didn't check from it)"
	}
	if len(tried) == 0 {
		return false, "any address (the agent reported no check)"
	}
	for _, a := range slices.Sorted(maps.Keys(tried)) {
		if tried[a] {
			return true, a
		}
	}
	return false, "any of its addresses"
}

// addressIn is the machine's first reported address on the primary's
// subnet, or the zero Addr.
func addressIn(addrs []string, primary netip.Prefix) netip.Addr {
	for _, a := range addrs {
		if p, err := ParseAddress(a); err == nil && primary.Masked().Contains(p.Addr().Unmap()) {
			return p.Addr().Unmap()
		}
	}
	return netip.Addr{}
}

// ParseAddress reads an address with its prefix length ("10.10.0.4/24").
// A bare address is taken as a host route (/32 or /128), which no other
// address shares. An IPv4 address written in IPv6 form
// ("::ffff:10.0.0.4/120") is read as the IPv4 one, so the two compare
// equal.
func ParseAddress(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		if a := p.Addr(); a.Is4In6() && p.Bits() >= 96 {
			return netip.PrefixFrom(a.Unmap(), p.Bits()-96), nil
		}
		return p, nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("topology: %q is not an address", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// subnetKnown reports whether an address's prefix says its subnet: a
// host prefix (/32, /128), as cloud networks give a machine, says
// nothing about which machines share its network (spec 031 T026, Google
// Cloud).
func subnetKnown(p netip.Prefix) bool { return p.Bits() < p.Addr().BitLen() }

// hasMemory reports whether memory the machine reports (the kernel's
// MemTotal) means a machine of at least min: the kernel and firmware
// keep part of what's installed, so a 4 GB machine reports about 3.8
// GB and an 8 GB one about 7.5 (spec 031 T026). Up to an eighth of min
// below it still counts as min.
func hasMemory(reported, min int64) bool { return reported >= min-min/8 }

func gb(b int64) string { return fmt.Sprintf("%.1f GB", float64(b)/(1<<30)) }

func orUnknown(s string) string {
	if s == "" {
		return "not reported"
	}
	return s
}
