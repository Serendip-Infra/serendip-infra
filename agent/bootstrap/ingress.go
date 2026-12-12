package bootstrap

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// K3s's bundled Traefik is off on every Serendip server (spec 037): nothing
// in Serendip routes through it, and its CRD chart claims the Gateway API
// definitions Serendip installs itself (bug #515). One K3s config drop-in
// does it, for a new install and for the agent's one-time migration of an
// existing one ("disable+" adds to whatever else a config disables).
const BundledIngressDropIn = "/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml"

// BundledIngressConfig is the drop-in's content.
var BundledIngressConfig = []byte("# Written by serendip-agent (specs/037-disable-bundled-traefik): K3s's\n" +
	"# bundled Traefik stays off; Serendip routes through its Gateway capability.\n" +
	"disable+:\n  - traefik\n")

// WriteBundledIngressDropIn writes the drop-in under root ("/" on a real
// host), atomically, unless it's already there as written; it reports
// whether it wrote. Its directories are world-readable (0755), as K3s
// makes /etc/rancher/k3s itself.
func WriteBundledIngressDropIn(root string) (bool, error) {
	full := filepath.Join(root, filepath.FromSlash(BundledIngressDropIn))
	if b, err := os.ReadFile(full); err == nil && bytes.Equal(b, BundledIngressConfig) {
		return false, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("bootstrap: read %s: %w", full, err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return false, fmt.Errorf("bootstrap: create %s: %w", filepath.Dir(full), err)
	}
	if err := writeAtomic(full, BundledIngressConfig); err != nil {
		return false, fmt.Errorf("bootstrap: write %s: %w", full, err)
	}
	if err := os.Chmod(full, 0o644); err != nil {
		return false, fmt.Errorf("bootstrap: chmod %s: %w", full, err)
	}
	return true, nil
}
