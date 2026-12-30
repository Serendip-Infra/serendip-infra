package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// restoreInterface is the audit interface of a restore, so its records stand
// apart from every API, console and bootstrap change.
const restoreInterface = "restore"

// The steps a restore records in its journal, in their order (spec 038 plan
// decision 8, steps 4 to 8). Looking, refusing and asking (1 to 3) write
// nothing.
const (
	stepFetch    = "fetch"
	stepSecrets  = "secrets"
	stepIdentity = "identity"
	stepStore    = "store"
	stepMark     = "mark"
	stepMove     = "move"
)

// restoreSteps are the journal's steps in order, and stepNumbers their
// numbers in the plan.
var (
	restoreSteps = []string{stepFetch, stepSecrets, stepIdentity, stepStore, stepMark, stepMove}
	stepNumbers  = []string{"4", "5", "6", "7", "8a", "8b"}
)

// restoreJournal is what a restore did so far. It's beside the store, and
// serendipd refuses to start while one is unfinished: the store moved into
// place last is the only thing that makes the restore count.
type restoreJournal struct {
	// Backup is the platform backup's ID, and Install the install it was
	// made by: the kit's.
	Backup  string `json:"backup"`
	Install string `json:"install"`
	// NewInstall is the restored store's new install ID, once it's
	// prepared.
	NewInstall string               `json:"newInstall,omitempty"`
	StartedAt  time.Time            `json:"startedAt"`
	Done       map[string]time.Time `json:"done"`
	// Aside are what was moved aside, by where it was. An entry is written
	// before its move, so it may name one that didn't happen.
	Aside      map[string]string `json:"aside,omitempty"`
	FinishedAt *time.Time        `json:"finishedAt,omitempty"`
}

func journalPath(dbPath string) string { return dbPath + ".restore.json" }

// readJournal is the store's restore journal, nil for none.
func readJournal(dbPath string) (*restoreJournal, error) {
	b, err := os.ReadFile(journalPath(dbPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the restore's journal: %w", err)
	}
	var j restoreJournal
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, fmt.Errorf("the restore's journal %s can't be read: %w", journalPath(dbPath), err)
	}
	if j.Done == nil {
		j.Done = map[string]time.Time{}
	}
	return &j, nil
}

// checkNoUnfinishedRestore is serendipd's own check at its start.
func checkNoUnfinishedRestore(dbPath string) error {
	j, err := readJournal(dbPath)
	if err != nil {
		return err
	}
	if j != nil && j.FinishedAt == nil {
		return fmt.Errorf("a restore of platform backup %s is unfinished (%s): run \"serendipd restore --kit <file>\" again to finish it", j.Backup, journalPath(dbPath))
	}
	return nil
}

// checkNoStoreMidMove refuses to start when a restore is unfinished and no
// store is at dbPath: the restore stopped between moving the old store aside
// and the restored one in. Opening would make a new, empty store there.
func checkNoStoreMidMove(dbPath string) error {
	if fileExists(dbPath) {
		return nil
	}
	j, err := readJournal(dbPath)
	if err != nil || j == nil || j.FinishedAt != nil {
		return err
	}
	return fmt.Errorf("a restore of platform backup %s stopped while moving the store into place, so there's no store at %s: "+
		"stop serendipd and run \"serendipd restore --kit <file>\" to finish it (%s)", j.Backup, dbPath, journalPath(dbPath))
}

// restoreVault is what a restore asks of the backup capability.
type restoreVault interface {
	reconcile.PlatformRestorer
	reconcile.VaultMarker
}

// restoreService is a platform service whose data a restore brings back.
type restoreService struct {
	step   string
	part   resource.PlatformPart
	keeper reconcile.StateKeeper
	// prepare makes the service's volumes, with nothing of it running.
	prepare func(ctx context.Context, host hostFiles) error
	// filled runs once its volumes hold the backup's files.
	filled func(ctx context.Context, host hostFiles) error
}

// hostFiles reads the host part's files fetched for the restore.
type hostFiles func(name string) ([]byte, error)

// restorer is one run of `serendipd restore`.
type restorer struct {
	kit             resource.RecoveryKitText
	access          reconcile.BackupAccess
	vault           restoreVault
	services        []restoreService
	dbPath          string
	credentialsPath string
	// backup is the one asked for, "" for the newest.
	backup string
	yes    bool
	in     *bufio.Reader
	out    io.Writer
	now    func() time.Time
	// environ is this machine's settings, to compare with the backup's.
	environ func() []string
	// stoppedWait bounds the wait for a service to stop; poll is how often
	// it's looked at.
	stoppedWait, poll time.Duration
	// hereVersions are what this build serves: a backup of a newer one is
	// refused.
	hereSchema int
	// afterStep, for tests, runs once a step's work is done and before
	// the journal records it, as a restore killed there would stop.
	afterStep func(step string) error
	// stepped, when set, is told as each journal step starts (stepRunning),
	// is found done before (stepDoneBefore), ends (stepDone) or fails
	// (stepFailed): the wizard's progress (spec 033 plan decision 10). What
	// the restore prints goes to out either way.
	stepped func(step, status string)
	// actor names who restores in the store's audit rows: the person at
	// the machine (restoreActor), or the setup code's holder.
	actor string
	// settingsFile, when set, is serendipd's own settings file
	// (SERENDIP_SETTINGS_FILE): the backup's settings are merged into it.
	// Otherwise they're written beside the store for a person to use.
	settingsFile string

	// found are the platform backups the look found, newest first, and
	// refusals why refuse refused: what the wizard's look shows.
	found    []reconcile.FoundPlatformBackup
	refusals []string
}

