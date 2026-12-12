package ops

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// serverTokenFile is the cluster's server token on a control-plane
// member: a new member joins with it (T001, U2: a bootstrap token is
// refused for a server).
const serverTokenFile = "/var/lib/rancher/k3s/server/token"

// stateDB is a single-server cluster's SQLite datastore.
const stateDB = "/var/lib/rancher/k3s/server/db/state.db"

// readServerToken reads the server token on a control-plane member, for
// an approved plan step's server join (spec 031 plan decision 7). Like a
// join token it goes to serendipd's memory in the outcome only.
func (h Host) readServerToken(_ context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	forNode, err := param(op.Spec.Params, "forNode")
	if err != nil {
		return run.Outcome{}, err
	}
	if !idRE.MatchString(forNode) {
		return run.Outcome{}, errors.New("the forNode parameter isn't a Node ID")
	}
	if h.installed() != installServer {
		return run.Outcome{}, errors.New("only a control-plane member holds the server token, and this machine isn't one")
	}
	b, err := os.ReadFile(h.path(serverTokenFile))
	token := strings.TrimSpace(string(b))
	markToken(s, token)
	if err != nil {
		// The error names the path and the cause, never the content.
		return run.Outcome{}, fmt.Errorf("read the server token: %w", err)
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return run.Outcome{}, errors.New("read the server token: the file holds no token")
	}
	s.Progress("read the server token for Node " + forNode)
	return run.Outcome{JoinToken: token}, nil
}

// verifyReadServerToken: as with a join token, only the step that asked
// can take the hand-over; it asks again.
func (h Host) verifyReadServerToken(context.Context, client.Operation, *run.Session) (run.Outcome, error) {
	return run.Outcome{}, notDone("a token read before the restart can't be handed over; the step asks again")
}

// settingValueRE is a setting's value as it may go on K3s's command line:
// no blank or quote (the installer splits INSTALL_K3S_EXEC on blanks).
var settingValueRE = regexp.MustCompile(`^[A-Za-z0-9.,:/_-]{1,255}$`)

// notFlags are settings that aren't server flags: the CNI comes with the
// cluster's HelmChart, which the cluster already runs.
var notFlags = []string{"cni"}

// parseSettings reads a settings line ("name=value …", as adopt reports
// it). Only allowlisted names are taken: the line becomes flags.
func parseSettings(line string) (Settings, error) {
	s := Settings{}
	if line == "" {
		return s, nil
	}
	for _, kv := range strings.Split(line, " ") {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !(allowed(name) || slices.Contains(notFlags, name)) || !settingValueRE.MatchString(value) {
			return nil, fmt.Errorf("the settings parameter has %q, which isn't a cluster setting this agent passes on", kv)
		}
		if _, dup := s[name]; dup {
			return nil, fmt.Errorf("the settings parameter names %s twice", name)
		}
		if !takesValue(name) && !slices.Contains(notFlags, name) && value != "true" {
			return nil, fmt.Errorf("the settings parameter's %s is a switch: only true", name)
		}
		s[name] = value
	}
	return s, nil
}

// flags are the settings as K3s server flags, in name order.
func (s Settings) flags() []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(s)) {
		switch {
		case slices.Contains(notFlags, n):
		case takesValue(n):
			out = append(out, "--"+n+"="+s[n])
		default:
			out = append(out, "--"+n)
		}
	}
	return out
}

// withoutNotFlags is s without the settings a server's own files don't
// show.
func (s Settings) withoutNotFlags() Settings {
	c := maps.Clone(s)
	for _, n := range notFlags {
		delete(c, n)
	}
	return c
}

// serverJoin is a joinServer operation's parameters.
type serverJoin struct {
	joinParams
	settings Settings
}

func readServerJoin(p map[string]string) (serverJoin, error) {
	jp, err := readJoinParams(p)
	if err != nil {
		return serverJoin{}, err
	}
	set, err := parseSettings(p["settings"])
	if err != nil {
		return serverJoin{}, err
	}
	return serverJoin{jp, set}, nil
}

// serverEnvFor is the install's environment for a server join (spec 031
// plan decision 9, path 3): the cluster's version and address, the server
// token, and the cluster's settings as flags.
func serverEnvFor(j serverJoin, token string) []string {
	exec := []string{"server"}
	if j.address != "" {
		exec = append(exec, "--node-ip="+j.address)
	}
	exec = append(exec, j.settings.flags()...)
	return []string{
		"INSTALL_K3S_VERSION=" + j.version,
		"K3S_URL=" + j.server,
		"K3S_TOKEN=" + token,
		"INSTALL_K3S_EXEC=" + strings.Join(exec, " "),
	}
}

