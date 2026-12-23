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

var script = template.Must(template.New("install.sh").Parse(scriptText))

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
	var b strings.Builder
	err := script.Execute(&b, struct {
		Params
		Binaries []string
		Files    []file
	}{p, Binaries, files})
	if err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	return b.String(), nil
}
