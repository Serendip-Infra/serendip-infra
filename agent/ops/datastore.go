package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

const (
	// backupsDir holds the datastore backups, one directory each.
	backupsDir = run.DefaultStateDir + "/backups"
	// manifestName is written last in a backup: its presence marks the
	// backup complete.
	manifestName = "serendip-backup.json"
	// clusterInitFile turns a single server's SQLite datastore into the
	// replicated one at its next start (T001, U1).
	clusterInitFile = configDir + "/50-serendip-cluster-init.yaml"
	clusterInit     = "# Written by serendip-agent (convertDatastore): this server's datastore is replicated.\ncluster-init: true\n"
)

// dbFiles are SQLite's files, the database and its journals.
var dbFiles = []string{"state.db", "state.db-wal", "state.db-shm"}

// backupManifest records what a backup holds and which operation and
// plan made it: a conversion takes only its own plan's backup.
type backupManifest struct {
	Operation string       `json:"operation"`
	Plan      string       `json:"plan,omitempty"`
	Files     []backupFile `json:"files"`
}

type backupFile struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// backupDatastore copies a single server's SQLite datastore aside (spec
// 031 plan decision 11, step 2): stop K3s, copy, start K3s. Pods keep
// serving while it's stopped (T001, U9). K3s is started again whatever
// the copy did.
func (h Host) backupDatastore(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	if err := h.singleServer(); err != nil {
		return run.Outcome{}, err
	}
	if dir, m, err := h.findBackup(op.Metadata.ID); err == nil {
		s.Progress("this operation's backup is already complete")
		return backupOutcome(dir, m), nil
	}
	h.removeIncomplete(s)
	dir := path.Join(backupsDir, h.Now().UTC().Format("20060102T150405Z"))
	if idRE.MatchString(op.Metadata.ID) {
		dir += "-" + op.Metadata.ID
	}
	if err := os.MkdirAll(h.path(dir), 0o700); err != nil {
		return run.Outcome{}, fmt.Errorf("make the backup directory: %w", err)
	}
	if need, free := h.dbBytes()+backupHeadroom, h.FreeSpace(h.path(dir)); free < need {
		_ = os.Remove(h.path(dir))
		return run.Outcome{}, fmt.Errorf("refused: the backup needs %d MiB free beside the agent's state, and %d MiB are", need>>20, free>>20)
	}

	s.Progress("stopping K3s to copy its datastore (workloads keep running)")
	if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"stop", serverService}}); err != nil {
		_ = os.Remove(h.path(dir))
		return run.Outcome{}, errors.Join(fmt.Errorf("stop K3s: %w", err), h.startAgain(ctx, s))
	}
	files, copyErr := h.copyDB(dir)
	startErr := h.startAgain(ctx, s)
	if copyErr != nil {
		_ = os.RemoveAll(h.path(dir))
		return run.Outcome{}, errors.Join(fmt.Errorf("copy the datastore: %w", copyErr), startErr)
	}
	m := backupManifest{Operation: op.Metadata.ID, Plan: op.Spec.PlanID, Files: files}
	if err := writeManifest(h.path(dir), m); err != nil {
		_ = os.RemoveAll(h.path(dir))
		return run.Outcome{}, errors.Join(err, startErr)
	}
	if startErr != nil {
		return run.Outcome{}, fmt.Errorf("the backup is complete in %s, but %w", dir, startErr)
	}
	s.Progress("the datastore is backed up in " + dir)
	return backupOutcome(dir, m), nil
}

// verifyBackupDatastore checks a backup claimed before a restart. A crash
// between the stop and the start leaves K3s stopped; it's started again
// (that's no repeat of the backup), then the backup is looked for.
func (h Host) verifyBackupDatastore(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	if h.installed() == installServer && !h.active(ctx, serverService) {
		s.Progress("K3s was left stopped; starting it")
		if err := h.startServer(ctx, s); err != nil {
			return run.Outcome{}, notDone("%v", err)
		}
	}
	dir, m, err := h.findBackup(op.Metadata.ID)
	if err != nil {
		return run.Outcome{}, notDone("%v", err)
	}
	return backupOutcome(dir, m), nil
}

func backupOutcome(dir string, m backupManifest) run.Outcome {
	var n int64
	for _, f := range m.Files {
		n += f.Bytes
	}
	return run.Outcome{Result: map[string]string{"backup": dir, "bytes": strconv.FormatInt(n, 10)}}
}

// singleServer refuses unless this is a control-plane member with a
// SQLite datastore.
func (h Host) singleServer() error {
	if h.installed() != installServer {
		return errors.New("only a control-plane member has a datastore, and this machine isn't one")
	}
	if h.exists(etcdDir) && h.exists(clusterInitFile) {
		return fmt.Errorf("this member's datastore was converted (or partly: %s is in place); it isn't converted again", clusterInitFile)
	}
	if h.exists(etcdDir) {
		return errors.New("this member's datastore is already replicated")
	}
	if !h.exists(stateDB) {
		return errors.New("this member has no SQLite datastore")
	}
	return nil
}