// joinServer installs K3s as a new control-plane member of the cluster
// with the cluster's settings, then checks it as decision 9 and
// Amendment 1 have it. An empty token is refused before anything runs:
// a server join without one quietly starts a cluster of its own (T001).
// A worker isn't promoted in place: the plan has it leave first.
func (h Host) joinServer(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	token := s.JoinToken
	if token == "" {
		return run.Outcome{}, errors.New("refused: no server token came with the operation (a join without one could start a separate cluster)")
	}
	markToken(s, token)
	j, err := readServerJoin(op.Spec.Params)
	if err != nil {
		return run.Outcome{}, err
	}
	switch kind := h.installed(); kind {
	case installAgent, installUnknown:
		return run.Outcome{}, fmt.Errorf("this machine already holds %s of K3s; it leaves the cluster before it joins as a control-plane member", kind)
	case installServer:
		joined, err := h.joinedServer(serverEnv)
		if err != nil || joined != j.server {
			return run.Outcome{}, errors.New("this machine already runs a control-plane member that wasn't joined to this cluster; it isn't installed over")
		}
		out, err := h.checkServer(ctx, j)
		if err == nil {
			s.Progress("already a Ready control-plane member of the cluster; nothing to install")
			return out, nil
		}
		if h.active(ctx, serverService) {
			return run.Outcome{}, fmt.Errorf("a running control-plane member of this cluster is here and doesn't check out (%v); it isn't installed over", err)
		}
		s.Progress("a stopped control-plane install for this cluster is here (" + err.Error() + "); running the install again")
	}

	if err := h.hostSettings(j.joinParams, s); err != nil {
		return run.Outcome{}, err
	}
	script, err := h.InstallScript(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	s.Progress("installing K3s " + j.version + " as a control-plane member of " + j.server)
	if _, err := h.Run.Run(ctx, Command{Name: "sh", Args: []string{"-s", "-"}, Env: serverEnvFor(j, token), Stdin: script,
		Secrets: tokenParts(token)}); err != nil {
		return run.Outcome{}, fmt.Errorf("install K3s as a control-plane member: %w", err)
	}
	s.Progress("installed; waiting for the Node to be Ready and a member of the datastore")
	var out run.Outcome
	var last error
	if !h.wait(ctx, func() bool { out, last = h.checkServer(ctx, j); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("the control-plane member didn't check out within %s: %w", h.ReadyWait, last)
	}
	return out, nil
}

// verifyJoinServer checks a server join claimed before a restart.
func (h Host) verifyJoinServer(ctx context.Context, op client.Operation, _ *run.Session) (run.Outcome, error) {
	j, err := readServerJoin(op.Spec.Params)
	if err != nil {
		return run.Outcome{}, err
	}
	if h.installed() != installServer {
		return run.Outcome{}, notDone("no control-plane install is here")
	}
	out, err := h.checkServer(ctx, j)
	if err != nil {
		return run.Outcome{}, notDone("%v", err)
	}
	return out, nil
}

// checkServer is a server join's check from this machine's side. The
// cluster's side (the Node and its datastore annotations seen from the
// other members) is serendipd's to check (Amendment 1). Here: joined to
// this server; the service active at the version asked; a replicated
// datastore with no SQLite file (a server whose token was empty starts
// its own SQLite cluster, T001); the cluster's settings, exactly; a
// leader and at least one other active member; the Node Ready.
func (h Host) checkServer(ctx context.Context, j serverJoin) (run.Outcome, error) {
	joined, err := h.joinedServer(serverEnv)
	if err != nil {
		return run.Outcome{}, err
	}
	if joined != j.server {
		return run.Outcome{}, fmt.Errorf("this member belongs to %s, not %s", joined, j.server)
	}
	if !h.active(ctx, serverService) {
		return run.Outcome{}, errors.New("the K3s server service isn't active")
	}
	version, err := h.clusterVersion(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	if version != j.version {
		return run.Outcome{}, fmt.Errorf("K3s %s is installed, not the cluster's %s", version, j.version)
	}
	if !h.exists(etcdDir) || h.exists(stateDB) {
		return run.Outcome{}, errors.New("this member's datastore isn't the cluster's replicated one (it may have started a cluster of its own)")
	}
	got, err := h.serverSettings()
	if err != nil {
		return run.Outcome{}, err
	}
	if want := j.settings.withoutNotFlags(); !maps.Equal(got, want) {
		return run.Outcome{}, fmt.Errorf("this member's settings (%s) aren't the cluster's (%s)", got, want)
	}
	m := h.Membership(ctx)
	switch {
	case m == nil:
		return run.Outcome{}, errors.New("the datastore's metrics can't be read yet")
	case !m.HasLeader:
		return run.Outcome{}, errors.New("the datastore has no leader")
	case m.ActivePeers < 1:
		return run.Outcome{}, errors.New("the datastore reaches no other member")
	}
	name, err := h.nodeReady(ctx)
	if err != nil {
		return run.Outcome{}, err
	}
	return run.Outcome{Result: map[string]string{"clusterVersion": version, "clusterName": name}}, nil
}

// restartCluster restarts the machine's K3s service and waits for it to
// be active and its Node Ready.
func (h Host) restartCluster(ctx context.Context, _ client.Operation, s *run.Session) (run.Outcome, error) {
	unit, err := h.service()
	if err != nil {
		return run.Outcome{}, err
	}
	s.Progress("restarting " + unit)
	if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"restart", unit}}); err != nil {
		return run.Outcome{}, fmt.Errorf("restart %s: %w", unit, err)
	}
	var last error
	if !h.wait(ctx, func() bool { last = h.checkRunning(ctx, unit); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("K3s didn't come back within %s: %w", h.ReadyWait, last)
	}
	s.Progress(unit + " is active and the Node Ready")
	return run.Outcome{}, nil
}

// verifyRestartCluster: whether the restart ran before a crash can't be
// told (K3s running proves nothing: it ran before too), so it's never
// reported done; a restart is safe to ask for again.
func (h Host) verifyRestartCluster(context.Context, client.Operation, *run.Session) (run.Outcome, error) {
	return run.Outcome{}, notDone("whether the restart ran can't be told after a restart of the agent; ask for it again")
}

// service is the machine's K3s unit.
func (h Host) service() (string, error) {
	switch kind := h.installed(); kind {
	case installServer:
		return serverService, nil
	case installAgent:
		return agentService, nil
	default:
		return "", fmt.Errorf("this machine holds %s of K3s: there's nothing to restart", kind)
	}
}

func (h Host) checkRunning(ctx context.Context, unit string) error {
	if !h.active(ctx, unit) {
		return fmt.Errorf("%s isn't active", unit)
	}
	_, err := h.nodeReady(ctx)
	return err
}
