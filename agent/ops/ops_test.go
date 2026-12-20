package ops

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

const (
	testToken   = "K10cafebabe0123456789::abcdef.0123456789abcdef"
	testVersion = "v1.36.4+k3s1"
	testServer  = "https://10.10.0.2:6443"
)

// fakeRunner records every command and answers from answer.
type fakeRunner struct {
	mu     sync.Mutex
	cmds   []Command
	answer func(c Command) (string, error)
}

func (f *fakeRunner) Run(_ context.Context, c Command) (string, error) {
	f.mu.Lock()
	f.cmds = append(f.cmds, c)
	f.mu.Unlock()
	if f.answer == nil {
		return "", nil
	}
	return f.answer(c)
}

// lines are the commands as one line each: the added environment, the
// command, and stdin's size.
func (f *fakeRunner) lines() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.cmds {
		l := strings.Join(append(append(slices.Clone(c.Env), c.Name), c.Args...), " ")
		if c.Stdin != nil {
			l += fmt.Sprintf(" <stdin %d bytes>", len(c.Stdin))
		}
		out = append(out, l)
	}
	return out
}

func line(c Command) string { return strings.Join(append([]string{c.Name}, c.Args...), " ") }

// touch makes files under root.
func touch(t *testing.T, root string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func copyFile(t *testing.T, root, from, to string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", from))
	if err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(root, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// k3sAnswers answers the read-only commands like a healthy node.
func k3sAnswers(ready string) func(c Command) (string, error) {
	return func(c Command) (string, error) {
		switch l := line(c); {
		case l == k3sBin+" --version":
			return "k3s version " + testVersion + " (deadbeef)\ngo version go1.26\n", nil
		case strings.HasPrefix(l, "systemctl is-active"):
			return "active\n", nil
		case strings.HasPrefix(l, k3sBin+" kubectl"):
			return ready, nil
		case strings.HasPrefix(l, k3sBin+" token create"):
			return testToken + "\n", nil
		}
		return "", nil
	}
}

type sent struct {
	mu    sync.Mutex
	lines []string
}

func session(token string) (*run.Session, *sent) {
	s := &sent{}
	ss := run.NewSession(token, func(m string) {
		s.mu.Lock()
		s.lines = append(s.lines, m)
		s.mu.Unlock()
	})
	return ss, s
}

func operation(typ string, params map[string]string) client.Operation {
	var op client.Operation
	op.Metadata.ID = "op1"
	op.Spec.Type = typ
	op.Spec.Params = params
	return op
}

// acceptLocal is the kernel setting a Cilium join applies, under Root.
const acceptLocal = "proc/sys/net/ipv4/conf/all/accept_local"

func host(t *testing.T, r *fakeRunner) Host {
	t.Helper()
	root := t.TempDir()
	// /proc/sys as on a host: a Cilium join applies a setting there.
	p := filepath.Join(root, filepath.FromSlash(acceptLocal))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return Host{
		Root:          root,
		Run:           r,
		InstallScript: func(context.Context) ([]byte, error) { return []byte("#!/bin/sh\necho k3s\n"), nil },
		Hostname:      func() (string, error) { return "Worker-1", nil },
		ReadyWait:     50 * time.Millisecond,
		ReadyPoll:     time.Millisecond,
		FreeSpace:     func(string) int64 { return 10 << 30 },
	}.withDefaults()
}

func equal(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

// noSecret fails if any text holds the token or a part of it.
func noSecret(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, part := range []string{testToken, "abcdef.0123456789abcdef", "0123456789abcdef"} {
			if strings.Contains(s, part) {
				t.Errorf("a token part is in %q", s)
			}
		}
	}
}

func TestSettings(t *testing.T) {
	cases := []struct {
		name, unit string
		configs    map[string]string
		want       string
	}{
		{name: "T001's install", unit: "k3s.service.t001",
			want: "disable-network-policy=true flannel-backend=none secrets-encryption=true"},
		{name: "flags, config and a drop-in", unit: "k3s.service.flags",
			configs: map[string]string{"config.yaml": configFile, "dropin.yaml": configDir + "/50-serendip.yaml"},
			// The drop-in's disable+ appends to config.yaml's; the command
			// line's disable (no +) replaces both.
			want: "cluster-cidr=10.52.0.0/16 cluster-dns=10.53.0.10 cluster-domain=cluster.example " +
				"disable=local-storage,servicelb,traefik flannel-backend=vxlan " +
				"secrets-encryption=true service-cidr=10.53.0.0/16"},
		{name: "dual-stack lists, switches off, secrets in block scalars", unit: "k3s.service.t001",
			configs: map[string]string{"config-dualstack.yaml": configFile},
			// The command line turns disable-network-policy back on; the
			// helm controller's "false" is the same as unset.
			want: "cluster-cidr=10.42.0.0/16,2001:cafe:42::/56 disable=traefik disable-network-policy=true " +
				"flannel-backend=none secrets-encryption=true service-cidr=10.43.0.0/16,2001:cafe:43::/112"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := host(t, &fakeRunner{})
			copyFile(t, h.Root, tc.unit, serverUnit)
			for from, to := range tc.configs {
				copyFile(t, h.Root, from, to)
			}
			s, err := h.serverSettings()
			if err != nil {
				t.Fatal(err)
			}
			got := s.String()
			if got != tc.want {
				t.Errorf("settings:\n got  %s\n want %s", got, tc.want)
			}
			for _, secret := range []string{"s3cr3t", "pa55word", "hidden-value", "agent-secret", "config-token", "l480", "token",
				"block-secret", "plus-secret", "folded-secret", "helm-controller"} {
				if strings.Contains(got, secret) {
					t.Errorf("%q reached the settings: %s", secret, got)
				}
			}
		})
	}
}

func TestSettingsRefusesAnAgentUnit(t *testing.T) {
	h := host(t, &fakeRunner{})
	full := h.path(serverUnit)
	_ = os.MkdirAll(filepath.Dir(full), 0o755)
	_ = os.WriteFile(full, []byte("ExecStart=/usr/local/bin/k3s agent\n"), 0o644)
	if _, err := h.serverSettings(); err == nil {
		t.Error("an agent's command line was read as a server's")
	}
}

func TestSettingsRefusesAnExecStartDropin(t *testing.T) {
	h := host(t, &fakeRunner{})
	copyFile(t, h.Root, "k3s.service.t001", serverUnit)
	copyFile(t, h.Root, "override.conf", unitDropins+"/override.conf")
	if _, err := h.serverSettings(); err == nil || !strings.Contains(err.Error(), "drop-in") {
		t.Errorf("err: %v", err)
	}
}

func TestSplitWordsAndConfig(t *testing.T) {
	equal(t, "words", splitWords(`a 'b c' "d\"e" f\ g`), []string{"a", "b c", `d"e`, "f g"})
	cfg := parseConfig("a: 1 # note\nb: '#x'\nc: [x, \"y\"]\nd:\n  - p\n  - q\ne: |\n  - not-an-item\n")
	if fmt.Sprint(cfg) != "[[a 1] [b #x] [c x] [c y] [d p] [d q]]" {
		t.Errorf("config: %v", cfg)
	}
}

func TestStderrTail(t *testing.T) {
	secret := "0123456789abcdef"
	long := strings.Repeat("x", maxStderr-5) + secret + "\nlast line"
	got := stderrTail(long, []string{secret})
	if strings.Contains(got, "0123") || strings.Contains(got, "cdef") {
		t.Errorf("a part of the secret is in %q", got)
	}
	if got != "…last line" {
		t.Errorf("tail: %q", got)
	}
	// No line to cut at: a character boundary.
	got = stderrTail(strings.Repeat("é", maxStderr), nil)
	if !strings.HasPrefix(got, "…é") || !utf8.ValidString(got) {
		t.Errorf("cut mid-character: %q", got[:8])
	}
	if got := stderrTail("  short  ", nil); got != "short" {
		t.Errorf("short: %q", got)
	}
}

func TestCapped(t *testing.T) {
	head := &capped{max: 4}
	_, _ = head.Write([]byte("abcdef"))
	tail := &capped{max: 4, tail: true}
	_, _ = tail.Write([]byte("abc"))
	_, _ = tail.Write([]byte("def"))
	if head.String() != "abcd" || !head.over || tail.String() != "cdef" {
		t.Errorf("head %q, tail %q", head.String(), tail.String())
	}
}

func TestAdopt(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := host(t, r)
	copyFile(t, h.Root, "k3s.service.t001", serverUnit)
	touch(t, h.Root, k3sBin, bootstrap.CiliumManifestPath)
	s, _ := session("")
	for _, f := range []func(context.Context, client.Operation, *run.Session) (run.Outcome, error){h.adopt, Ops(h)["adopt"].Verify} {
		out, err := f(context.Background(), operation("adopt", nil), s)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"clusterVersion": testVersion, "datastore": datastoreEmbedded,
			"settings": "cni=cilium disable-network-policy=true flannel-backend=none secrets-encryption=true"}
		if fmt.Sprint(out.Result) != fmt.Sprint(want) {
			t.Errorf("result: %v", out.Result)
		}
	}
	touch(t, h.Root, etcdDir+"/member/x")
	out, _ := h.adopt(context.Background(), operation("adopt", nil), s)
	if out.Result["datastore"] != datastoreReplicated {
		t.Errorf("etcd: %v", out.Result)
	}
	// Only reads: the version, nothing else.
	for _, l := range r.lines() {
		if l != k3sBin+" --version" {
			t.Errorf("adopt ran %q", l)
		}
	}
}

func TestAdoptWorkerAndNone(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := host(t, r)
	s, _ := session("")
	if _, err := h.adopt(context.Background(), operation("adopt", nil), s); err == nil {
		t.Error("adopted a machine without K3s")
	}
	touch(t, h.Root, k3sBin)
	if _, err := h.adopt(context.Background(), operation("adopt", nil), s); err == nil {
		t.Error("adopted an incomplete install")
	}
	touch(t, h.Root, agentUnit)
	out, err := h.adopt(context.Background(), operation("adopt", nil), s)
	if err != nil || fmt.Sprint(out.Result) != "map[clusterVersion:"+testVersion+"]" {
		t.Errorf("worker: %v %v", out.Result, err)
	}
}

func TestIssueJoinToken(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("")}
	h := host(t, r)
	s, prog := session("")
	op := operation("issueJoinToken", map[string]string{"forNode": "n-42"})
	if _, err := h.issueJoinToken(context.Background(), op, s); err == nil {
		t.Error("a machine that isn't a server made a token")
	}
	touch(t, h.Root, k3sBin, serverUnit)
	out, err := h.issueJoinToken(context.Background(), op, s)
	if err != nil {
		t.Fatal(err)
	}
	if out.JoinToken != testToken || out.Result != nil {
		t.Errorf("outcome: %+v", out)
	}
	equal(t, "commands", r.lines(), []string{k3sBin + " token create --ttl 30m --description serendip-n-42"})
	noSecret(t, prog.lines...)
	// Every part is marked.
	noSecret(t, s.Scrub("t="+testToken+" b=abcdef.0123456789abcdef s=0123456789abcdef"))

	bad := operation("issueJoinToken", map[string]string{"forNode": "x;rm -rf"})
	if _, err := h.issueJoinToken(context.Background(), bad, s); err == nil {
		t.Error("a bad forNode ran")
	}
	if _, err := Ops(h).Verify(context.Background(), op, s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("verify: %v", err)
	}
}