// backupHeadroom is the free space a backup leaves beside its copy.
const backupHeadroom = 256 << 20

// dbBytes is the size of SQLite's files.
func (h Host) dbBytes() int64 {
	var n int64
	for _, name := range dbFiles {
		if fi, err := os.Stat(h.path(path.Join(path.Dir(stateDB), name))); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// removeIncomplete removes backup directories without a manifest: what a
// crash or a failed copy left. They're only ever this agent's.
func (h Host) removeIncomplete(s *run.Session) {
	entries, err := os.ReadDir(h.path(backupsDir))
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(h.path(backupsDir), e.Name())
		if _, err := os.Stat(filepath.Join(dir, manifestName)); e.IsDir() && os.IsNotExist(err) {
			if os.RemoveAll(dir) == nil {
				s.Progress("removed an incomplete backup, " + e.Name())
			}
		}
	}
}

// startAgain starts K3s after a stop even when the operation is being
// cancelled (the agent stopping): K3s isn't left down for that.
func (h Host) startAgain(ctx context.Context, s *run.Session) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.ReadyWait+time.Minute)
	defer cancel()
	return h.startServer(ctx, s)
}

// startServer starts K3s and waits for it to be active.
func (h Host) startServer(ctx context.Context, s *run.Session) error {
	if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"start", serverService}}); err != nil {
		return fmt.Errorf("start K3s again: %w", err)
	}
	if !h.wait(ctx, func() bool { return h.active(ctx, serverService) }) {
		return fmt.Errorf("K3s wasn't active again within %s", h.ReadyWait)
	}
	s.Progress("K3s is running again")
	return nil
}

// copyDB copies SQLite's files into dir (synced, 0600), with their sizes
// and hashes.
func (h Host) copyDB(dir string) ([]backupFile, error) {
	var files []backupFile
	for _, name := range dbFiles {
		from := h.path(path.Join(path.Dir(stateDB), name))
		f, err := copyFileSync(from, filepath.Join(h.path(dir), name))
		if errors.Is(err, os.ErrNotExist) && name != "state.db" {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

func copyFileSync(from, to string) (backupFile, error) {
	in, err := os.Open(from)
	if err != nil {
		return backupFile{}, err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return backupFile{}, err
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, sum), in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return backupFile{}, fmt.Errorf("copy %s: %w", filepath.Base(from), err)
	}
	return backupFile{Name: filepath.Base(from), Bytes: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}

// writeManifest writes the manifest through a synced temporary file, then
// syncs the directory: a manifest that's there is whole.
func writeManifest(dir string, m backupManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+manifestName)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("write the backup's manifest: %w", err)
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, manifestName))
	}
	if err != nil {
		return fmt.Errorf("write the backup's manifest: %w", err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// readBackup reads a backup's manifest and checks its files are there at
// their recorded sizes.
func (h Host) readBackup(dir string) (backupManifest, error) {
	var m backupManifest
	b, err := os.ReadFile(filepath.Join(h.path(dir), manifestName))
	if err != nil {
		return m, fmt.Errorf("%s isn't a complete backup (no manifest)", dir)
	}
	if err := json.Unmarshal(b, &m); err != nil || len(m.Files) == 0 {
		return m, fmt.Errorf("%s's manifest can't be read", dir)
	}
	for _, f := range m.Files {
		if f.Name != filepath.Base(f.Name) {
			return m, fmt.Errorf("%s's manifest names a file outside it", dir)
		}
		fi, err := os.Stat(filepath.Join(h.path(dir), f.Name))
		if err != nil || fi.Size() != f.Bytes {
			return m, fmt.Errorf("%s's %s is missing or not the size recorded", dir, f.Name)
		}
	}
	return m, nil
}

// findBackup finds the complete backup an operation made.
func (h Host) findBackup(opID string) (string, backupManifest, error) {
	entries, err := os.ReadDir(h.path(backupsDir))
	if err == nil && opID != "" {
		for _, e := range entries {
			dir := path.Join(backupsDir, e.Name())
			if m, err := h.readBackup(dir); err == nil && m.Operation == opID {
				return dir, m, nil
			}
		}
	}
	return "", backupManifest{}, errors.New("no complete backup from this operation is here")
}

// convertDatastore turns the primary's SQLite datastore into the
// replicated one (spec 031 plan decision 11, step 3): cluster-init in a
// config drop-in, then a restart; K3s migrates the data (T001, U1). It
// runs only with a complete backup from the same plan, checked before
// anything changes. A failure is left as it is, with where the backup
// is: nothing is undone automatically (plan decision 11).
func (h Host) convertDatastore(ctx context.Context, op client.Operation, s *run.Session) (run.Outcome, error) {
	backup, err := h.planBackup(op)
	if err != nil {
		return run.Outcome{}, err
	}
	if h.installed() == installServer && h.exists(etcdDir) && h.exists(clusterInitFile) {
		if err := h.checkConverted(ctx); err == nil {
			s.Progress("the datastore is already replicated; nothing to convert")
			return run.Outcome{Result: map[string]string{"datastore": datastoreReplicated}}, nil
		}
	}
	if err := h.singleServer(); err != nil {
		return run.Outcome{}, err
	}
	// 0644 like the other drop-ins: it holds no secret, and K3s's kubectl
	// reads the directory as whoever runs it (a root-only file there made
	// every non-root kubectl warn).
	if err := writeFileSync(h.path(clusterInitFile), []byte(clusterInit), 0o644); err != nil {
		return run.Outcome{}, fmt.Errorf("write the conversion's setting: %w", err)
	}
	s.Progress("converting the datastore: restarting K3s with cluster-init (the backup is in " + backup + ")")
	if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"restart", serverService}}); err != nil {
		return run.Outcome{}, fmt.Errorf("restart K3s to convert (nothing was undone; the backup is in %s): %w", backup, err)
	}
	var last error
	if !h.wait(ctx, func() bool { last = h.checkConverted(ctx); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("the conversion didn't check out within %s (nothing was undone; the backup is in %s): %w",
			h.ReadyWait, backup, last)
	}
	s.Progress("the datastore is replicated, with one member")
	return run.Outcome{Result: map[string]string{"datastore": datastoreReplicated}}, nil
}

