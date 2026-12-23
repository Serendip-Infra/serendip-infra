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
		"for bin in serendip-agent serendipd serendip; do", `BASE="${SERENDIP_DOWNLOAD_BASE:-https://github.com/`} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	// sh -n, where there's a shell.
	if sh, err := exec.LookPath("sh"); err == nil {
		p := filepath.Join(t.TempDir(), "install.sh")
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(sh, "-n", p).CombinedOutput(); err != nil {
			t.Errorf("sh -n: %v: %s", err, out)
		}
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
