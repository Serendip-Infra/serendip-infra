package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

const testBackupDir = backupsDir + "/20261208T101500Z-op1"

// sqliteServer is a single server on SQLite with a database and its WAL.
func sqliteServer(t *testing.T, r *fakeRunner) Host {
	t.Helper()
	h := host(t, r)
	h.Now = func() time.Time { return time.Date(2026, 12, 8, 10, 15, 0, 0, time.UTC) }
	touch(t, h.Root, k3sBin)
	copyFile(t, h.Root, "k3s.service.t001", serverUnit)
	write(t, h.Root, stateDB, "sqlite database")
	write(t, h.Root, stateDB+"-wal", "wal")
	return h
}

func planOp(typ, plan string, params map[string]string) client.Operation {
	op := operation(typ, params)
	op.Spec.PlanID, op.Spec.PlanStep = plan, 2
	return op
}

func TestBackupDatastore(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := sqliteServer(t, r)
	s, prog := session("")
	op := planOp("backupDatastore", "plan-1", nil)
	out, err := h.backupDatastore(context.Background(), op, s)
	if err != nil {
		t.Fatal(err)
	}
	// 15 + 3 bytes; no -shm file was there, so none is copied.
	if out.Result["backup"] != testBackupDir || out.Result["bytes"] != "18" {
		t.Errorf("result: %v", out.Result)
	}
	equal(t, "commands", r.lines(), []string{"systemctl stop k3s", "systemctl start k3s", "systemctl is-active k3s"})
	dir := filepath.Join(h.Root, filepath.FromSlash(testBackupDir))
	if b, _ := os.ReadFile(filepath.Join(dir, "state.db")); string(b) != "sqlite database" {
		t.Errorf("copy: %q", b)
	}
	var m backupManifest
	b, _ := os.ReadFile(filepath.Join(dir, manifestName))
	if err := json.Unmarshal(b, &m); err != nil || m.Operation != "op1" || m.Plan != "plan-1" || len(m.Files) != 2 ||
		m.Files[0].Name != "state.db" || len(m.Files[0].SHA256) != 64 {
		t.Errorf("manifest: %s %v", b, err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 && os.PathSeparator == '/' {
		t.Errorf("directory mode %v", fi.Mode())
	}
	if len(prog.lines) == 0 {
		t.Error("no progress")
	}

	// Again: the backup is there, nothing is stopped.
	r.cmds = nil
	again, err := h.backupDatastore(context.Background(), op, s)
	if err != nil || again.Result["backup"] != testBackupDir || len(r.lines()) != 0 {
		t.Errorf("re-run: %v %v %q", again.Result, err, r.lines())
	}
	if v, err := h.verifyBackupDatastore(context.Background(), op, s); err != nil || v.Result["backup"] != testBackupDir {
		t.Errorf("verify: %v %v", v.Result, err)
	}
	// Another operation's backup isn't this one's.
	other := operation("backupDatastore", nil)
	other.Metadata.ID = "op2"
	if _, err := h.verifyBackupDatastore(context.Background(), other, s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("another operation's backup verified: %v", err)
	}
}

func TestBackupDatastoreStartsK3sAgain(t *testing.T) {
	healthy := k3sAnswers("True")
	r := &fakeRunner{answer: func(c Command) (string, error) {
		if line(c) == "systemctl stop k3s" {
			return "", errors.New("stop failed")
		}
		return healthy(c)
	}}
	h := sqliteServer(t, r)
	s, _ := session("")
	if _, err := h.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err == nil {
		t.Fatal("a failed stop succeeded")
	}
	equal(t, "commands", r.lines(), []string{"systemctl stop k3s", "systemctl start k3s", "systemctl is-active k3s"})

	// A copy that fails (the database can't be read) leaves no backup, and
	// K3s is started again.
	r2 := &fakeRunner{answer: k3sAnswers("True")}
	h2 := sqliteServer(t, r2)
	db := filepath.Join(h2.Root, filepath.FromSlash(stateDB))
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(db, 0o700); err != nil { // there, but not a file
		t.Fatal(err)
	}
	if _, err := h2.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err == nil {
		t.Fatal("a failed copy succeeded")
	}
	equal(t, "commands", r2.lines(), []string{"systemctl stop k3s", "systemctl start k3s", "systemctl is-active k3s"})
	if _, err := os.Stat(filepath.Join(h2.Root, filepath.FromSlash(testBackupDir))); !os.IsNotExist(err) {
		t.Errorf("a partial backup was left: %v", err)
	}
}

func TestBackupDatastoreSpaceAndLeftovers(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := sqliteServer(t, r)
	s, prog := session("")
	// What a crash mid-copy left: a directory with no manifest.
	write(t, h.Root, backupsDir+"/20261207T000000Z-old/state.db", "half")
	h.FreeSpace = func(string) int64 { return 100 << 20 }
	if _, err := h.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err == nil ||
		!strings.Contains(err.Error(), "MiB free") {
		t.Errorf("no space: %v", err)
	}
	if len(r.lines()) != 0 {
		t.Errorf("K3s stopped without room for the copy: %q", r.lines())
	}
	entries, _ := os.ReadDir(filepath.Join(h.Root, filepath.FromSlash(backupsDir)))
	if len(entries) != 0 {
		t.Errorf("left %v", entries)
	}
	if len(prog.lines) == 0 || !strings.Contains(prog.lines[0], "incomplete backup") {
		t.Errorf("progress: %q", prog.lines)
	}
}

// An agent stopping mid-backup still starts K3s again.
func TestBackupDatastoreCancelledStartsK3sAgain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	healthy := k3sAnswers("True")
	r := &fakeRunner{answer: func(c Command) (string, error) {
		if line(c) == "systemctl stop k3s" {
			cancel()
		}
		return healthy(c)
	}}
	h := sqliteServer(t, r)
	s, _ := session("")
	_, _ = h.backupDatastore(ctx, planOp("backupDatastore", "plan-1", nil), s)
	equal(t, "commands", r.lines(), []string{"systemctl stop k3s", "systemctl start k3s", "systemctl is-active k3s"})
}

func TestVerifyBackupDatastoreStartsAStoppedK3s(t *testing.T) {
	stopped := true
	healthy := k3sAnswers("True")
	r := &fakeRunner{answer: func(c Command) (string, error) {
		switch line(c) {
		case "systemctl start k3s":
			stopped = false
		case "systemctl is-active k3s":
			if stopped {
				return "inactive\n", errors.New("exit status 3")
			}
		}
		return healthy(c)
	}}
	h := sqliteServer(t, r)
	s, _ := session("")
	if _, err := h.verifyBackupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("no backup verified: %v", err)
	}
	if stopped {
		t.Error("K3s left stopped")
	}
}

