package restic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Reading a platform backup back is one Job that opens the repository and
// waits, and the commands are run in it through exec. It writes nothing to
// the vault, not even a lock.

const (
	// readLimit ends a reading Job that nobody removed.
	readLimit = time.Hour
	// readyWait is how long such a Job may take to be ready: its image may
	// have to be pulled.
	readyWait = 5 * time.Minute
	// goneWait is how long its removal is waited for.
	goneWait = 30 * time.Second

	readScript = platformBegin + checkRepository + `echo step=wait >$m
touch /tmp/ready
while :; do sleep 1; done
`
	listScript = `restic --no-lock --quiet snapshots --json 2>/dev/null`
	lsScript   = `restic --no-lock --quiet ls "$1" 2>/dev/null`
	dumpScript = `restic --no-lock --quiet dump "$1" "$2" 2>/dev/null`
	// dumpSumScript reads the same file too, so that a stream cut short on
	// its way out is found.
	dumpSumScript = `set -o pipefail; ` + dumpScript + ` | sha256sum`
	// fillScript makes the mounted volumes the snapshot's, and reads each
	// file back (--verify).
	fillScript = `set -eu
set -o pipefail
restic --no-lock --quiet restore "$1:/scratch/state" --target /scratch/state --delete --verify >/dev/null 2>&1 || exit $?
cd /scratch/state
` + sumsOf + `
`
)

var (
	_ reconcile.PlatformRestorer = (*Provider)(nil)
	_ reconcile.VaultMarker      = (*Provider)(nil)
)

// execFunc runs a script in a reading Job's pod.
type execFunc func(stdout io.Writer, script string, args ...string) error

// reading runs do beside a Job that can read j.install's platform backups,
// with j's claims mounted, and removes the Job after.
func (p *Provider) reading(ctx context.Context, a reconcile.BackupAccess, j platformJob, do func(exec execFunc) error) (err error) {
	if p.cluster == nil {
		return reconcile.ErrBackupsUnsupported
	}
	if !installRE.MatchString(j.install) {
		return errors.New("restic: reading platform backups takes the install's ID")
	}
	// One that was cut short earlier left its Job.
	if err := p.removed(ctx, j.id); err != nil {
		return err
	}
	if j.place == forgetNamespace {
		if err := p.ownNamespace(ctx); err != nil {
			return err
		}
	}
	defer func() {
		// Also when ctx is over: the Job's Secret holds the vault's keys.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), goneWait)
		defer cancel()
		if rerr := p.removed(cctx, j.id); err == nil {
			err = rerr
		}
	}()
	j.script, j.limit = readScript, readLimit
	if err := p.startPlatformJob(ctx, a, j); err != nil {
		return err
	}
	if err := p.waitReady(ctx, j); err != nil {
		return err
	}
	return do(func(stdout io.Writer, script string, args ...string) error {
		return p.partExec(ctx, j.place, j.id, j.part, kubernetes.ExecIO{Stdout: stdout}, script, args...)
	})
}

// removed removes what platformLabel id left, and waits until it's gone.
func (p *Provider) removed(ctx context.Context, id string) error {
	for {
		gone, err := p.remove(ctx, platformLabel, id)
		if err != nil || gone {
			return err
		}
		if err := sleep(ctx, time.Second); err != nil {
			return fmt.Errorf("restic: a Job that read a backup is still there: %w", err)
		}
	}
}

func (p *Provider) waitReady(ctx context.Context, j platformJob) error {
	ctx, cancel := context.WithTimeout(ctx, readyWait)
	defer cancel()
	for {
		obs, err := p.observe(ctx, j.place, j.name, platformSelector(j.id, j.part), readOutcome)
		if err != nil {
			return err
		}
		if obs.Done {
			return fail(obs.Reason, "%s", obs.Message)
		}
		if !obs.Found {
			return errors.New("restic: the Job that reads the backup is gone")
		}
		if pod, err := p.partPod(ctx, j.place, j.id, j.part, true); err != nil || pod != "" {
			return err
		}
		if err := sleep(ctx, time.Second); err != nil {
			return fmt.Errorf("restic: the Job that reads the backup didn't start: %w", err)
		}
	}
}

