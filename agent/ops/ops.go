// Package ops holds the resident agent's operations (spec 031 plan
// decisions 7, 9, 10 and 12): each a run.Ops entry with a run and a
// verification that checks without repeating the work. Every host
// command goes through the Runner seam, so tests compare the exact
// commands against a fake.
package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// Command is one host command: the program, its arguments, the variables
// added to the agent's environment, and what it reads on stdin. Secrets
// are blanked from its stderr before any of it goes into an error.
type Command struct {
	Name    string
	Args    []string
	Env     []string
	Stdin   []byte
	Secrets []string
}

// Runner runs host commands. It answers the command's stdout; a failure's
// error carries the end of its stderr, with the command's secrets blanked
// (the session scrubs the rest before anything is sent).
type Runner interface {
	Run(ctx context.Context, c Command) (string, error)
}

// ExecRunner runs commands on this host.
type ExecRunner struct{}

const (
	// maxStderr is how much of a failed command's stderr its error keeps.
	maxStderr = 400
	// maxStdout bounds what a command may print: the ruleset and link
	// lists read are far smaller.
	maxStdout = 8 << 20
	// waitDelay is how long a cancelled command's leftover children may
	// hold its output open.
	waitDelay = 10 * time.Second
)

// inherited drops the agent's own K3s variables, so only what an
// operation sets reaches K3s's installer.
func inherited() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "K3S_") && !strings.HasPrefix(kv, "INSTALL_K3S_") {
			env = append(env, kv)
		}
	}
	return env
}

// Run runs c with os/exec: no shell between the agent and the program.
func (ExecRunner) Run(ctx context.Context, c Command) (string, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = append(inherited(), c.Env...)
	cmd.WaitDelay = waitDelay
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	stdout := &capped{max: maxStdout}
	stderr := &capped{max: 64 << 10, tail: true}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if err == nil && stdout.over {
		err = fmt.Errorf("printed more than %d bytes", maxStdout)
	}
	if err != nil {
		if tail := stderrTail(stderr.String(), c.Secrets); tail != "" {
			return stdout.String(), fmt.Errorf("%s: %w: %s", c.Name, err, tail)
		}
		return stdout.String(), fmt.Errorf("%s: %w", c.Name, err)
	}
	return stdout.String(), nil
}

// stderrTail is the end of a command's stderr for its error: secrets
// blanked first (a cut could leave half of one), then cut on a line, or
// at least a character, boundary.
func stderrTail(stderr string, secrets []string) string {
	for _, sec := range secrets {
		if sec != "" {
			stderr = strings.ReplaceAll(stderr, sec, "[redacted]")
		}
	}
	tail := strings.TrimSpace(strings.ToValidUTF8(stderr, "?"))
	if len(tail) <= maxStderr {
		return tail
	}
	tail = tail[len(tail)-maxStderr:]
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i < len(tail)-1 {
		tail = tail[i+1:]
	} else {
		for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
			tail = tail[1:]
		}
	}
	return "…" + tail
}

// capped keeps at most max bytes of what's written: the first ones, or
// with tail the last ones.
type capped struct {
	buf  []byte
	max  int
	tail bool
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.buf = append(c.buf, p...)
	if len(c.buf) > c.max {
		c.over = true
		if c.tail {
			c.buf = append(c.buf[:0], c.buf[len(c.buf)-c.max:]...)
		} else {
			c.buf = c.buf[:c.max]
		}
	}
	return len(p), nil
}

func (c *capped) String() string { return string(c.buf) }

// The paths K3s's installer uses. Commands name them as they are on the
// host; files are read under Host.Root.
const (
	k3sBin           = "/usr/local/bin/k3s"
	serverUnit       = "/etc/systemd/system/k3s.service"
	agentUnit        = "/etc/systemd/system/k3s-agent.service"
	configFile       = "/etc/rancher/k3s/config.yaml"
	configDir        = "/etc/rancher/k3s/config.yaml.d"
	serverDir        = "/var/lib/rancher/k3s/server"
	etcdDir          = "/var/lib/rancher/k3s/server/db/etcd"
	kubeletConfig    = "/var/lib/rancher/k3s/agent/kubelet.kubeconfig"
	serverService    = "k3s"
	agentService     = "k3s-agent"
	tokenTTL         = "30m"
	tokenDescription = "serendip-"
)

// serverTokenFiles are where a control-plane member keeps the cluster's
// server token; a worker must have none of them (criterion 6).
var serverTokenFiles = []string{
	"/var/lib/rancher/k3s/server/token",
	"/var/lib/rancher/k3s/server/node-token",
	"/var/lib/rancher/k3s/server/agent-token",
}

// Datastores, as the Node's status names them (core/resource).
const (
	datastoreEmbedded   = "embedded"
	datastoreReplicated = "replicated"
)

// Host is the machine the operations act on.
type Host struct {
	// Root is "/" on a host; tests use a temp directory. Files are read
	// and removed under it.
	Root string
	Run  Runner
	// InstallScript fetches K3s's install script.
	InstallScript func(ctx context.Context) ([]byte, error)
	// Hostname is the machine's name, which K3s gives its Node.
	Hostname func() (string, error)
	// Instance reads a local Serendip control plane's instance ID ("" for
	// none): leave refuses on that machine.
	Instance func(ctx context.Context) string
	// ReadyWait bounds a join's wait for its Node to be Ready; ReadyPoll
	// spaces the checks. A new machine pulls the network plugin's images
	// before its Node is Ready: on the L480's home link that took 5 min
	// 40 s (T028), so the default leaves room. The agent's heartbeats keep
	// the operation alive meanwhile (the server's ClaimedOperationLimit is
	// an hour).
	ReadyWait, ReadyPoll time.Duration
	// MetricsURL is the datastore's local metrics page, read with HTTP.
	MetricsURL string
	HTTP       *http.Client
	// Now names a backup's directory.
	Now func() time.Time
	// FreeSpace reads the free bytes on a path's filesystem.
	FreeSpace func(path string) int64
}

