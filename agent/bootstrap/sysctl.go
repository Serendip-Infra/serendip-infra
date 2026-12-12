package bootstrap

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CiliumSysctlPath is the kernel setting a Cilium node needs, written so
// it survives a reboot (systemd-sysctl reads /etc/sysctl.d at boot).
const CiliumSysctlPath = "/etc/sysctl.d/60-serendip-cilium.conf"

// ciliumSysctls are the settings in CiliumSysctlPath, as /proc/sys paths
// and values.
//
// net.ipv4.conf.all.accept_local=1: Cilium hands a connection to its
// Envoy proxy (an L7 policy, such as Serendip's request-visibility
// policies) by marking the packet 0x200 and TPROXYing it; the mark's
// routing table (2004) holds only `local default`. When something else
// on the host turns net.ipv4.conf.all.src_valid_mark on (tailscaled and
// wg-quick do), the kernel checks the packet's source with that mark, so
// a pod's address resolves as local, and without accept_local the packet
// is dropped as a martian: every connection to such a pod times out
// (bug #527, found on the L480 with Tailscale). Pods' interfaces already
// run with rp_filter=0, so this loosens little (RP-195).
var ciliumSysctls = []struct{ key, value string }{
	{"net/ipv4/conf/all/accept_local", "1"},
}

// CiliumSysctlFile is CiliumSysctlPath's content.
func CiliumSysctlFile() []byte {
	var b strings.Builder
	b.WriteString("# Written by serendip-agent for Cilium (bug #527): its L7 proxy's\n")
	b.WriteString("# redirected packets would be dropped as martians when another\n")
	b.WriteString("# program (Tailscale, wg-quick) turns src_valid_mark on.\n")
	for _, s := range ciliumSysctls {
		fmt.Fprintf(&b, "%s = %s\n", strings.ReplaceAll(s.key, "/", "."), s.value)
	}
	return []byte(b.String())
}

// WriteCiliumSysctls writes CiliumSysctlPath under root ("/" on a real
// host) and applies its settings now, through root's /proc/sys, so K3s's
// first start already has them. bootstrap and spec 031's join operations
// call it. Without Cilium it removes a file an earlier attempt left; the
// running value stays until the next boot.
func WriteCiliumSysctls(root string, cni CNI) error {
	full := filepath.Join(root, filepath.FromSlash(CiliumSysctlPath))
	if cni != CNICilium {
		if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("bootstrap: remove %s: %w", full, err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("bootstrap: create %s: %w", filepath.Dir(full), err)
	}
	if err := writeAtomic(full, CiliumSysctlFile()); err != nil {
		return fmt.Errorf("bootstrap: write %s: %w", full, err)
	}
	if err := os.Chmod(full, 0o644); err != nil {
		return fmt.Errorf("bootstrap: chmod %s: %w", full, err)
	}
	for _, s := range ciliumSysctls {
		p := filepath.Join(root, "proc", "sys", filepath.FromSlash(s.key))
		if err := os.WriteFile(p, []byte(s.value+"\n"), 0o644); err != nil {
			return fmt.Errorf("bootstrap: set %s: %w", strings.ReplaceAll(s.key, "/", "."), err)
		}
	}
	return nil
}
