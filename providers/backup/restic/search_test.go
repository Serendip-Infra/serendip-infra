package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	vol1   = "01a28f77-b97a-70d7-8799-40de4effed38"
	vol2   = "01a28f78-b97a-70d7-8799-40de4effed38"
	point1 = "01a28f79-0000-7000-8000-000000000001"
)

// loggingCluster also answers a pod's log.
type loggingCluster struct {
	*fakeCluster
	log string
}

func (l loggingCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/log") {
		io.WriteString(w, l.log)
		return
	}
	l.fakeCluster.ServeHTTP(w, r)
}

// snapshotLine is a list as restic 0.20.0 answers it: one backup of ours,
// and one somebody made by hand.
func snapshotLine(t *testing.T, about resource.BackupAbout) string {
	t.Helper()
	tag, err := aboutTag(about)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tag, ",") {
		t.Fatalf("the tool splits %q", tag)
	}
	return fmt.Sprintf(`[{"time":"2026-12-20T03:01:38.87Z","paths":["/data"],"hostname":"serendip","tags":["rp-%s","%s"],"summary":{"backup_end":"2026-12-20T03:01:39.5Z","total_files_processed":3,"total_bytes_processed":42},"id":"abc"},`+
		`{"time":"2026-12-20T04:00:00Z","tags":["by-hand"],"id":"def"}]`, point1, tag)
}

func TestReadFound(t *testing.T) {
	about := resource.BackupAbout{Name: "web-data-1", Consistency: resource.BackupStop, ComponentID: "c1",
		BackupSource: resource.BackupSource{Project: "My shop, Ltd", Component: "web", Volume: "data", VolumeSizeBytes: 5}}
	line := snapshotLine(t, about)
	for _, tc := range []struct {
		name, log, reason string
		backups, unread   int
	}{
		{"good", "begin\nvolume " + vol1 + " 0\n" + line + "\n\nend\n", "", 1, 0},
		{"nothing in the vault", "begin\nend\n", "", 0, 0},
		{"all deleted, or never finished", "begin\nvolume " + vol1 + " 0\n[]\n\nvolume " + vol2 + " 10\nend\n", "", 0, 0},
		{"one with another key", "begin\nvolume " + vol1 + " 0\n" + line + "\nvolume " + vol2 + " 12\nend\n", "", 1, 1},
		{"one damaged", "begin\nvolume " + vol1 + " 1\nvolume " + vol2 + " 0\n" + line + "\nend\n", "", 1, 1},
		{"one list can't be read", "begin\nvolume " + vol1 + " 0\n[{\"id\":5}]\nvolume " + vol2 + " 0\n" + line + "\nend\n", "", 1, 1},
		{"the wrong key", "begin\nvolume " + vol1 + " 12\nvolume " + vol2 + " 12\nend\n", reconcile.ReasonWrongKey, 0, 0},
		{"its start is gone", "volume " + vol1 + " 0\n" + line + "\nend\n", reconcile.ReasonSearchFailed, 0, 0},
		{"its end is missing", "begin\nvolume " + vol1 + " 0\n" + line[:80], reconcile.ReasonSearchFailed, 0, 0},
		{"no output", "", reconcile.ReasonSearchFailed, 0, 0},
	} {
		var obs reconcile.SearchObservation
		if err := readFound(strings.NewReader(tc.log), &obs); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if obs.Reason != tc.reason || len(obs.Backups) != tc.backups || len(obs.Unread) != tc.unread {
			t.Errorf("%s: %+v", tc.name, obs)
			continue
		}
		if tc.backups == 1 {
			b := obs.Backups[0]
			if b.ID != point1 || b.Volume == "" || b.Snapshot != "abc" || b.Files != 3 || b.SizeBytes != 42 || b.About != about || !b.EndedAt.After(b.StartedAt) {
				t.Errorf("%s: backup = %+v", tc.name, b)
			}
		}
	}
}