func TestIssueJoinTokenFailureQuotesNoToken(t *testing.T) {
	r := &fakeRunner{answer: func(Command) (string, error) { return testToken, errors.New("exit 1: printed " + testToken) }}
	h := host(t, r)
	touch(t, h.Root, k3sBin, serverUnit)
	s, _ := session("")
	_, err := h.issueJoinToken(context.Background(), operation("issueJoinToken", map[string]string{"forNode": "n1"}), s)
	if err == nil {
		t.Fatal("no error")
	}
	noSecret(t, s.Scrub(err.Error()))
}

var workerOp = operation("joinWorker", map[string]string{"version": testVersion, "server": testServer, "address": "10.10.0.4"})

func TestJoinWorker(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := host(t, r)
	h.Run = runnerThat(r, func() { installWorker(t, h.Root, testServer) })
	s, prog := session(testToken)
	out, err := h.joinWorker(context.Background(), workerOp, s)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(out.Result) != "map[clusterName:worker-1 clusterVersion:"+testVersion+"]" || out.JoinToken != "" {
		t.Errorf("outcome: %+v", out)
	}
	equal(t, "commands", r.lines(), []string{
		"INSTALL_K3S_VERSION=" + testVersion + " K3S_URL=" + testServer + " K3S_TOKEN=" + testToken +
			" INSTALL_K3S_EXEC=agent --node-ip=10.10.0.4 sh -s - <stdin 19 bytes>",
		"systemctl is-active k3s-agent",
		k3sBin + " --version",
		k3sBin + ` kubectl --kubeconfig /var/lib/rancher/k3s/agent/kubelet.kubeconfig get node worker-1 -o jsonpath={.status.conditions[?(@.type=="Ready")].status}`,
	})
	noSecret(t, prog.lines...)

	// Run again: verified, not installed again.
	r.cmds = nil
	if _, err := h.joinWorker(context.Background(), workerOp, s); err != nil {
		t.Fatal(err)
	}
	for _, l := range r.lines() {
		if strings.Contains(l, "sh -s") {
			t.Error("a joined worker was installed again")
		}
	}
	// Verified after a restart, with no token (it came in a lost claim).
	empty, _ := session("")
	if _, err := Ops(h).Verify(context.Background(), workerOp, empty); err != nil {
		t.Errorf("verify: %v", err)
	}

	// A worker of another cluster isn't this join done.
	other := operation("joinWorker", map[string]string{"version": testVersion, "server": "https://10.20.0.2:6443"})
	if _, err := Ops(h).Verify(context.Background(), other, empty); !errors.Is(err, run.ErrNotDone) || !strings.Contains(err.Error(), "belongs to") {
		t.Errorf("another cluster's worker: %v", err)
	}
	r.cmds = nil
	if _, err := h.joinWorker(context.Background(), other, s); err == nil {
		t.Error("another cluster's worker counted as joined")
	}
}

