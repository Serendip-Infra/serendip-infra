package install

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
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

// Spec 031 T016: the install script and the unit. Spec 034 T013: over
// TLS, with the channel's CA.

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
)

// testCA is a CA certificate (PEM) and its SHA-256; leaf is a server
// certificate (not a CA's), PEM.
func testCA(t *testing.T) (ca []byte, sum string, leaf []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ltmpl := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"h"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	parent, _ := x509.ParseCertificate(der)
	lder, err := x509.CreateCertificate(rand.Reader, ltmpl, parent, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := sha256.Sum256(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), hex.EncodeToString(s[:]), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: lder})
}

func TestRender_CarriesTheServerHashesCAAndUnit(t *testing.T) {
	ca, sum, _ := testCA(t)
	text, err := Render(Params{Server: "https://192.168.1.22:8089", SHA256AMD64: hashA, SHA256ARM64: hashB, CA: ca})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SERVER='https://192.168.1.22:8089'", "SHA256_AMD64='" + hashA + "'",
		"SHA256_ARM64='" + hashB + "'", "CA_SHA256='" + sum + "'", "<<'SERENDIP_CA'\n" + string(ca) + "SERENDIP_CA\n",
		"RestartPreventExitStatus=3", "\nSERENDIP_UNIT\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	if strings.Contains(text, "{{") || strings.Contains(text, "\r") {
		t.Error("script has template leftovers or CR line ends")
	}
	// The download trusts the channel's CA alone, over https only; no
	// call turns verification off.
	if !strings.Contains(text, `curl -fsSL --proto '=https' --cacert "$tmp/ca.pem" -o "$tmp/serendip-agent"`) {
		t.Error("the download doesn't trust the channel's CA alone")
	}
	for _, line := range strings.Split(text, "\n") {
		if code := strings.TrimSpace(line); !strings.HasPrefix(code, "#") && (strings.Contains(code, "--insecure") || strings.Contains(code, "wget") ||
			strings.Contains(code, "http://") || strings.Contains(code, "no-check-certificate")) {
			t.Errorf("script line %q", line)
		}
	}
	// The CA is written before the download; ask to join, with the CA,
	// before the unit is installed or started.
	caAt := strings.Index(text, `cat >"$tmp/ca.pem"`)
	download := strings.Index(text, `"$SERVER/agent/download/$arch"`)
	join := strings.Index(text, `"$BIN" join "$code" --server "$SERVER" --ca-file "$tmp/ca.pem" --ca-sha256 "$CA_SHA256"`)
	unit := strings.Index(text, `cat >"$UNIT"`)
	enable := strings.Index(text, "systemctl enable")
	if caAt < 0 || download < caAt || join < download || unit < join || enable < unit {
		t.Errorf("order: CA %d, download %d, join %d, unit %d, enable %d", caAt, download, join, unit, enable)
	}
}

func TestRender_RefusesWhatCouldBreakTheShell(t *testing.T) {
	ca, _, leaf := testCA(t)
	for _, p := range []Params{
		{Server: "https://h:1'; rm -rf /; '"},
		{Server: "ftp://h"},
		{Server: "http://h:8089"},
		{Server: "https://h/path"},
		{Server: "https://h:8089", SHA256AMD64: "nothex"},
		{Server: "https://h:8089", SHA256ARM64: strings.ToUpper(hashA)},
		{Server: "https://h:99999"},
		{Server: "https://h:0"},
		{Server: "https://[fe80::1%eth0]:8089"},
		{Server: "https://h:8089\n"},
		{Server: "https://h_1:8089"},
	} {
		p.CA = ca
		if _, err := Render(p); err == nil {
			t.Errorf("Render(%+v) accepted", p)
		}
	}
	for _, s := range []string{"https://h:8089", "https://node-1.lan", "https://[fd00::1]:8089"} {
		if _, err := Render(Params{Server: s, CA: ca}); err != nil {
			t.Errorf("Render(%q): %v", s, err)
		}
	}
	// The CA is one CA certificate, nothing else: what the heredoc holds
	// is re-encoded from it, so no text of the caller's reaches the shell.
	for name, bad := range map[string][]byte{
		"none":          nil,
		"not PEM":       []byte("SERENDIP_CA\nid\n"),
		"a key":         []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"),
		"two":           append(append([]byte{}, ca...), ca...),
		"not a CA":      leaf,
		"garbage DER":   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("SERENDIP_CA")}),
		"headers added": []byte(strings.Replace(string(ca), "-----\n", "-----\nX: SERENDIP_CA\n\n", 1)),
	} {
		text, err := Render(Params{Server: "https://h:8089", CA: bad})
		if err == nil && name != "headers added" {
			t.Errorf("CA %s accepted", name)
		}
		if err == nil && strings.Contains(text, "X: SERENDIP_CA") {
			t.Errorf("CA %s: the PEM's own text reached the script", name)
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
	ca, _, _ := testCA(t)
	text, rerr := Render(Params{Server: "https://127.0.0.1:1", SHA256AMD64: want, CA: ca})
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
		"curl":      `echo "curl $*" >>'` + logSlash + `'; while [ $# -gt 0 ]; do if [ "$1" = -o ]; then printf '%s' '` + payload + `' >"$2"; shift; fi; shift; done`,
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
	// Only the download ran.
	if lines := strings.Split(strings.TrimSpace(calls), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], "curl ") {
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
	// The download trusted the CA the script wrote, and only that.
	if !strings.Contains(calls, "curl -fsSL --proto =https --cacert ") || !strings.Contains(calls, "/ca.pem -o ") ||
		!strings.Contains(calls, " https://127.0.0.1:1/agent/download/linux-amd64") {
		t.Errorf("download: calls %q", calls)
	}
	if !strings.Contains(out, "trusting the agent channel's CA") {
		t.Errorf("output %q doesn't name the CA it trusts", out)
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
	ca, _, _ := testCA(t)
	text, _ := Render(Params{Server: "https://h:1", CA: ca})
	b, err := exec.Command(sh, "-c", text, "sh").CombinedOutput()
	if err == nil || !strings.Contains(string(b), "the invitation code is required") {
		t.Errorf("no code: err %v, %q", err, b)
	}
	if b, err := exec.Command(sh, "-n", "-c", text).CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v %s", err, b)
	}
}
