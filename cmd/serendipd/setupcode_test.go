package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

var codeShape = regexp.MustCompile(`^[` + api.SetupCodeAlphabet + `]{4}(-[` + api.SetupCodeAlphabet + `]{4}){3}$`)

// Spec 033 T007: a held-back install keeps one live code, in a 0600 file
// beside the store and as its hash in the store; the file goes once setup
// no longer waits.
func TestEnsureSetupCode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	s, err := decideSetup(ctx, db, func(context.Context) (bool, error) { return false, nil })
	if err != nil || s == nil || s.State != resource.SetupNotSetUp {
		t.Fatalf("decide: %+v %v", s, err)
	}
	path := setupCodePath(filepath.Join(dir, "s.db"))

	// The first start makes a code.
	s, code, err := ensureSetupCode(ctx, db, s, path)
	if err != nil {
		t.Fatal(err)
	}
	if !codeShape.MatchString(code) {
		t.Errorf("code %q isn't four groups of four", code)
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(b)) != code {
		t.Fatalf("the file holds %q (%v), want the code", b, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("the file's mode is %v, want 0600", fi.Mode().Perm())
		}
	}
	stored, _ := sqlite.Setup(ctx, db)
	if stored.CodeHash != api.SetupCodeHash(code) || strings.Contains(stored.CodeHash, code) {
		t.Errorf("the store holds %q, want the code's hash", stored.CodeHash)
	}

	// A restart keeps it, without a write.
	again, code2, err := ensureSetupCode(ctx, db, stored, path)
	if err != nil || code2 != code || again.Version != stored.Version {
		t.Errorf("restart: code %q version %d (%v), want %q at %d", code2, again.Version, err, code, stored.Version)
	}

	// A lost file means a new code; the old one stops working.
	os.Remove(path)
	_, code3, err := ensureSetupCode(ctx, db, stored, path)
	if err != nil || code3 == code || code3 == "" {
		t.Errorf("after the file was lost: %q (%v)", code3, err)
	}
	if now, _ := sqlite.Setup(ctx, db); now.CodeHash != api.SetupCodeHash(code3) {
		t.Error("the store still holds the old code's hash")
	}

	// Once setup no longer waits, the file goes.
	done := &resource.Setup{State: resource.SetupDone, Adopted: "test"}
	if _, c, err := ensureSetupCode(ctx, db, done, path); err != nil || c != "" {
		t.Errorf("done: %q %v", c, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the code's file is still there after setup: %v", err)
	}
}
