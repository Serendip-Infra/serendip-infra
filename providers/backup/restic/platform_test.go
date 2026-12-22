package restic

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const install1 = "0123456789abcdef0123456789abcdef"

// The store's own install ID isn't a UUID, unlike every resource's.
func TestInstallRE_TakesTheStoresID(t *testing.T) {
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	got, err := sqlite.InstanceID(context.Background(), db)
	if err != nil || !installRE.MatchString(got) {
		t.Errorf("%q isn't taken as an install's ID, %v", got, err)
	}
}

var platformRun = reconcile.PlatformRun{ID: point1, Install: install1, Limit: 10 * time.Minute, Services: []reconcile.PlatformService{
	{Part: resource.PartSecrets, Volumes: []reconcile.StateVolume{{Name: "data", Partition: "sec", Claim: "sec-0"}}},
	{Part: resource.PartIdentity, Volumes: []reconcile.StateVolume{{Name: "db", Partition: "idp", Claim: "idp-db"}, {Name: "keys", Partition: "idp", Claim: "idp-keys"}}},
}}

const (
	hostAt    = "/apis/batch/v1/namespaces/serendip-backups/jobs/platform-host-" + point1
	secretsAt = "/apis/batch/v1/namespaces/sec/jobs/platform-secrets-" + point1
	identAt   = "/apis/batch/v1/namespaces/idp/jobs/platform-identity-" + point1
)

// partPod is a part's pod with a container in the given state.
func (f *fakeCluster) partPod(ns string, part resource.PlatformPart, state string) {
	name := platformName(part, point1)
	f.objects["/api/v1/namespaces/"+ns+"/pods/"+name] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: name, Namespace: ns,
		Labels: map[string]string{platformLabel: point1, partLabel: string(part), volumeLabel: install1}},
		Status: json.RawMessage(`{"containerStatuses":[` + state + `]}`)}
}

const (
	waiting = `{"ready":true,"state":{"running":{}}}`
	working = `{"ready":false,"state":{"running":{}}}`
)

func TestPreparePlatform(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	prepare := func() {
		t.Helper()
		if err := p.PreparePlatform(ctx, testTo, platformRun); err != nil {
			t.Fatal(err)
		}
	}
	prepare()
	prepare()
	if f.objects[hostAt].Kind == "" || f.objects[secretsAt].Kind != "" {
		t.Fatal("the host part's Job must be the first, and alone until the vault is open")
	}
	// The service runs on one node, and its volume is mounted there.
	f.objects["/api/v1/namespaces/idp/pods/idp-0"] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "idp-0"},
		Spec: json.RawMessage(`{"nodeName":"n2","volumes":[{"persistentVolumeClaim":{"claimName":"idp-db"}}]}`), Status: json.RawMessage(`{"phase":"Running"}`)}
	f.partPod("serendip-backups", resource.PartHost, waiting)
	prepare()
	prepare()
	host, sec, idp := string(f.objects[hostAt].Spec), string(f.objects[secretsAt].Spec), string(f.objects[identAt].Spec)
	if sec == "" || idp == "" {
		t.Fatal("the services' Jobs didn't start")
	}
	for name, job := range map[string]string{"host": host, "secrets": sec, "identity": idp} {
		for _, want := range []string{`"activeDeadlineSeconds":600`, `"backoffLimit":0`, `"automountServiceAccountToken":false`, `"medium":"Memory"`, `"value":"rp-` + point1 + `"`, `"value":"part-` + name + `"`} {
			if !strings.Contains(job, want) {
				t.Errorf("the %s Job lacks %s", name, want)
			}
		}
		if strings.Contains(job, testKey) || strings.Contains(job, testSecret) {
			t.Errorf("the %s Job holds a credential", name)
		}
		if strings.Contains(job, "restic init") != (name == "host") {
			t.Errorf("the %s Job: only the host part's may make the repository", name)
		}
	}
	if !strings.Contains(host, `"runAsNonRoot":true`) || strings.Contains(host, "persistentVolumeClaim") {
		t.Error("the host part's Job may not be root, and mounts no claim")
	}
	if !strings.Contains(idp, `"values":["n2"]`) || strings.Count(idp, `"claimName":`) != 2 || strings.Count(idp, `"mountPath":"/state/`) != 2 || strings.Contains(idp, `"readOnly":false`) {
		t.Errorf("the identity Job must be on the service's node with both claims read-only: %s", idp)
	}
	var access map[string][]byte
	if err := json.Unmarshal(f.objects["/api/v1/namespaces/sec/secrets/platform-secrets-"+point1].Data, &access); err != nil {
		t.Fatal(err)
	}
	if got := string(access["RESTIC_REPOSITORY"]); got != "s3:https://s3.example:9000/b/site/a/platform/"+install1 {
		t.Errorf("repository = %s", got)
	}
	if n := len(slices.DeleteFunc(slices.Clone(f.writes), func(k string) bool { return k != "Job" })); n != 3 {
		t.Errorf("%d Jobs were started", n)
	}
}

