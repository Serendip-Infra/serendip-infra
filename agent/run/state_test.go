package run

import (
	"context"
	"errors"
	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestState_SaveAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if _, _, err := Load(dir); !errors.Is(err, ErrNotJoined) {
		t.Fatalf("Load before a join = %v, want ErrNotJoined", err)
	}
	want := State{NodeID: "n-1", Name: "worker-1", Server: "http://10.0.0.1:8089"}
	if err := Save(dir, want, "snode_abc"); err != nil {
		t.Fatal(err)
	}
	got, cred, err := Load(dir)
	if err != nil || got != want || cred != "snode_abc" {
		t.Fatalf("Load = %+v, %q, %v", got, cred, err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, nodeFile))
	if strings.Contains(string(raw), "snode_abc") {
		t.Error("node.json holds the credential")
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{nodeFile, credentialFile} {
			fi, err := os.Stat(filepath.Join(dir, name))
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s mode = %v, %v; want 0600", name, fi.Mode().Perm(), err)
			}
		}
		if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
			t.Errorf("state dir mode = %v, want 0700", fi.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("state dir holds %d files, want 2 (no temporary left)", len(entries))
	}
}

func TestState_SaveRefusesAnEmptyCredential(t *testing.T) {
	if err := Save(t.TempDir(), State{NodeID: "n", Server: "http://x:1"}, ""); err == nil {
		t.Error("saved a state with no credential")
	}
}

func TestMachine_Report(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/os-release", "NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.5 LTS\"\n")
	write("proc/sys/kernel/osrelease", "6.8.0-90-generic\n")
	write("etc/resolv.conf", "# x\nnameserver 127.0.0.53\nnameserver fe80::1%eth0\nsearch lan\n")
	write("usr/local/bin/k3s", "")
	if err := os.MkdirAll(filepath.Join(root, "run/systemd/system"), 0o755); err != nil {
		t.Fatal(err)
	}
	free := int64(5<<30 + 12345)
	m := Machine{Root: root, Interfaces: func() []string { return []string{"10.0.0.4/24"} }, FreeDisk: func() int64 { return free }}
	rep := m.Report(context.Background())
	if rep.OS != runtime.GOOS || rep.Distribution != "Ubuntu 24.04.5 LTS" || rep.Kernel != "6.8.0-90-generic" || rep.InitSystem != "systemd" ||
		!rep.ClusterInstalled || rep.Arch != runtime.GOARCH {
		t.Errorf("report = %+v", rep)
	}
	if len(rep.DNSServers) != 1 || rep.DNSServers[0] != "127.0.0.53" {
		t.Errorf("dns = %v, want the address without a zone only", rep.DNSServers)
	}
	if rep.FreeDiskBytes != 5<<30 {
		t.Errorf("free disk = %d, want it rounded down to 5 GiB", rep.FreeDiskBytes)
	}
	if rep.ReplicatedStorage != "notPrepared" {
		t.Errorf("replicated storage = %q on a machine nobody set up", rep.ReplicatedStorage)
	}
	// Set up: the files, the module, and an iscsid that runs.
	if _, err := bootstrap.WriteStorageHostFiles(root); err != nil {
		t.Fatal(err)
	}
	write("sys/module/iscsi_tcp/refcnt", "0\n")
	write("run/iscsid.pid", "812\n")
	if got := m.Report(context.Background()).ReplicatedStorage; got != "notPrepared" {
		t.Errorf("replicated storage = %q with iscsid's PID file but no process", got)
	}
	write("proc/812/comm", "iscsid\n")
	if got := m.Report(context.Background()).ReplicatedStorage; got != "notPrepared" {
		t.Errorf("replicated storage = %q with iscsid not started at boot", got)
	}
	write("etc/systemd/system/sysinit.target.wants/iscsid.service", "")
	if got := m.Report(context.Background()).ReplicatedStorage; got != "prepared" {
		t.Errorf("replicated storage = %q once set up", got)
	}
	// A small change on the disk doesn't change the report (RP-178).
	free += 1 << 20
	if m.Report(context.Background()).FreeDiskBytes != rep.FreeDiskBytes {
		t.Error("a 1 MiB write changed the report")
	}
}
