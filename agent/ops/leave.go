package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// ciliumFiles are the CNI files K3s's uninstall leaves behind with Cilium
// (operations.md, "Uninstalling K3s with Cilium"; RP-083).
var ciliumFiles = []string{
	"/etc/cni/net.d/05-cilium.conflist",
	"/opt/cni/bin/cilium-cni",
	"/opt/cni/bin/loopback",
}

// ciliumMount is Cilium's cgroup mount: only a reboot clears it, with the
// BPF maps pinned beside it.
const ciliumMount = "/run/cilium"

// controlPlaneUnits are where serendipd's service is installed: a machine
// with one runs Serendip's control plane, whether or not it answers now.
var controlPlaneUnits = []string{
	"/etc/systemd/system/serendipd.service",
	"/usr/lib/systemd/system/serendipd.service",
	"/lib/systemd/system/serendipd.service",
}

// ciliumLinkRE are the links Cilium makes: its own (cilium_host and
// cilium_net, a veth pair, and cilium_vxlan), its health endpoint's, and
// each pod's ("lxc" and a hex suffix), not an LXC host's own links.
var ciliumLinkRE = regexp.MustCompile(`^(cilium_[a-z0-9_]+|lxc_health|lxc[0-9a-f]{6,})$`)

// leave uninstalls K3s from the machine with the uninstaller for its
// role, then clears Cilium's leftovers (spec 031 plan decision 12). It
// refuses on the machine that runs Serendip's control plane, and when the
// install isn't the role it was asked to leave. Run again on a machine
// already uninstalled, it only clears what's left.
func (h Host) leave(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	role, err := param(op.Spec.Params, "role")
	if err != nil {
		return run.Outcome{}, err
	}
	// Two signals: a live answer, or serendipd's unit (a control plane
	// that's slow or restarting doesn't answer within a second).
	if h.Instance(ctx) != "" || slices.ContainsFunc(controlPlaneUnits, h.exists) {
		return run.Outcome{}, errors.New("refused: Serendip's control plane runs on this machine, so it can't leave the cluster")
	}
	script := ""
	switch kind := h.installed(); {
	case kind == installServer && role == "controlPlane":
		script = bootstrap.UninstallScriptPath
	case kind == installAgent && role == "worker":
		script = bootstrap.AgentUninstallScriptPath
	case kind == installNone:
		s.Progress("K3s isn't installed here; clearing what's left")
	case kind == installUnknown:
		return run.Outcome{}, errors.New("K3s's binary is here but neither its server nor its agent unit: uninstall it by hand (operations.md)")
	default:
		return run.Outcome{}, fmt.Errorf("asked to leave as %s, but this machine holds %s of K3s", role, kind)
	}
	if script != "" {
		if !h.exists(script) {
			return run.Outcome{}, fmt.Errorf("K3s's uninstaller %s is missing", script)
		}
		s.Progress("uninstalling K3s (" + script + ")")
		if _, err := h.Run.Run(ctx, Command{Name: script}); err != nil {
			return run.Outcome{}, fmt.Errorf("uninstall K3s: %w", err)
		}
	}
	if h.installed() != installNone {
		return run.Outcome{}, errors.New("K3s is still installed after its uninstaller ran")
	}
	if err := h.clearCilium(ctx, s); err != nil {
		return run.Outcome{}, err
	}
	return run.Outcome{Result: map[string]string{"leftovers": h.leftovers(ctx)}}, nil
}

// verifyLeave: done when K3s is gone; it reports what's left without
// clearing it.
func (h Host) verifyLeave(ctx context.Context, _ client.Operation, _ *run.Session) (run.Outcome, error) {
	if kind := h.installed(); kind != installNone {
		return run.Outcome{}, notDone("K3s is still installed here (%s)", kind)
	}
	return run.Outcome{Result: map[string]string{"leftovers": h.leftovers(ctx)}}, nil
}

// clearCilium removes Cilium's CNI files, its network links and its
// iptables rules. The cgroup mount and the pinned BPF maps stay until a
// reboot (reported as leftovers): unmounting under a running system is
// not worth the risk.
func (h Host) clearCilium(ctx context.Context, s *run.Session) error {
	for _, f := range ciliumFiles {
		if err := os.Remove(h.path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", f, err)
		}
	}
	links, err := h.ciliumLinks(ctx)
	if err != nil {
		return err
	}
	for _, l := range links {
		if _, err := h.Run.Run(ctx, Command{Name: "ip", Args: []string{"link", "delete", l}}); err != nil {
			// A veth pair goes as one: the other end is gone already.
			now, lerr := h.ciliumLinks(ctx)
			if lerr != nil || slices.Contains(now, l) {
				return fmt.Errorf("remove link %s: %w", l, err)
			}
		}
	}
	if len(links) > 0 {
		s.Progress(fmt.Sprintf("removed the network links Cilium left (%d)", len(links)))
	}
	for _, tool := range []string{"iptables", "ip6tables"} {
		rules, err := h.Run.Run(ctx, Command{Name: tool + "-save"})
		switch {
		case errors.Is(err, exec.ErrNotFound):
			continue // that family's tools aren't here
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return fmt.Errorf("read the %s rules: %w", tool, err)
		}
		delta, n := ciliumDelta(rules)
		if n == 0 {
			continue
		}
		// Only Cilium's chains and the jumps to them go; every other
		// tool's rules stay as they are (--noflush).
		if _, err := h.Run.Run(ctx, Command{Name: tool + "-restore", Args: []string{"--noflush", "-w"}, Stdin: []byte(delta)}); err != nil {
			return fmt.Errorf("remove Cilium's %s rules: %w", tool, err)
		}
		s.Progress(fmt.Sprintf("removed Cilium's %s chains and the rules that jump to them (%d)", tool, n))
	}
	return nil
}