func TestPreparePlatform_Refuses(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	// Another backup of the install is being deleted, which locks the vault.
	if done, err := p.ForgetPlatform(ctx, testTo, install1, vol1); done || err != nil {
		t.Fatal(done, err)
	}
	if err := p.PreparePlatform(ctx, testTo, platformRun); !errors.Is(err, reconcile.ErrVolumeBusy) {
		t.Errorf("beside a delete: %v", err)
	}
	if _, ok := f.objects[hostAt]; ok {
		t.Error("it started beside a delete")
	}
	if err := p.PreparePlatform(ctx, testTo, reconcile.PlatformRun{ID: point1}); err == nil {
		t.Error("it took a run without an install")
	}
	noLimit := platformRun
	noLimit.Limit = 0
	if err := p.PreparePlatform(ctx, testTo, noLimit); err == nil {
		t.Error("it took a run without a limit")
	}
	for name, volumes := range map[string][]reconcile.StateVolume{
		"none":           nil,
		"two namespaces": {{Name: "a", Partition: "x"}, {Name: "b", Partition: "y"}},
		"a path":         {{Name: "../a", Partition: "x"}},
	} {
		if _, err := placeOf(reconcile.PlatformService{Volumes: volumes}); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestObservePlatformPart(t *testing.T) {
	ended := func(code int, reason, message string) string {
		return fmt.Sprintf(`{"state":{"terminated":{"exitCode":%d,"reason":%q,"message":%q}}}`, code, reason, message)
	}
	summary := "step=backup\n" + `{"message_type":"summary","snapshot_id":"abc","total_bytes_processed":42,"total_files_processed":3}`
	for name, c := range map[string]struct {
		pod    string
		ready  bool
		done   bool
		reason string
		says   string
	}{
		"waits":                    {pod: waiting, ready: true},
		"opens or uploads":         {pod: working},
		"uploaded":                 {pod: ended(0, "Completed", summary), done: true},
		"names no snapshot":        {pod: ended(0, "Completed", "step=backup\n"), done: true, reason: reconcile.ReasonBackupFailed},
		"vault error":              {pod: ended(1, "Error", "step=open\n"), done: true, reason: reconcile.ReasonUnreachable},
		"vault never answers":      {pod: ended(143, "Error", "step=open\n"), done: true, reason: reconcile.ReasonUnreachable},
		"can't make it":            {pod: ended(1, "Error", "step=init\n"), done: true, reason: reconcile.ReasonUnreachable},
		"no repository for a part": {pod: ended(10, "Error", "step=open\n"), done: true, reason: reconcile.ReasonUnreachable},
		"locked":                   {pod: ended(11, "Error", "step=backup\n"), done: true, reason: reconcile.ReasonBackupFailed, says: "exit code 11"},
		"another key":              {pod: ended(12, "Error", "step=open\n"), done: true, reason: reconcile.ReasonWrongKey, says: "of this install"},
		"nothing copied":           {pod: ended(90, "Error", "step=wait\n"), done: true, reason: reconcile.ReasonBackupFailed, says: "no copy"},
		"a file can't be read":     {pod: ended(3, "Error", "step=backup\n"), done: true, reason: reconcile.ReasonFilesUnreadable},
		"upload fails":             {pod: ended(1, "Error", "step=backup\n"), done: true, reason: reconcile.ReasonBackupFailed},
		"killed while waiting":     {pod: ended(143, "Error", "step=wait\n"), done: true, reason: reconcile.ReasonBackupFailed, says: "stopped before"},
		"killed while uploading":   {pod: ended(137, "Error", "step=backup\n"), done: true, reason: reconcile.ReasonBackupFailed, says: "stopped before"},
		"out of memory":            {pod: ended(137, "OOMKilled", "step=backup\n"), done: true, reason: reconcile.ReasonOutOfMemory},
	} {
		t.Run(name, func(t *testing.T) {
			f, p := newCluster(t)
			f.objects[secretsAt] = kubernetes.Object{Kind: "Job"}
			f.partPod("sec", resource.PartSecrets, c.pod)
			f.partPod("idp", resource.PartIdentity, waiting) // isn't taken for it
			o, err := p.ObservePlatformPart(context.Background(), platformRun, resource.PartSecrets)
			if err != nil || !o.Found || o.Ready != c.ready || o.Done != c.done || o.Reason != c.reason || !strings.Contains(o.Message, c.says) {
				t.Errorf("got %+v, %v", o, err)
			}
		})
	}
	_, p := newCluster(t)
	if o, err := p.ObservePlatformPart(context.Background(), platformRun, resource.PartSecrets); err != nil || o.Found {
		t.Errorf("without a Job: %+v, %v", o, err)
	}
	if _, err := p.ObservePlatformPart(context.Background(), platformRun, "other"); err == nil {
		t.Error("a part that isn't in the run was observed")
	}
}

func TestReadSums(t *testing.T) {
	sum := strings.Repeat("a", 64)
	got, err := readSums(sum + "  ./data/a b\n" + sum + "  ./x\n")
	if err != nil || !maps.Equal(got, reconcile.PlatformFiles{"data/a b": sum, "x": sum}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "sha256sum: ./x: I/O error\n", sum + "  ./a\nb\n", sum[1:] + "  ./a\n"} {
		if got, err := readSums(bad); err == nil {
			t.Errorf("%q = %v", bad, got)
		}
	}
}

func TestSendPlatformHost_Refuses(t *testing.T) {
	_, p := newCluster(t)
	sum := strings.Repeat("a", 64)
	whole := reconcile.PlatformAbout{Parts: map[resource.PlatformPart]string{resource.PartSecrets: sum, resource.PartIdentity: sum}}
	file := reconcile.PlatformFile{Name: "store.db", SHA256: sum, Open: func() (io.ReadCloser, error) { return nil, errors.New("opened") }}
	path := file
	path.Name = "../store.db"
	long := whole
	long.Counts = map[string]int{strings.Repeat("x", maxAbout): 1}
	for name, c := range map[string]struct {
		about reconcile.PlatformAbout
		files []reconcile.PlatformFile
		says  string
	}{
		"a part isn't in the vault": {reconcile.PlatformAbout{Parts: map[resource.PlatformPart]string{resource.PartSecrets: sum}}, []reconcile.PlatformFile{file}, "isn't whole"},
		"no files":                  {whole, nil, "no files"},
		"a path":                    {whole, []reconcile.PlatformFile{path}, "can't be sent"},
		"too much about it":         {long, []reconcile.PlatformFile{file}, "too long"},
		"unreadable":                {whole, []reconcile.PlatformFile{file}, "opened"},
	} {
		if err := p.SendPlatformHost(context.Background(), platformRun, c.about, c.files); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReadPlatform(t *testing.T) {
	id := func(c string) string { return strings.Repeat(c, 64) }
	at := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	about := func(at time.Time, secrets, identity string) string {
		tag, err := platformTag(reconcile.PlatformAbout{CopiedAt: at, Parts: map[resource.PlatformPart]string{resource.PartSecrets: secrets, resource.PartIdentity: identity}})
		if err != nil || strings.Contains(tag, ",") {
			t.Fatal(tag, err)
		}
		return tag
	}
	snap := func(id string, tags ...string) string {
		return fmt.Sprintf(`{"id":%q,"tags":["%s"]}`, id, strings.Join(tags, `","`))
	}
	rp := func(id string) string { return "rp-" + id }
	const cut, newer, alien, damaged = vol1, vol2, "01a28f79-0000-7000-8000-000000000002", "01a28f79-0000-7000-8000-000000000003"
	list := "[" + strings.Join([]string{
		snap(id("1"), rp(point1), "part-secrets"), snap(id("2"), rp(point1), "part-identity"), snap(id("3"), rp(point1), "part-host", about(at, id("1"), id("2"))),
		// Cut short before the host part.
		snap(id("4"), rp(cut), "part-secrets"), snap(id("5"), rp(cut), "part-identity"),
		snap(id("6"), rp(newer), "part-secrets"), snap(id("7"), rp(newer), "part-identity"), snap(id("8"), rp(newer), "part-host", about(at.Add(time.Hour), id("6"), id("7"))),
		// Its parts are another backup's, or the wrong way round.
		snap(id("9"), rp(alien), "part-host", about(at, id("1"), id("2"))),
		snap(id("a"), rp(damaged), "part-host", "about-!!"),
		snap(id("b"), "by-hand"),
	}, ",") + "]"
	found, err := readPlatform([]byte(list))
	if err != nil || len(found) != 2 || found[0].ID != newer || found[1].ID != point1 || found[1].Host != id("3") || !found[1].About.CopiedAt.Equal(at) {
		t.Errorf("got %+v, %v", found, err)
	}
	if _, err := readPlatform([]byte("[")); err == nil {
		t.Error("half a list was read")
	}
	if found, err := readPlatform([]byte("[]")); err != nil || len(found) != 0 {
		t.Errorf("an empty list = %v, %v", found, err)
	}
}

func TestHostPaths(t *testing.T) {
	got, err := hostPaths("/private\n/private/state\n/private/state/kit.json\n/scratch\n/scratch/state\n/scratch/state/store.db\n")
	if err != nil || !slices.Equal(got, []string{"/private/state/kit.json", "/scratch/state/store.db"}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "/scratch/state/a/b\n", "/scratch/state/..\n", "/private/state/C:x\n"} {
		if got, err := hostPaths(bad); err == nil {
			t.Errorf("%q = %v", bad, got)
		}
	}
}

// The host part goes first, so what's left of a delete that was cut short
// is never listed.
func TestForgetPlatform(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	at := "/apis/batch/v1/namespaces/serendip-backups/jobs/forget-" + point1
	if done, err := p.ForgetPlatform(ctx, testTo, install1, point1); err != nil || done {
		t.Fatal(done, err)
	}
	job := string(f.objects[at].Spec)
	i, j := strings.Index(job, `,part-host`), strings.LastIndex(job, "restic forget")
	if i < 0 || j < i {
		t.Error("the host part isn't deleted first")
	}
	f.end(at, "Complete", 0)
	if done, err := p.ForgetPlatform(ctx, testTo, install1, point1); err != nil || !done {
		t.Errorf("done %v, %v", done, err)
	}
	if _, err := p.ForgetPlatform(ctx, testTo, install1, ""); err == nil {
		t.Error("it took no ID")
	}
	if _, err := p.RemovePlatform(ctx, ""); err == nil {
		t.Error("a removal took no ID")
	}
}

func TestVaultMark(t *testing.T) {
	s3 := &fakeS3{objects: map[string]string{}}
	srv := httptest.NewTLSServer(s3)
	defer srv.Close()
	p, a, ctx := testProvider(), access(srv.URL), context.Background()
	a.CACertificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	s3.refuse = func(r *http.Request) (int, string) {
		if _, ok := s3.objects[r.URL.Path]; !ok && r.Method == http.MethodGet {
			return http.StatusNotFound, "NoSuchKey"
		}
		return 0, ""
	}
	if got, err := p.ReadVaultMark(ctx, a); err != nil || got != "" {
		t.Fatalf("without a mark: %q, %v", got, err)
	}
	if err := p.WriteVaultMark(ctx, a, install1); err != nil {
		t.Fatal(err)
	}
	if got, err := p.ReadVaultMark(ctx, a); err != nil || got != install1 {
		t.Errorf("mark = %q, %v", got, err)
	}
	if _, ok := s3.objects["/backups/home/platform/owner.json"]; !ok {
		t.Errorf("it's in another place: %v", s3.objects)
	}
	// Damaged isn't missing: it would be written over.
	s3.objects["/backups/home/platform/owner.json"] = `{"install":""}`
	_, err := p.ReadVaultMark(ctx, a)
	wantReason(t, err, reconcile.ReasonUnexpectedAnswer)
	s3.refuse = func(*http.Request) (int, string) { return http.StatusForbidden, "AccessDenied" }
	_, err = p.ReadVaultMark(ctx, a)
	wantReason(t, err, reconcile.ReasonBadCredentials)
	if err := p.WriteVaultMark(ctx, a, "me"); err == nil {
		t.Error("it wrote a mark that isn't an install's ID")
	}
}