// verifyConvertDatastore never converts again blindly (plan decision 8):
// it reports whether the conversion is done.
func (h Host) verifyConvertDatastore(ctx context.Context, _ client.Operation, _ *run.Session) (run.Outcome, error) {
	if h.installed() != installServer || !h.exists(clusterInitFile) {
		return run.Outcome{}, notDone("the conversion's setting isn't in place")
	}
	if err := h.checkConverted(ctx); err != nil {
		return run.Outcome{}, notDone("%v", err)
	}
	return run.Outcome{Result: map[string]string{"datastore": datastoreReplicated}}, nil
}

// planBackup is the conversion's backup parameter, checked: a backup
// directory of this agent's, complete, and made by a step of the same
// plan.
func (h Host) planBackup(op client.Operation) (string, error) {
	backup, err := param(op.Spec.Params, "backup")
	if err != nil {
		return "", err
	}
	if path.Clean(backup) != backup || path.Dir(backup) != backupsDir {
		return "", errors.New("refused: the backup parameter isn't one of this agent's backups")
	}
	if op.Spec.PlanID == "" {
		return "", errors.New("refused: a conversion runs only as a plan step, after that plan's backup")
	}
	m, err := h.readBackup(backup)
	if err != nil {
		return "", fmt.Errorf("refused: %w", err)
	}
	if m.Plan != op.Spec.PlanID {
		return "", fmt.Errorf("refused: %s was made by another plan, not this one", backup)
	}
	if m.Files[0].Name != "state.db" {
		return "", fmt.Errorf("refused: %s holds no datastore", backup)
	}
	if err := h.checkHashes(backup, m); err != nil {
		return "", fmt.Errorf("refused: %w", err)
	}
	return backup, nil
}

// checkHashes reads a backup's files against their recorded SHA-256: the
// conversion's guard, so it's read whole (a small database, once).
func (h Host) checkHashes(dir string, m backupManifest) error {
	for _, f := range m.Files {
		in, err := os.Open(filepath.Join(h.path(dir), f.Name))
		if err != nil {
			return fmt.Errorf("%s's %s can't be read", dir, f.Name)
		}
		sum := sha256.New()
		_, err = io.Copy(sum, in)
		_ = in.Close()
		if err != nil || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
			return fmt.Errorf("%s's %s isn't the file that was copied (its hash differs)", dir, f.Name)
		}
	}
	return nil
}

// checkConverted is the conversion's check: the replicated datastore's
// directory, K3s active, a leader, the Node Ready.
func (h Host) checkConverted(ctx context.Context) error {
	if !h.exists(etcdDir) {
		return errors.New("the replicated datastore's directory isn't there")
	}
	if !h.active(ctx, serverService) {
		return errors.New("the K3s server service isn't active")
	}
	if m := h.Membership(ctx); m == nil || !m.HasLeader {
		return errors.New("the replicated datastore has no leader yet")
	}
	_, err := h.nodeReady(ctx)
	return err
}

// writeFileSync writes a file with mode perm through a synced temporary
// one.
func writeFileSync(name string, b []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	tmp := name + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	err = f.Chmod(perm) // not through OpenFile's mode, which the umask trims
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, name)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(filepath.Dir(name)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
