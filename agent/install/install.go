// Package install holds the node install script and the agent's systemd
// unit (spec 031 T016). serendipd's agent channel renders the script
// with its own address and the SHA-256 of the binaries it serves; the
// script carries the unit.
package install

import (
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"text/template"
)

//go:embed install.sh.tmpl
var scriptText string

// Unit is the serendip-agent.service systemd unit the script installs.
//
//go:embed serendip-agent.service
var Unit string

var script = template.Must(template.New("install.sh").Parse(scriptText))

// Params are what the script is rendered with.
type Params struct {
	// Server is the agent channel as the machine reaches it,
	// http(s)://host:port.
	Server string
	// SHA256AMD64 and SHA256ARM64 are the binaries' hex SHA-256; an
	// empty one means the server doesn't serve that architecture, and
	// the script stops on such a machine.
	SHA256AMD64, SHA256ARM64 string
}

var (
	serverPattern = regexp.MustCompile(`^https?://[A-Za-z0-9.\-]+(:[0-9]{1,5})?$|^https?://\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)
	hashPattern   = regexp.MustCompile(`^([0-9a-f]{64})?$`)
)

// Render returns the install script. Every value lands in the shell
// script, so each is checked against a strict pattern first.
func Render(p Params) (string, error) {
	if !serverPattern.MatchString(p.Server) || !portInRange(p.Server) {
		return "", fmt.Errorf("install: server %q isn't http(s)://host[:port]", p.Server)
	}
	if !hashPattern.MatchString(p.SHA256AMD64) || !hashPattern.MatchString(p.SHA256ARM64) {
		return "", errors.New("install: a SHA-256 isn't 64 lowercase hex digits")
	}
	var b strings.Builder
	err := script.Execute(&b, struct {
		Params
		Unit string
	}{p, Unit})
	if err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	return b.String(), nil
}

// portInRange reports whether server's port, if it names one, is at most
// 65535 (the pattern allows five digits).
func portInRange(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		return err == nil && n >= 1 && n <= 65535
	}
	return true
}
