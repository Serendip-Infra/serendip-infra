package ops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/agent/run"
)

const (
	testServerToken  = "K10cafebabe0123456789::server:feedface0123456789abcdef"
	testSettingsLine = "cni=cilium disable=servicelb,traefik disable-network-policy=true flannel-backend=none secrets-encryption=true"
)

// metrics serves etcd's metrics page; body "" answers 500.
func metrics(t *testing.T, h *Host, body *string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if *body == "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(*body))
	}))
	t.Cleanup(srv.Close)
	h.MetricsURL, h.HTTP = srv.URL, srv.Client()
}

func sample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "etcd-metrics.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, root, p, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// envOf is one variable of a command's added environment.
func envOf(c Command, k string) string {
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, k+"="); ok {
			return v
		}
	}
	return ""
}

// serverInstall answers like a healthy node and, on the install, lays
// down what K3s's installer would for a server: the unit with the
// command line asked for, the environment file, the token, the
// replicated datastore. ownCluster makes it start alone on SQLite, as an
// empty token did in T001.
func serverInstall(root string, ownCluster bool) func(c Command) (string, error) {
	healthy := k3sAnswers("True")
	return func(c Command) (string, error) {
		if line(c) == "sh -s -" {
			_ = os.MkdirAll(filepath.Join(root, "etc/systemd/system"), 0o755)
			_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(serverUnit)),
				[]byte("[Service]\nExecStart=/usr/local/bin/k3s \\\n    "+envOf(c, "INSTALL_K3S_EXEC")+" \\\n\n"), 0o644)
			_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(serverEnv)),
				[]byte("K3S_TOKEN='"+envOf(c, "K3S_TOKEN")+"'\nK3S_URL='"+envOf(c, "K3S_URL")+"'\n"), 0o600)
			for _, p := range []string{k3sBin, serverTokenFile} {
				_ = os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(p))), 0o755)
				_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), []byte("x"), 0o600)
			}
			db := etcdDir + "/member"
			if ownCluster {
				db = stateDB
			}
			_ = os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(db))), 0o755)
			_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(db)), nil, 0o600)
			return "", nil
		}
		return healthy(c)
	}
}

func serverJoinOp(settings string) map[string]string {
	p := map[string]string{"version": testVersion, "server": testServer, "address": "10.10.0.5"}
	if settings != "" {
		p["settings"] = settings
	}
	return p
}

// noServerSecret fails if any text holds the server token or a part of
// it.
func noServerSecret(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, part := range []string{testServerToken, "server:feedface0123456789abcdef", "feedface0123456789abcdef"} {
			if strings.Contains(s, part) {
				t.Errorf("a server token part is in %q", s)
			}
		}
	}
}

func TestReadServerToken(t *testing.T) {
	r := &fakeRunner{}
	h := host(t, r)
	s, prog := session("")
	op := operation("readServerToken", map[string]string{"forNode": "n-7"})
	if _, err := h.readServerToken(context.Background(), op, s); err == nil {
		t.Error("a machine that isn't a server read a token")
	}
	touch(t, h.Root, k3sBin, serverUnit)
	if _, err := h.readServerToken(context.Background(), op, s); err == nil {
		t.Error("a missing token file answered")
	}
	write(t, h.Root, serverTokenFile, "  \n")
	if _, err := h.readServerToken(context.Background(), op, s); err == nil {
		t.Error("an empty token file answered")
	}
	write(t, h.Root, serverTokenFile, testServerToken+"\n")
	out, err := h.readServerToken(context.Background(), op, s)
	if err != nil {
		t.Fatal(err)
	}
	if out.JoinToken != testServerToken || out.Result != nil {
		t.Errorf("outcome: %+v", out)
	}
	if len(r.lines()) != 0 {
		t.Errorf("ran %q: the token is read from its file", r.lines())
	}
	noServerSecret(t, prog.lines...)
	noServerSecret(t, s.Scrub("t="+testServerToken+" u=server:feedface0123456789abcdef s=feedface0123456789abcdef"))
	if _, err := h.readServerToken(context.Background(), operation("readServerToken", map[string]string{"forNode": "../x"}), s); err == nil {
		t.Error("a bad forNode ran")
	}
	if _, err := h.verifyReadServerToken(context.Background(), op, s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("verify: %v", err)
	}
}