// What stepped is told of a step.
const (
	stepRunning    = "running"
	stepDoneBefore = "doneBefore"
	stepDone       = "done"
	stepFailed     = "failed"
)

func (r *restorer) step(step, status string) {
	if r.stepped != nil {
		r.stepped(step, status)
	}
}

// testAfterStep is restorer.afterStep for a whole run. It's nil but in a
// build made for a live check that stops the process at a chosen step.
var testAfterStep func(step string) error

// errRestoreRefused: the restore was refused before anything was written.
// It's the API's, so the wizard answers it as a refusal too.
var errRestoreRefused = api.ErrRestoreRefused

// run is the restore, from the look to the store moved into place. Its
// error never holds the kit's keys, whatever the vault answered.
func (r *restorer) run(ctx context.Context) error {
	return r.redact(r.restore(ctx))
}

func (r *restorer) restore(ctx context.Context) error {
	b, j, done, err := r.begin(ctx, true)
	if err != nil || done {
		return err
	}
	// 3. Ask.
	if !r.yes {
		fmt.Fprint(r.out, "\nThis replaces Serendip's Secrets, sign-in data and internal CA on this cluster (certificates another CA signed here are issued again), and its store on this machine (what's there is moved aside).\nType \"restore\" to go on: ")
		line, err := r.in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if strings.TrimSpace(line) != "restore" {
			return fmt.Errorf("%w: not confirmed; nothing was written", errRestoreRefused)
		}
	}
	return r.apply(ctx, b, j)
}

// begin reads the journal, then looks (1) and refuses (2): nothing is
// written but, when write is set, a finished journal of another restore,
// which is kept under another name. done says the restore asked for is
// finished here already. Without write, a finished journal is passed over:
// the look of the wizard writes nothing.
func (r *restorer) begin(ctx context.Context, write bool) (b reconcile.FoundPlatformBackup, j *restoreJournal, done bool, err error) {
	j, err = readJournal(r.dbPath)
	if err != nil {
		return b, nil, false, err
	}
	if j != nil && j.FinishedAt != nil {
		if !write {
			j = nil
		} else {
			done, err := r.finishedHere(ctx, j)
			if err != nil || done {
				return b, nil, done, err
			}
			j = nil // kept under another name: this is a new restore
		}
	}
	if j != nil {
		if j.Install != r.kit.Install {
			return b, j, false, fmt.Errorf("%w: the unfinished restore here is of install %s's backup, and the kit is install %s's", errRestoreRefused, j.Install, r.kit.Install)
		}
		if r.backup != "" && r.backup != j.Backup {
			return b, j, false, fmt.Errorf("%w: the unfinished restore here is of backup %s: run it again with that one", errRestoreRefused, j.Backup)
		}
		r.backup = j.Backup
		fmt.Fprintf(r.out, "A restore of backup %s is unfinished here: it goes on from where it stopped.\n\n", j.Backup)
	}

	// 1. Look.
	b, err = r.look(ctx)
	if err != nil {
		if j != nil {
			return b, j, false, fmt.Errorf("%w (the unfinished restore here can't go on without its backup: remove %s and what it lists, and %s, which holds the backup's keys, to start over)", err, journalPath(r.dbPath), r.stagingDir(j.Backup))
		}
		return b, j, false, err
	}
	// 2. Refuse.
	return b, j, false, r.refuse(ctx, b, j)
}

