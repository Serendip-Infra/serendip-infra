package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testParams() Params {
	sums := map[string]string{}
	for _, a := range Arches {
		for _, b := range Binaries {
			sums[Asset(b, a)] = strings.Repeat("ab", 32)
		}
	}
	return Params{Tag: "preview-20261223-8ebbaf1", BaseURL: "https://github.com/Serendip-Infra/serendip-infra/releases/download/preview-20261223-8ebbaf1", Sums: sums}
}

func TestRender(t *testing.T) {
	s, err := Render(testParams())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TAG='preview-20261223-8ebbaf1'", "serendipd-linux-arm64) echo '" + strings.Repeat("ab", 32) + "'",
		"for bin in serendip-agent serendipd serendip; do", `BASE="${SERENDIP_DOWNLOAD_BASE:-https://github.com/`,
		"HELM_VERSION='v3.22.2'", "amd64) want='" + helmSHA256AMD64 + "'", "arm64) want='" + helmSHA256ARM64 + "'",
		"# serendipd's environment, written by install.sh (preview-20261223-8ebbaf1).\n",
		"SERENDIP_SETTINGS_FILE=/etc/serendip/serendipd.env\nSERENDIP_ENV\n",
		"WantedBy=multi-user.target\nSERENDIP_UNIT\n", "main \"$@\"\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	if strings.Contains(s, "{{") || strings.Contains(s, "<no value>") {
		t.Error("the script holds an unrendered template value")
	}
	// sh -n, where there's a shell; shellcheck where it's installed.
	if sh, err := exec.LookPath("sh"); err == nil {
		p := filepath.Join(t.TempDir(), "install.sh")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(sh, "-n", p).CombinedOutput(); err != nil {
			t.Errorf("sh -n: %v: %s", err, out)
		}
		if sc, err := exec.LookPath("shellcheck"); err == nil {
			if out, err := exec.Command(sc, "-s", "sh", p).CombinedOutput(); err != nil {
				t.Errorf("shellcheck: %v: %s", err, out)
			}
		} else {
			t.Log("shellcheck isn't installed: skipped")
		}
	}
}

// TestFilesInScript: the unit and env file go into the script as quoted
// here-documents, so neither may hold its terminator, and each says what
// serendipd needs (plan decision 13).
func TestFilesInScript(t *testing.T) {
	env, err := Env("preview-20261223-8ebbaf1")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ name, text string }{{"env", env}, {"unit", Unit()}} {
		for _, end := range []string{"SERENDIP_ENV", "SERENDIP_UNIT", "SERENDIP_USAGE"} {
			if strings.Contains(f.text, end) {
				t.Errorf("the %s file holds %s", f.name, end)
			}
		}
		if !strings.HasSuffix(f.text, "\n") {
			t.Errorf("the %s file doesn't end with a newline", f.name)
		}
	}
	for _, want := range []string{"SERENDIP_ADDR=127.0.0.1:8088\n", "SERENDIP_DB_PATH=/var/lib/serendip/serendip.db\n",
		"SERENDIP_KUBECONFIG=/var/lib/serendip/kubeconfig\n",
		"SERENDIP_OPENBAO_CREDENTIALS_PATH=/var/lib/serendip/secrets/openbao-init.json\n",
		"SERENDIP_SETTINGS_FILE=/etc/serendip/serendipd.env\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("the env file lacks %q", want)
		}
	}
	for _, want := range []string{"User=serendip\n", "EnvironmentFile=/etc/serendip/serendipd.env\n",
		"Restart=on-failure\n", "ReadWritePaths=/var/lib/serendip /etc/serendip\n",
		"Environment=PATH=/usr/local/lib/serendip/bin:", "ExecStart=/usr/local/bin/serendipd\n",
		"ExecStartPre=+/usr/local/bin/serendipd cluster-identity ensure --admin-kubeconfig /etc/rancher/k3s/k3s.yaml --kubeconfig /var/lib/serendip/kubeconfig --owner serendip\n"} {
		if !strings.Contains(Unit(), want) {
			t.Errorf("the unit lacks %q", want)
		}
	}
	// The administrator's credential is never copied to serendipd.
	if strings.Contains(Unit(), "bin/install") {
		t.Error("the unit copies a file for serendipd")
	}
	if _, err := Env("v1"); err == nil {
		t.Error("Env took a malformed tag")
	}
}

func TestRenderRefuses(t *testing.T) {
	for name, mut := range map[string]func(*Params){
		"tag":         func(p *Params) { p.Tag = "v1'; rm -rf /" },
		"url quote":   func(p *Params) { p.BaseURL = "https://x/'$(id)'" },
		"url slash":   func(p *Params) { p.BaseURL = "https://x/" },
		"url scheme":  func(p *Params) { p.BaseURL = "ftp://x" },
		"missing sum": func(p *Params) { delete(p.Sums, "serendipd-linux-amd64") },
		"bad sum":     func(p *Params) { p.Sums["serendip-linux-arm64"] = strings.Repeat("AB", 32) },
	} {
		p := testParams()
		mut(&p)
		if _, err := Render(p); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
}