func TestBackupDatastoreRefusals(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")}
	h := host(t, r)
	s, _ := session("")
	op := planOp("backupDatastore", "plan-1", nil)
	if _, err := h.backupDatastore(context.Background(), op, s); err == nil {
		t.Error("backed up a machine without K3s")
	}
	touch(t, h.Root, k3sBin, serverUnit)
	if _, err := h.backupDatastore(context.Background(), op, s); err == nil || !strings.Contains(err.Error(), "no SQLite") {
		t.Errorf("no database: %v", err)
	}
	write(t, h.Root, stateDB, "db")
	touch(t, h.Root, etcdDir+"/member/x")
	if _, err := h.backupDatastore(context.Background(), op, s); err == nil || !strings.Contains(err.Error(), "already replicated") {
		t.Errorf("replicated: %v", err)
	}
	if len(r.lines()) != 0 {
		t.Errorf("ran %q", r.lines())
	}
}

// converting answers like a healthy node and, on the restart, does what
// K3s does with cluster-init (T001, U1): the database renamed, the
// replicated datastore created.
func converting(root string) func(c Command) (string, error) {
	healthy := k3sAnswers("True")
	return func(c Command) (string, error) {
		if line(c) == "systemctl restart k3s" {
			db := filepath.Join(root, filepath.FromSlash(stateDB))
			_ = os.Rename(db, db+".migrated")
			_ = os.MkdirAll(filepath.Join(root, filepath.FromSlash(etcdDir), "member"), 0o700)
		}
		return healthy(c)
	}
}

func TestConvertDatastore(t *testing.T) {
	r := &fakeRunner{}
	h := sqliteServer(t, r)
	body := "etcd_server_has_leader 1\n"
	metrics(t, &h, &body)
	r.answer = converting(h.Root)
	s, _ := session("")
	if _, err := h.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err != nil {
		t.Fatal(err)
	}
	r.cmds = nil
	op := planOp("convertDatastore", "plan-1", map[string]string{"backup": testBackupDir})
	op.Metadata.ID = "op2"
	out, err := h.convertDatastore(context.Background(), op, s)
	if err != nil {
		t.Fatal(err)
	}
	if out.Result["datastore"] != datastoreReplicated {
		t.Errorf("result: %v", out.Result)
	}
	equal(t, "commands", r.lines(), []string{"systemctl restart k3s", "systemctl is-active k3s",
		k3sBin + ` kubectl --kubeconfig ` + kubeletConfig + ` get node worker-1 -o jsonpath={.status.conditions[?(@.type=="Ready")].status}`})
	if b, _ := os.ReadFile(filepath.Join(h.Root, filepath.FromSlash(clusterInitFile))); !strings.Contains(string(b), "\ncluster-init: true\n") {
		t.Errorf("drop-in: %q", b)
	}
	// Readable by a non-root kubectl, like K3s's other drop-ins.
	if fi, err := os.Stat(filepath.Join(h.Root, filepath.FromSlash(clusterInitFile))); err != nil ||
		(runtime.GOOS != "windows" && fi.Mode().Perm() != 0o644) {
		t.Errorf("drop-in mode: %v %v", fi, err)
	}
	// The drop-in isn't a setting a joining server must match.
	if set, err := h.serverSettings(); err != nil || set["cluster-init"] != "" {
		t.Errorf("settings: %v %v", set, err)
	}

	// Again: verified, not restarted.
	r.cmds = nil
	if _, err := h.convertDatastore(context.Background(), op, s); err != nil {
		t.Fatal(err)
	}
	for _, l := range r.lines() {
		if strings.Contains(l, "restart") {
			t.Errorf("restarted again: %q", l)
		}
	}
	if _, err := h.verifyConvertDatastore(context.Background(), op, s); err != nil {
		t.Errorf("verify: %v", err)
	}
	body = "etcd_server_has_leader 0\n"
	if _, err := h.verifyConvertDatastore(context.Background(), op, s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("verify without a leader: %v", err)
	}
}