// installWorker leaves what K3s's installer leaves for a worker: the
// binary, the unit and its environment (with the token).
func installWorker(t *testing.T, root, server string) {
	t.Helper()
	touch(t, root, k3sBin, agentUnit)
	env := "K3S_TOKEN='" + testToken + "'\nK3S_URL='" + server + "'\n"
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(agentEnv)), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
}

// runnerThat runs then after the install script, as the installer
// would leave its files.
func runnerThat(r *fakeRunner, then func()) Runner {
	return runnerFunc(func(ctx context.Context, c Command) (string, error) {
		out, err := r.Run(ctx, c)
		if c.Name == "sh" {
			then()
		}
		return out, err
	})
}

type runnerFunc func(ctx context.Context, c Command) (string, error)

func (f runnerFunc) Run(ctx context.Context, c Command) (string, error) { return f(ctx, c) }

// ciliumSettings reports whether a join left the Cilium kernel setting
// written and applied under root (bug #527).
func ciliumSettings(t *testing.T, root string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(bootstrap.CiliumSysctlPath)))
	now, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(acceptLocal)))
	applied := strings.TrimSpace(string(now)) == "1"
	if (err == nil) != applied {
		t.Errorf("the file written %v, the setting applied %v", err == nil, applied)
	}
	return applied
}

