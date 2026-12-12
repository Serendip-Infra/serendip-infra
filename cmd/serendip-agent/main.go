// Command serendip-agent is the node agent: hardware/environment
// discovery, local node identity, self-registration against a Serendip
// control plane's /v1/nodes API (spec 004), and, since spec 031, joining
// a control plane with an invitation and running resident
// (`serendip-agent run`). Lives outside Kubernetes (agent/CLAUDE.md).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/discover"
	"github.com/serendip-infra/serendip-infra/agent/identity"
	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	err := run(os.Args[1:])
	if errors.Is(err, agentrun.ErrRevoked) {
		fmt.Fprintln(os.Stderr, "serendip-agent:", err)
		os.Exit(agentrun.ExitRevoked)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "serendip-agent:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}

	switch args[0] {
	case "discover":
		return runDiscover(args[1:])
	case "register":
		return runRegister(args[1:])
	case "bootstrap":
		return runBootstrap(args[1:])
	case "join":
		return runJoin(args[1:])
	case "run":
		return runResident(args[1:])
	case "version":
		fmt.Println(version)
		return nil
	default:
		usage()
		os.Exit(2)
		return nil
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: serendip-agent <discover|register|bootstrap|join|run|version> [flags]")
}

// runDiscover prints discovered facts as JSON to stdout. No network
// call -- always safe (agent/CLAUDE.md: "discovery is always
// safe/read-only").
func runDiscover(args []string) error {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := discover.Discover(context.Background())
	if err != nil {
		return fmt.Errorf("discover: %w", err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

// runRegister discovers this host's hardware facts and upserts its Node
// resource against the given control plane. Neither this nor discover
// needs --confirm (agent/CLAUDE.md's --confirm gate is for *host*
// mutations -- installing K3s, formatting a disk; register mutates the
// control plane's data, not the local host).
func runRegister(args []string) error {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	controlPlaneURL := fs.String("control-plane-url", "", "base URL of the Serendip control plane (required)")
	token := fs.String("token", "", "bearer token for control-plane auth (required)")
	name := fs.String("name", "", "node name (default: this host's hostname)")
	// Default resolution order matches cmd/serendipd's SERENDIP_DB_PATH/
	// SERENDIP_ADDR pattern: flag > env var > hardcoded fallback.
	// specs/004-bootstrap-agent/plan.md's resolved decision names
	// SERENDIP_AGENT_STATE_DIR explicitly -- T009's holistic review
	// caught that this env var had never actually been wired up despite
	// being a recorded design decision.
	defaultStateDir := "/var/lib/serendip/agent"
	if v := os.Getenv("SERENDIP_AGENT_STATE_DIR"); v != "" {
		defaultStateDir = v
	}
	stateDir := fs.String("state-dir", defaultStateDir, "directory for persisted agent state (env: SERENDIP_AGENT_STATE_DIR)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *controlPlaneURL == "" || *token == "" {
		return fmt.Errorf("register: --control-plane-url and --token are required")
	}

	nodeName := *name
	if nodeName == "" {
		hostname, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("register: determine hostname: %w", err)
		}
		nodeName = hostname
	}

	nodeID, err := identity.Load(*stateDir)
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}

	res, err := discover.Discover(context.Background())
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}

	status := client.NodeStatusWire{
		CPUCores:              res.CPUCores,
		MemoryBytes:           res.MemoryBytes,
		DiskType:              res.DiskType,
		DiskBytes:             res.DiskBytes,
		NetworkMbps:           res.NetworkMbps,
		VirtualizationSupport: res.VirtualizationSupport,
	}

	c := client.New(*controlPlaneURL, *token)
	node, err := c.Upsert(context.Background(), nodeID, nodeName, status)
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}

	fmt.Printf("registered node %s (id=%s, resourceVersion=%d)\n",
		node.Metadata.Name, node.Metadata.ID, node.Metadata.ResourceVersion)
	return nil
}