func TestConvertDatastoreFailureNamesTheBackup(t *testing.T) {
	r := &fakeRunner{answer: k3sAnswers("True")} // the restart converts nothing
	h := sqliteServer(t, r)
	body := "etcd_server_has_leader 1\n"
	metrics(t, &h, &body)
	s, _ := session("")
	if _, err := h.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err != nil {
		t.Fatal(err)
	}
	_, err := h.convertDatastore(context.Background(), planOp("convertDatastore", "plan-1", map[string]string{"backup": testBackupDir}), s)
	if err == nil || !strings.Contains(err.Error(), testBackupDir) || !strings.Contains(err.Error(), "nothing was undone") {
		t.Errorf("got %v", err)
	}
	if _, err := h.verifyConvertDatastore(context.Background(), planOp("convertDatastore", "plan-1", nil), s); !errors.Is(err, run.ErrNotDone) {
		t.Errorf("verify: %v", err)
	}
}

// The conversion refuses, before anything runs or is written, without a
// complete backup from the same plan.
func TestConvertDatastoreRefusals(t *testing.T) {
	cases := []struct {
		name, plan, backup string
		prepare            func(t *testing.T, root string)
		want               string
	}{
		{name: "no backup parameter", plan: "plan-1", want: "backup"},
		{name: "not a plan step", backup: testBackupDir, want: "plan step"},
		{name: "another plan's backup", plan: "plan-2", backup: testBackupDir, want: "another plan"},
		{name: "outside the backups", plan: "plan-1", backup: "/var/lib/rancher/k3s/server/db", want: "isn't one of this agent's backups"},
		{name: "a dot segment", plan: "plan-1", backup: backupsDir + "/../backups/20261208T101500Z-op1", want: "isn't one of this agent's backups"},
		{name: "a nested path", plan: "plan-1", backup: testBackupDir + "/x", want: "isn't one of this agent's backups"},
		{name: "no such backup", plan: "plan-1", backup: backupsDir + "/missing", want: "no manifest"},
		{name: "a file cut short", plan: "plan-1", backup: testBackupDir, want: "not the size recorded",
			prepare: func(t *testing.T, root string) {
				write(t, root, testBackupDir+"/state.db", "short")
			}},
		{name: "a file changed, same size", plan: "plan-1", backup: testBackupDir, want: "hash differs",
			prepare: func(t *testing.T, root string) {
				write(t, root, testBackupDir+"/state.db", "sqlite DATABASE")
			}},
		{name: "a file gone", plan: "plan-1", backup: testBackupDir, want: "not the size recorded",
			prepare: func(t *testing.T, root string) {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(testBackupDir), "state.db-wal")); err != nil {
					t.Fatal(err)
				}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeRunner{answer: k3sAnswers("True")}
			h := sqliteServer(t, r)
			s, _ := session("")
			if _, err := h.backupDatastore(context.Background(), planOp("backupDatastore", "plan-1", nil), s); err != nil {
				t.Fatal(err)
			}
			if tc.prepare != nil {
				tc.prepare(t, h.Root)
			}
			r.cmds = nil
			params := map[string]string{}
			if tc.backup != "" {
				params["backup"] = tc.backup
			}
			_, err := h.convertDatastore(context.Background(), planOp("convertDatastore", tc.plan, params), s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if len(r.lines()) != 0 {
				t.Errorf("ran %q", r.lines())
			}
			if _, err := os.Stat(filepath.Join(h.Root, filepath.FromSlash(clusterInitFile))); !os.IsNotExist(err) {
				t.Error("the conversion's setting was written")
			}
		})
	}
}
