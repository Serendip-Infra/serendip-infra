package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The wizard's restore (spec 033 plan decision 10): the restorer of
// `serendipd restore`, run by serendipd itself, which already holds the
// store's lock. Its printed lines become the steps' lines. Once the
// restored store is in place under the open one, serendipd exits with code
// 75 (exitRestartAfterRestore) and starts again on it, paused (spec 038).

// exitRestartAfterRestore is serendipd's exit code once the wizard's
// restore put its store in place: EX_TEMPFAIL, which the install's systemd
// unit restarts on.
const exitRestartAfterRestore = 75

// errRestartAfterRestore is run's answer once the wizard's restore is done.
var errRestartAfterRestore = errors.New("a platform backup was restored: start serendipd again to run on it")

// wizardRestore is api.SetupRestorer. Safe for concurrent use.
type wizardRestore struct {
	// base is serendipd's own context: a restore runs past its request.
	base   context.Context
	db     *sql.DB
	view   *setupView
	dbPath string
	// credentialsPath and settingsFile are the restorer's.
	credentialsPath, settingsFile string
	// wire reaches the cluster; what it says goes to out.
	wire       func(ctx context.Context, out io.Writer) (restoreDeps, error)
	hereSchema int
	now        func() time.Time
	// stoppedWait and poll are the restorer's; afterStep is for tests.
	stoppedWait, poll time.Duration
	afterStep         func(step string) error
	// restored closes once a restore put its store in place.
	restored chan struct{}

	mu      sync.Mutex
	running bool
	// prog is the last restore started by this process; Status "" for
	// none.
	prog api.SetupRestoreProgress
}

func newWizardRestore(base context.Context, db *sql.DB, view *setupView, dbPath, kubeconfig, credentialsPath string) (*wizardRestore, error) {
	schema, err := sqlite.LatestSchema()
	if err != nil {
		return nil, err
	}
	return &wizardRestore{
		base: base, db: db, view: view, dbPath: dbPath, credentialsPath: credentialsPath, settingsFile: os.Getenv(settingsFileEnv),
		wire: func(ctx context.Context, out io.Writer) (restoreDeps, error) {
			return wireRestore(ctx, kubeconfig, credentialsPath, dbPath, out)
		},
		hereSchema: schema, now: time.Now, stoppedWait: 3 * time.Minute, poll: time.Second, afterStep: testAfterStep,
		restored: make(chan struct{}),
	}, nil
}

// restorer is one run's restorer; what it prints goes to out, its steps to
// stepped.
func (w *wizardRestore) restorer(ctx context.Context, kit resource.RecoveryKitText, backup string, out io.Writer, stepped func(step, status string)) (*restorer, error) {
	deps, err := w.wire(ctx, out)
	if err != nil {
		return nil, fmt.Errorf("the cluster: %w", err)
	}
	return &restorer{
		kit: kit,
		access: reconcile.BackupAccess{VaultID: "restore", Endpoint: kit.Endpoint, Bucket: kit.Bucket, Prefix: kit.Prefix, Region: kit.Region,
			CACertificate: kit.CACertificate, AccessKey: kit.AccessKey, SecretKey: kit.SecretKey, EncryptionKey: kit.EncryptionKey},
		vault: deps.vault, services: deps.services,
		dbPath: w.dbPath, credentialsPath: w.credentialsPath, backup: backup,
		// The word "restore" was checked by the API.
		yes: true, in: bufio.NewReader(strings.NewReader("")), out: out, now: w.now, environ: os.Environ,
		stoppedWait: w.stoppedWait, poll: w.poll, hereSchema: w.hereSchema, afterStep: w.afterStep,
		stepped: stepped, actor: audit.ActorFrom(ctx), settingsFile: w.settingsFile,
	}, nil
}

func vaultName(kit resource.RecoveryKitText) string {
	v := kit.Endpoint + ", bucket " + kit.Bucket
	if kit.Prefix != "" {
		v += ", prefix " + kit.Prefix
	}
	return v
}

