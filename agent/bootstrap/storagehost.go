package bootstrap

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// What replicated storage (Longhorn) needs of each host (spec 032 T016):
// the iSCSI initiator running, its kernel module loaded, and multipathd, where
// it runs, leaving the volumes' devices alone. A device multipathd claims
// can't be mounted.
const (
	// ISCSIModule is the kernel module the initiator connects through.
	ISCSIModule = "iscsi_tcp"
	// StorageModulePath loads ISCSIModule at every boot.
	StorageModulePath = "/etc/modules-load.d/60-serendip-storage.conf"
	// StorageMultipathPath is the exception, in the directory multipathd
	// reads beside its own multipath.conf, which stays the machine owner's.
	StorageMultipathPath = "/etc/multipath/conf.d/60-serendip-storage.conf"
	// StorageMultipathRule is the exception as multipathd lists it.
	StorageMultipathRule = "IET:VIRTUAL-DISK"
	// iscsidPID is where the initiator's unit keeps its process ID.
	iscsidPID = "/run/iscsid.pid"
)

// storageHostFiles are the files and their contents. The exception names
// Longhorn's devices by vendor and product, not every sd* disk as
// Longhorn's own advice does: a machine may have real multipath disks.
var storageHostFiles = []struct {
	path    string
	content []byte
}{
	{StorageModulePath, []byte("# Written by serendip-agent (specs/032-storage): replicated storage needs it.\n" + ISCSIModule + "\n")},
	{StorageMultipathPath, []byte("# Written by serendip-agent (specs/032-storage): multipathd leaves the\n" +
		"# replicated storage's own devices alone.\n" +
		"blacklist {\n    device {\n        vendor \"IET\"\n        product \"VIRTUAL-DISK\"\n    }\n}\n")},
}

// WriteStorageHostFiles writes the files that aren't already there as
// written, under root ("/" on a real host), each atomically, and answers
// the paths it wrote.
func WriteStorageHostFiles(root string) ([]string, error) {
	var wrote []string
	for _, f := range storageHostFiles {
		full := filepath.Join(root, filepath.FromSlash(f.path))
		b, err := os.ReadFile(full)
		if err == nil && bytes.Equal(b, f.content) {
			continue
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return wrote, fmt.Errorf("bootstrap: read %s: %w", full, err)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return wrote, fmt.Errorf("bootstrap: create %s: %w", filepath.Dir(full), err)
		}
		if err := writeAtomic(full, f.content); err != nil {
			return wrote, fmt.Errorf("bootstrap: write %s: %w", full, err)
		}
		if err := os.Chmod(full, 0o644); err != nil {
			return wrote, fmt.Errorf("bootstrap: chmod %s: %w", full, err)
		}
		wrote = append(wrote, f.path)
	}
	return wrote, nil
}

// StorageModuleLoaded reports whether the kernel has ISCSIModule.
func StorageModuleLoaded(root string) bool {
	_, err := os.Stat(filepath.Join(root, "sys", "module", ISCSIModule))
	return err == nil
}

// StorageHostMissing is what the host still lacks for replicated storage,
// for a person; empty when it's prepared. It only reads a few small files:
// the agent's report asks on every heartbeat. So it can't ask multipathd
// which rules it runs with; the operation does.
func StorageHostMissing(root string) []string {
	var missing []string
	for _, f := range storageHostFiles {
		if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.path))); err != nil || !bytes.Equal(b, f.content) {
			missing = append(missing, "the file "+f.path)
		}
	}
	if !StorageModuleLoaded(root) {
		missing = append(missing, "the kernel module "+ISCSIModule)
	}
	if !iscsidRuns(root) {
		missing = append(missing, "a running iscsid")
	}
	if links, _ := filepath.Glob(filepath.Join(root, "etc", "systemd", "system", "*.wants", "iscsid.service")); len(links) == 0 {
		missing = append(missing, "iscsid started at boot")
	}
	return missing
}

// iscsidRuns checks the process its PID file names: the file alone
// outlives a crash.
func iscsidRuns(root string) bool {
	pid, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(iscsidPID)))
	if err != nil {
		return false
	}
	p := strings.TrimSpace(string(pid))
	if p == "" || strings.Trim(p, "0123456789") != "" {
		return false
	}
	comm, err := os.ReadFile(filepath.Join(root, "proc", p, "comm"))
	return err == nil && strings.TrimSpace(string(comm)) == "iscsid"
}
