package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// readinessNotSetUp is each platform capability's readiness while the
// install waits for its first setup (spec 033).
const readinessNotSetUp = "NotSetUp"

// clusterHasAdmin says whether the cluster already holds the identity
// service's administrator: nil when there's no cluster.
type clusterHasAdmin func(context.Context) (bool, error)

// decideSetup reads this install's setup state, recognising one from
// before spec 033 on first sight (plan decision 2). It answers nil when it
// can't tell: the store holds no install, and the cluster can't be read.
// Then nothing is held back and nothing is recorded, and the next start
// decides. The decision is recorded, and audited, as serendipd.
func decideSetup(ctx context.Context, db *sql.DB, hasAdmin clusterHasAdmin) (*resource.Setup, error) {
	s, err := sqlite.Setup(ctx, db)
	if err != nil || s != nil {
		return s, err
	}
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	reason, err := installHeld(ctx, db)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		if hasAdmin == nil {
			log.Print("serendipd: setup: no cluster configured, so whether this install was set up can't be told; nothing is held back")
			return nil, nil
		}
		found, err := askAdmin(ctx, hasAdmin)
		if err != nil {
			log.Printf("serendipd: setup: can't tell whether this install was set up, the cluster can't be read (%v); nothing is held back, the next start decides", err)
			return nil, nil
		}
		if found {
			reason = "the cluster already holds the sign-in administrator"
		}
	}
	next := resource.Setup{State: resource.SetupNotSetUp}
	if reason != "" {
		next = resource.Setup{State: resource.SetupDone, Adopted: reason}
	}
	saved, err := sqlite.SaveSetup(ctx, db, next)
	if err != nil {
		return nil, fmt.Errorf("setup: record the state: %w", err)
	}
	if reason != "" {
		log.Printf("serendipd: setup: this install was set up before setup was recorded (%s)", reason)
	}
	return &saved, nil
}

// adminAsks bounds askAdmin: how many reads, and the wait after a failed one.
var (
	adminAsks     = 4
	adminAskAfter = 10 * time.Second
)

// askAdmin asks the cluster whether it holds the sign-in administrator,
// again after a failure, for about a minute in all: an API server still
// starting beside serendipd (a boot) mustn't let a new install skip setup
// (RP-288). It answers the last error if no read succeeds.
func askAdmin(ctx context.Context, hasAdmin clusterHasAdmin) (bool, error) {
	var err error
	for i := 0; i < adminAsks; i++ {
		if i > 0 {
			t := time.NewTimer(adminAskAfter)
			select {
			case <-ctx.Done():
				t.Stop()
				return false, ctx.Err()
			case <-t.C:
			}
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var found bool
		found, err = hasAdmin(cctx)
		cancel()
		if err == nil {
			return found, nil
		}
	}
	return false, err
}

// installHeld says why the store already holds an install, or "" if it
// doesn't: a restore, any Project, or any package.
func installHeld(ctx context.Context, db *sql.DB) (string, error) {
	restored, err := sqlite.PlatformRestore(ctx, db)
	if err != nil {
		return "", err
	}
	if restored != nil {
		return "it was restored from a platform backup", nil
	}
	counts, err := sqlite.CountKinds(ctx, db)
	if err != nil {
		return "", err
	}
	if n := counts[string(resource.KindProject)]; n > 0 {
		return fmt.Sprintf("the store holds %d Projects", n), nil
	}
	if n := counts[string(resource.KindProviderInstance)]; n > 0 {
		return fmt.Sprintf("the store holds %d packages", n), nil
	}
	return "", nil
}

// setupHeldBack says whether a setup state holds the platform back.
func setupHeldBack(s *resource.Setup) bool {
	return s != nil && (s.State == resource.SetupNotSetUp || s.State == resource.SetupRestoring)
}

// setupView is this process's copy of the setup state, which the API reads
// on every setup call. Safe for concurrent use.
type setupView struct {
	mu sync.Mutex
	s  *resource.Setup
}

// set keeps s unless the view already holds a later version: two writers
// (a person's finish, serendipd's move to installed) each set what they
// saved, in either order.
func (v *setupView) set(s *resource.Setup) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if s != nil && v.s != nil && s.Version < v.s.Version {
		return
	}
	v.s = s
}

func (v *setupView) get() *resource.Setup {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.s
}

func (v *setupView) access() api.SetupAccess {
	return api.SetupAccess{
		Setup: v.get,
		Saved: func(s resource.Setup) { v.set(&s) },
		State: func() resource.SetupState {
			if s := v.get(); s != nil {
				return s.State
			}
			return ""
		},
		CodeHash: func() string {
			if s := v.get(); s != nil {
				return s.CodeHash
			}
			return ""
		},
	}
}

// setupCodePath is where the setup code is written: beside the store.
func setupCodePath(dbPath string) string { return dbPath + ".setup-code" }

// newSetupCode is 16 letters from api.SetupCodeAlphabet, 80 bits, shown in
// four groups.
func newSetupCode() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, x := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(api.SetupCodeAlphabet[int(x)%len(api.SetupCodeAlphabet)])
	}
	return sb.String(), nil
}