func TestJoinWorkerAppliesTheNetworksHostSettings(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		want           bool
	}{
		{"cilium", "cni=cilium disable=traefik", true},
		{"another plugin", "disable=traefik", false},
		{"no settings", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{answer: k3sAnswers("True")}
			h := host(t, r)
			h.Run = runnerThat(r, func() {
				if !ciliumSettings(t, h.Root) && tc.want {
					t.Error("K3s installed before the kernel setting")
				}
				installWorker(t, h.Root, testServer)
			})
			p := maps.Clone(workerOp.Spec.Params)
			if tc.settings != "" {
				p["settings"] = tc.settings
			}
			s, prog := session(testToken)
			if _, err := h.joinWorker(context.Background(), operation("joinWorker", p), s); err != nil {
				t.Fatal(err)
			}
			if got := ciliumSettings(t, h.Root); got != tc.want {
				t.Errorf("applied %v, want %v", got, tc.want)
			}
			if got := slices.ContainsFunc(prog.lines, func(l string) bool { return strings.Contains(l, bootstrap.CiliumSysctlPath) }); got != tc.want {
				t.Errorf("progress names the file %v, want %v: %q", got, tc.want, prog.lines)
			}
		})
	}
	// Settings the agent doesn't pass on refuse the join before anything runs.
	r := &fakeRunner{}
	h := host(t, r)
	p := maps.Clone(workerOp.Spec.Params)
	p["settings"] = "cni=cilium rm=-rf"
	s, _ := session(testToken)
	if _, err := h.joinWorker(context.Background(), operation("joinWorker", p), s); err == nil || len(r.cmds) > 0 || ciliumSettings(t, h.Root) {
		t.Errorf("bad settings: err %v, commands %q", err, r.lines())
	}
}

func TestJoinWorkerRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("empty token", func(t *testing.T) {
		r := &fakeRunner{}
		h := host(t, r)
		s, _ := session("")
		if _, err := h.joinWorker(ctx, workerOp, s); err == nil || !strings.Contains(err.Error(), "no join token") {
			t.Errorf("err: %v", err)
		}
		if len(r.cmds) != 0 {
			t.Errorf("ran %q", r.lines())
		}
	})
	t.Run("a server here", func(t *testing.T) {
		r := &fakeRunner{}
		h := host(t, r)
		touch(t, h.Root, k3sBin, serverUnit)
		s, _ := session(testToken)
		if _, err := h.joinWorker(ctx, workerOp, s); err == nil {
			t.Error("joined a server as a worker")
		}
		if len(r.cmds) != 0 {
			t.Errorf("ran %q", r.lines())
		}
	})
	t.Run("bad params", func(t *testing.T) {
		h := host(t, &fakeRunner{})
		s, _ := session(testToken)
		for _, p := range []map[string]string{
			{"version": "latest", "server": testServer},
			{"version": testVersion, "server": "http://10.10.0.2:6443"},
			{"version": testVersion, "server": "https://u:p@10.10.0.2:6443"},
			{"version": testVersion, "server": testServer, "address": "10.0.0.1 --x"},
		} {
			if _, err := h.joinWorker(ctx, operation("joinWorker", p), s); err == nil {
				t.Errorf("ran with %v", p)
			}
		}
	})
	t.Run("not ready", func(t *testing.T) {
		r := &fakeRunner{answer: k3sAnswers("False")}
		h := host(t, r)
		h.Run = runnerThat(r, func() { installWorker(t, h.Root, testServer) })
		s, _ := session(testToken)
		_, err := h.joinWorker(ctx, workerOp, s)
		if err == nil || !strings.Contains(err.Error(), "isn't Ready") {
			t.Errorf("err: %v", err)
		}
		noSecret(t, s.Scrub(err.Error()))
		if _, err := h.verifyJoinWorker(ctx, workerOp, s); !errors.Is(err, run.ErrNotDone) {
			t.Errorf("verify: %v", err)
		}
	})
	t.Run("server token on disk", func(t *testing.T) {
		r := &fakeRunner{answer: k3sAnswers("True")}
		h := host(t, r)
		touch(t, h.Root, k3sBin, agentUnit, serverTokenFiles[0])
		s, _ := session(testToken)
		if _, err := h.verifyJoinWorker(ctx, workerOp, s); !errors.Is(err, run.ErrNotDone) || !strings.Contains(err.Error(), "server token") {
			t.Errorf("verify: %v", err)
		}
	})
	t.Run("nothing installed", func(t *testing.T) {
		h := host(t, &fakeRunner{})
		s, _ := session("")
		if _, err := h.verifyJoinWorker(ctx, workerOp, s); !errors.Is(err, run.ErrNotDone) {
			t.Errorf("verify: %v", err)
		}
	})
}

