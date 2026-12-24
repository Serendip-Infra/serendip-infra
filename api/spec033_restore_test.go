package api_test

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// fakeSetupRestorer records what it was given, and answers as told.
type fakeSetupRestorer struct {
	mu       sync.Mutex
	looks    []resource.RecoveryKitText
	starts   []string
	startErr error
	lookErr  error
}

func (f *fakeSetupRestorer) Look(_ context.Context, kit resource.RecoveryKitText, backup string) (api.SetupRestoreLook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.looks = append(f.looks, kit)
	return api.SetupRestoreLook{Install: kit.Install, CanRestore: true, Backups: []api.SetupRestoreBackup{{ID: "b1"}}}, f.lookErr
}

func (f *fakeSetupRestorer) Start(_ context.Context, _ resource.RecoveryKitText, backup string) (api.SetupRestoreProgress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return api.SetupRestoreProgress{}, f.startErr
	}
	f.starts = append(f.starts, backup)
	return api.SetupRestoreProgress{Status: api.RestoreRunning, Backup: "b1"}, nil
}

func (f *fakeSetupRestorer) Progress(context.Context) (api.SetupRestoreProgress, error) {
	return api.SetupRestoreProgress{Status: api.RestoreNone}, nil
}

const testKitSecret = "kit-secret-key-0123456789"

func testKitText(t *testing.T) string {
	t.Helper()
	text, err := resource.RecoveryKitText{Install: strings.Repeat("a", 32), Endpoint: "https://s3.example", Bucket: "b",
		AccessKey: "kit-access-key", SecretKey: testKitSecret, EncryptionKey: "kit-encryption-key"}.Text()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// Spec 033 T012: the restore routes need the setup code, the kit in the
// body, and the word "restore"; they answer only while setup waits.
func TestSpec033_RestoreRoutes(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := &fakeSetupRestorer{}
	w := newSetupWorld(t, api.WithSetupRestorer(f))
	kit := testKitText(t)

	// Look: the kit parsed, handed on, nothing started.
	rec := w.setupCall(http.MethodPost, "/v1/setup/restore/look", api.SetupRestoreRequest{Kit: kit})
	look := decodeAs[api.SetupRestoreLook](t, rec)
	if !look.CanRestore || look.Install != strings.Repeat("a", 32) || len(f.looks) != 1 || f.looks[0].SecretKey != testKitSecret || len(f.starts) != 0 {
		t.Fatalf("look = %+v, looks %d, starts %v", look, len(f.looks), f.starts)
	}

	for _, c := range []struct {
		name, path string
		body       any
		want       int
		has        string
	}{
		{"no kit", "/v1/setup/restore/look", api.SetupRestoreRequest{}, http.StatusBadRequest, "kit"},
		{"a bad kit", "/v1/setup/restore/look", api.SetupRestoreRequest{Kit: "not a kit"}, http.StatusBadRequest, "kit"},
		{"a kit changed", "/v1/setup/restore", api.SetupRestoreRequest{Kit: strings.Replace(kit, "bucket: b", "bucket: c", 1), Confirm: "restore"}, http.StatusBadRequest, "kit"},
		{"not confirmed", "/v1/setup/restore", api.SetupRestoreRequest{Kit: kit, Confirm: "yes"}, http.StatusBadRequest, "confirm"},
		{"a query string", "/v1/setup/restore/look?kit=x", api.SetupRestoreRequest{Kit: kit}, http.StatusBadRequest, "query string"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := w.setupCall(http.MethodPost, c.path, c.body)
			if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.has) {
				t.Errorf("%d %s, want %d with %q", rec.Code, rec.Body, c.want, c.has)
			}
		})
	}
	if len(f.starts) != 0 {
		t.Fatalf("a refused call started a restore: %v", f.starts)
	}

	// Start: 202, with the backup asked for.
	rec = w.setupCall(http.MethodPost, "/v1/setup/restore", api.SetupRestoreRequest{Kit: kit, Backup: "b1", Confirm: "restore"})
	if rec.Code != http.StatusAccepted || len(f.starts) != 1 || f.starts[0] != "b1" {
		t.Fatalf("start: %d %s, starts %v", rec.Code, rec.Body, f.starts)
	}
	// A refusal and a busy restorer are 409s.
	for _, err := range []error{fmt.Errorf("%w: the store here holds 1 Project(s)", api.ErrRestoreRefused), api.ErrRestoreBusy} {
		f.startErr = err
		rec = w.setupCall(http.MethodPost, "/v1/setup/restore", api.SetupRestoreRequest{Kit: kit, Confirm: "restore"})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), err.Error()) {
			t.Errorf("start refused: %d %s", rec.Code, rec.Body)
		}
	}
	f.startErr = nil
	if rec := w.setupCall(http.MethodGet, "/v1/setup/restore", nil); rec.Code != http.StatusOK {
		t.Errorf("progress: %d %s", rec.Code, rec.Body)
	}

	// Without the setup code: refused.
	req := httptest.NewRequest(http.MethodGet, "/v1/setup/restore", nil)
	rr := httptest.NewRecorder()
	w.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("progress without the code: %d", rr.Code)
	}

	// Once setup isn't waiting, the restore isn't offered.
	for _, st := range []resource.SetupState{resource.SetupInstalling, resource.SetupInstalled} {
		w.state.Store(st)
		if rec := w.setupCall(http.MethodPost, "/v1/setup/restore/look", api.SetupRestoreRequest{Kit: kit}); rec.Code != http.StatusConflict {
			t.Errorf("look while %s: %d %s", st, rec.Code, rec.Body)
		}
	}
	// It goes on while restoring (one cut short).
	w.state.Store(resource.SetupRestoring)
	if rec := w.setupCall(http.MethodPost, "/v1/setup/restore", api.SetupRestoreRequest{Kit: kit, Confirm: "restore"}); rec.Code != http.StatusAccepted {
		t.Errorf("start while restoring: %d %s", rec.Code, rec.Body)
	}

	// The kit's keys are never logged.
	for _, secret := range []string{testKitSecret, "kit-access-key", "kit-encryption-key"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log holds the kit's %q", secret)
		}
	}
}

// Without a restorer (no cluster), the routes say so.
func TestSpec033_RestoreUnavailable(t *testing.T) {
	w := newSetupWorld(t)
	rec := w.setupCall(http.MethodPost, "/v1/setup/restore/look", api.SetupRestoreRequest{Kit: testKitText(t)})
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("look: %d %s", rec.Code, rec.Body)
	}
}
