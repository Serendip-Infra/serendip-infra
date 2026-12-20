package restic

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// fakeCluster keeps objects by path, as an API server would.
type fakeCluster struct {
	objects map[string]kubernetes.Object
	writes  []string
	deletes []string
}

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch r.Method {
	case http.MethodPost, http.MethodPatch:
		var o kubernetes.Object
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &o); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			path += "/" + o.Metadata.Name
		}
		f.writes = append(f.writes, o.Kind)
		f.objects[path] = o
		json.NewEncoder(w).Encode(o)
	case http.MethodDelete:
		f.deletes = append(f.deletes, path+"?"+r.URL.RawQuery)
		delete(f.objects, path)
		io.WriteString(w, "{}")
	default:
		if o, ok := f.objects[path]; ok {
			json.NewEncoder(w).Encode(o)
			return
		}
		if !r.URL.Query().Has("labelSelector") {
			if !strings.HasSuffix(path, "/pods") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			items := []kubernetes.Object{}
			for p, o := range f.objects {
				if strings.HasPrefix(p, path+"/") {
					items = append(items, o)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		matches := func(o kubernetes.Object) bool {
			for want := range strings.SplitSeq(r.URL.Query().Get("labelSelector"), ",") {
				if key, value, _ := strings.Cut(want, "="); o.Metadata.Labels[key] != value {
					return false
				}
			}
			return true
		}
		kind := path[strings.LastIndex(path, "/")+1:]
		items := []kubernetes.Object{}
		for p, o := range f.objects {
			if strings.Contains(p, "/"+kind+"/") && matches(o) {
				items = append(items, o)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}

func newCluster(t *testing.T) (*fakeCluster, *Provider) {
	t.Helper()
	f := &fakeCluster{objects: map[string]kubernetes.Object{}}
	return f, clusterOf(t, f)
}

// clusterOf is a Provider on the API server h.
func clusterOf(t *testing.T, h http.Handler) *Provider {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	c, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: ca, BearerToken: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return (&Provider{}).WithCluster(c)
}

const testKey = "test-encryption-key-value"

var (
	testRun = reconcile.BackupRun{ID: "r1", VolumeID: "v1", Place: "dp-shop", Claim: "vol-v1-0", Limit: 30 * time.Minute}
	testTo  = reconcile.BackupAccess{Endpoint: "https://s3.example:9000/", Bucket: "b", Prefix: "site/a", AccessKey: testAccess, SecretKey: testSecret, EncryptionKey: testKey}
)

const (
	jobAt    = "/apis/batch/v1/namespaces/dp-shop/jobs/backup-r1"
	secretAt = "/api/v1/namespaces/dp-shop/secrets/backup-r1"
	podAt    = "/api/v1/namespaces/dp-shop/pods/backup-r1-x"
)

func TestStartBackup(t *testing.T) {
	f, p := newCluster(t)
	if err := p.StartBackup(context.Background(), testTo, testRun); err != nil {
		t.Fatal(err)
	}
	job := string(f.objects[jobAt].Spec)
	for _, secret := range []string{testAccess, testSecret, testKey} {
		if strings.Contains(job, secret) {
			t.Error("the Job holds a credential; only its Secret may")
		}
	}
	for _, want := range []string{`"backoffLimit":0`, `"activeDeadlineSeconds":1800`, `"automountServiceAccountToken":false`,
		`"add":["DAC_READ_SEARCH"]`, `"drop":["ALL"]`, `"readOnlyRootFilesystem":true`, `{"claimName":"vol-v1-0","readOnly":true}`} {
		if !strings.Contains(job, want) {
			t.Errorf("the Job lacks %s", want)
		}
	}
	var values map[string][]byte
	if err := json.Unmarshal(f.objects[secretAt].Data, &values); err != nil {
		t.Fatal(err)
	}
	if got := string(values["RESTIC_REPOSITORY"]); got != "s3:https://s3.example:9000/b/site/a/volumes/v1" {
		t.Errorf("repository = %s", got)
	}
	if string(values["RESTIC_PASSWORD"]) != testKey || string(values["AWS_DEFAULT_REGION"]) != defaultRegion {
		t.Error("the Secret lacks the key or the region")
	}
	// The credentials are there before the pod that needs them, and a
	// second start, after a crash, makes no second run.
	if err := p.StartBackup(context.Background(), testTo, testRun); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.writes, ","); got != "Secret,Job" {
		t.Errorf("writes = %s", got)
	}
}

// One node at a time may mount a volume, so a backup of a running app goes
// to the app's node. A stopped app has none, and its finished pods don't
// count.
func TestStartBackup_GoesWhereTheAppRuns(t *testing.T) {
	pod := func(node, claim, phase string) kubernetes.Object {
		return kubernetes.Object{Spec: json.RawMessage(`{"nodeName":"` + node + `","volumes":[{"name":"t","emptyDir":{}},{"name":"d","persistentVolumeClaim":{"claimName":"` + claim + `"}}]}`),
			Status: json.RawMessage(`{"phase":"` + phase + `"}`)}
	}
	for name, tc := range map[string]struct {
		pods []kubernetes.Object
		want string
	}{
		"running":      {[]kubernetes.Object{pod("n9", "other", "Running"), pod("n2", "vol-v1-0", "Running")}, "n2"},
		"stopped":      {nil, ""},
		"finished pod": {[]kubernetes.Object{pod("n2", "vol-v1-0", "Succeeded")}, ""},
		"not placed":   {[]kubernetes.Object{pod("", "vol-v1-0", "Pending")}, ""},
	} {
		f, p := newCluster(t)
		for i, o := range tc.pods {
			f.objects["/api/v1/namespaces/dp-shop/pods/p"+string(rune('a'+i))] = o
		}
		if err := p.StartBackup(context.Background(), testTo, testRun); err != nil {
			t.Fatal(err)
		}
		job := string(f.objects[jobAt].Spec)
		if got := strings.Contains(job, `"affinity"`); got != (tc.want != "") || !strings.Contains(job, tc.want) {
			t.Errorf("%s: want node %q in %s", name, tc.want, job)
		}
	}
}

func TestStartBackupWithCA(t *testing.T) {
	f, p := newCluster(t)
	to := testTo
	to.CACertificate = "PEM"
	if err := p.StartBackup(context.Background(), to, testRun); err != nil {
		t.Fatal(err)
	}
	if job := string(f.objects[jobAt].Spec); !strings.Contains(job, `"RESTIC_CACERT"`) || !strings.Contains(job, `"secretName":"backup-r1"`) {
		t.Error("the Job doesn't use the vault's certificate")
	}
}

func TestObserveBackup(t *testing.T) {
	const summary = `{"message_type":"summary","total_files_processed":2,"total_bytes_processed":13,"data_added_packed":1133,"snapshot_id":"34d1"}`
	for name, tc := range map[string]struct {
		pod, job string // their status; "" for no pod
		want     reconcile.BackupObservation
		says     string
	}{
		"starting": {pod: `{}`, want: reconcile.BackupObservation{Found: true}},
		"running":  {pod: `{"containerStatuses":[{"state":{"running":{}}}]}`, want: reconcile.BackupObservation{Found: true, Begun: true}},
		"good": {pod: exit(0, "", "step=open\nstep=backup\n"+summary+"\n"),
			want: reconcile.BackupObservation{Found: true, Done: true, Snapshot: "34d1", SizeBytes: 13, Files: 2, AddedBytes: 1133}},
		"good, but names nothing": {pod: exit(0, "", "step=backup\n"), want: failure(reconcile.ReasonBackupFailed)},
		"unread files": {pod: exit(3, "", "step=backup\n"+summary+"\n"+`"item":"/data/private"`+"\n"+`"item":"/data/a\nb"`+"\n"+`"item":"/data/cut`),
			want: failure(reconcile.ReasonFilesUnreadable), says: ": /private, /a?b"},
		"wrong key":       {pod: exit(12, "", "step=open\n"), want: failure(reconcile.ReasonWrongKey)},
		"can't open":      {pod: exit(143, "", "step=open\n"), want: failure(reconcile.ReasonUnreachable)},
		"failed halfway":  {pod: exit(1, "", "step=backup\n\n"), want: failure(reconcile.ReasonBackupFailed)},
		"out of memory":   {pod: exit(137, "OOMKilled", "step=backup\n"), want: failure(reconcile.ReasonOutOfMemory)},
		"past its limit":  {job: `{"conditions":[{"type":"Failed","status":"True","reason":"DeadlineExceeded"}]}`, want: failure(reconcile.ReasonBackupTimedOut)},
		"pod gone":        {job: `{"conditions":[{"type":"Failed","status":"True","reason":"BackoffLimitExceeded"}]}`, want: failure(reconcile.ReasonBackupLost)},
		"ended, pod gone": {job: `{"conditions":[{"type":"Complete","status":"True"}]}`, want: failure(reconcile.ReasonBackupLost)},
	} {
		t.Run(name, func(t *testing.T) {
			f, p := newCluster(t)
			f.objects[jobAt] = kubernetes.Object{Status: json.RawMessage(tc.job)}
			if tc.pod != "" {
				f.objects[podAt] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Labels: map[string]string{runLabel: "r1"}}, Status: json.RawMessage(tc.pod)}
			}
			got, err := p.ObserveBackup(context.Background(), testRun)
			if err != nil {
				t.Fatal(err)
			}
			if (got.Reason == "") != (got.Message == "") || !strings.HasSuffix(got.Message, tc.says) {
				t.Errorf("message = %q", got.Message)
			}
			got.Message = ""
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("no run", func(t *testing.T) {
		_, p := newCluster(t)
		if got, err := p.ObserveBackup(context.Background(), testRun); err != nil || got.Found {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func failure(reason string) reconcile.BackupObservation {
	return reconcile.BackupObservation{Found: true, Done: true, Reason: reason}
}

func exit(code int, reason, message string) string {
	b, _ := json.Marshal(map[string]any{"containerStatuses": []any{map[string]any{"state": map[string]any{
		"terminated": terminated{ExitCode: code, Reason: reason, Message: message}}}}})
	return string(b)
}

func TestRemoveBackup(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	if err := p.StartBackup(ctx, testTo, testRun); err != nil {
		t.Fatal(err)
	}
	other := testRun
	other.ID, other.VolumeID = "r2", "v2"
	if err := p.StartBackup(ctx, testTo, other); err != nil {
		t.Fatal(err)
	}
	f.objects[podAt] = kubernetes.Object{Metadata: kubernetes.ObjectMeta{Labels: map[string]string{runLabel: "r1"}}}
	if gone, err := p.RemoveBackup(ctx, "r1"); err != nil || gone {
		t.Fatalf("first pass: gone %v, %v", gone, err)
	}
	if !strings.Contains(strings.Join(f.deletes, " "), "jobs/backup-r1?propagationPolicy=Background") {
		t.Errorf("deletes = %v: the Job's pod would be orphaned", f.deletes)
	}
	// Its pod may still read the volume.
	if gone, err := p.RemoveBackup(ctx, "r1"); err != nil || gone {
		t.Fatalf("with a pod left: gone %v, %v", gone, err)
	}
	delete(f.objects, podAt)
	if gone, err := p.RemoveBackup(ctx, "r1"); err != nil || !gone {
		t.Fatalf("with nothing left: gone %v, %v", gone, err)
	}
	if _, ok := f.objects["/apis/batch/v1/namespaces/dp-shop/jobs/backup-r2"]; !ok {
		t.Error("another backup's run was removed")
	}
}

// Only an answer that asking again won't change is final.
func TestRefused(t *testing.T) {
	for code, want := range map[int]bool{400: true, 403: true, 404: true, 422: true, 408: false, 409: false, 429: false, 500: false, 503: false} {
		if got := errors.Is(refused(&kubernetes.StatusError{Code: code}), reconcile.ErrBackupRefused); got != want {
			t.Errorf("%d is final: %v, want %v", code, got, want)
		}
	}
}