// apply runs the journal's steps (4 to 8b) from the first not done, and
// marks the restore finished: confirmed, and after begin.
func (r *restorer) apply(ctx context.Context, b reconcile.FoundPlatformBackup, j *restoreJournal) error {
	if j == nil {
		j = &restoreJournal{Backup: b.ID, Install: r.kit.Install, StartedAt: r.now().UTC(), Done: map[string]time.Time{}}
		if err := r.saveJournal(j); err != nil {
			return err
		}
	}
	steps := map[string]func(context.Context, reconcile.FoundPlatformBackup, *restoreJournal) error{
		stepFetch: r.fetch, stepStore: r.prepareStore, stepMark: r.takeMark, stepMove: r.moveStore,
	}
	for _, s := range r.services {
		steps[s.step] = func(ctx context.Context, b reconcile.FoundPlatformBackup, _ *restoreJournal) error {
			return r.fill(ctx, b, s)
		}
	}
	for n, step := range restoreSteps {
		if _, done := j.Done[step]; done {
			fmt.Fprintf(r.out, "%s. %s: done before\n", stepNumbers[n], stepTitle(step))
			r.step(step, stepDoneBefore)
			continue
		}
		fmt.Fprintf(r.out, "%s. %s ...\n", stepNumbers[n], stepTitle(step))
		r.step(step, stepRunning)
		do, ok := steps[step]
		if !ok {
			r.step(step, stepFailed)
			return fmt.Errorf("the restore has no %s step", step)
		}
		if err := do(ctx, b, j); err != nil {
			r.step(step, stepFailed)
			return fmt.Errorf("%s: %w (run the restore again to go on from this step)", stepTitle(step), err)
		}
		if r.afterStep != nil {
			if err := r.afterStep(step); err != nil {
				r.step(step, stepFailed)
				return err
			}
		}
		j.Done[step] = r.now().UTC()
		if err := r.saveJournal(j); err != nil {
			r.step(step, stepFailed)
			return err
		}
		r.step(step, stepDone)
	}
	// It held the backup's keys and passwords, which are in place now:
	// gone before the restore counts as finished, so no run leaves it.
	if err := os.RemoveAll(r.stagingDir(b.ID)); err != nil {
		return fmt.Errorf("remove %s, which holds the backup's keys: %w (run the restore again to finish)", r.stagingDir(b.ID), err)
	}
	at := r.now().UTC()
	j.FinishedAt = &at
	if err := r.saveJournal(j); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "\nRestored platform backup %s as install %s.\n", b.ID, j.NewInstall)
	fmt.Fprintln(r.out, "Serendip starts paused: nothing is deployed, deleted, backed up or sent until an Owner reviews the restore and resumes.")
	if r.settingsFile != "" {
		fmt.Fprintf(r.out, "Next: start serendipd again (its settings are in %s), sign in, and review the restore.\n", r.settingsFile)
	} else {
		fmt.Fprintf(r.out, "Next: set serendipd's settings (see %s), start serendipd, sign in, and review the restore.\n", r.settingsPath())
	}
	return nil
}

// finishedHere says whether the finished restore in j is the one asked
// for, with its store still in place. A finished restore of something else,
// or one whose store was replaced since, is kept under another name, and a
// new one starts.
func (r *restorer) finishedHere(ctx context.Context, j *restoreJournal) (bool, error) {
	if j.Install == r.kit.Install && (r.backup == "" || r.backup == j.Backup) && fileExists(r.dbPath) {
		if install, err := sqlite.StoreInstallAt(ctx, r.dbPath); err == nil && install == j.NewInstall {
			// A run killed before it removed the staging folder: finished
			// now.
			if err := os.RemoveAll(r.stagingDir(j.Backup)); err != nil {
				return false, err
			}
			fmt.Fprintf(r.out, "Platform backup %s was restored here at %s; nothing to do.\n", j.Backup, j.FinishedAt.UTC().Format(time.RFC3339))
			return true, nil
		}
	}
	kept := journalPath(r.dbPath) + ".done-" + j.FinishedAt.UTC().Format("20060102T150405Z")
	if err := os.Rename(journalPath(r.dbPath), freeName(kept)); err != nil {
		return false, err
	}
	fmt.Fprintf(r.out, "An earlier restore here (of backup %s) is finished; its journal is kept as %s.\n\n", j.Backup, freeName(kept))
	return false, nil
}

// freeName is path, or path with a number after it, that no file has: what
// is moved aside never replaces something moved aside before.
func freeName(path string) string {
	name := path
	for n := 2; fileExists(name); n++ {
		name = fmt.Sprintf("%s-%d", path, n)
	}
	return name
}

// redact hides the kit's keys in err, should a provider's answer quote one.
func (r *restorer) redact(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	hidden := msg
	for _, secret := range []string{r.kit.AccessKey, r.kit.SecretKey, r.kit.EncryptionKey} {
		if len(secret) >= 4 {
			hidden = strings.ReplaceAll(hidden, secret, "[hidden]")
		}
	}
	if hidden == msg {
		return err
	}
	return redactedError{msg: hidden, err: err}
}

// redactedError keeps errors.Is working on an error whose text was
// redacted.
type redactedError struct {
	msg string
	err error
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }

func stepTitle(step string) string {
	switch step {
	case stepFetch:
		return "Fetch the store, keys and settings, and check every checksum"
	case stepSecrets:
		return "Fill the Secrets service's volume and write its keys"
	case stepIdentity:
		return "Write Serendip's own sign-in credential, install sign-in with nothing running, and fill its volumes"
	case stepStore:
		return "Prepare the store: migrations, a new install ID, paused, the old cluster's claims dropped"
	case stepMark:
		return "Take the vault's mark for the new install"
	case stepMove:
		return "Move the store into place"
	}
	return step
}

