package bootstrap

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeProc makes root/proc/sys/<key> exist, as on a host.
func fakeProc(t *testing.T, root string) {
	t.Helper()
	for _, s := range ciliumSysctls {
		p := filepath.Join(root, "proc", "sys", filepath.FromSlash(s.key))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCiliumSysctlFile(t *testing.T) {
	got := string(CiliumSysctlFile())
	if !strings.Contains(got, "\nnet.ipv4.conf.all.accept_local = 1\n") {
		t.Errorf("file lacks accept_local:\n%s", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if !strings.HasPrefix(line, "#") && !strings.Contains(line, " = ") {
			t.Errorf("not a sysctl.d line: %q", line)
		}
	}
}

func TestWriteCiliumSysctls(t *testing.T) {
	root := t.TempDir()
	fakeProc(t, root)
	if err := writeCiliumSysctls(root, CNICilium); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, filepath.FromSlash(CiliumSysctlPath))
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(CiliumSysctlFile()) {
		t.Error("written file differs from CiliumSysctlFile()")
	}
	// Modes are a Linux check (the agent runs only there).
	if fi, _ := os.Stat(file); runtime.GOOS == "linux" && fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v, want 0644 (systemd-sysctl reads it)", fi.Mode().Perm())
	}
	now, _ := os.ReadFile(filepath.Join(root, "proc", "sys", "net", "ipv4", "conf", "all", "accept_local"))
	if strings.TrimSpace(string(now)) != "1" {
		t.Errorf("accept_local now %q, want 1 (applied at once)", now)
	}

	// Again: the same result, no error.
	if err := writeCiliumSysctls(root, CNICilium); err != nil {
		t.Fatal(err)
	}

	// A later --cni default removes the file.
	if err := writeCiliumSysctls(root, CNIDefault); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("stale sysctl file kept: %v", err)
	}
	// And with nothing there, nothing fails.
	if err := writeCiliumSysctls(t.TempDir(), CNIDefault); err != nil {
		t.Fatal(err)
	}
}

func TestWriteCiliumSysctls_NoProc(t *testing.T) {
	// A kernel without the setting fails clearly, naming it.
	err := writeCiliumSysctls(t.TempDir(), CNICilium)
	if err == nil || !strings.Contains(err.Error(), "net.ipv4.conf.all.accept_local") {
		t.Errorf("got %v, want an error naming the setting", err)
	}
}