// NewHost is this machine.
func NewHost() Host {
	return Host{
		Root:          "/",
		Run:           ExecRunner{},
		InstallScript: bootstrap.InstallScript,
		Hostname:      os.Hostname,
		Instance:      run.LocalInstance,
	}
}

func (h Host) withDefaults() Host {
	if h.Root == "" {
		h.Root = "/"
	}
	if h.ReadyWait <= 0 {
		h.ReadyWait = 15 * time.Minute
	}
	if h.ReadyPoll <= 0 {
		h.ReadyPoll = 5 * time.Second
	}
	if h.Instance == nil {
		h.Instance = func(context.Context) string { return "" }
	}
	if h.MetricsURL == "" {
		h.MetricsURL = metricsURL
	}
	if h.HTTP == nil {
		h.HTTP = metricsClient
	}
	if h.Now == nil {
		h.Now = time.Now
	}
	if h.FreeSpace == nil {
		h.FreeSpace = run.FreeBytes
	}
	return h
}

// Ops are the operations this agent runs, by type (core/resource's
// NodeOperationType values).
func Ops(h Host) run.Ops {
	h = h.withDefaults()
	return run.Ops{
		"adopt":                    {Run: h.adopt, Verify: h.adopt},
		"issueJoinToken":           {Run: h.issueJoinToken, Verify: h.verifyIssueJoinToken},
		"readServerToken":          {Run: h.readServerToken, Verify: h.verifyReadServerToken},
		"joinWorker":               {Run: h.joinWorker, Verify: h.verifyJoinWorker},
		"joinServer":               {Run: h.joinServer, Verify: h.verifyJoinServer},
		"backupDatastore":          {Run: h.backupDatastore, Verify: h.verifyBackupDatastore},
		"convertDatastore":         {Run: h.convertDatastore, Verify: h.verifyConvertDatastore},
		"restartCluster":           {Run: h.restartCluster, Verify: h.verifyRestartCluster},
		"disableBundledIngress":    {Run: h.disableBundledIngress, Verify: h.verifyDisableBundledIngress},
		"leave":                    {Run: h.leave, Verify: h.verifyLeave},
		"prepareReplicatedStorage": {Run: h.prepareReplicatedStorage, Verify: h.verifyPrepareReplicatedStorage},
	}
}

// path is p under Root.
func (h Host) path(p string) string { return filepath.Join(h.Root, filepath.FromSlash(p)) }

func (h Host) exists(p string) bool {
	_, err := os.Stat(h.path(p))
	return err == nil
}

// install is what K3s install the machine holds.
type install int

const (
	installNone install = iota
	installServer
	installAgent
	// installUnknown: the binary without either unit.
	installUnknown
)

func (i install) String() string {
	return [...]string{"none", "a control-plane member", "a worker", "an incomplete install"}[i]
}

func (h Host) installed() install {
	switch {
	case h.exists(serverUnit):
		return installServer
	case h.exists(agentUnit):
		return installAgent
	case h.exists(k3sBin):
		return installUnknown
	}
	return installNone
}

// clusterVersion is the installed K3s's version, from `k3s --version`
// ("k3s version v1.36.4+k3s1 (…)").
func (h Host) clusterVersion(ctx context.Context) (string, error) {
	out, err := h.Run.Run(ctx, Command{Name: k3sBin, Args: []string{"--version"}})
	if err != nil {
		return "", fmt.Errorf("read the cluster's version: %w", err)
	}
	for _, f := range strings.Fields(out) {
		if versionRE.MatchString(f) {
			return f, nil
		}
	}
	return "", errors.New("read the cluster's version: k3s --version printed no version")
}

// active reports whether a systemd unit is active.
func (h Host) active(ctx context.Context, unit string) bool {
	out, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"is-active", unit}})
	return err == nil && strings.TrimSpace(out) == "active"
}

// nodeName is the name K3s gives this machine's Node: its host name, in
// lower case.
func (h Host) nodeName() (string, error) {
	n, err := h.Hostname()
	if err != nil {
		return "", fmt.Errorf("read the host name: %w", err)
	}
	n = strings.ToLower(strings.TrimSpace(n))
	if !nodeNameRE.MatchString(n) {
		return "", fmt.Errorf("the host name %q isn't a valid cluster node name", n)
	}
	return n, nil
}

var (
	// versionRE is a K3s version, as core/resource checks one.
	versionRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]{0,40}$`)
	// nodeNameRE is a Kubernetes node name (a DNS subdomain).
	nodeNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?$`)
	// idRE is a Serendip resource ID, as it goes into a token's
	// description.
	idRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// param reads a required parameter.
func param(op map[string]string, k string) (string, error) {
	v := op[k]
	if v == "" {
		return "", fmt.Errorf("the operation has no %q parameter", k)
	}
	return v, nil
}

// wait checks done every ReadyPoll until it answers true or ReadyWait
// passes.
func (h Host) wait(ctx context.Context, done func() bool) bool {
	deadline := time.Now().Add(h.ReadyWait)
	for {
		if done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(h.ReadyPoll):
		}
	}
}

// notDone is ErrNotDone with what the check found.
func notDone(format string, args ...any) error {
	return fmt.Errorf("%w: %s", run.ErrNotDone, fmt.Sprintf(format, args...))
}