// fakeLinks is a host's links: cilium_host and cilium_net are a veth
// pair, so deleting one deletes both (as on a real host).
type fakeLinks struct{ names []string }

func (f *fakeLinks) show() string {
	var b strings.Builder
	b.WriteString("1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN\n")
	for i, n := range f.names {
		peer := ""
		switch n {
		case "cilium_host":
			peer = "@cilium_net"
		case "cilium_net":
			peer = "@cilium_host"
		}
		fmt.Fprintf(&b, "%d: %s%s: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500\n", i+2, n, peer)
	}
	return b.String()
}

func (f *fakeLinks) delete(n string) error {
	if !slices.Contains(f.names, n) {
		return errors.New(`ip: exit status 1: Cannot find device "` + n + `"`)
	}
	gone := []string{n}
	if n == "cilium_host" || n == "cilium_net" {
		gone = []string{"cilium_host", "cilium_net"}
	}
	f.names = slices.DeleteFunc(f.names, func(x string) bool { return slices.Contains(gone, x) })
	return nil
}

const iptablesRules = `# Generated by iptables-save
*filter
:INPUT ACCEPT [0:0]
:FORWARD ACCEPT [0:0]
:CILIUM_INPUT - [0:0]
:CILIUM_FORWARD - [0:0]
:ts-input - [0:0]
-A INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT" -j CILIUM_INPUT
-A INPUT -j ts-input
-A INPUT -p tcp --dport 22 -m comment --comment "ssh, not cilium's" -j ACCEPT
-A FORWARD -m comment --comment "cilium-feeder: CILIUM_FORWARD" -j CILIUM_FORWARD
-A CILIUM_INPUT -m mark --mark 0x200/0xf00 -j ACCEPT
-A CILIUM_FORWARD -o cilium_host -j CILIUM_INPUT
-A ts-input -i tailscale0 -j ACCEPT
COMMIT
*nat
:POSTROUTING ACCEPT [0:0]
:CILIUM_POST_nat - [0:0]
-A POSTROUTING -m comment --comment "cilium-feeder: CILIUM_POST_nat" -j CILIUM_POST_nat
COMMIT
*mangle
:PREROUTING ACCEPT [0:0]
COMMIT
`

const iptablesDelta = `*filter
-D INPUT -m comment --comment "cilium-feeder: CILIUM_INPUT" -j CILIUM_INPUT
-D FORWARD -m comment --comment "cilium-feeder: CILIUM_FORWARD" -j CILIUM_FORWARD
-F CILIUM_INPUT
-F CILIUM_FORWARD
-X CILIUM_INPUT
-X CILIUM_FORWARD
COMMIT
*nat
-D POSTROUTING -m comment --comment "cilium-feeder: CILIUM_POST_nat" -j CILIUM_POST_nat
-F CILIUM_POST_nat
-X CILIUM_POST_nat
COMMIT
`

func TestCiliumDelta(t *testing.T) {
	got, n := ciliumDelta(iptablesRules)
	if got != iptablesDelta || n != 6 {
		t.Errorf("delta (%d):\n%s", n, got)
	}
	if got, n := ciliumDelta("*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -j ACCEPT\nCOMMIT\n"); got != "" || n != 0 {
		t.Errorf("nothing of Cilium's: %q %d", got, n)
	}
}

