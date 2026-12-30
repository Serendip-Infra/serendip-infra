package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeRestoreVault is a vault holding one platform backup.
type fakeRestoreVault struct {
	found   []reconcile.FoundPlatformBackup
	listErr error
	host    map[string][]byte
	parts   map[resource.PlatformPart]reconcile.PlatformFiles
	mark    string
	// fail makes the named call fail once.
	fail  map[string]error
	calls []string
}

func (v *fakeRestoreVault) failed(call string) error {
	v.calls = append(v.calls, call)
	if err := v.fail[call]; err != nil {
		delete(v.fail, call)
		return err
	}
	return nil
}

func (v *fakeRestoreVault) ListPlatform(context.Context, reconcile.BackupAccess, string) ([]reconcile.FoundPlatformBackup, error) {
	if err := v.failed("list"); err != nil {
		return nil, err
	}
	return v.found, v.listErr
}

func (v *fakeRestoreVault) FetchPlatformHost(_ context.Context, _ reconcile.BackupAccess, _ string, _ reconcile.FoundPlatformBackup, create func(string) (io.WriteCloser, error)) error {
	if err := v.failed("fetch"); err != nil {
		return err
	}
	for name, data := range v.host {
		w, err := create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (v *fakeRestoreVault) FillPlatformPart(_ context.Context, _ reconcile.BackupAccess, _ string, _ reconcile.FoundPlatformBackup, s reconcile.PlatformService) (reconcile.PlatformFiles, error) {
	if err := v.failed("fill-" + string(s.Part)); err != nil {
		return nil, err
	}
	return v.parts[s.Part], nil
}

func (v *fakeRestoreVault) ReadVaultMark(context.Context, reconcile.BackupAccess) (string, error) {
	return v.mark, v.failed("read-mark")
}

func (v *fakeRestoreVault) WriteVaultMark(_ context.Context, _ reconcile.BackupAccess, install string) error {
	if err := v.failed("write-mark"); err != nil {
		return err
	}
	v.mark = install
	return nil
}

type fakeKeeper struct {
	version string
	stops   int
}

func (k *fakeKeeper) StateVolumes() []reconcile.StateVolume {
	return []reconcile.StateVolume{{Name: "data", Partition: "ns", Claim: "c"}}
}
func (k *fakeKeeper) StateVersion() string             { return k.version }
func (k *fakeKeeper) StopState(context.Context) error  { k.stops++; return nil }
func (k *fakeKeeper) StartState(context.Context) error { return nil }
func (k *fakeKeeper) State(context.Context) (reconcile.StateService, error) {
	return reconcile.StateService{Stopped: true}, nil
}

// restoreBed is a new machine, and a vault with one backup of another
// install.
type restoreBed struct {
	dir, dbPath, credentials string
	vault                    *fakeRestoreVault
	kit                      resource.RecoveryKitText
	backup                   reconcile.FoundPlatformBackup
	out                      *bytes.Buffer
	secrets, identity        *fakeKeeper
	prepared                 map[resource.PlatformPart]int
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func newRestoreBed(t *testing.T) *restoreBed {
	t.Helper()
	ctx := context.Background()
	// The old install's store, with a Project.
	old := filepath.Join(t.TempDir(), "old.db")
	db, err := sqlite.Open(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	install, err := sqlite.InstanceID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	if _, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "shop"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := sqlite.LatestSchema()
	if err != nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]string{"SERENDIP_DB_PATH": "/old/serendip.db", "SERENDIP_API_KEYS": "k=secret-api-key", "SERENDIP_REENSURE_INTERVAL": "5m"})
	host := map[string][]byte{
		reconcile.StoreFile: store, secretsKeysFile: []byte(`{"root_token":"r","unseal_key":"u"}`),
		identityCredentialFile: []byte("old-credential"), settingsFile: settings,
		reconcile.ReleasesFile: []byte(`[{"component":"c1","name":"cmp-a-1","created":"2026-12-01T00:00:00Z","content":{"owner":"a"}}]`),
		httpsSecretsFile:       []byte(`{"format":1,"secrets":[]}`),
	}
	at := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	versions := resource.PlatformVersions{Format: reconcile.PlatformFormat, StoreSchema: schema, Secrets: "2.7.1", Identity: "1.0.1"}
	snapshots := map[resource.PlatformPart]string{resource.PartSecrets: "s1", resource.PartIdentity: "i1"}
	parts := map[resource.PlatformPart]reconcile.PlatformFiles{
		resource.PartSecrets:  {"data/pebble/000001.sst": sum([]byte("a"))},
		resource.PartIdentity: {"database/users.db": sum([]byte("b")), "certs/signing.key": sum([]byte("c"))},
	}
	id := "0193c6a8-0000-7000-8000-000000000001"
	manifest := reconcile.PlatformManifest{RecoveryPoint: id, Install: install, CopiedAt: at, Versions: versions, Snapshots: snapshots, Files: parts,
		Host: reconcile.PlatformFiles{}}
	for name, data := range host {
		manifest.Host[name] = sum(data)
	}
	raw, _ := json.Marshal(manifest)
	host[reconcile.ManifestFile] = raw

	dir := t.TempDir()
	b := reconcile.FoundPlatformBackup{ID: id, Host: "h1", About: reconcile.PlatformAbout{Versions: versions, CopiedAt: at, Parts: snapshots, Counts: map[string]int{"Project": 1}}}
	return &restoreBed{
		dir: dir, dbPath: filepath.Join(dir, "serendip.db"), credentials: filepath.Join(dir, "secrets", "openbao-init.json"),
		vault:  &fakeRestoreVault{found: []reconcile.FoundPlatformBackup{b}, host: host, parts: parts, mark: install, fail: map[string]error{}},
		kit:    resource.RecoveryKitText{Install: install, Endpoint: "https://s3.example", Bucket: "b", AccessKey: "ak", SecretKey: "sk", EncryptionKey: "ek"},
		backup: b, out: &bytes.Buffer{},
		secrets: &fakeKeeper{version: "2.7.1"}, identity: &fakeKeeper{version: "1.0.1"},
		prepared: map[resource.PlatformPart]int{},
	}
}

// setVersions changes the backup's versions, in the vault's list and its
// manifest alike.
func (e *restoreBed) setVersions(change func(*resource.PlatformVersions)) {
	change(&e.vault.found[0].About.Versions)
	var m reconcile.PlatformManifest
	if err := json.Unmarshal(e.vault.host[reconcile.ManifestFile], &m); err != nil {
		panic(err)
	}
	change(&m.Versions)
	raw, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	e.vault.host[reconcile.ManifestFile] = raw
}

func (e *restoreBed) restorer(in string) *restorer {
	schema, _ := sqlite.LatestSchema()
	service := func(step string, part resource.PlatformPart, k *fakeKeeper) restoreService {
		return restoreService{step: step, part: part, keeper: k,
			prepare: func(context.Context, hostFiles) error { e.prepared[part]++; return nil }}
	}
	secrets := service(stepSecrets, resource.PartSecrets, e.secrets)
	secrets.filled = func(_ context.Context, host hostFiles) error {
		keys, err := host(secretsKeysFile)
		if err != nil {
			return err
		}
		_, err = writeCredentials(e.credentials, keys, e.credentials+".before-restore")
		return err
	}
	return &restorer{
		kit: e.kit, vault: e.vault, services: []restoreService{secrets, service(stepIdentity, resource.PartIdentity, e.identity)},
		dbPath: e.dbPath, credentialsPath: e.credentials, in: bufio.NewReader(strings.NewReader(in)), out: e.out,
		now: time.Now, environ: func() []string { return []string{"SERENDIP_DB_PATH=" + e.dbPath, "PATH=/bin"} },
		stoppedWait: time.Second, poll: time.Millisecond, hereSchema: schema,
	}
}

// files are the names and checksums of everything in the machine's folder.
func (e *restoreBed) files(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(e.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		out[path] = sum(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// restoredInstall is the install ID of the store in place, "" for none,
// with whether it's paused after a restore.
func (e *restoreBed) storeInPlace(t *testing.T) (install string, paused bool) {
	t.Helper()
	if !fileExists(e.dbPath) {
		return "", false
	}
	counts, err := sqlite.CountKindsAt(context.Background(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if counts[string(resource.KindProject)] == 0 {
		return "empty", false
	}
	db, err := sqlite.Open(context.Background(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	install, err = sqlite.InstanceID(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return install, true
}

func TestRestore_Whole(t *testing.T) {
	e := newRestoreBed(t)
	// An empty Serendip ran here: its store and keys are moved aside.
	emptyStore(t, e.dbPath)
	if err := os.MkdirAll(filepath.Dir(e.credentials), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.credentials, []byte("the empty install's keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.restorer("restore\n").run(context.Background()); err != nil {
		t.Fatalf("restore: %v\n%s", err, e.out)
	}
	install, paused := e.storeInPlace(t)
	if !paused || install == e.kit.Install || install == "" {
		t.Fatalf("store in place: install %q (old %q), restored %v", install, e.kit.Install, paused)
	}
	if e.vault.mark != install {
		t.Errorf("vault's mark = %q, want the new install %q", e.vault.mark, install)
	}
	if keys, _ := os.ReadFile(e.credentials); string(keys) != string(e.vault.host[secretsKeysFile]) {
		t.Errorf("the Secrets service's keys weren't put in place")
	}
	if old, _ := os.ReadFile(e.credentials + ".before-restore"); string(old) != "the empty install's keys" {
		t.Errorf("the keys that were there weren't moved aside")
	}
	j, err := readJournal(e.dbPath)
	if err != nil || j == nil || j.FinishedAt == nil || j.NewInstall != install || len(j.Done) != len(restoreSteps) {
		t.Fatalf("journal = %+v, %v", j, err)
	}
	if len(j.Aside) == 0 {
		t.Error("the empty store wasn't moved aside")
	}
	for _, to := range j.Aside {
		if !fileExists(to) {
			t.Errorf("%s isn't there", to)
		}
	}
	if fileExists(filepath.Join(e.dir, "restore-"+e.backup.ID)) {
		t.Error("the staging folder, which holds keys, is left")
	}
	if err := checkNoUnfinishedRestore(e.dbPath); err != nil {
		t.Errorf("serendipd refuses a finished restore: %v", err)
	}
	if e.prepared[resource.PartSecrets] != 1 || e.prepared[resource.PartIdentity] != 1 {
		t.Errorf("services prepared %v, want once each", e.prepared)
	}
	// The apps' releases are kept in the store, to put back after the
	// resume (plan decision 13).
	if rs := e.releasesInPlace(t); len(rs) != 1 || rs[0].Component != "c1" || rs[0].Name != "cmp-a-1" || string(rs[0].Content) != `{"owner":"a"}` ||
		!rs[0].Created.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || rs[0].Put {
		t.Errorf("releases kept = %+v", rs)
	}
	// The settings: machine ones commented out, differences named, values
	// never printed.
	settings, err := os.ReadFile(filepath.Join(e.dir, "restored-settings.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# SERENDIP_DB_PATH=/old/serendip.db\n", "SERENDIP_API_KEYS=k=secret-api-key\n", "SERENDIP_REENSURE_INTERVAL=5m\n"} {
		if !strings.Contains(string(settings), want) {
			t.Errorf("settings file lacks %q:\n%s", want, settings)
		}
	}
	out := e.out.String()
	for _, want := range []string{"SERENDIP_API_KEYS: in the backup, not set here", "SERENDIP_DB_PATH: set otherwise here", "Project 1", e.backup.ID, "starts paused"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"secret-api-key", "old-credential", "root_token", "unseal_key"} {
		if strings.Contains(out, secret) {
			t.Errorf("output holds a secret %q", secret)
		}
	}
	// Again: nothing to do.
	e.out.Reset()
	if err := e.restorer("").run(context.Background()); err != nil || !strings.Contains(e.out.String(), "nothing to do") {
		t.Errorf("a second run: %v\n%s", err, e.out)
	}
}

// emptyStore is the store of a new Serendip that ran once: no Project.
func emptyStore(t *testing.T, path string) {
	t.Helper()
	db, err := sqlite.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// Criterion 9: a restore cut short after any step's work, before its
// journal says so, can be run again and ends whole. Until the last step,
// the store in place is never the restored one, and serendipd won't start.
func TestRestore_CutShortAfterEachStep(t *testing.T) {
	for _, step := range restoreSteps {
		t.Run(step, func(t *testing.T) {
			e := newRestoreBed(t)
			r := e.restorer("restore\n")
			killed := errors.New("killed")
			r.afterStep = func(s string) error {
				if s == step {
					return killed
				}
				return nil
			}
			if err := r.run(context.Background()); !errors.Is(err, killed) {
				t.Fatalf("first run: %v", err)
			}
			if err := checkNoUnfinishedRestore(e.dbPath); err == nil {
				t.Error("serendipd would start on an unfinished restore")
			}
			if install, _ := e.storeInPlace(t); install != "" && step != stepMove {
				t.Errorf("after %s the store in place is %q", step, install)
			}
			if err := e.restorer("restore\n").run(context.Background()); err != nil {
				t.Fatalf("second run: %v\n%s", err, e.out)
			}
			install, paused := e.storeInPlace(t)
			if !paused || install == e.kit.Install || e.vault.mark != install {
				t.Errorf("after the second run: install %q, paused %v, mark %q", install, paused, e.vault.mark)
			}
			if err := checkNoUnfinishedRestore(e.dbPath); err != nil {
				t.Error(err)
			}
		})
	}
}

// A call that fails part way stops the restore at that step, and the next
// run goes on from it.
func TestRestore_FailedCallsGoOn(t *testing.T) {
	for _, call := range []string{"fetch", "fill-secrets", "fill-identity", "write-mark"} {
		t.Run(call, func(t *testing.T) {
			e := newRestoreBed(t)
			e.vault.fail[call] = errors.New("the vault went away")
			if err := e.restorer("restore\n").run(context.Background()); err == nil || !strings.Contains(err.Error(), "run the restore again") {
				t.Fatalf("first run: %v", err)
			}
			if install, _ := e.storeInPlace(t); install != "" {
				t.Errorf("a failed restore left a store in place: %q", install)
			}
			if err := e.restorer("restore\n").run(context.Background()); err != nil {
				t.Fatalf("second run: %v\n%s", err, e.out)
			}
			if _, paused := e.storeInPlace(t); !paused {
				t.Error("the second run didn't end whole")
			}
		})
	}
}

// Criteria 5, 6 and 10: each refusal comes before anything is written.
func TestRestore_Refusals(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*restoreBed, *restorer)
		in     string
		reason string
	}{
		{"wrong key", func(e *restoreBed, _ *restorer) {
			e.vault.listErr = &reconcile.VaultError{Reason: reconcile.ReasonBackupFailed, Message: "the vault holds platform backups of this install made with another encryption key"}
		}, "restore\n", "another encryption key"},
		{"no backup", func(e *restoreBed, _ *restorer) { e.vault.found = nil }, "restore\n", "no whole platform backup"},
		{"keys the vault refuses", func(e *restoreBed, _ *restorer) {
			e.vault.fail["read-mark"] = &reconcile.VaultError{Reason: reconcile.ReasonBadCredentials, Message: "the store refused the access key"}
		}, "restore\n", "can't be read with the kit's keys: BadCredentials"},
		{"backup asked for isn't there", func(_ *restoreBed, r *restorer) { r.backup = "0193c6a8-0000-7000-8000-000000000999" }, "restore\n", "no whole platform backup 0193c6a8-0000-7000-8000-000000000999"},
		{"a Project here", func(e *restoreBed, _ *restorer) {
			if err := os.WriteFile(e.dbPath, e.vault.host[reconcile.StoreFile], 0o600); err != nil {
				panic(err)
			}
		}, "restore\n", "holds 1 Project(s)"},
		{"newer format", func(e *restoreBed, _ *restorer) { e.setVersions(func(v *resource.PlatformVersions) { v.Format++ }) }, "restore\n", "format"},
		{"newer schema", func(e *restoreBed, _ *restorer) {
			e.setVersions(func(v *resource.PlatformVersions) { v.StoreSchema++ })
		}, "restore\n", "schema"},
		{"newer Secrets", func(e *restoreBed, _ *restorer) {
			e.setVersions(func(v *resource.PlatformVersions) { v.Secrets = "2.8.0" })
		}, "restore\n", "secrets part was served by version 2.8.0"},
		{"newer Identity", func(e *restoreBed, _ *restorer) {
			e.setVersions(func(v *resource.PlatformVersions) { v.Identity = "1.0.2" })
		}, "restore\n", "identity part was served by version 1.0.2"},
		{"taken over", func(e *restoreBed, _ *restorer) { e.vault.mark = strings.Repeat("e", 32) }, "restore\n", "has the vault's mark now"},
		{"not confirmed", func(*restoreBed, *restorer) {}, "yes\n", "not confirmed"},
		{"no answer", func(*restoreBed, *restorer) {}, "", "not confirmed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newRestoreBed(t)
			r := e.restorer(c.in)
			c.setup(e, r)
			before := e.files(t)
			err := r.run(context.Background())
			if !errors.Is(err, errRestoreRefused) || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("err = %v, want refused with %q", err, c.reason)
			}
			if after := e.files(t); len(after) != len(before) {
				t.Errorf("files changed: %v to %v", before, after)
			} else {
				for k, v := range before {
					if after[k] != v {
						t.Errorf("%s changed", k)
					}
				}
			}
			for _, call := range e.vault.calls {
				if call != "list" && call != "read-mark" {
					t.Errorf("a refused restore called %s", call)
				}
			}
			if e.secrets.stops+e.identity.stops+e.prepared[resource.PartSecrets]+e.prepared[resource.PartIdentity] != 0 {
				t.Error("a refused restore touched a service")
			}
		})
	}
}

// A backup from an older Serendip restores (criterion 10; its store
// brought up to date is in PrepareRestoredStore's tests).
func TestRestore_OlderVersions(t *testing.T) {
	e := newRestoreBed(t)
	e.setVersions(func(v *resource.PlatformVersions) { v.Secrets, v.Identity = "2.6.0", "0.9.0" })
	if err := e.restorer("restore\n").run(context.Background()); err != nil {
		t.Fatalf("restore: %v\n%s", err, e.out)
	}
	if _, paused := e.storeInPlace(t); !paused {
		t.Error("not restored")
	}
}

// A backup of format 1 holds no releases: it's restored with none kept,
// and says so.
func TestRestore_FormatWithoutReleases(t *testing.T) {
	e := newRestoreBed(t)
	e.setVersions(func(v *resource.PlatformVersions) { v.Format = 1 })
	e.setHostFile(identityCredentialFile, nil)
	e.setHostFile(adminPasswordFile, []byte("old-admin-password"))
	delete(e.vault.host, reconcile.ReleasesFile)
	var m reconcile.PlatformManifest
	if err := json.Unmarshal(e.vault.host[reconcile.ManifestFile], &m); err != nil {
		t.Fatal(err)
	}
	delete(m.Host, reconcile.ReleasesFile)
	e.vault.host[reconcile.ManifestFile], _ = json.Marshal(m)
	if err := e.restorer("restore\n").run(context.Background()); err != nil {
		t.Fatalf("restore: %v\n%s", err, e.out)
	}
	if rs := e.releasesInPlace(t); len(rs) != 0 {
		t.Errorf("releases kept = %+v", rs)
	}
	if !strings.Contains(e.out.String(), "holds no releases") {
		t.Errorf("it doesn't say the backup holds no releases:\n%s", e.out)
	}
}

// A format 2 backup without its releases file isn't restored.
func TestRestore_ReleasesFileNeeded(t *testing.T) {
	e := newRestoreBed(t)
	delete(e.vault.host, reconcile.ReleasesFile)
	var m reconcile.PlatformManifest
	if err := json.Unmarshal(e.vault.host[reconcile.ManifestFile], &m); err != nil {
		t.Fatal(err)
	}
	delete(m.Host, reconcile.ReleasesFile)
	e.vault.host[reconcile.ManifestFile], _ = json.Marshal(m)
	if err := e.restorer("restore\n").run(context.Background()); err == nil || !strings.Contains(err.Error(), "the backup has no releases.json") {
		t.Fatalf("err = %v", err)
	}
}

// A format 3 backup without the certificates' Secrets isn't restored: an
// install restored without its internal CA would break every client that
// trusts it. A format 2 one, from before HTTPS, has none and is restored.
func TestRestore_HTTPSSecretsFileNeeded(t *testing.T) {
	for _, format := range []int{2, 3} {
		t.Run(fmt.Sprint("format ", format), func(t *testing.T) {
			e := newRestoreBed(t)
			e.setVersions(func(v *resource.PlatformVersions) { v.Format = format })
			e.setHostFile(identityCredentialFile, nil)
			e.setHostFile(adminPasswordFile, []byte("old-admin-password"))
			delete(e.vault.host, httpsSecretsFile)
			var m reconcile.PlatformManifest
			if err := json.Unmarshal(e.vault.host[reconcile.ManifestFile], &m); err != nil {
				t.Fatal(err)
			}
			delete(m.Host, httpsSecretsFile)
			e.vault.host[reconcile.ManifestFile], _ = json.Marshal(m)
			err := e.restorer("restore\n").run(context.Background())
			if format == 3 && (err == nil || !strings.Contains(err.Error(), "the backup has no https-secrets.json")) {
				t.Fatalf("err = %v", err)
			}
			if format == 2 && err != nil {
				t.Fatalf("restore: %v\n%s", err, e.out)
			}
		})
	}
}

// setHostFile puts a private file in the backup, or with nil takes it out.
func (e *restoreBed) setHostFile(name string, data []byte) {
	var m reconcile.PlatformManifest
	if err := json.Unmarshal(e.vault.host[reconcile.ManifestFile], &m); err != nil {
		panic(err)
	}
	if data == nil {
		delete(e.vault.host, name)
		delete(m.Host, name)
	} else {
		e.vault.host[name] = data
		m.Host[name] = sum(data)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	e.vault.host[reconcile.ManifestFile] = raw
}

// Without what serendipd signs in to the identity provider with, a backup
// isn't restored: its own credential from format 4 on, or the
// administrator's password when it had none yet, and only that before.
func TestRestore_IdentityCredentialNeeded(t *testing.T) {
	for name, tc := range map[string]struct {
		format  int
		file    string
		wantErr string
	}{
		"format 4, its credential":     {4, identityCredentialFile, ""},
		"format 4, none yet":           {4, adminPasswordFile, ""},
		"format 4, neither":            {4, "", "the backup has no identity-credential"},
		"format 3, the password":       {3, adminPasswordFile, ""},
		"format 3 without a password":  {3, "", "the backup has no admin-password"},
		"format 3 with the credential": {3, identityCredentialFile, "the backup has no admin-password"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRestoreBed(t)
			e.setVersions(func(v *resource.PlatformVersions) { v.Format = tc.format })
			e.setHostFile(identityCredentialFile, nil)
			if tc.file != "" {
				e.setHostFile(tc.file, []byte("secret-sign-in"))
			}
			err := e.restorer("restore\n").run(context.Background())
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if strings.Contains(e.out.String(), "secret-sign-in") {
				t.Error("the output holds the secret")
			}
		})
	}
}

// releasesInPlace reads the releases kept in the store in place.
func (e *restoreBed) releasesInPlace(t *testing.T) []resource.SavedRelease {
	t.Helper()
	db, err := sqlite.Open(context.Background(), e.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rs, err := sqlite.RestoredReleases{DB: db}.ReleasesToPut(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// The vault's list and the manifest must agree.
func TestRestore_ListAndManifestAgree(t *testing.T) {
	e := newRestoreBed(t)
	e.vault.found[0].About.Versions.Secrets = "2.6.0"
	if err := e.restorer("restore\n").run(context.Background()); err == nil || !strings.Contains(err.Error(), "versions aren't the ones") {
		t.Fatalf("err = %v", err)
	}
}

// Files that don't match the manifest stop the restore, naming them.
func TestRestore_FilesMustMatch(t *testing.T) {
	e := newRestoreBed(t)
	e.vault.parts[resource.PartIdentity] = reconcile.PlatformFiles{"database/users.db": sum([]byte("other"))}
	err := e.restorer("restore\n").run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "1 missing [certs/signing.key], 1 with another checksum [database/users.db]") {
		t.Fatalf("err = %v", err)
	}
	e = newRestoreBed(t)
	e.vault.host[identityCredentialFile] = []byte("changed")
	if err := e.restorer("restore\n").run(context.Background()); err == nil || !strings.Contains(err.Error(), "identity-credential doesn't match its checksum") {
		t.Fatalf("err = %v", err)
	}
}

// An unfinished restore of another backup or install isn't mixed with
// this one.
func TestRestore_UnfinishedOfAnother(t *testing.T) {
	e := newRestoreBed(t)
	r := e.restorer("restore\n")
	r.afterStep = func(string) error { return errors.New("killed") }
	_ = r.run(context.Background())
	r = e.restorer("restore\n")
	r.backup = "0193c6a8-0000-7000-8000-000000000002"
	if err := r.run(context.Background()); !errors.Is(err, errRestoreRefused) || !strings.Contains(err.Error(), "run it again with that one") {
		t.Errorf("another backup: %v", err)
	}
	r = e.restorer("restore\n")
	r.kit.Install = strings.Repeat("a", 32)
	if err := r.run(context.Background()); !errors.Is(err, errRestoreRefused) {
		t.Errorf("another install: %v", err)
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		backup, here string
		newer, err   bool
	}{
		{"2.7.1", "2.7.1", false, false},
		{"", "2.7.1", false, false},
		{"2.7.0", "2.7.1", false, false},
		{"2.8.0", "2.7.1", true, false},
		{"2.7.1.1", "2.7.1", true, false},
		{"v1.0.2", "1.0.1", true, false},
		{"1.0.1-rc1", "1.0.1", false, false},
		{"latest", "1.0.1", false, true},
	} {
		newer, err := newerVersion(c.backup, c.here)
		if newer != c.newer || (err != nil) != c.err {
			t.Errorf("newerVersion(%q, %q) = %v, %v", c.backup, c.here, newer, err)
		}
	}
}

func TestLockStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "serendip.db")
	unlock, err := lockStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockStore(path); !errors.Is(err, errStoreLocked) {
		t.Errorf("a second lock: %v", err)
	}
	unlock()
	again, err := lockStore(path)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	again()
}

func TestRunRestore_RunningServerRefused(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "serendip.db")
	kit, err := (resource.RecoveryKitText{Install: strings.Repeat("a", 32), Endpoint: "https://s3.example", Bucket: "b", AccessKey: "ak", SecretKey: "sk", EncryptionKey: "ek"}).Text()
	if err != nil {
		t.Fatal(err)
	}
	kitPath := filepath.Join(dir, "kit.txt")
	if err := os.WriteFile(kitPath, []byte(kit), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	var out bytes.Buffer
	err = runRestore(context.Background(), []string{"--kit", kitPath, "--db", db, "--kubeconfig", "unused"}, strings.NewReader(""), &out, &out)
	if !errors.Is(err, errRestoreRefused) || !strings.Contains(err.Error(), "serendipd is running") {
		t.Errorf("err = %v", err)
	}
	if fileExists(db) || fileExists(journalPath(db)) {
		t.Error("a refused restore wrote a file")
	}
	// A kit changed by hand is refused before anything else.
	if err := os.WriteFile(kitPath, []byte(strings.Replace(kit, "bucket: b", "bucket: c", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runRestore(context.Background(), []string{"--kit", kitPath, "--db", db, "--kubeconfig", "unused"}, strings.NewReader(""), &out, &out); !errors.Is(err, resource.ErrRecoveryKit) {
		t.Errorf("a changed kit: %v", err)
	}
}

// A finished restore is "nothing to do" only for its own kit and store. A
// store replaced since, or another install's kit, starts a new restore, and
// the old journal is kept.
func TestRestore_FinishedJournal(t *testing.T) {
	e := newRestoreBed(t)
	if err := e.restorer("restore\n").run(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A run killed after the journal said finished, before the staging
	// folder went: the next one removes it.
	staging := filepath.Join(e.dir, "restore-"+e.backup.ID)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	e.out.Reset()
	if err := e.restorer("").run(context.Background()); err != nil || !strings.Contains(e.out.String(), "nothing to do") {
		t.Fatalf("again: %v\n%s", err, e.out)
	}
	if fileExists(staging) {
		t.Error("the staging folder is left")
	}
	// The store was wiped and the machine set up again: a new restore.
	for _, ext := range []string{"", "-wal", "-shm"} {
		os.Remove(e.dbPath + ext)
	}
	emptyStore(t, e.dbPath)
	e.vault.mark = e.kit.Install // as if the vault's mark were given back
	e.out.Reset()
	if err := e.restorer("restore\n").run(context.Background()); err != nil {
		t.Fatalf("a restore after the store was replaced: %v\n%s", err, e.out)
	}
	if !strings.Contains(e.out.String(), "its journal is kept as") {
		t.Errorf("output:\n%s", e.out)
	}
	if _, paused := e.storeInPlace(t); !paused {
		t.Error("not restored again")
	}
	kept, _ := filepath.Glob(journalPath(e.dbPath) + ".done-*")
	if len(kept) != 1 {
		t.Errorf("kept journals: %v", kept)
	}
	// Two restores moved two stores aside, under names of their own.
	aside, _ := filepath.Glob(e.dbPath + ".before-restore-*")
	if len(aside) < 1 {
		t.Errorf("aside: %v", aside)
	}
}

// After the prepared store was moved, a stray store in its place isn't
// taken for it.
func TestRestore_StrayStoreAfterTheMove(t *testing.T) {
	e := newRestoreBed(t)
	r := e.restorer("restore\n")
	r.afterStep = func(s string) error {
		if s == stepMove {
			return errors.New("killed")
		}
		return nil
	}
	_ = r.run(context.Background())
	// Something put another store there before the next run.
	for _, ext := range []string{"", "-wal", "-shm"} {
		os.Remove(e.dbPath + ext)
	}
	emptyStore(t, e.dbPath)
	err := e.restorer("restore\n").run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "isn't it") {
		t.Fatalf("err = %v", err)
	}
}

// Keys moved aside are never written over, by a rerun or a second restore.
func TestWriteCredentials(t *testing.T) {
	dir := t.TempDir()
	path, aside := filepath.Join(dir, "keys.json"), filepath.Join(dir, "keys.json.before-restore")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if moved, err := writeCredentials(path, []byte("restored"), aside); err != nil || moved != aside {
		t.Fatalf("first: %q, %v", moved, err)
	}
	if moved, err := writeCredentials(path, []byte("restored"), aside); err != nil || moved != "" {
		t.Fatalf("a rerun: %q, %v", moved, err)
	}
	if err := os.WriteFile(path, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if moved, err := writeCredentials(path, []byte("restored"), aside); err != nil || moved != aside+"-2" {
		t.Fatalf("second: %q, %v", moved, err)
	}
	for name, want := range map[string]string{aside: "first", aside + "-2": "second", path: "restored"} {
		if b, _ := os.ReadFile(name); string(b) != want {
			t.Errorf("%s = %q, want %q", name, b, want)
		}
	}
	// The aside was made but the write was cut short: the rerun writes.
	os.Remove(path)
	if moved, err := writeCredentials(path, []byte("restored"), aside); err != nil || moved != "" {
		t.Fatalf("after a cut: %q, %v", moved, err)
	}
}

// A vault's answer that quotes the kit's keys is never printed with them.
func TestRestore_KeysNeverInErrors(t *testing.T) {
	e := newRestoreBed(t)
	e.kit.SecretKey, e.kit.EncryptionKey, e.kit.AccessKey = "the-secret-key-1234", "the-encryption-key-5678", "the-access-key-9012"
	e.vault.listErr = errors.New("restic: open s3:the-access-key-9012:the-secret-key-1234 with the-encryption-key-5678 failed")
	err := e.restorer("restore\n").run(context.Background())
	if err == nil || !errors.Is(err, errRestoreRefused) {
		t.Fatalf("err = %v", err)
	}
	for _, s := range []string{e.kit.SecretKey, e.kit.EncryptionKey, e.kit.AccessKey} {
		if strings.Contains(err.Error(), s) || strings.Contains(e.out.String(), s) {
			t.Errorf("%q printed: %v", s, err)
		}
	}
}

// A store a serendipd never got to migrate, or an empty file, isn't a store
// with Projects.
func TestRestore_UnmigratedStoreHere(t *testing.T) {
	for name, make := range map[string]func(string){
		"empty file": func(p string) { os.WriteFile(p, nil, 0o600) },
		"no tables": func(p string) {
			db, _ := sqlite.Open(context.Background(), p)
			db.Exec("CREATE TABLE x (y)")
			db.Close()
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRestoreBed(t)
			make(e.dbPath)
			if err := e.restorer("restore\n").run(context.Background()); err != nil {
				t.Fatalf("restore: %v\n%s", err, e.out)
			}
		})
	}
}