// refusalReasons are why a refused restore was refused, as a list.
func refusalReasons(r *restorer, err error) []string {
	if len(r.refusals) > 0 {
		return slices.Clone(r.refusals)
	}
	msg := err.Error()
	msg = strings.TrimPrefix(msg, errRestoreRefused.Error())
	return []string{strings.TrimLeft(msg, ":; ")}
}

// Look is the command's look and checks. It writes nothing.
func (w *wizardRestore) Look(ctx context.Context, kit resource.RecoveryKitText, backup string) (api.SetupRestoreLook, error) {
	out := api.SetupRestoreLook{Install: kit.Install, Vault: vaultName(kit), Backups: []api.SetupRestoreBackup{}}
	r, err := w.restorer(ctx, kit, backup, io.Discard, nil)
	if err != nil {
		return out, err
	}
	b, j, _, err := r.begin(ctx, false)
	err = r.redact(err)
	if j != nil && j.FinishedAt == nil {
		out.Unfinished = &api.SetupRestoreUnfinished{Backup: j.Backup, StartedAt: j.StartedAt}
	}
	for i, f := range r.found {
		if i == 10 {
			out.More = len(r.found) - i
			break
		}
		out.Backups = append(out.Backups, api.SetupRestoreBackup{ID: f.ID, MadeAt: f.About.CopiedAt})
	}
	if b.ID != "" {
		v := b.About.Versions
		chosen := api.SetupRestoreBackup{ID: b.ID, MadeAt: b.About.CopiedAt, Versions: &v, Counts: b.About.Counts}
		for p := range b.About.Parts {
			chosen.Parts = append(chosen.Parts, p)
		}
		slices.Sort(chosen.Parts)
		out.Chosen = &chosen
	}
	switch {
	case errors.Is(err, errRestoreRefused):
		out.Refusals = refusalReasons(r, err)
		return out, nil
	case err != nil:
		return out, err
	}
	out.CanRestore = true
	return out, nil
}

// Start checks as Look does, records the state restoring, and runs the
// steps in the background.
func (w *wizardRestore) Start(ctx context.Context, kit resource.RecoveryKitText, backup string) (api.SetupRestoreProgress, error) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return api.SetupRestoreProgress{}, api.ErrRestoreBusy
	}
	w.running = true
	w.mu.Unlock()
	started := false
	defer func() {
		if !started {
			w.mu.Lock()
			w.running = false
			w.mu.Unlock()
		}
	}()
	sink := &restoreSink{w: w}
	r, err := w.restorer(ctx, kit, backup, sink, sink.stepped)
	if err != nil {
		return api.SetupRestoreProgress{}, err
	}
	b, j, done, err := r.begin(ctx, true)
	if err != nil {
		return api.SetupRestoreProgress{}, r.redact(err)
	}
	if done {
		return api.SetupRestoreProgress{}, fmt.Errorf("%w: platform backup %s was restored here already: start serendipd again", errRestoreRefused, b.ID)
	}
	if err := w.markRestoring(ctx); err != nil {
		return api.SetupRestoreProgress{}, err
	}
	now := w.now().UTC()
	if j != nil {
		now = j.StartedAt
	}
	w.mu.Lock()
	w.prog = api.SetupRestoreProgress{Status: api.RestoreRunning, Backup: b.ID, StartedAt: &now, Steps: journalSteps(j)}
	sink.begun = true
	w.mu.Unlock()
	started = true
	// It runs past the request, as the same caller, until serendipd stops:
	// a restore cut short goes on when given the kit again.
	bctx := audit.WithInterface(audit.WithActor(w.base, audit.ActorFrom(ctx)), audit.InterfaceFrom(ctx))
	go w.apply(bctx, r, b, j)
	return w.Progress(ctx)
}

