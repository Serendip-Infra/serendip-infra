package install

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
)

// Spec 031 T016: the install script and the unit.

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
)

func TestRender_CarriesTheServerHashesAndUnit(t *testing.T) {
	text, err := Render(Params{Server: "http://192.168.1.22:8089", SHA256AMD64: hashA, SHA256ARM64: hashB})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SERVER='http://192.168.1.22:8089'", "SHA256_AMD64='" + hashA + "'",
		"SHA256_ARM64='" + hashB + "'", "RestartPreventExitStatus=3", "\nSERENDIP_UNIT\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	if strings.Contains(text, "{{") || strings.Contains(text, "\r") {
		t.Error("script has template leftovers or CR line ends")
	}
	// Ask to join before the unit is installed or started.
	join := strings.Index(text, `"$BIN" join "$code" --server "$SERVER"`)
	unit := strings.Index(text, `cat >"$UNIT"`)
	enable := strings.Index(text, "systemctl enable")
	if join < 0 || unit < join || enable < unit {
		t.Errorf("order: join %d, unit %d, enable %d", join, unit, enable)
	}
}

func TestRender_RefusesWhatCouldBreakTheShell(t *testing.T) {
	for _, p := range []Params{
		{Server: "http://h:1'; rm -rf /; '"},
		{Server: "ftp://h"},
		{Server: "http://h/path"},
		{Server: "http://h:8089", SHA256AMD64: "nothex"},
		{Server: "http://h:8089", SHA256ARM64: strings.ToUpper(hashA)},
		{Server: "http://h:99999"},
		{Server: "http://h:0"},
		{Server: "http://[fe80::1%eth0]:8089"},
		{Server: "http://h:8089\n"},
		{Server: "http://h_1:8089"},
	} {
		if _, err := Render(p); err == nil {
			t.Errorf("Render(%+v) accepted", p)
		}
	}
	for _, s := range []string{"http://h:8089", "https://node-1.lan", "http://[fd00::1]:8089"} {
		if _, err := Render(Params{Server: s}); err != nil {
			t.Errorf("Render(%q): %v", s, err)
		}
	}
}

func TestUnit_RevokedIsntRestartedAndStopOutlastsTheGrace(t *testing.T) {
	if !strings.Contains(Unit, "RestartPreventExitStatus="+strconv.Itoa(agentrun.ExitRevoked)+"\n") {
		t.Errorf("unit doesn't stop restarting on exit %d", agentrun.ExitRevoked)
	}
	m := regexp.MustCompile(`(?m)^TimeoutStopSec=(\d+)$`).FindStringSubmatch(Unit)
	if m == nil {
		t.Fatal("unit has no TimeoutStopSec")
	}
	if n, _ := strconv.Atoi(m[1]); time.Duration(n)*time.Second <= agentrun.StopGrace {
		t.Errorf("TimeoutStopSec=%s isn't above StopGrace %s", m[1], agentrun.StopGrace)
	}
	for _, want := range []string{"ExecStart=/usr/local/bin/serendip-agent run\n", "Restart=always\n", "KillMode=mixed\n", "WantedBy=multi-user.target\n"} {
		if !strings.Contains(Unit, want) {
			t.Errorf("unit lacks %q", want)
		}
	}
}

// shell runs the rendered script under sh with stub commands first on
// PATH: id (root), uname (Linux x86_64), curl (writes payload), and
// install and systemctl (which log their calls).
func shell(t *testing.T, want string, payload string) (out string, err error, calls string) {
	t.Helper()
	sh, lerr := exec.LookPath("sh")
	if lerr != nil {
		t.Skip("no sh")
	}
	if _, lerr := exec.LookPath("sha256sum"); lerr != nil {
		t.Skip("no sha256sum")
	}
	text, rerr := Render(Params{Server: "http://127.0.0.1:1", SHA256AMD64: want})
	if rerr != nil {
		t.Fatal(rerr)
	}
	dir := t.TempDir()
	stubs := filepath.Join(dir, "bin")
	if err := os.Mkdir(stubs, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls")
	logSlash := filepath.ToSlash(log)
	for name, body := range map[string]string{
		"id":        `echo 0`,
		"uname":     `case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; esac`,
		"curl":      `while [ $# -gt 0 ]; do if [ "$1" = -o ]; then printf '%s' '` + payload + `' >"$2"; shift; fi; shift; done`,
		"install":   `echo "install $*" >>'` + logSlash + `'`,
		"systemctl": `[ "$1" = show-environment ] || echo "systemctl $*" >>'` + logSlash + `'`,
	} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "install.sh")
	if err := os.WriteFile(script, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, filepath.ToSlash(script), "the-code")
	cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	b, err := cmd.CombinedOutput()
	c, _ := os.ReadFile(log)
	return string(b), err, string(c)
}

func TestScript_WrongHashInstallsNothing(t *testing.T) {
	out, err, calls := shell(t, hashA, "not the agent")
	if err == nil || !strings.Contains(out, "checksum mismatch") || !strings.Contains(out, "nothing was installed") {
		t.Fatalf("err %v, output %q", err, out)
	}
	if calls != "" {
		t.Errorf("commands ran after a wrong hash: %q", calls)
	}
}

func TestScript_RightHashInstallsAndARefusedJoinStartsNoService(t *testing.T) {
	if _, err := os.Stat("/usr/local/bin/serendip-agent"); err == nil {
		t.Skip("a real serendip-agent is installed here; the script would run it")
	}
	payload := "the agent"
	sum := sha256.Sum256([]byte(payload))
	out, err, calls := shell(t, hex.EncodeToString(sum[:]), payload)
	if !strings.Contains(calls, "install -m 0755 ") || !strings.Contains(calls, " /usr/local/bin/serendip-agent") {
		t.Fatalf("binary not installed: calls %q, output %q", calls, out)
	}
	// The stub installs nothing, so the join fails: no unit is enabled.
	if err == nil || strings.Contains(calls, "systemctl") {
		t.Errorf("err %v, calls %q: a failed join must stop the script before systemd", err, calls)
	}
}

func TestScript_NeedsACodeAndParses(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	text, _ := Render(Params{Server: "http://h:1"})
	b, err := exec.Command(sh, "-c", text, "sh").CombinedOutput()
	if err == nil || !strings.Contains(string(b), "the invitation code is required") {
		t.Errorf("no code: err %v, %q", err, b)
	}
	if b, err := exec.Command(sh, "-n", "-c", text).CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v %s", err, b)
	}
}