func TestParseSettings(t *testing.T) {
	got, err := parseSettings(testSettingsLine)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "flags", got.flags(), []string{"--disable=servicelb,traefik", "--disable-network-policy",
		"--flannel-backend=none", "--secrets-encryption"})
	if got.String() != testSettingsLine {
		t.Errorf("round trip: %q", got)
	}
	for _, bad := range []string{
		"token=abc",                   // not on the allowlist
		"datastore-endpoint=postgres", // nor this
		"disable='a b'",               // a quote
		"secrets-encryption=false",    // a switch is on or absent
		"disable=a disable=b",         // twice
		"flannel-backend",             // no value
		"disable=a;reboot",            // not a value's characters
	} {
		if _, err := parseSettings(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	if s, err := parseSettings(""); err != nil || len(s) != 0 {
		t.Errorf("empty: %v %v", s, err)
	}
}

func TestJoinServer(t *testing.T) {
	r := &fakeRunner{}
	h := host(t, r)
	body := sample(t)
	metrics(t, &h, &body)
	r.answer = serverInstall(h.Root, false)
	s, prog := session(testServerToken)
	op := operation("joinServer", serverJoinOp(testSettingsLine))
	out, err := h.joinServer(context.Background(), op, s)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result["clusterVersion"] != testVersion || out.Result["clusterName"] != "worker-1" {
		t.Errorf("result: %v", out.Result)
	}
	got := r.lines()
	want := "INSTALL_K3S_VERSION=" + testVersion + " K3S_URL=" + testServer + " K3S_TOKEN=" + testServerToken +
		" INSTALL_K3S_EXEC=server --node-ip=10.10.0.5 --disable=servicelb,traefik --disable-network-policy" +
		" --flannel-backend=none --secrets-encryption sh -s - <stdin 19 bytes>"
	if len(got) == 0 || got[0] != want {
		t.Fatalf("install:\n got  %q\n want %q", got, want)
	}
	equal(t, "checks", got[1:], []string{"systemctl is-active k3s", k3sBin + " --version",
		k3sBin + ` kubectl --kubeconfig ` + kubeletConfig + ` get node worker-1 -o jsonpath={.status.conditions[?(@.type=="Ready")].status}`})
	noServerSecret(t, prog.lines...)
	if !ciliumSettings(t, h.Root) {
		t.Error("a Cilium cluster's member joined without the kernel setting (bug #527)")
	}

	// Again: verified, not installed again.
	r.cmds = nil
	if _, err := h.joinServer(context.Background(), op, s); err != nil {
		t.Fatal(err)
	}
	for _, l := range r.lines() {
		if strings.Contains(l, "sh -s") {
			t.Errorf("installed again: %q", l)
		}
	}
	if _, err := h.verifyJoinServer(context.Background(), op, s); err != nil {
		t.Errorf("verify: %v", err)
	}
	// The datastore down to no other member: not done.
	body = strings.ReplaceAll(body, "} 1\n", "} 0\n")
	if _, err := h.verifyJoinServer(context.Background(), op, s); !errors.Is(err, run.ErrNotDone) || !strings.Contains(err.Error(), "no other member") {
		t.Errorf("verify alone: %v", err)
	}
}

func TestJoinServerChecksFail(t *testing.T) {
	cases := []struct {
		name, settings, metrics string
		ownCluster              bool
		want                    string
	}{
		// The empty-token case from T001: Ready, on SQLite, alone.
		{name: "a cluster of its own", ownCluster: true, want: "cluster of its own"},
		{name: "no leader", metrics: "etcd_server_has_leader 0\n", want: "no leader"},
		{name: "no other member", metrics: "etcd_server_has_leader 1\n", want: "no other member"},
		{name: "metrics down", metrics: "-", want: "can't be read"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{}
			h := host(t, r)
			body := sample(t)
			if tc.metrics == "-" {
				body = ""
			} else if tc.metrics != "" {
				body = tc.metrics
			}
			metrics(t, &h, &body)
			r.answer = serverInstall(h.Root, tc.ownCluster)
			s, _ := session(testServerToken)
			_, err := h.joinServer(context.Background(), operation("joinServer", serverJoinOp(testSettingsLine)), s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestJoinServerSettingsDiffer(t *testing.T) {
	r := &fakeRunner{}
	h := host(t, r)
	body := sample(t)
	metrics(t, &h, &body)
	r.answer = serverInstall(h.Root, false)
	s, _ := session(testServerToken)
	op := operation("joinServer", serverJoinOp(testSettingsLine))
	if _, err := h.joinServer(context.Background(), op, s); err != nil {
		t.Fatal(err)
	}
	// A config file on the machine adds a setting the cluster doesn't have.
	write(t, h.Root, configFile, "cluster-domain: other.example\n")
	if _, err := h.verifyJoinServer(context.Background(), op, s); err == nil || !strings.Contains(err.Error(), "aren't the cluster's") {
		t.Errorf("verify: %v", err)
	}
}

func TestJoinServerRefusals(t *testing.T) {
	cases := []struct {
		name, token string
		params      map[string]string
		files       []string
		env         string
		want        string
	}{
		{name: "no token", params: serverJoinOp(""), want: "no server token"},
		{name: "a setting off the list", token: testServerToken, params: serverJoinOp("token=abc"), want: "settings parameter"},
		{name: "bad version", token: testServerToken, params: map[string]string{"version": "v1 && x", "server": testServer}, want: "version"},
		{name: "a worker", token: testServerToken, params: serverJoinOp(""), files: []string{k3sBin, agentUnit}, want: "leaves the cluster"},
		{name: "an incomplete install", token: testServerToken, params: serverJoinOp(""), files: []string{k3sBin}, want: "leaves the cluster"},
		{name: "a first server", token: testServerToken, params: serverJoinOp(""), files: []string{k3sBin, serverUnit}, want: "wasn't joined to this cluster"},
		{name: "another cluster's server", token: testServerToken, params: serverJoinOp(""), files: []string{k3sBin, serverUnit},
			env: "K3S_URL='https://10.20.0.2:6443'\n", want: "wasn't joined to this cluster"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{answer: k3sAnswers("True")}
			h := host(t, r)
			touch(t, h.Root, tc.files...)
			if tc.env != "" {
				write(t, h.Root, serverEnv, tc.env)
			}
			s, _ := session(tc.token)
			_, err := h.joinServer(context.Background(), operation("joinServer", tc.params), s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			for _, l := range r.lines() {
				if strings.Contains(l, "sh -s") {
					t.Errorf("installed: %q", l)
				}
			}
		})
	}
}

func TestRestartCluster(t *testing.T) {
	for _, tc := range []struct{ unit, file string }{{"k3s", serverUnit}, {"k3s-agent", agentUnit}} {
		r := &fakeRunner{answer: k3sAnswers("True")}
		h := host(t, r)
		touch(t, h.Root, k3sBin, tc.file)
		s, _ := session("")
		if _, err := h.restartCluster(context.Background(), operation("restartCluster", nil), s); err != nil {
			t.Fatal(err)
		}
		lines := r.lines()
		if len(lines) == 0 || lines[0] != "systemctl restart "+tc.unit || lines[1] != "systemctl is-active "+tc.unit {
			t.Errorf("%s: %q", tc.unit, lines)
		}
		// K3s running proves nothing about a restart: never verified done.
		if _, err := h.verifyRestartCluster(context.Background(), operation("restartCluster", nil), s); !errors.Is(err, run.ErrNotDone) {
			t.Errorf("verify: %v", err)
		}
	}
	r := &fakeRunner{answer: k3sAnswers("False")}
	h := host(t, r)
	s, _ := session("")
	if _, err := h.restartCluster(context.Background(), operation("restartCluster", nil), s); err == nil {
		t.Error("restarted a machine without K3s")
	}
	touch(t, h.Root, k3sBin, agentUnit)
	if _, err := h.restartCluster(context.Background(), operation("restartCluster", nil), s); err == nil || !strings.Contains(err.Error(), "didn't come back") {
		t.Errorf("not Ready: %v", err)
	}
}

// A member of this cluster that runs but doesn't check out isn't
// installed over; a stopped one is installed again.
func TestJoinServerOverAnExistingMember(t *testing.T) {
	for _, running := range []bool{true, false} {
		r := &fakeRunner{}
		h := host(t, r)
		body := sample(t)
		metrics(t, &h, &body)
		install := serverInstall(h.Root, false)
		r.answer = func(c Command) (string, error) {
			if line(c) == "sh -s -" {
				running = true // the install starts it
			}
			if !running && line(c) == "systemctl is-active k3s" {
				return "inactive\n", errors.New("exit status 3")
			}
			return install(c)
		}
		s, _ := session(testServerToken)
		op := operation("joinServer", serverJoinOp(testSettingsLine))
		touch(t, h.Root, k3sBin)
		copyFile(t, h.Root, "k3s.service.t001", serverUnit) // settings differ from the asked ones
		write(t, h.Root, serverEnv, "K3S_URL='"+testServer+"'\n")
		touch(t, h.Root, etcdDir+"/member/x")
		wasRunning := running
		_, err := h.joinServer(context.Background(), op, s)
		installed := false
		for _, l := range r.lines() {
			installed = installed || strings.Contains(l, "sh -s")
		}
		if wasRunning && (err == nil || !strings.Contains(err.Error(), "isn't installed over") || installed) {
			t.Errorf("running: %v, installed %v", err, installed)
		}
		if !wasRunning && (err != nil || !installed) {
			t.Errorf("stopped: %v, installed %v", err, installed)
		}
	}
}

func TestMembership(t *testing.T) {
	m, ok := parseMembership(strings.NewReader(sample(t)))
	if !ok || m.ActivePeers != 2 || !m.HasLeader {
		t.Errorf("sample: %+v %v", m, ok)
	}
	if _, ok := parseMembership(strings.NewReader("go_goroutines 12\n")); ok {
		t.Error("a page without etcd's leader series was read as etcd's")
	}
	m, ok = parseMembership(strings.NewReader("etcd_server_has_leader 0\netcd_network_active_peers{Remote=\"a\"} 1\n"))
	if !ok || m.HasLeader || m.ActivePeers != 1 {
		t.Errorf("no leader: %+v", m)
	}

	h := host(t, &fakeRunner{})
	body := sample(t)
	metrics(t, &h, &body)
	if h.Membership(context.Background()) != nil {
		t.Error("a machine without K3s reported membership")
	}
	touch(t, h.Root, k3sBin, serverUnit)
	if h.Membership(context.Background()) != nil {
		t.Error("a SQLite server reported membership")
	}
	touch(t, h.Root, etcdDir+"/member/x")
	if got := h.Membership(context.Background()); got == nil || got.ActivePeers != 2 || !got.HasLeader {
		t.Errorf("member: %+v", got)
	}
	body = ""
	if h.Membership(context.Background()) != nil {
		t.Error("a failing page reported membership")
	}
}