// look lists the backups and shows the chosen one. Nothing is written.
func (r *restorer) look(ctx context.Context) (reconcile.FoundPlatformBackup, error) {
	fmt.Fprintf(r.out, "1. Looking in the vault %s, bucket %s", r.kit.Endpoint, r.kit.Bucket)
	if r.kit.Prefix != "" {
		fmt.Fprintf(r.out, ", prefix %s", r.kit.Prefix)
	}
	fmt.Fprintf(r.out, ", for install %s's platform backups ...\n", r.kit.Install)
	// Read from this machine first: the vault's own answer says why the
	// kit's keys don't open it, where a Job on the cluster can only say it
	// failed.
	if _, err := r.vault.ReadVaultMark(ctx, r.access); err != nil {
		return reconcile.FoundPlatformBackup{}, fmt.Errorf("%w: the vault can't be read with the kit's keys: %w", errRestoreRefused, err)
	}
	found, err := r.vault.ListPlatform(ctx, r.access, r.kit.Install)
	if err != nil {
		return reconcile.FoundPlatformBackup{}, fmt.Errorf("%w: the vault's platform backups can't be listed: %w", errRestoreRefused, err)
	}
	r.found = found
	if len(found) == 0 {
		return reconcile.FoundPlatformBackup{}, fmt.Errorf("%w: the vault holds no whole platform backup of install %s", errRestoreRefused, r.kit.Install)
	}
	var chosen *reconcile.FoundPlatformBackup
	for i := range found {
		if (r.backup == "" && i == 0) || found[i].ID == r.backup {
			chosen = &found[i]
		}
	}
	fmt.Fprintln(r.out, "   Platform backups, newest first:")
	for i, f := range found {
		if i == 10 {
			fmt.Fprintf(r.out, "     ... and %d older\n", len(found)-i)
			break
		}
		mark := " "
		if chosen != nil && f.ID == chosen.ID {
			mark = "*"
		}
		fmt.Fprintf(r.out, "   %s %s  %s\n", mark, f.ID, f.About.CopiedAt.UTC().Format(time.RFC3339))
	}
	if chosen == nil {
		return reconcile.FoundPlatformBackup{}, fmt.Errorf("%w: the vault holds no whole platform backup %s", errRestoreRefused, r.backup)
	}
	v := chosen.About.Versions
	fmt.Fprintf(r.out, "\n   The backup to restore: %s, made %s\n", chosen.ID, chosen.About.CopiedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(r.out, "   Made by: store schema %d, backup format %d, Secrets service %s, sign-in service %s\n",
		v.StoreSchema, v.Format, orUnknown(v.Secrets), orUnknown(v.Identity))
	if len(chosen.About.Counts) > 0 {
		kinds := slices.Sorted(maps.Keys(chosen.About.Counts))
		parts := make([]string, 0, len(kinds))
		for _, k := range kinds {
			parts = append(parts, fmt.Sprintf("%s %d", k, chosen.About.Counts[k]))
		}
		fmt.Fprintf(r.out, "   It holds: %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintln(r.out, "   What changed after it was made (access removed, keys revoked, Secrets changed) comes back as it was then.")
	return *chosen, nil
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// refuse says why the restore can't be done here. Nothing is written.
func (r *restorer) refuse(ctx context.Context, b reconcile.FoundPlatformBackup, j *restoreJournal) error {
	fmt.Fprintln(r.out, "2. Checking that it can be restored here ...")
	var why []string
	v := b.About.Versions
	if v.Format > reconcile.PlatformFormat {
		why = append(why, fmt.Sprintf("the backup is of format %d, and this Serendip reads format %d at most", v.Format, reconcile.PlatformFormat))
	}
	if v.StoreSchema > r.hereSchema {
		why = append(why, fmt.Sprintf("its store is of schema %d, and this Serendip knows schema %d at most", v.StoreSchema, r.hereSchema))
	}
	for _, s := range r.services {
		backup := v.Secrets
		if s.part == resource.PartIdentity {
			backup = v.Identity
		}
		if newer, err := newerVersion(backup, s.keeper.StateVersion()); err != nil {
			why = append(why, fmt.Sprintf("the %s part: %v", s.part, err))
		} else if newer {
			why = append(why, fmt.Sprintf("its %s part was served by version %s, newer than this Serendip's %s", s.part, backup, s.keeper.StateVersion()))
		}
	}
	if _, ok := b.About.Parts[resource.PartHost]; ok {
		why = append(why, "it names a host part among the others")
	}
	for _, s := range r.services {
		if _, ok := b.About.Parts[s.part]; !ok {
			why = append(why, fmt.Sprintf("it has no %s part", s.part))
		}
	}
	// Once the store is prepared, the store here may be the restored one,
	// moved into place by a run cut short. The first run checked the one
	// that was here.
	if _, prepared := j.doneStep(stepStore); !prepared {
		if err := r.checkEmptyStore(ctx); err != nil {
			why = append(why, err.Error())
		}
	}
	// The mark: another install, restored elsewhere, may have taken the
	// vault already.
	mark, err := r.vault.ReadVaultMark(ctx, r.access)
	if err != nil {
		why = append(why, fmt.Sprintf("the vault's mark can't be read: %v", err))
	} else if mark != "" && mark != r.kit.Install && (j == nil || mark != j.NewInstall) {
		why = append(why, fmt.Sprintf("install %s has the vault's mark now, not install %s: another restore took it over", mark, r.kit.Install))
	}
	r.refusals = why
	if len(why) > 0 {
		return fmt.Errorf("%w; nothing was written:\n  - %s", errRestoreRefused, strings.Join(why, "\n  - "))
	}
	fmt.Fprintln(r.out, "   It can.")
	return nil
}

func (j *restoreJournal) doneStep(step string) (time.Time, bool) {
	if j == nil {
		return time.Time{}, false
	}
	t, ok := j.Done[step]
	return t, ok
}

// checkEmptyStore refuses a store here that holds a Project: a restore
// never overwrites one in use.
func (r *restorer) checkEmptyStore(ctx context.Context) error {
	if !fileExists(r.dbPath) {
		return nil
	}
	counts, err := sqlite.CountKindsAt(ctx, r.dbPath)
	if err != nil {
		return fmt.Errorf("the store here can't be read: %v", err)
	}
	if n := counts[string(resource.KindProject)]; n > 0 {
		return fmt.Errorf("the store here (%s) holds %d Project(s): a restore goes onto an empty Serendip only", r.dbPath, n)
	}
	return nil
}

// newerVersion says whether a backup's version of a service is newer than
// this build's. Versions are numbers separated by dots; one that isn't is
// refused unless it's the same.
func newerVersion(backup, here string) (bool, error) {
	if backup == "" || backup == here {
		return false, nil
	}
	b, okB := versionNumbers(backup)
	h, okH := versionNumbers(here)
	if !okB || !okH {
		return false, fmt.Errorf("version %s can't be compared with this Serendip's %s", backup, here)
	}
	for i := range max(len(b), len(h)) {
		var x, y int
		if i < len(b) {
			x = b[i]
		}
		if i < len(h) {
			y = h[i]
		}
		if x != y {
			return x > y, nil
		}
	}
	return false, nil
}

func versionNumbers(v string) ([]int, bool) {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out []int
	for p := range strings.SplitSeq(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) > 0
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// stagingDir holds the host part's files until they're in place. It's
// beside the store, with the same protection.
func (r *restorer) stagingDir(backup string) string {
	return filepath.Join(filepath.Dir(r.dbPath), "restore-"+backup)
}

func (r *restorer) stagedStore(backup string) string {
	return filepath.Join(r.stagingDir(backup), reconcile.StoreFile)
}

func (r *restorer) settingsPath() string {
	return filepath.Join(filepath.Dir(r.dbPath), "restored-settings.env")
}

// staged reads one of the fetched host files.
func (r *restorer) staged(backup string) hostFiles {
	return func(name string) ([]byte, error) {
		if name != filepath.Base(name) {
			return nil, fmt.Errorf("the host file %q isn't a plain name", name)
		}
		return os.ReadFile(filepath.Join(r.stagingDir(backup), name))
	}
}

// manifest is the fetched backup's manifest.
func (r *restorer) manifest(b reconcile.FoundPlatformBackup) (reconcile.PlatformManifest, error) {
	raw, err := r.staged(b.ID)(reconcile.ManifestFile)
	if err != nil {
		return reconcile.PlatformManifest{}, fmt.Errorf("the backup's manifest: %w", err)
	}
	var m reconcile.PlatformManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return reconcile.PlatformManifest{}, errors.New("the backup's manifest can't be read")
	}
	return m, nil
}

// 4. fetch brings the host part here, and checks it against its manifest.
func (r *restorer) fetch(ctx context.Context, b reconcile.FoundPlatformBackup, _ *restoreJournal) error {
	dir := r.stagingDir(b.ID)
	// A fetch cut short left part of it.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	create := func(name string) (io.WriteCloser, error) {
		if name != filepath.Base(name) || name == "." || name == ".." {
			return nil, fmt.Errorf("the host file %q isn't a plain name", name)
		}
		return os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err := r.vault.FetchPlatformHost(ctx, r.access, r.kit.Install, b, create); err != nil {
		return err
	}
	m, err := r.manifest(b)
	if err != nil {
		return err
	}
	switch {
	case m.RecoveryPoint != b.ID || m.Install != r.kit.Install:
		return errors.New("the manifest is of another backup")
	case m.Versions != b.About.Versions:
		return errors.New("the manifest's versions aren't the ones the vault lists")
	case !maps.Equal(m.Snapshots, b.About.Parts):
		return errors.New("the manifest's parts aren't the ones the vault lists")
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	got := map[string]bool{}
	for _, e := range names {
		if e.Name() == reconcile.ManifestFile {
			continue
		}
		got[e.Name()] = true
		want, ok := m.Host[e.Name()]
		if !ok {
			return fmt.Errorf("the host file %s isn't in the manifest", e.Name())
		}
		sum, err := fileSum(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		if sum != want {
			return fmt.Errorf("the host file %s doesn't match its checksum", e.Name())
		}
	}
	for name := range m.Host {
		if !got[name] {
			return fmt.Errorf("the host file %s is missing", name)
		}
	}
	need := []string{reconcile.StoreFile, secretsKeysFile, settingsFile}
	if m.Versions.Format >= 2 {
		need = append(need, reconcile.ReleasesFile)
	}
	if m.Versions.Format >= 3 {
		need = append(need, httpsSecretsFile)
	}
	// From format 4 on it's one or the other.
	if m.Versions.Format < 4 {
		need = append(need, adminPasswordFile)
	} else if !got[adminPasswordFile] {
		need = append(need, identityCredentialFile)
	}
	for _, need := range need {
		if !got[need] {
			return fmt.Errorf("the backup has no %s", need)
		}
	}
	fmt.Fprintf(r.out, "   %d files, each matching the manifest\n", len(got))
	return nil
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// 5 and 6. fill makes a service's volumes the backup's, with nothing of it
// running, and checks every file against the manifest.
func (r *restorer) fill(ctx context.Context, b reconcile.FoundPlatformBackup, s restoreService) error {
	m, err := r.manifest(b)
	if err != nil {
		return err
	}
	want, ok := m.Files[s.part]
	if !ok {
		return fmt.Errorf("the manifest has no %s part", s.part)
	}
	host := r.staged(b.ID)
	if err := s.prepare(ctx, host); err != nil {
		return err
	}
	if err := r.waitStopped(ctx, s); err != nil {
		return err
	}
	got, err := r.vault.FillPlatformPart(ctx, r.access, r.kit.Install, b, reconcile.PlatformService{Part: s.part, Volumes: s.keeper.StateVolumes()})
	if err != nil {
		return err
	}
	if err := sameFiles(want, got); err != nil {
		return fmt.Errorf("the %s part: %w", s.part, err)
	}
	fmt.Fprintf(r.out, "   %d files, each matching the manifest\n", len(got))
	if s.filled != nil {
		return s.filled(ctx, host)
	}
	return nil
}

// sameFiles compares what a fill answered with the manifest, naming files,
// never their content.
func sameFiles(want, got reconcile.PlatformFiles) error {
	var missing, wrong, extra []string
	for name, sum := range want {
		switch g, ok := got[name]; {
		case !ok:
			missing = append(missing, name)
		case g != sum:
			wrong = append(wrong, name)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			extra = append(extra, name)
		}
	}
	if len(missing)+len(wrong)+len(extra) == 0 {
		return nil
	}
	sort.Strings(missing)
	sort.Strings(wrong)
	sort.Strings(extra)
	return fmt.Errorf("the volumes don't match the manifest: %d missing %v, %d with another checksum %v, %d not in it %v",
		len(missing), firstFew(missing), len(wrong), firstFew(wrong), len(extra), firstFew(extra))
}

func firstFew(s []string) []string {
	if len(s) > 5 {
		return append(slices.Clone(s[:5]), "...")
	}
	return s
}

// waitStopped waits until nothing of the service runs. A service that isn't
// there at all is stopped.
func (r *restorer) waitStopped(ctx context.Context, s restoreService) error {
	ctx, cancel := context.WithTimeout(ctx, r.stoppedWait)
	defer cancel()
	tick := time.NewTicker(r.poll)
	defer tick.Stop()
	for {
		st, err := s.keeper.State(ctx)
		if err == nil && st.Stopped {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the %s service didn't stop: %w", s.part, errors.Join(ctx.Err(), err))
		case <-tick.C:
		}
	}
}

// 7. prepareStore prepares the fetched store where it is, not in place.
func (r *restorer) prepareStore(ctx context.Context, b reconcile.FoundPlatformBackup, j *restoreJournal) error {
	m, err := r.manifest(b)
	if err != nil {
		return err
	}
	parts := []resource.PlatformPartResult{}
	for _, part := range slices.Sorted(maps.Keys(m.Snapshots)) {
		parts = append(parts, resource.PlatformPartResult{Part: part, Snapshot: m.Snapshots[part], Files: int64(len(m.Files[part]))})
	}
	parts = append(parts, resource.PlatformPartResult{Part: resource.PartHost, Snapshot: b.Host, Files: int64(len(m.Host) + 1)})
	releases, err := r.releases(b, m)
	if err != nil {
		return err
	}
	actor := r.actor
	if actor == "" {
		actor = restoreActor()
	}
	ctx = audit.WithInterface(audit.WithActor(ctx, actor), restoreInterface)
	prep, err := sqlite.PrepareRestoredStore(ctx, r.stagedStore(b.ID), sqlite.RestoredBackup{
		Restore: resource.PlatformRestore{RecoveryPoint: b.ID, BackupAt: m.CopiedAt, FromInstall: r.kit.Install, RestoredAt: r.now().UTC()},
		Parts:   parts, Versions: m.Versions, Releases: releases,
	})
	if err != nil {
		return err
	}
	j.NewInstall = prep.Install
	if prep.AlreadyDone {
		fmt.Fprintf(r.out, "   prepared before, as install %s\n", prep.Install)
		return nil
	}
	kinds := slices.Sorted(maps.Keys(prep.Changed))
	changed := make([]string, 0, len(kinds))
	for _, k := range kinds {
		changed = append(changed, fmt.Sprintf("%s %d", k, prep.Changed[k]))
	}
	fmt.Fprintf(r.out, "   schema %d to %d, new install %s", prep.From, prep.To, prep.Install)
	if len(changed) > 0 {
		fmt.Fprintf(r.out, "; changed: %s", strings.Join(changed, ", "))
	}
	fmt.Fprintln(r.out)
	return nil
}

// releases are the apps' releases the backup holds: none before format 2
// (spec 038 plan decision 13).
func (r *restorer) releases(b reconcile.FoundPlatformBackup, m reconcile.PlatformManifest) ([]resource.SavedRelease, error) {
	if m.Versions.Format < 2 {
		fmt.Fprintf(r.out, "   the backup is of format %d, which holds no releases: a Deployment pinned to one waits\n", m.Versions.Format)
		return nil, nil
	}
	raw, err := r.staged(b.ID)(reconcile.ReleasesFile)
	if err != nil {
		return nil, fmt.Errorf("the backup's releases: %w", err)
	}
	var rs []resource.SavedRelease
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, errors.New("the backup's releases can't be read")
	}
	return rs, nil
}

// 8a. takeMark writes the new install's ID as the vault's mark, so the old
// install stops writing there (plan decision 7).
func (r *restorer) takeMark(ctx context.Context, _ reconcile.FoundPlatformBackup, j *restoreJournal) error {
	if j.NewInstall == "" {
		return errors.New("the store isn't prepared yet")
	}
	mark, err := r.vault.ReadVaultMark(ctx, r.access)
	if err != nil {
		return err
	}
	if mark != "" && mark != r.kit.Install && mark != j.NewInstall {
		return fmt.Errorf("install %s has the vault's mark now: another restore took it over", mark)
	}
	return r.vault.WriteVaultMark(ctx, r.access, j.NewInstall)
}

// 8b. moveStore writes the settings, moves what's here aside, and moves the
// restored store into place: last, so a restore cut short never leaves a
// Serendip that looks ready on part of the data.
func (r *restorer) moveStore(ctx context.Context, b reconcile.FoundPlatformBackup, j *restoreJournal) error {
	staged := r.stagedStore(b.ID)
	if !fileExists(staged) {
		// Moved by a run cut short right after: only if the store in place
		// is the one prepared.
		if fileExists(r.dbPath) {
			if install, err := sqlite.StoreInstallAt(ctx, r.dbPath); err == nil && install == j.NewInstall {
				return nil
			}
			return fmt.Errorf("the prepared store is gone, and the store at %s isn't it", r.dbPath)
		}
		return errors.New("the prepared store is gone")
	}
	if err := r.writeSettings(b); err != nil {
		return err
	}
	if j.Aside == nil {
		j.Aside = map[string]string{}
	}
	suffix := ".before-restore-" + j.StartedAt.Format("20060102T150405Z")
	for _, ext := range []string{"", "-wal", "-shm", "-journal"} {
		from := r.dbPath + ext
		if !fileExists(from) {
			continue
		}
		to := freeName(r.dbPath + suffix + ext)
		// Recorded first, so a run cut short knows what it may have moved.
		j.Aside[from] = to
		if err := r.saveJournal(j); err != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
		fmt.Fprintf(r.out, "   moved %s aside to %s\n", from, to)
	}
	if err := syncDir(filepath.Dir(r.dbPath)); err != nil {
		return err
	}
	if err := os.Rename(staged, r.dbPath); err != nil {
		return err
	}
	return syncDir(filepath.Dir(r.dbPath))
}

// machineSettings belong to a machine, not to an install: the restored
// settings file leaves them commented out.
func machineSetting(name string) bool {
	for _, s := range []string{"_PATH", "_ADDR", "_HOST", "_KUBECONFIG", "_BINARIES", "_ISSUER", "_ISSUERS", "_URL", "_ORIGIN", "_NODE_PORT", "_FILE"} {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// writeSettings writes the backup's settings to a file for the person to
// use, and says, by name only, how they differ from this machine's.
func (r *restorer) writeSettings(b reconcile.FoundPlatformBackup) error {
	raw, err := r.staged(b.ID)(settingsFile)
	if err != nil {
		return err
	}
	var settings map[string]string
	if err := json.Unmarshal(raw, &settings); err != nil {
		return errors.New("the backup's settings can't be read")
	}
	here := map[string]string{}
	for _, kv := range r.environ() {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(name, "SERENDIP_") {
			here[name] = value
		}
	}
	var f bytes.Buffer
	fmt.Fprintf(&f, "# serendipd's settings in platform backup %s (made %s).\n", b.ID, b.About.CopiedAt.UTC().Format(time.RFC3339))
	fmt.Fprintln(&f, "# Those that belong to a machine (paths, addresses) are commented out: set them for this one.")
	fmt.Fprintln(&f, "# Put the rest where serendipd's service takes its environment from. This file holds secrets: keep it private.")
	var differ []string
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		value := settings[name]
		if strings.ContainsAny(value, "\r\n") {
			fmt.Fprintf(&f, "# %s spans lines in the backup, and is left out\n", name)
			continue
		}
		prefix := ""
		if machineSetting(name) {
			prefix = "# "
		}
		fmt.Fprintf(&f, "%s%s=%s\n", prefix, name, value)
		switch h, ok := here[name]; {
		case !ok:
			differ = append(differ, name+": in the backup, not set here")
		case h != value:
			differ = append(differ, name+": set otherwise here")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(here)) {
		if _, ok := settings[name]; !ok {
			differ = append(differ, name+": set here, not in the backup")
		}
	}
	if r.settingsFile != "" {
		header := fmt.Sprintf("# From platform backup %s (made %s), not set in this file before the restore:\n", b.ID, b.About.CopiedAt.UTC().Format(time.RFC3339))
		keptAs, err := mergeSettingsFile(r.settingsFile, settings, header)
		if err != nil {
			return fmt.Errorf("merge the backup's settings into %s: %w", r.settingsFile, err)
		}
		fmt.Fprintf(r.out, "   the backup's settings are merged into %s, this machine's paths and addresses kept", r.settingsFile)
		if keptAs != "" {
			fmt.Fprintf(r.out, " (the file as it was is %s)", keptAs)
		}
		fmt.Fprintln(r.out)
	} else {
		if err := writeFileSynced(r.settingsPath(), f.Bytes(), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(r.out, "   the backup's settings are in %s\n", r.settingsPath())
	}
	for _, d := range differ {
		fmt.Fprintf(r.out, "     %s\n", d)
	}
	return nil
}

func (r *restorer) saveJournal(j *restoreJournal) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return writeFileSynced(journalPath(r.dbPath), append(b, '\n'), 0o600)
}

// writeFileSynced replaces path with data, whole or not at all. Its fixed
// temporary name is safe only because the store's lock lets one restore
// run at a time.
func writeFileSynced(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	// A leftover temp file would keep its own mode: start from none.
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// writeCredentials puts the Secrets service's keys in place, moving what's
// there aside first when it's something else, to aside or a name after it
// that's free.
func writeCredentials(path string, keys []byte, aside string) (movedTo string, err error) {
	switch old, err := os.ReadFile(path); {
	case err == nil && bytes.Equal(old, keys):
		return "", nil
	case err == nil:
		movedTo = freeName(aside)
		if err := os.Rename(path, movedTo); err != nil {
			return "", err
		}
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return movedTo, err
	}
	return movedTo, writeFileSynced(path, keys, 0o600)
}

// restoreActor names who ran the restore, for the audit rows, as
// break-glass does.
func restoreActor() string {
	return "restore" + strings.TrimPrefix(breakGlassActor(), "break-glass")
}

// runRestore is `serendipd restore --kit <file>`: a platform backup brought
// back onto a new, empty Serendip (spec 038 plan decision 8, ADR 0032).
// Access to the machine is the permission, as for break-glass.
func runRestore(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	kitPath := fs.String("kit", "", "the recovery kit's file")
	backup := fs.String("backup", "", "the platform backup to restore (default: the newest)")
	yes := fs.Bool("yes", false, "don't ask for the word \"restore\" (for scripts)")
	dbPath := fs.String("db", envOr("SERENDIP_DB_PATH", "serendip.db"), "serendipd's store file")
	kubeconfig := fs.String("kubeconfig", os.Getenv("SERENDIP_KUBECONFIG"), "the new cluster's kubeconfig")
	credentials := fs.String("credentials", envOr("SERENDIP_OPENBAO_CREDENTIALS_PATH", defaultOpenBaoCredentialsPath), "where the Secrets service's keys go")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *kitPath == "" || fs.NArg() != 0 {
		return errors.New("usage: serendipd restore --kit <file> [--backup <id>] [--yes] [--db <path>] [--kubeconfig <path>] [--credentials <path>]")
	}
	if *kubeconfig == "" {
		return errors.New("the new cluster's kubeconfig is needed: --kubeconfig or SERENDIP_KUBECONFIG")
	}
	raw, err := os.ReadFile(*kitPath)
	if err != nil {
		return fmt.Errorf("the recovery kit: %w", err)
	}
	kit, err := resource.ParseRecoveryKit(string(raw))
	if err != nil {
		return err
	}
	noteForeignKubeconfig(stderr, *kubeconfig)
	if dir := filepath.Dir(*dbPath); !fileExists(dir) {
		return fmt.Errorf("the store's folder %s doesn't exist", dir)
	}
	// The running check: serendipd holds this lock while it runs.
	unlock, err := lockStore(*dbPath)
	if errors.Is(err, errStoreLocked) {
		return fmt.Errorf("%w: serendipd is running on %s (or another restore is): stop it first; nothing was written", errRestoreRefused, *dbPath)
	}
	if err != nil {
		return err
	}
	defer unlock()
	schema, err := sqlite.LatestSchema()
	if err != nil {
		return err
	}
	deps, err := wireRestore(ctx, *kubeconfig, *credentials, *dbPath, stdout)
	if err != nil {
		return err
	}
	r := &restorer{
		kit: kit,
		access: reconcile.BackupAccess{VaultID: "restore", Endpoint: kit.Endpoint, Bucket: kit.Bucket, Prefix: kit.Prefix, Region: kit.Region,
			CACertificate: kit.CACertificate, AccessKey: kit.AccessKey, SecretKey: kit.SecretKey, EncryptionKey: kit.EncryptionKey},
		vault: deps.vault, services: deps.services,
		dbPath: *dbPath, credentialsPath: *credentials, backup: *backup, yes: *yes,
		in: bufio.NewReader(stdin), out: stdout, now: time.Now, environ: os.Environ,
		stoppedWait: 3 * time.Minute, poll: time.Second, hereSchema: schema, afterStep: testAfterStep,
		settingsFile: os.Getenv(settingsFileEnv),
	}
	return r.run(ctx)
}