// runBootstrap drives a real K3s single-node install/uninstall --
// the one host-mutating operation in this whole binary
// (specs/005-k3s-bootstrap/plan.md). --dry-run always works, no root
// required, no changes made. Without --confirm, both the install and
// uninstall paths print the same dry-run summary and return an error
// rather than mutating anything (agent/CLAUDE.md's hard rule).
func runBootstrap(args []string) error {
	fs := flag.NewFlagSet("bootstrap", flag.ExitOnError)
	dryRun := fs.Bool("dry-run", false, "print what would run, without making any changes (always safe, no root required)")
	confirm := fs.Bool("confirm", false, "required to actually install or uninstall -- host mutation gate")
	uninstall := fs.Bool("uninstall", false, "uninstall k3s instead of installing it")
	version := fs.String("version", bootstrap.DefaultVersion, "k3s version to install (INSTALL_K3S_VERSION)")
	cniFlag := fs.String("cni", string(bootstrap.CNICilium), "pod network: cilium (recommended; request metrics, flows and policy need it) or default (K3s's Flannel)")
	timeout := fs.Duration("timeout", 0, "how long to wait for the node to become Ready after install (default 10m with --cni cilium, 5m otherwise)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// --cni means nothing to --uninstall; it isn't checked there.
	cni := bootstrap.CNIDefault
	if !*uninstall {
		var err error
		if cni, err = bootstrap.ParseCNI(*cniFlag); err != nil {
			return err
		}
	}
	if *timeout == 0 {
		// With Cilium the node is Ready only once its images are pulled
		// and running (about 7 minutes cold, RP-083).
		*timeout = 5 * time.Minute
		if cni == bootstrap.CNICilium {
			*timeout = 10 * time.Minute
		}
	}

	opts := bootstrap.InstallOptions{Version: *version, CNI: cni}

	if *dryRun {
		printBootstrapPlan(opts, *uninstall)
		return nil
	}
	if !*confirm {
		printBootstrapPlan(opts, *uninstall)
		return fmt.Errorf("bootstrap: refusing to make host changes without --confirm")
	}

	ctx := context.Background()

	if *uninstall {
		if err := bootstrap.CheckLinux(); err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		if err := bootstrap.CheckRoot(); err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
		if err := bootstrap.Uninstall(ctx); err != nil {
			return err
		}
		fmt.Println("bootstrap: k3s uninstalled")
		return nil
	}

	if err := bootstrap.CheckLinux(); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	if err := bootstrap.CheckRoot(); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	if warning, err := bootstrap.CheckSystemd(); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	} else if warning != "" {
		fmt.Fprintln(os.Stderr, "bootstrap: warning:", warning)
	}
	if warning, err := bootstrap.CheckIPTablesMode(); err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	} else if warning != "" {
		fmt.Fprintln(os.Stderr, "bootstrap: warning:", warning)
	}
	if warning := bootstrap.CheckKernelForCNI(opts.CNI); warning != "" {
		fmt.Fprintln(os.Stderr, "bootstrap: warning:", warning)
	}
	fmt.Printf("bootstrap: waiting up to %s for the node to become Ready\n", *timeout)

	// Install's own timeout is separate from --timeout (which is
	// documented as, and only applies to, the post-install Ready-wait
	// budget) -- a fixed, generous bound so a stalled script/binary
	// download can't hang bootstrap --confirm indefinitely with only
	// Ctrl-C as an escape (T008 holistic review finding).
	installCtx, cancelInstall := context.WithTimeout(ctx, 3*time.Minute)
	defer cancelInstall()
	if err := bootstrap.Install(installCtx, opts); err != nil {
		return err
	}
	if err := bootstrap.WaitForReady(ctx, *timeout); err != nil {
		return err
	}
	fmt.Println("bootstrap: k3s installed and ready")
	return nil
}

func printBootstrapPlan(opts bootstrap.InstallOptions, uninstall bool) {
	if uninstall {
		fmt.Println("Would run the official k3s uninstall script (/usr/local/bin/k3s-uninstall.sh).")
		fmt.Println("No changes made (dry-run, or --confirm not given).")
		return
	}
	fmt.Println("Would run the official K3s install script (https://get.k3s.io) with:")
	for _, e := range bootstrap.InstallEnv(opts) {
		fmt.Println("  " + e)
	}
	manifests := bootstrap.Manifests(opts)
	paths := make([]string, 0, len(manifests))
	for p := range manifests {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		fmt.Printf("Would first write %s (K3s's Helm controller installs it):\n", p)
		fmt.Print(string(manifests[p]))
	}
	fmt.Printf("Would first write %s (K3s's bundled Traefik stays off):\n", bootstrap.BundledIngressDropIn)
	fmt.Print(string(bootstrap.BundledIngressConfig))
	if opts.CNI == bootstrap.CNICilium {
		fmt.Printf("Would first write %s and apply it:\n", bootstrap.CiliumSysctlPath)
		fmt.Print(string(bootstrap.CiliumSysctlFile()))
	}
	// The real path warns about this too (on Linux; elsewhere nothing is read).
	if warning := bootstrap.CheckKernelForCNI(opts.CNI); warning != "" {
		fmt.Println("Warning:", warning)
	}
	fmt.Println("No changes made (dry-run, or --confirm not given).")
}