// leaveHost is a host for leave: links, rules, and the K3s install for
// the role, which its uninstaller removes.
type leaveHost struct {
	links     *fakeLinks
	rules     string
	restored  []string
	failOn    string
	r         *fakeRunner
	uninstall string
}

func newLeaveHost(t *testing.T, unit, script string) (Host, *leaveHost) {
	t.Helper()
	lh := &leaveHost{links: &fakeLinks{names: []string{"ens4", "lxcbr0", "cilium_net", "cilium_host", "cilium_vxlan", "lxc_health", "lxc1a2b3c4d5e6f"}},
		rules: iptablesRules, r: &fakeRunner{}, uninstall: script}
	h := host(t, lh.r)
	if unit != "" {
		touch(t, h.Root, k3sBin, unit, script)
	}
	touch(t, h.Root, ciliumFiles[0], ciliumFiles[1])
	h.Run = runnerFunc(func(ctx context.Context, c Command) (string, error) {
		_, _ = lh.r.Run(ctx, c)
		if lh.failOn != "" && line(c) == lh.failOn {
			return "", errors.New(c.Name + ": exit status 1")
		}
		switch l := line(c); {
		case c.Name == lh.uninstall:
			for _, p := range []string{k3sBin, agentUnit, serverUnit, lh.uninstall} {
				_ = os.Remove(h.path(p))
			}
		case l == "ip -o link show":
			return lh.links.show(), nil
		case strings.HasPrefix(l, "ip link delete "):
			return "", lh.links.delete(c.Args[2])
		case l == "iptables-save":
			return lh.rules, nil
		case l == "ip6tables-save":
			return "", fmt.Errorf("ip6tables-save: %w", exec.ErrNotFound)
		case strings.HasPrefix(l, "iptables-restore"):
			lh.restored = append(lh.restored, string(c.Stdin))
			lh.rules = "*filter\n:INPUT ACCEPT [0:0]\n-A INPUT -j ts-input\nCOMMIT\n"
		}
		return "", nil
	})
	return h, lh
}

func TestLeave(t *testing.T) {
	for _, tc := range []struct {
		role, unit, script string
	}{
		{"worker", agentUnit, bootstrap.AgentUninstallScriptPath},
		{"controlPlane", serverUnit, bootstrap.UninstallScriptPath},
	} {
		t.Run(tc.role, func(t *testing.T) {
			h, lh := newLeaveHost(t, tc.unit, tc.script)
			s, _ := session("")
			op := operation("leave", map[string]string{"role": tc.role})
			out, err := h.leave(context.Background(), op, s)
			if err != nil {
				t.Fatal(err)
			}
			if out.Result["leftovers"] != "none" {
				t.Errorf("leftovers: %v", out.Result)
			}
			equal(t, "commands", lh.r.lines(), []string{
				tc.script,
				"ip -o link show",
				"ip link delete cilium_net",
				"ip link delete cilium_host", // gone with its pair: listed again, not an error
				"ip -o link show",
				"ip link delete cilium_vxlan", "ip link delete lxc_health", "ip link delete lxc1a2b3c4d5e6f",
				"iptables-save",
				fmt.Sprintf("iptables-restore --noflush -w <stdin %d bytes>", len(iptablesDelta)),
				"ip6tables-save",
				// leftovers
				"ip -o link show", "iptables-save", "ip6tables-save",
			})
			equal(t, "restored", lh.restored, []string{iptablesDelta})
			equal(t, "links kept", lh.links.names, []string{"ens4", "lxcbr0"})
			for _, f := range ciliumFiles {
				if h.exists(f) {
					t.Errorf("%s left", f)
				}
			}

			// Again: nothing to uninstall, nothing left to clear.
			lh.r.cmds = nil
			if _, err := h.leave(context.Background(), op, s); err != nil {
				t.Fatal(err)
			}
			for _, l := range lh.r.lines() {
				if l == tc.script || strings.HasPrefix(l, "ip link delete") || strings.HasPrefix(l, "iptables-restore") {
					t.Errorf("ran again: %s", l)
				}
			}
			if out, err := Ops(h).Verify(context.Background(), op, s); err != nil || out.Result["leftovers"] != "none" {
				t.Errorf("verify: %v %v", out, err)
			}
		})
	}
}

