// Package install holds the node install script and the agent's systemd
// unit (spec 031 T016). serendipd's agent channel renders the script
// with its own address, the SHA-256 of the binaries it serves and the
// channel's CA (spec 034 plan decision 9); the script carries the unit.
package install

import (
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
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
	// https://host:port.
	Server string
	// SHA256AMD64 and SHA256ARM64 are the binaries' hex SHA-256; an
	// empty one means the server doesn't serve that architecture, and
	// the script stops on such a machine.
	SHA256AMD64, SHA256ARM64 string
	// CA is the channel's CA certificate, PEM: the script's downloads
	// trust it alone, and the agent keeps it as the channel's only trust
	// root.
	CA []byte
}

var (
	serverPattern = regexp.MustCompile(`^https://[A-Za-z0-9.\-]+(:[0-9]{1,5})?$|^https://\[[0-9A-Fa-f:.]+\](:[0-9]{1,5})?$`)
	hashPattern   = regexp.MustCompile(`^([0-9a-f]{64})?$`)
)

// Render returns the install script. Every value lands in the shell
// script, so each is checked against a strict pattern first, and the CA
// goes in re-encoded from its parsed certificate.
func Render(p Params) (string, error) {
	if err := CheckServer(p.Server); err != nil {
		return "", err
	}
	if !hashPattern.MatchString(p.SHA256AMD64) || !hashPattern.MatchString(p.SHA256ARM64) {
		return "", errors.New("install: a SHA-256 isn't 64 lowercase hex digits")
	}
	ca, sum, err := CACertificate(p.CA)
	if err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	var b strings.Builder
	err = script.Execute(&b, struct {
		Params
		CAPEM, CASHA256, Unit string
	}{p, ca, sum, Unit})
	if err != nil {
		return "", fmt.Errorf("install: %w", err)
	}
	return b.String(), nil
}

// CheckServer checks that server is https://host[:port] and nothing that
// could break a shell line: the script and the printed command name it.
func CheckServer(server string) error {
	if !serverPattern.MatchString(server) || !portInRange(server) {
		return fmt.Errorf("install: server %q isn't https://host[:port]", server)
	}
	return nil
}

// CACertificate checks that caPEM is one CA certificate and answers it
// re-encoded as PEM, with its SHA-256 (lower-case hex of the DER, as GET
// /v1/platform/https/ca gives it).
func CACertificate(caPEM []byte) (string, string, error) {
	block, rest := pem.Decode(caPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return "", "", errors.New("the channel's CA isn't a PEM certificate")
	}
	if next, _ := pem.Decode(rest); next != nil {
		return "", "", errors.New("the channel's CA is more than one certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", "", fmt.Errorf("the channel's CA doesn't parse: %w", err)
	}
	if !cert.IsCA {
		return "", "", errors.New("the channel's CA certificate isn't a CA's")
	}
	sum := sha256.Sum256(cert.Raw)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})), hex.EncodeToString(sum[:]), nil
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
