package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// DefaultStateDir is where a resident agent keeps its state (spec 031
// plan decision 8).
const DefaultStateDir = "/var/lib/serendip-agent"

const (
	nodeFile       = "node.json"
	credentialFile = "credential"
	caFile         = "ca.pem"
)

// ErrNotJoined is a state directory with no node in it: run `join` first.
var ErrNotJoined = errors.New("run: this machine hasn't joined a control plane (run `serendip-agent join` first)")

// State is what the agent learned when it joined. The credential is kept
// apart, in its own 0600 file, so this can be printed.
type State struct {
	NodeID string `json:"nodeId"`
	Name   string `json:"name"`
	// Server is the agent channel's base URL.
	Server string `json:"server"`
	// CA is the channel's CA certificate (PEM), its only trust root over
	// https (spec 034 plan decision 9). It's kept in its own file,
	// ca.pem; a plain http:// server has none.
	CA []byte `json:"-"`
}

// Save writes the state, the credential and the CA, each 0600 in a 0700
// directory, node.json last: a node.json never names a node whose
// credential or CA wasn't kept.
func Save(dir string, s State, credential string) error {
	if s.NodeID == "" || s.Server == "" || credential == "" {
		return errors.New("run: save: node ID, server and credential are required")
	}
	if tlsServer(s.Server) != (len(s.CA) > 0) {
		return errors.New("run: save: an https server needs its CA, and a plain http one has none")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("run: create %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("run: restrict %s: %w", dir, err)
	}
	if err := writePrivate(filepath.Join(dir, credentialFile), []byte(credential+"\n")); err != nil {
		return err
	}
	if len(s.CA) > 0 {
		if err := writePrivate(filepath.Join(dir, caFile), s.CA); err != nil {
			return err
		}
	} else if err := os.Remove(filepath.Join(dir, caFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("run: remove an earlier CA: %w", err)
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("run: encode state: %w", err)
	}
	return writePrivate(filepath.Join(dir, nodeFile), append(raw, '\n'))
}

// Load reads the state (with the CA for an https server) and the
// credential; ErrNotJoined when there's no node.json.
func Load(dir string) (State, string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, nodeFile))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, "", ErrNotJoined
	}
	if err != nil {
		return State{}, "", fmt.Errorf("run: read state: %w", err)
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{}, "", fmt.Errorf("run: %s: %w", filepath.Join(dir, nodeFile), err)
	}
	if u, err := url.Parse(s.Server); s.NodeID == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return State{}, "", fmt.Errorf("run: %s names no node or no http(s) server", filepath.Join(dir, nodeFile))
	}
	cred, err := os.ReadFile(filepath.Join(dir, credentialFile))
	if err != nil {
		return State{}, "", fmt.Errorf("run: read the credential: %w", err)
	}
	c := strings.TrimSpace(string(cred))
	if c == "" {
		return State{}, "", fmt.Errorf("run: %s is empty", filepath.Join(dir, credentialFile))
	}
	if tlsServer(s.Server) {
		if s.CA, err = os.ReadFile(filepath.Join(dir, caFile)); err != nil {
			return State{}, "", fmt.Errorf("run: read the agent channel's CA: %w", err)
		}
		if len(s.CA) == 0 {
			return State{}, "", fmt.Errorf("run: %s is empty", filepath.Join(dir, caFile))
		}
	}
	return s, c, nil
}

// tlsServer says whether server is the channel over TLS.
func tlsServer(server string) bool { return strings.HasPrefix(server, "https://") }

// writePrivate writes a 0600 file through a temporary one and a rename,
// so a crash leaves the old file or the new, never half of one.
func writePrivate(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("run: write %s: %w", path, err)
	}
	// The rename lasts a power cut only once the directory is synced
	// (not possible everywhere: best effort).
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}