func readOutcome(t terminated) reconcile.BackupObservation {
	if t.ExitCode == 10 {
		return reconcile.BackupObservation{Found: true, Done: true, Reason: reconcile.ReasonBackupMissing,
			Message: "the vault holds no platform backup of this install"}
	}
	return platformOutcome(t)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// hostReader is the Job that reads install's snapshots and host files.
func hostReader(install string) platformJob {
	id := "read-" + install
	return platformJob{name: platformName(resource.PartHost, id), place: forgetNamespace, id: id,
		install: install, part: resource.PartHost}
}

// ListPlatform implements reconcile.PlatformRestorer.
func (p *Provider) ListPlatform(ctx context.Context, a reconcile.BackupAccess, install string) ([]reconcile.FoundPlatformBackup, error) {
	var out bytes.Buffer
	if err := p.reading(ctx, a, hostReader(install), func(exec execFunc) error { return exec(&out, listScript) }); err != nil {
		return nil, err
	}
	return readPlatform(out.Bytes())
}

// readPlatform keeps the whole backups of a list of snapshots: the host
// part is there, and so is every part it names.
func readPlatform(b []byte) ([]reconcile.FoundPlatformBackup, error) {
	var list []struct {
		ID   string   `json:"id"`
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fail(reconcile.ReasonUnexpectedAnswer, "the vault's list of platform backups can't be read")
	}
	owner := map[string]string{} // each snapshot's backup and part
	var found []reconcile.FoundPlatformBackup
	for _, s := range list {
		f := reconcile.FoundPlatformBackup{Host: s.ID}
		part, said := "", false
		for _, t := range s.Tags {
			if v, ok := strings.CutPrefix(t, pointPrefix); ok && uuidRE.MatchString(v) {
				f.ID = v
			} else if v, ok := strings.CutPrefix(t, partPrefix); ok {
				part = v
			} else if v, ok := strings.CutPrefix(t, aboutPrefix); ok && len(v) <= maxAbout {
				b, err := base64.RawURLEncoding.DecodeString(v)
				said = err == nil && json.Unmarshal(b, &f.About) == nil
			}
		}
		if f.ID == "" || !sumRE.MatchString(s.ID) {
			continue // not one of Serendip's
		}
		owner[s.ID] = f.ID + "/" + part
		if part == string(resource.PartHost) && said {
			found = append(found, f)
		}
	}
	found = slices.DeleteFunc(found, func(f reconcile.FoundPlatformBackup) bool {
		return slices.ContainsFunc(resource.PlatformParts(), func(part resource.PlatformPart) bool {
			return part != resource.PartHost && owner[f.About.Parts[part]] != f.ID+"/"+string(part)
		})
	})
	slices.SortStableFunc(found, func(x, y reconcile.FoundPlatformBackup) int { return y.About.CopiedAt.Compare(x.About.CopiedAt) })
	return found, nil
}

// FetchPlatformHost implements reconcile.PlatformRestorer.
func (p *Provider) FetchPlatformHost(ctx context.Context, a reconcile.BackupAccess, install string, b reconcile.FoundPlatformBackup, create func(name string) (io.WriteCloser, error)) error {
	if !sumRE.MatchString(b.Host) {
		return errors.New("restic: the backup has no host part")
	}
	return p.reading(ctx, a, hostReader(install), func(exec execFunc) error {
		var ls bytes.Buffer
		if err := exec(&ls, lsScript, b.Host); err != nil {
			return fmt.Errorf("restic: list the host part: %w", err)
		}
		paths, err := hostPaths(ls.String())
		if err != nil {
			return err
		}
		for _, path := range paths {
			name := path[strings.LastIndex(path, "/")+1:]
			if err := fetchFile(exec, b.Host, path, name, create); err != nil {
				return fmt.Errorf("restic: fetch the host file %s: %w", name, err)
			}
		}
		return nil
	})
}

// hostPaths are the host part's files in a list of its snapshot. The names
// become files on this machine, so each must be a plain one.
func hostPaths(ls string) ([]string, error) {
	var out []string
	for line := range strings.Lines(ls) {
		path := strings.TrimSuffix(line, "\n")
		name, ok := strings.CutPrefix(path, "/scratch/state/")
		if !ok {
			name, ok = strings.CutPrefix(path, "/private/state/")
		}
		if !ok {
			continue // a folder above them
		}
		if !fileRE.MatchString(name) {
			return nil, errors.New("restic: the host part has a file whose name can't be used")
		}
		out = append(out, path)
	}
	if len(out) == 0 {
		return nil, errors.New("restic: the host part has no files")
	}
	return out, nil
}

func fetchFile(exec execFunc, snapshot, path, name string, create func(string) (io.WriteCloser, error)) (err error) {
	var want bytes.Buffer
	if err := exec(&want, dumpSumScript, snapshot, path); err != nil {
		return err
	}
	out, err := create(name)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	sum := sha256.New()
	if err := exec(io.MultiWriter(out, sum), dumpScript, snapshot, path); err != nil {
		return err
	}
	if got, _, _ := strings.Cut(want.String(), " "); got != hex.EncodeToString(sum.Sum(nil)) {
		return errors.New("what arrived isn't what the backup has")
	}
	return nil
}

// FillPlatformPart implements reconcile.PlatformRestorer.
func (p *Provider) FillPlatformPart(ctx context.Context, a reconcile.BackupAccess, install string, b reconcile.FoundPlatformBackup, s reconcile.PlatformService) (reconcile.PlatformFiles, error) {
	snapshot := b.About.Parts[s.Part]
	if !sumRE.MatchString(snapshot) || !uuidRE.MatchString(b.ID) {
		return nil, fmt.Errorf("restic: the backup has no part %q", s.Part)
	}
	place, err := placeOf(s)
	if err != nil {
		return nil, err
	}
	id := "fill-" + b.ID
	j := platformJob{name: platformName(s.Part, id), place: place, id: id, install: install, part: s.Part}
	for _, v := range s.Volumes {
		j.claims = append(j.claims, mount{claim: v.Claim, at: "/scratch/state/" + v.Name})
	}
	var out bytes.Buffer
	if err := p.reading(ctx, a, j, func(exec execFunc) error { return exec(&out, fillScript, snapshot) }); err != nil {
		return nil, fmt.Errorf("restic: fill the part %s: %w", s.Part, err)
	}
	return readSums(out.String())
}

// vaultMark is the object that says which install makes its platform
// backups in a vault.
type vaultMark struct {
	Install string `json:"install"`
}

func markKey(a reconcile.BackupAccess) string {
	return strings.TrimPrefix(a.Prefix+"/platform/owner.json", "/")
}

// ReadVaultMark implements reconcile.VaultMarker. A mark that can't be read
// is an error, not "no mark", or it would be written over.
func (p *Provider) ReadVaultMark(ctx context.Context, a reconcile.BackupAccess) (string, error) {
	c, done, err := p.client(a)
	if err != nil {
		return "", err
	}
	defer done()
	b, err := c.do(ctx, "read from", http.MethodGet, markKey(a), nil, nil)
	if errors.Is(err, errNoObject) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var m vaultMark
	if json.Unmarshal(b, &m) != nil || !installRE.MatchString(m.Install) {
		return "", fail(reconcile.ReasonUnexpectedAnswer, "the vault's platform/owner.json can't be read, so whose platform backups it holds isn't known")
	}
	return m.Install, nil
}

// WriteVaultMark implements reconcile.VaultMarker.
func (p *Provider) WriteVaultMark(ctx context.Context, a reconcile.BackupAccess, install string) error {
	if !installRE.MatchString(install) {
		return errors.New("restic: a vault's mark takes the install's ID")
	}
	c, done, err := p.client(a)
	if err != nil {
		return err
	}
	defer done()
	b, err := json.Marshal(vaultMark{Install: install})
	if err != nil {
		return fmt.Errorf("restic: encode the vault's mark: %w", err)
	}
	_, err = c.do(ctx, "write to", http.MethodPut, markKey(a), nil, b)
	return err
}
