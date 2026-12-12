package ops

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// joinParams are a join operation's parameters, checked again here:
// they go into the install's environment.
type joinParams struct {
	version, server, address string
	// cni is the cluster's network plugin, from the settings parameter
	// ("" when the primary reported none).
	cni string
}

func readJoinParams(p map[string]string) (joinParams, error) {
	var w joinParams
	var err error
	if w.version, err = param(p, "version"); err != nil {
		return w, err
	}
	if !versionRE.MatchString(w.version) {
		return w, errors.New("the version parameter isn't a K3s version")
	}
	if w.server, err = param(p, "server"); err != nil {
		return w, err
	}
	if u, err := url.Parse(w.server); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return w, errors.New("the server parameter isn't the cluster's https address")
	}
	if w.address = p["address"]; w.address != "" {
		if _, err := netip.ParseAddr(w.address); err != nil {
			return w, errors.New("the address parameter isn't an IP address")
		}
	}
	set, err := parseSettings(p["settings"])
	if err != nil {
		return w, err
	}
	w.cni = set["cni"]
	return w, nil
}

// hostSettings applies the kernel settings the cluster's network plugin
// needs before K3s starts, as bootstrap does on the first machine: with
// Cilium, accept_local (bug #527, RP-195). Another plugin needs none.
func (h Host) hostSettings(w joinParams, s *run.Session) error {
	if w.cni != string(bootstrap.CNICilium) {
		return nil
	}
	if err := bootstrap.WriteCiliumSysctls(h.Root, bootstrap.CNICilium); err != nil {
		return err
	}
	s.Progress("wrote and applied " + bootstrap.CiliumSysctlPath + " (the cluster runs Cilium)")
	return nil
}

// workerEnv is the install's environment for a worker join (spec 031 plan
// decision 9, path 2): the cluster's version, its address, the token,
// and the approved address as the node's IP.
func workerEnv(w joinParams, token string) []string {
	exec := "agent"
	if w.address != "" {
		exec += " --node-ip=" + w.address
	}
	return []string{
		"INSTALL_K3S_VERSION=" + w.version,
		"K3S_URL=" + w.server,
		"K3S_TOKEN=" + token,
		"INSTALL_K3S_EXEC=" + exec,
	}
}

// joinWorker installs K3s as a worker of the cluster, then waits for its
// Node to be Ready with no server token on the disk. A machine that
// already joined is verified, not installed again. An empty token is
// refused before anything runs: a K3s join without one can quietly start
// a cluster of its own (T001).
func (h Host) joinWorker(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	token := s.JoinToken
	if token == "" {
		return run.Outcome{}, errors.New("refused: no join token came with the operation (a join without one could start a separate cluster)")
	}
	markToken(s, token)
	w, err := readJoinParams(op.Spec.Params)
	if err != nil {
		return run.Outcome{}, err
	}
	switch kind := h.installed(); kind {
	case installServer, installUnknown:
		return run.Outcome{}, fmt.Errorf("this machine already holds %s of K3s; it can't join as a worker", kind)
	case installAgent:
		if out, err := h.checkWorker(ctx, w); err == nil {
			s.Progress("already a Ready worker of the cluster; nothing to install")
			return out, nil
		}
		s.Progress("a worker install is here but not Ready; running the install again")
	}

	if err := h.hostSettings(w, s); err != nil {
		return run.Outcome{}, err
	}
	script, err := h.InstallScript(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	s.Progress("installing K3s " + w.version + " as a worker of " + w.server)
	if _, err := h.Run.Run(ctx, Command{Name: "sh", Args: []string{"-s", "-"}, Env: workerEnv(w, token), Stdin: script,
		Secrets: tokenParts(token)}); err != nil {
		return run.Outcome{}, fmt.Errorf("install K3s as a worker: %w", err)
	}
	s.Progress("installed; waiting for the Node to be Ready")
	var out run.Outcome
	var last error
	if !h.wait(ctx, func() bool { out, last = h.checkWorker(ctx, w); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("the worker wasn't Ready within %s: %w", h.ReadyWait, last)
	}
	return out, nil
}

// verifyJoinWorker checks a join claimed before a restart: done only if
// the worker is installed, Ready and clean.
func (h Host) verifyJoinWorker(ctx context.Context, op client.Operation, _ *run.Session) (run.Outcome, error) {
	w, err := readJoinParams(op.Spec.Params)
	if err != nil {
		return run.Outcome{}, err
	}
	if h.installed() != installAgent {
		return run.Outcome{}, notDone("no worker install is here")
	}
	out, err := h.checkWorker(ctx, w)
	if err != nil {
		return run.Outcome{}, notDone("%v", err)
	}
	return out, nil
}

// checkWorker is a worker join's check (criterion 6): the agent unit
// active, the version as asked, the Node Ready as the cluster sees it
// (through the kubelet's own credentials, which reach the servers), and
// no server token on the disk.
func (h Host) checkWorker(ctx context.Context, w joinParams) (run.Outcome, error) {
	for _, f := range serverTokenFiles {
		if h.exists(f) {
			return run.Outcome{}, fmt.Errorf("a server token is on this worker's disk (%s)", f)
		}
	}
	joined, err := h.joinedServer(agentEnv)
	if err != nil {
		return run.Outcome{}, err
	}
	if joined != w.server {
		return run.Outcome{}, fmt.Errorf("this worker belongs to %s, not %s", joined, w.server)
	}
	if !h.active(ctx, agentService) {
		return run.Outcome{}, errors.New("the K3s agent service isn't active")
	}
	version, err := h.clusterVersion(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	if version != w.version {
		return run.Outcome{}, fmt.Errorf("K3s %s is installed, not the cluster's %s", version, w.version)
	}
	name, err := h.nodeReady(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	return run.Outcome{Result: map[string]string{"clusterVersion": version, "clusterName": name}}, nil
}

// nodeReady answers this machine's Node name if the cluster shows it
// Ready, read through the kubelet's own credentials (a Node may read
// itself), which reach the servers.
func (h Host) nodeReady(ctx context.Context) (string, error) {
	name, err := h.nodeName()
	if err != nil {
		return "", err
	}
	ready, err := h.Run.Run(ctx, Command{Name: k3sBin, Args: []string{"kubectl", "--kubeconfig", kubeletConfig,
		"get", "node", name, "-o", `jsonpath={.status.conditions[?(@.type=="Ready")].status}`}})
	if err != nil {
		return "", fmt.Errorf("read Node %s from the cluster: %w", name, err)
	}
	if strings.TrimSpace(ready) != "True" {
		return "", fmt.Errorf("Node %s isn't Ready yet", name)
	}
	return name, nil
}

// agentEnv and serverEnv are where K3s's installer keeps a joined
// machine's K3S_URL and token (root-only).
const (
	agentEnv  = "/etc/systemd/system/k3s-agent.service.env"
	serverEnv = "/etc/systemd/system/k3s.service.env"
)

// errNoJoinedServer: the environment file names no cluster address (a
// cluster's first server).
var errNoJoinedServer = errors.New("the install's environment names no cluster address")

// joinedServer is the cluster address the machine was installed with,
// from the installer's environment file (KEY='value' lines). Only the
// K3S_URL line is read: the file also holds the token.
func (h Host) joinedServer(envFile string) (string, error) {
	b, err := os.ReadFile(h.path(envFile))
	if err != nil {
		return "", fmt.Errorf("read the install's cluster address: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "K3S_URL="); ok {
			return unquote(strings.TrimSpace(v)), nil
		}
	}
	return "", errNoJoinedServer
}