func (w *wizardRestore) apply(ctx context.Context, r *restorer, b reconcile.FoundPlatformBackup, j *restoreJournal) {
	err := r.redact(r.apply(ctx, b, j))
	w.mu.Lock()
	w.running = false
	if err != nil {
		w.prog.Status, w.prog.Error = api.RestoreFailed, err.Error()
		w.prog.Next = "Give the recovery kit again to go on from the step that stopped."
	} else {
		w.prog.Status = api.RestoreDone
		w.prog.Next = "serendipd starts again on the restored store, paused: sign in as the backup's administrator and review the restore."
	}
	w.mu.Unlock()
	if err != nil {
		log.Printf("serendipd: setup: the restore of platform backup %s stopped: %v", b.ID, err)
		// Before its journal was written nothing was: the install waits for
		// setup again.
		if jj, jerr := readJournal(w.dbPath); jerr == nil && jj == nil {
			if err := w.moveState(ctx, resource.SetupRestoring, resource.SetupNotSetUp); err != nil {
				log.Printf("serendipd: setup: record that no restore runs: %v", err)
			}
		}
		return
	}
	log.Printf("serendipd: SETUP: platform backup %s is restored and its store is in place; serendipd stops to start again on it (exit code %d)", b.ID, exitRestartAfterRestore)
	close(w.restored)
}

// markRestoring records the state restoring, audited as the caller.
func (w *wizardRestore) markRestoring(ctx context.Context) error {
	return w.moveState(ctx, resource.SetupNotSetUp, resource.SetupRestoring)
}

// moveState moves the stored setup from one state to another; a setup in
// any other state is left.
func (w *wizardRestore) moveState(ctx context.Context, from, to resource.SetupState) error {
	cur, err := sqlite.Setup(ctx, w.db)
	if err != nil {
		return err
	}
	if cur == nil || cur.State != from {
		return nil
	}
	next := *cur
	next.State = to
	saved, err := sqlite.SaveSetup(ctx, w.db, next)
	if err != nil {
		return err
	}
	w.view.set(&saved)
	return nil
}

// Progress is the restore started here, or the one cut short before
// serendipd started, from its journal.
func (w *wizardRestore) Progress(context.Context) (api.SetupRestoreProgress, error) {
	w.mu.Lock()
	if w.prog.Status != "" {
		p := w.prog
		p.Look = slices.Clone(p.Look)
		p.Steps = slices.Clone(p.Steps)
		for i := range p.Steps {
			p.Steps[i].Lines = slices.Clone(p.Steps[i].Lines)
		}
		w.mu.Unlock()
		return p, nil
	}
	w.mu.Unlock()
	j, err := readJournal(w.dbPath)
	if err != nil {
		return api.SetupRestoreProgress{}, err
	}
	if j == nil || j.FinishedAt != nil {
		return api.SetupRestoreProgress{Status: api.RestoreNone}, nil
	}
	at := j.StartedAt
	return api.SetupRestoreProgress{Status: api.RestoreCutShort, Backup: j.Backup, StartedAt: &at, Steps: journalSteps(j),
		Next: "A restore was cut short: give the recovery kit to go on from where it stopped."}, nil
}

// journalSteps are the six steps, as far as j says they're done.
func journalSteps(j *restoreJournal) []api.SetupRestoreStep {
	out := make([]api.SetupRestoreStep, len(restoreSteps))
	for i, s := range restoreSteps {
		out[i] = api.SetupRestoreStep{Number: stepNumbers[i], Name: s, Title: stepTitle(s), Status: "pending"}
		if at, ok := j.doneStep(s); ok {
			at := at
			out[i].Status, out[i].At = stepDone, &at
		}
	}
	return out
}

// restoreSink turns what a restore prints into its progress's lines: those
// before the first step are the look's, the rest the step's that runs.
type restoreSink struct {
	w       *wizardRestore
	partial []byte
	current string
	// begun: the progress is set up, so lines land in it. Before, the look
	// of Start prints nothing kept.
	begun bool
	look  []string
}

func (s *restoreSink) Write(p []byte) (int, error) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.partial = append(s.partial, p...)
	for {
		i := slices.Index(s.partial, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(s.partial[:i]), " \r")
		s.partial = s.partial[i+1:]
		if strings.TrimSpace(line) == "" {
			continue
		}
		s.add(line)
	}
	return len(p), nil
}