// A tag that isn't one of ours, or holds control characters, is ignored.
func TestAboutOf_Untrusted(t *testing.T) {
	bad, err := aboutTag(resource.BackupAbout{Name: "a\x1b[2J"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tags := range [][]string{nil, {"rp-../../x"}, {"rp-"}, {"about-!!"}, {bad}, {"about-" + strings.Repeat("A", maxAbout+1)}} {
		if id, about := aboutOf(tags); id != "" || about != (resource.BackupAbout{}) {
			t.Errorf("%.40q: %q %+v", tags, id, about)
		}
	}
}

func TestStartSearch(t *testing.T) {
	// The store lists two volumes over two pages, and a folder that isn't a
	// volume's.
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || q.Get("prefix") != "home/volumes/" || q.Get("delimiter") != "/" {
			t.Errorf("asked %s %s", r.Method, r.URL)
		}
		if q.Get("continuation-token") == "" {
			fmt.Fprintf(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>n/2+</NextContinuationToken><CommonPrefixes><Prefix>home/volumes/%s/</Prefix></CommonPrefixes><CommonPrefixes><Prefix>home/volumes/$(reboot)/</Prefix></CommonPrefixes></ListBucketResult>`, vol2)
			return
		}
		fmt.Fprintf(w, `<ListBucketResult><IsTruncated>false</IsTruncated><CommonPrefixes><Prefix>home/volumes/%s/</Prefix></CommonPrefixes></ListBucketResult>`, vol1)
	}))
	defer s3.Close()
	f, on := newCluster(t)
	p := testProvider().WithCluster(on.cluster)
	a := access(s3.URL)
	a.EncryptionKey = testKey
	ctx := context.Background()
	for range 2 { // asked again after a crash: still one Job
		if skipped, err := p.StartSearch(ctx, a, "s1", nil); err != nil || skipped != 0 {
			t.Fatal(skipped, err)
		}
	}
	job, ok := f.objects["/apis/batch/v1/namespaces/serendip-backups/jobs/search-s1"]
	if !ok || strings.Count(strings.Join(f.writes, " "), "Job") != 1 {
		t.Fatalf("writes = %v", f.writes)
	}
	spec := string(job.Spec)
	if !strings.Contains(spec, `"value":"`+vol1+" "+vol2+`"`) || strings.Contains(spec, "reboot") {
		t.Errorf("volumes: %s", spec)
	}
	for _, secret := range []string{testKey, testSecret, testAccess} {
		if strings.Contains(spec, secret) {
			t.Error("the Job holds a credential")
		}
	}
	var data map[string][]byte
	if err := json.Unmarshal(f.objects["/api/v1/namespaces/serendip-backups/secrets/search-s1"].Data, &data); err != nil || !strings.HasSuffix(string(data["RESTIC_REPOSITORY"]), "/backups/home/volumes/") {
		t.Errorf("repository = %s (%v)", data["RESTIC_REPOSITORY"], err)
	}
	if strings.Contains(searchScript, "unlock") || !strings.Contains(searchScript, "--no-lock") {
		t.Error("a search must not write to the vault: another install may be using it")
	}
	if _, err := p.StartSearch(ctx, a, "s2", []string{"; reboot"}); err == nil {
		t.Error("a volume that isn't an ID reached the Job")
	}
	s3.Close()
	_, err := p.StartSearch(ctx, a, "s3", nil)
	if _, ok := errors.AsType[*reconcile.VaultError](err); !ok {
		t.Errorf("a store that's gone: %v", err)
	}
}

func TestObserveSearch(t *testing.T) {
	f := &fakeCluster{objects: map[string]kubernetes.Object{}}
	p := clusterOf(t, loggingCluster{f, "begin\nvolume " + vol1 + " 0\n" + snapshotLine(t, resource.BackupAbout{}) + "\nend\n"})
	ctx := context.Background()
	if obs, err := p.ObserveSearch(ctx, "s1"); err != nil || obs.Found {
		t.Fatalf("no Job: %+v %v", obs, err)
	}
	const jobPath = "/apis/batch/v1/namespaces/serendip-backups/jobs/search-s1"
	meta := kubernetes.ObjectMeta{Name: "search-s1", Namespace: forgetNamespace, Labels: map[string]string{searchLabel: "s1"}}
	f.objects[jobPath] = kubernetes.Object{Kind: "Job", Metadata: meta}
	pod := func(state string) {
		m := meta
		m.Name = "search-s1-x"
		f.objects["/api/v1/namespaces/serendip-backups/pods/search-s1-x"] = kubernetes.Object{Kind: "Pod", Metadata: m,
			Status: json.RawMessage(`{"containerStatuses":[{"state":` + state + `}]}`)}
	}
	pod(`{"running":{}}`)
	if obs, err := p.ObserveSearch(ctx, "s1"); err != nil || !obs.Begun || obs.Done {
		t.Errorf("running: %+v %v", obs, err)
	}
	pod(`{"terminated":{"exitCode":1}}`)
	if obs, err := p.ObserveSearch(ctx, "s1"); err != nil || obs.Reason != reconcile.ReasonUnreachable {
		t.Errorf("failed: %+v %v", obs, err)
	}
	pod(`{"terminated":{"exitCode":0}}`)
	if obs, err := p.ObserveSearch(ctx, "s1"); err != nil || !obs.Done || obs.Reason != "" || len(obs.Backups) != 1 {
		t.Errorf("done: %+v %v", obs, err)
	}
	if _, err := p.RemoveSearch(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, left := f.objects[jobPath]; left {
		t.Error("the Job is left")
	}
}

// A backup that missed files mustn't be found later as a good one.
func TestScript_DropsAnIncompleteBackup(t *testing.T) {
	partial := terminated{ExitCode: 3, Message: "step=backup\n\nleft=yes\n"}
	if o := outcome(partial); o.Reason != reconcile.ReasonFilesUnreadable || !strings.Contains(o.Message, "couldn't be deleted") {
		t.Errorf("a partial backup left in the vault: %+v", o)
	}
	i, j := strings.Index(script, `= 3 ]`), strings.Index(script, "restic forget")
	if i < 0 || j < i || !strings.Contains(script[j:], "fi\n") {
		t.Error("exit code 3 doesn't delete what was saved")
	}
}
