// Package install holds the one-command install script, install.sh (spec
// 033 Part 0, plan decision 13). scripts/release-preview.sh renders it at
// release with the release's tag, where its files are downloaded from, and
// every download's SHA-256, so the script fetched over HTTPS is the root of
// trust (ADR 0033).
package install

import (
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"text/template"
)

//go:embed install.sh.tmpl
var scriptText string

//go:embed serendipd.service
var unitText string

//go:embed serendipd.env.tmpl
var envText string

var (
	script  = template.Must(template.New("install.sh").Parse(scriptText))
	envTmpl = template.Must(template.New("serendipd.env").Parse(envText))
)

// The helm serendipd runs, pinned (spec 033 T016): the latest Helm 3
// release on 2026-12-23. The sums are helm's own, from
// https://get.helm.sh/helm-<version>-linux-<arch>.tar.gz.sha256sum.
const (
	HelmVersion     = "v3.22.2"
	helmSHA256AMD64 = "ceb5ab7ba9f8e973a79c23fe68b5932dbf4f943cb2de0679aaf54e68794a9ffd"
	helmSHA256ARM64 = "1206981b10ab2ec836a94c9b9041712baf465d58bf89841d57366d4e04c80e7d"
)

// Unit is serendipd's systemd unit, as install.sh writes it.
func Unit() string { return unitText }

// Env is serendipd's environment file for tag, as install.sh writes it.
func Env(tag string) (string, error) {
	if !tagPattern.MatchString(tag) {
		return "", fmt.Errorf("install: tag %q isn't preview-YYYYMMDD-<sha7>", tag)
	}
	var b strings.Builder
	if err := envTmpl.Execute(&b, struct{ Tag string }{tag}); err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	return b.String(), nil
}

// Binaries are what install.sh downloads for each architecture, as
// "<name>-linux-<arch>" assets.
var Binaries = []string{"serendip-agent", "serendipd", "serendip"}

// Arches are the Linux architectures a release carries.
var Arches = []string{"amd64", "arm64"}

// Params are what the script is rendered with.
type Params struct {
	// Tag is the release's build stamp, preview-YYYYMMDD-<sha7>.
	Tag string
	// BaseURL is where the assets are downloaded from, without a trailing
	// slash: the release's download address, or a test server's.
	BaseURL string
	// Sums maps each asset name to its hex SHA-256. Every Linux binary
	// must have one.
	Sums map[string]string
}

var (
	tagPattern  = regexp.MustCompile(`^preview-[0-9]{8}-[0-9a-f]{7}(-dirty)?$`)
	urlPattern  = regexp.MustCompile(`^https?://[A-Za-z0-9.\-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~\-/]*)?$`)
	hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Asset is a Linux binary's asset name.
func Asset(binary, arch string) string { return binary + "-linux-" + arch }

// Render returns install.sh. Every value lands in a shell script, so each
// is checked against a strict pattern first.
func Render(p Params) (string, error) {
	if !tagPattern.MatchString(p.Tag) {
		return "", fmt.Errorf("install: tag %q isn't preview-YYYYMMDD-<sha7>", p.Tag)
	}
	if !urlPattern.MatchString(p.BaseURL) || strings.HasSuffix(p.BaseURL, "/") {
		return "", fmt.Errorf("install: base URL %q isn't http(s)://host[:port][/path] without a trailing slash", p.BaseURL)
	}
	type file struct{ Name, Arch, Sum string }
	var files []file
	for _, arch := range Arches {
		for _, b := range Binaries {
			name := Asset(b, arch)
			sum, ok := p.Sums[name]
			if !ok {
				return "", fmt.Errorf("install: no SHA-256 for %s", name)
			}
			if !hashPattern.MatchString(sum) {
				return "", fmt.Errorf("install: %s's SHA-256 isn't 64 lowercase hex digits", name)
			}
			files = append(files, file{name, arch, sum})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.Name, b.Name) })
	env, err := Env(p.Tag)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = script.Execute(&b, struct {
		Params
		Binaries                         []string
		Files                            []file
		HelmVersion                      string
		HelmSHA256AMD64, HelmSHA256ARM64 string
		Env, Unit                        string
	}{p, Binaries, files, HelmVersion, helmSHA256AMD64, helmSHA256ARM64, env, unitText})
	if err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	return b.String(), nil
}