// add files a line; w.mu is held.
func (s *restoreSink) add(line string) {
	if !s.begun {
		s.look = append(s.look, line)
		return
	}
	if s.w.prog.Look == nil {
		s.w.prog.Look = s.look
	}
	for i := range s.w.prog.Steps {
		if s.w.prog.Steps[i].Name == s.current {
			// The step's own heading is its title, already given.
			if !strings.Contains(line, s.w.prog.Steps[i].Title) {
				s.w.prog.Steps[i].Lines = append(s.w.prog.Steps[i].Lines, strings.TrimSpace(line))
			}
			return
		}
	}
	s.w.prog.Look = append(s.w.prog.Look, strings.TrimSpace(line))
}

func (s *restoreSink) stepped(step, status string) {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.current = step
	if s.w.prog.Look == nil {
		s.w.prog.Look = s.look
	}
	for i := range s.w.prog.Steps {
		if s.w.prog.Steps[i].Name == step {
			s.w.prog.Steps[i].Status = status
			if status == stepDone || status == stepFailed {
				at := s.w.now().UTC()
				s.w.prog.Steps[i].At = &at
			}
		}
	}
}

// restoreAtStart settles the setup state with a restore's journal, before
// the setup code is made (plan decision 10). A restore cut short makes the
// state restoring, and the wizard asks for the kit to go on; a state
// restoring with no restore under way goes back to notSetUp. A restore cut
// short on an install that isn't waiting for setup (one `serendipd restore`
// was run on) still stops serendipd, as before. restorable says the wizard
// can restore here (a cluster is configured).
func restoreAtStart(ctx context.Context, db *sql.DB, s *resource.Setup, dbPath string, restorable bool) (*resource.Setup, error) {
	if err := finishMovedRestore(ctx, dbPath); err != nil {
		return s, err
	}
	j, err := readJournal(dbPath)
	if err != nil {
		return s, err
	}
	unfinished := j != nil && j.FinishedAt == nil
	ctx = audit.WithInterface(audit.WithActor(ctx, "serendipd"), "bootstrap")
	move := func(to resource.SetupState) (*resource.Setup, error) {
		next := *s
		next.State = to
		saved, err := sqlite.SaveSetup(ctx, db, next)
		if err != nil {
			return s, fmt.Errorf("setup: record the restore's state: %w", err)
		}
		return &saved, nil
	}
	switch {
	case unfinished && (s == nil || !restorable || (s.State != resource.SetupNotSetUp && s.State != resource.SetupRestoring)):
		return s, checkNoUnfinishedRestore(dbPath)
	case unfinished && s.State == resource.SetupNotSetUp:
		log.Printf("serendipd: SETUP: a restore of platform backup %s was cut short: give the recovery kit in the setup wizard to go on (or stop serendipd and run \"serendipd restore\")", j.Backup)
		return move(resource.SetupRestoring)
	case unfinished:
		log.Printf("serendipd: SETUP: a restore of platform backup %s was cut short: give the recovery kit in the setup wizard to go on (or stop serendipd and run \"serendipd restore\")", j.Backup)
		return s, nil
	case s != nil && s.State == resource.SetupRestoring:
		// Stopped before its journal was written: nothing was.
		return move(resource.SetupNotSetUp)
	}
	return s, nil
}

// finishMovedRestore finishes a restore cut short after its store was moved
// into place, before it was marked finished: what's left is removing the
// staging folder, which needs no kit.
func finishMovedRestore(ctx context.Context, dbPath string) error {
	j, err := readJournal(dbPath)
	if err != nil || j == nil || j.FinishedAt != nil || j.NewInstall == "" {
		return err
	}
	if _, moved := j.Done[stepMove]; !moved || !fileExists(dbPath) {
		return nil
	}
	if install, err := sqlite.StoreInstallAt(ctx, dbPath); err != nil || install != j.NewInstall {
		return nil
	}
	r := &restorer{dbPath: dbPath}
	if err := os.RemoveAll(r.stagingDir(j.Backup)); err != nil {
		return fmt.Errorf("remove %s, which holds the backup's keys: %w", r.stagingDir(j.Backup), err)
	}
	at := time.Now().UTC()
	j.FinishedAt = &at
	if err := r.saveJournal(j); err != nil {
		return err
	}
	log.Printf("serendipd: the restore of platform backup %s had its store in place: it's finished now", j.Backup)
	return nil
}