// ciliumLinks lists the network links Cilium makes.
func (h Host) ciliumLinks(ctx context.Context) ([]string, error) {
	out, err := h.Run.Run(ctx, Command{Name: "ip", Args: []string{"-o", "link", "show"}})
	if err != nil {
		return nil, fmt.Errorf("list network links: %w", err)
	}
	var links []string
	for _, line := range strings.Split(out, "\n") {
		// "4: cilium_host@cilium_net: <…> mtu …"
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimSuffix(f[1], ":"), "@")
		if ciliumLinkRE.MatchString(name) {
			links = append(links, name)
		}
	}
	return links, nil
}

// ciliumChain reports whether an iptables chain is Cilium's.
func ciliumChain(c string) bool {
	return strings.HasPrefix(c, "CILIUM_") || strings.HasPrefix(c, "OLD_CILIUM_")
}

// ciliumDelta turns an iptables-save ruleset into the iptables-restore
// --noflush input that removes Cilium's part of it: each rule in another
// chain that jumps to a Cilium chain is deleted, then Cilium's chains are
// flushed and deleted. It answers the input and how many rules and chains
// it removes (0: nothing of Cilium's).
func ciliumDelta(rules string) (string, int) {
	var out strings.Builder
	total := 0
	table := ""
	var dels, chains []string
	flush := func() {
		if table != "" && len(dels)+len(chains) > 0 {
			out.WriteString("*" + table + "\n")
			for _, d := range dels {
				out.WriteString(d + "\n")
			}
			for _, c := range chains {
				out.WriteString("-F " + c + "\n")
			}
			for _, c := range chains {
				out.WriteString("-X " + c + "\n")
			}
			out.WriteString("COMMIT\n")
			total += len(dels) + len(chains)
		}
		dels, chains = nil, nil
	}
	for _, line := range strings.Split(rules, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "*"):
			flush()
			table = line[1:]
		case line == "COMMIT":
			flush()
			table = ""
		case strings.HasPrefix(line, ":"):
			if c, _, _ := strings.Cut(line[1:], " "); ciliumChain(c) {
				chains = append(chains, c)
			}
		case strings.HasPrefix(line, "-A "):
			f := strings.Fields(line)
			if len(f) < 2 || ciliumChain(f[1]) {
				continue // flushed with its chain
			}
			for i := 2; i+1 < len(f); i++ {
				if (f[i] == "-j" || f[i] == "-g") && ciliumChain(f[i+1]) {
					dels = append(dels, "-D"+line[2:])
					break
				}
			}
		}
	}
	flush()
	return out.String(), total
}

// leftovers says what's left of Cilium (some of it only a reboot
// clears), or "none".
func (h Host) leftovers(ctx context.Context) string {
	var left []string
	for _, f := range ciliumFiles {
		if h.exists(f) {
			left = append(left, f)
		}
	}
	if links, err := h.ciliumLinks(ctx); err != nil {
		left = append(left, "network links not checked ("+err.Error()+")")
	} else if len(links) > 0 {
		left = append(left, fmt.Sprintf("%d Cilium network links", len(links)))
	}
	for _, tool := range []string{"iptables", "ip6tables"} {
		if rules, err := h.Run.Run(ctx, Command{Name: tool + "-save"}); err == nil {
			if _, n := ciliumDelta(rules); n > 0 {
				left = append(left, fmt.Sprintf("%d Cilium %s chains and rules", n, tool))
			}
		}
	}
	if mounts, err := os.ReadFile(h.path("/proc/mounts")); err == nil {
		for _, line := range strings.Split(string(mounts), "\n") {
			if f := strings.Fields(line); len(f) > 1 && strings.HasPrefix(f[1], ciliumMount) {
				left = append(left, ciliumMount+" mounted and Cilium's BPF maps (a reboot clears them)")
				break
			}
		}
	}
	if len(left) == 0 {
		return "none"
	}
	return strings.Join(left, "; ")
}