func TestLeaveRefusals(t *testing.T) {
	ctx := context.Background()
	worker := operation("leave", map[string]string{"role": "worker"})
	t.Run("the control plane answers here", func(t *testing.T) {
		h, lh := newLeaveHost(t, serverUnit, bootstrap.UninstallScriptPath)
		h.Instance = func(context.Context) string { return "inst-1" }
		s, _ := session("")
		if _, err := h.leave(ctx, operation("leave", map[string]string{"role": "controlPlane"}), s); err == nil {
			t.Error("the primary left")
		}
		if len(lh.r.cmds) != 0 {
			t.Errorf("ran %q", lh.r.lines())
		}
	})
	t.Run("the control plane's unit is here, not answering", func(t *testing.T) {
		h, lh := newLeaveHost(t, agentUnit, bootstrap.AgentUninstallScriptPath)
		touch(t, h.Root, controlPlaneUnits[0])
		s, _ := session("")
		if _, err := h.leave(ctx, worker, s); err == nil {
			t.Error("the primary left")
		}
		if len(lh.r.cmds) != 0 {
			t.Errorf("ran %q", lh.r.lines())
		}
	})
	t.Run("role mismatch", func(t *testing.T) {
		h, lh := newLeaveHost(t, serverUnit, bootstrap.UninstallScriptPath)
		s, _ := session("")
		if _, err := h.leave(ctx, worker, s); err == nil {
			t.Error("a server left as a worker")
		}
		if len(lh.r.cmds) != 0 {
			t.Errorf("ran %q", lh.r.lines())
		}
		if _, err := h.verifyLeave(ctx, worker, s); !errors.Is(err, run.ErrNotDone) {
			t.Errorf("verify: %v", err)
		}
	})
	t.Run("uninstaller missing", func(t *testing.T) {
		h := host(t, &fakeRunner{})
		touch(t, h.Root, k3sBin, agentUnit)
		s, _ := session("")
		if _, err := h.leave(ctx, worker, s); err == nil {
			t.Error("no error")
		}
	})
	for _, fail := range []string{bootstrap.AgentUninstallScriptPath, "ip link delete cilium_vxlan", "iptables-save", "iptables-restore --noflush -w"} {
		t.Run("fails: "+fail, func(t *testing.T) {
			h, lh := newLeaveHost(t, agentUnit, bootstrap.AgentUninstallScriptPath)
			lh.failOn = fail
			s, _ := session("")
			if _, err := h.leave(ctx, worker, s); err == nil {
				t.Errorf("%s failed, leave didn't", fail)
			}
		})
	}
	t.Run("leftovers a reboot clears", func(t *testing.T) {
		h, _ := newLeaveHost(t, "", "")
		full := h.path("/proc/mounts")
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte("cgroup2 /run/cilium/cgroupv2 cgroup2 rw 0 0\n"), 0o644)
		s, _ := session("")
		out, err := h.leave(ctx, worker, s)
		if err != nil || !strings.Contains(out.Result["leftovers"], "reboot") {
			t.Errorf("leftovers: %v %v", out.Result, err)
		}
	})
}

func TestOpsTypes(t *testing.T) {
	// core/resource's NodeOperationType values, every one.
	types := []string{"adopt", "issueJoinToken", "readServerToken", "joinWorker", "joinServer",
		"backupDatastore", "convertDatastore", "restartCluster", "leave", "disableBundledIngress", "prepareReplicatedStorage"}
	o := Ops(Host{})
	for _, typ := range types {
		if o[typ].Run == nil || o[typ].Verify == nil {
			t.Errorf("%s: run and verify", typ)
		}
	}
	if len(o) != len(types) {
		t.Errorf("%d operations, want %d", len(o), len(types))
	}
}