// ensureSetupCode makes sure a held-back install has a live code, in its
// file and as its hash in the store: the file's code when it matches,
// otherwise a new one (the file was lost, or this is the first start).
// While installing, the code still shows progress, so its file stays; once
// the code stops working, the file goes. It answers the state as stored and
// the code ("" when there's none, or when it's no longer made here).
func ensureSetupCode(ctx context.Context, db *sql.DB, s *resource.Setup, path string) (*resource.Setup, string, error) {
	if !setupHeldBack(s) {
		if s == nil || s.CodeHash == "" {
			removeSetupCode(path)
		}
		return s, "", nil
	}
	if b, err := os.ReadFile(path); err == nil {
		code := strings.TrimSpace(string(b))
		if s.CodeHash != "" && api.SetupCodeHash(code) == s.CodeHash {
			return s, code, nil
		}
	}
	code, err := newSetupCode()
	if err != nil {
		return nil, "", fmt.Errorf("setup: make a setup code: %w", err)
	}
	next := *s
	next.CodeHash = api.SetupCodeHash(code)
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	saved, err := sqlite.SaveSetup(ctx, db, next)
	if err != nil {
		return nil, "", fmt.Errorf("setup: record the setup code: %w", err)
	}
	tmp := path + ".tmp"
	// A leftover temp file would keep its own mode: start from none.
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", fmt.Errorf("setup: write the setup code: %w", err)
	}
	if err := os.WriteFile(tmp, []byte(code+"\n"), 0o600); err != nil {
		return nil, "", fmt.Errorf("setup: write the setup code: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, "", fmt.Errorf("setup: write the setup code: %w", err)
	}
	return &saved, code, nil
}

// logSetupCode says where to set the install up. The code itself is
// printed only to a terminal, so it doesn't sit in a service's journal.
func logSetupCode(consoleURL, path, code string) {
	log.Printf("serendipd: SETUP: open %s/setup and enter the setup code from %s (readable only by this user)", consoleURL, path)
	if fi, err := os.Stderr.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintf(os.Stderr, "\n    Setup code: %s\n\n", code)
	}
}

// removeSetupCode removes the setup code's file, if it's there.
func removeSetupCode(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("serendipd: setup: remove the old setup code's file: %v", err)
	}
}

// storeJobs runs the setup goroutines that write the store (markInstalled,
// finishLater), so shutdown can wait for them before the store closes. Once
// wait has begun, go starts nothing more.
type storeJobs struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (j *storeJobs) goRun(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return
	}
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		f()
	}()
}

// wait waits for the jobs started; they end with serendipd's context.
func (j *storeJobs) wait() {
	j.mu.Lock()
	j.closed = true
	j.mu.Unlock()
	j.wg.Wait()
}

// installedRetry is how long markInstalled waits after a failed write.
var installedRetry = 5 * time.Second

// markInstalled moves an installing setup to installed once every required
// capability is ready (plan decision 1): the setup code stops working and
// its file goes. It retries a failed write until ctx ends. An install that
// isn't installing (set up before, or already moved) is left as it is.
func markInstalled(ctx context.Context, db *sql.DB, view *setupView, codePath string, now func() time.Time) {
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	for {
		err := moveInstalled(ctx, db, view, codePath, now)
		if err == nil {
			return
		}
		log.Printf("serendipd: setup: record that the install is done (retrying in %s): %v", installedRetry, err)
		t := time.NewTimer(installedRetry)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func moveInstalled(ctx context.Context, db *sql.DB, view *setupView, codePath string, now func() time.Time) error {
	s, err := sqlite.Setup(ctx, db)
	if err != nil {
		return err
	}
	if s == nil || s.State != resource.SetupInstalling {
		return nil
	}
	at := now().UTC()
	next := *s
	next.State, next.CodeHash, next.InstalledAt = resource.SetupInstalled, "", &at
	saved, err := sqlite.SaveSetup(ctx, db, next)
	if err != nil {
		return err
	}
	view.set(&saved)
	removeSetupCode(codePath)
	log.Print("serendipd: SETUP: every required capability is ready; the setup code no longer works: sign in to finish setting up")
	return nil
}

// setupFinishAfter is how long after installed a setup nobody finished is
// done on its own (plan decision 1): nothing stays half-open.
const setupFinishAfter = 24 * time.Hour

// finishCheckEvery is how often finishLater looks at serendipd's copy.
var finishCheckEvery = time.Minute

// finishLater finishes setup on its own 24 h after it was installed, if
// nobody has (POST /v1/setup/finish). It returns once setup is done, or
// when ctx ends. A setup that isn't decided here never is in this process,
// so it returns at once.
func finishLater(ctx context.Context, db *sql.DB, view *setupView, now func() time.Time) {
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	t := time.NewTicker(finishCheckEvery)
	defer t.Stop()
	for {
		over, err := finishIfDue(ctx, db, view, now)
		if err != nil {
			log.Printf("serendipd: setup: finish setup on its own (retrying): %v", err)
		}
		if over {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// finishIfDue moves an installed setup to done once setupFinishAfter has
// passed since it was installed. over says nothing is left to do: setup is
// done (here, by a person, or adopted), or undecided.
func finishIfDue(ctx context.Context, db *sql.DB, view *setupView, now func() time.Time) (over bool, err error) {
	s := view.get()
	if s == nil || s.State == resource.SetupDone {
		return true, nil
	}
	if s.State != resource.SetupInstalled || s.InstalledAt == nil || now().Before(s.InstalledAt.Add(setupFinishAfter)) {
		return false, nil
	}
	// The store's, not the copy: a person may have just finished it.
	cur, err := sqlite.Setup(ctx, db)
	if err != nil {
		return false, err
	}
	if cur == nil || cur.State != resource.SetupInstalled {
		view.set(cur)
		return cur == nil || cur.State == resource.SetupDone, nil
	}
	at := now().UTC()
	next := *cur
	next.State, next.FinishedAt, next.FinishedBy = resource.SetupDone, &at, audit.ActorFrom(ctx)
	saved, err := sqlite.SaveSetup(ctx, db, next)
	if err != nil {
		return false, err
	}
	view.set(&saved)
	log.Printf("serendipd: setup: nobody finished setting up in %s, so it's finished; the choices stay readable on GET /v1/setup", setupFinishAfter)
	return true, nil
}
