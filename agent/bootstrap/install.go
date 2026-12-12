package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

// DefaultVersion is the K3s stable-channel release researched for this
// spec (2026-09-26) -- explicit pinning rather than relying on the
// installer's own unset-env "resolve against stable channel" behavior,
// for reproducibility (specs/005-k3s-bootstrap/spec.md).
const DefaultVersion = "v1.36.4+k3s1"

// installScriptURL is the official K3s install script -- this package
// never reimplements install logic (constitution rule 10: integrate,
// don't rebuild).
const installScriptURL = "https://get.k3s.io"

// InstallOptions configures Install.
type InstallOptions struct {
	// Version is set as INSTALL_K3S_VERSION. Defaults to DefaultVersion
	// if empty.
	Version string
	// CNI picks the pod network. The zero value is CNIDefault (K3s's
	// Flannel); serendip-agent's --cni defaults to CNICilium.
	CNI CNI
}

// InstallEnv returns the exact env vars Install would set -- the single
// source of truth both `--dry-run` and the real Install path read from,
// so the printed dry-run summary can never drift from what actually
// runs.
func InstallEnv(opts InstallOptions) []string {
	version := opts.Version
	if version == "" {
		version = DefaultVersion
	}
	env := []string{"INSTALL_K3S_VERSION=" + version}
	if args := k3sServerArgs(opts.CNI); len(args) > 0 {
		env = append(env, "INSTALL_K3S_EXEC=server "+strings.Join(args, " "))
	}
	return env
}

// Install downloads the official get.k3s.io script via net/http and
// pipes it to `sh -s -` with InstallEnv(opts) set on the command's
// environment -- not a shell pipeline string ("curl | sh"), so there's
// no shell-quoting ambiguity and download errors are distinguishable
// from install-script execution errors.
//
// Manifests(opts) and the bundled-ingress drop-in are written after the
// download and before the script runs, so K3s's first start already has them (with Cilium, the node only
// becomes Ready once K3s's Helm controller has installed the chart), and
// a failed download leaves the host unchanged. With Cilium, the kernel
// settings it needs (CiliumSysctlPath) are written and applied then too.
func Install(ctx context.Context, opts InstallOptions) error {
	script, err := InstallScript(ctx)
	if err != nil {
		return err
	}
	if err := prepare("/", opts); err != nil {
		return err
	}
	if err := WriteCiliumSysctls("/", opts.CNI); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "sh", "-s", "-")
	cmd.Stdin = bytes.NewReader(script)
	cmd.Env = append(os.Environ(), InstallEnv(opts)...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("bootstrap: run install script: %w", err)
	}
	return nil
}

// prepare writes what K3s's first start must already find, under root:
// the manifests, and the drop-in that keeps K3s's bundled Traefik from
// ever starting (spec 037).
func prepare(root string, opts InstallOptions) error {
	if err := writeManifests(root, opts); err != nil {
		return err
	}
	_, err := WriteBundledIngressDropIn(root)
	return err
}

// maxInstallScript bounds the install script read into memory (it's
// about 40 KB).
const maxInstallScript = 4 << 20

// InstallScript downloads the official get.k3s.io script. Install and
// the resident agent's join operations (agent/ops) both run it, piped to
// `sh -s -`, with their own environment.
func InstallScript(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, installScriptURL, nil)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: build install script request: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bootstrap: download install script: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bootstrap: download install script: unexpected status %d", resp.StatusCode)
	}
	script, err := io.ReadAll(io.LimitReader(resp.Body, maxInstallScript+1))
	if err != nil {
		return nil, fmt.Errorf("bootstrap: download install script: %w", err)
	}
	if len(script) > maxInstallScript || len(script) == 0 {
		return nil, fmt.Errorf("bootstrap: download install script: %d bytes, not a script", len(script))
	}
	return script, nil
}
