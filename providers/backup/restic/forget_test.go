package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	forgetAt       = "/apis/batch/v1/namespaces/serendip-backups/jobs/forget-r1"
	forgetSecretAt = "/api/v1/namespaces/serendip-backups/secrets/forget-r1"
)

// end makes the Job at path end, with a Condition of this type, ago.
func (f *fakeCluster) end(path, condition string, ago time.Duration) {
	o := f.objects[path]
	o.Status = json.RawMessage(fmt.Sprintf(`{"conditions":[{"type":%q,"status":"True","lastTransitionTime":%q}]}`, condition, time.Now().Add(-ago).UTC().Format(time.RFC3339)))
	f.objects[path] = o
}

func TestForgetBackup(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	forget := func(want bool) {
		t.Helper()
		if done, err := p.ForgetBackup(ctx, testTo, "v1", "r1"); err != nil || done != want {
			t.Fatalf("done %v, %v; want %v", done, err, want)
		}
	}
	// A backup of the volume is running, so its lock mustn't be removed.
	other := testRun
	other.ID = "r2"
	if err := p.StartBackup(ctx, testTo, other); err != nil {
		t.Fatal(err)
	}
	forget(false)
	if _, ok := f.objects[forgetAt]; ok {
		t.Fatal("it started beside a running backup")
	}
	f.end("/apis/batch/v1/namespaces/dp-shop/jobs/backup-r2", "Complete", 0)
	forget(false)
	job := string(f.objects[forgetAt].Spec)
	for _, want := range []string{`"value":"rp-r1"`, `"runAsNonRoot":true`, `"backoffLimit":0`, `"activeDeadlineSeconds":3600`, `"automountServiceAccountToken":false`} {
		if !strings.Contains(job, want) {
			t.Errorf("the Job lacks %s", want)
		}
	}
	if strings.Contains(job, testKey) || strings.Contains(job, testSecret) {
		t.Error("the Job holds a credential")
	}
	if _, ok := f.objects["/api/v1/namespaces/serendip-backups"]; !ok {
		t.Error("its namespace wasn't made")
	}
	// No backup starts beside it, and it isn't started twice.
	if err := p.StartBackup(ctx, testTo, testRun); !errors.Is(err, reconcile.ErrVolumeBusy) {
		t.Errorf("a backup beside it: %v", err)
	}
	if busy, err := p.VolumeBusy(ctx, "v1"); err != nil || !busy {
		t.Errorf("VolumeBusy = %v, %v", busy, err)
	}
	writes := len(f.writes)
	forget(false)
	if len(f.writes) != writes {
		t.Error("it was written again while it ran")
	}
	f.end(forgetAt, "Complete", 0)
	forget(true)
	if _, ok := f.objects[forgetAt]; ok {
		t.Error("its Job was left")
	}
	if _, ok := f.objects[forgetSecretAt]; ok {
		t.Error("its credentials were left")
	}
	if busy, err := p.VolumeBusy(ctx, "v1"); err != nil || busy {
		t.Errorf("VolumeBusy after it = %v, %v", busy, err)
	}
}

// A failed one is started again, but not at once.
func TestForgetBackup_Failed(t *testing.T) {
	f, p := newCluster(t)
	ctx := context.Background()
	if _, err := p.ForgetBackup(ctx, testTo, "v1", "r1"); err != nil {
		t.Fatal(err)
	}
	f.end(forgetAt, "Failed", time.Minute)
	if done, err := p.ForgetBackup(ctx, testTo, "v1", "r1"); err == nil || done || len(f.deletes) != 0 {
		t.Errorf("a minute after it failed: done %v, %v, deleted %v", done, err, f.deletes)
	}
	f.end(forgetAt, "Failed", forgetRetry+time.Minute)
	for range 2 {
		if done, err := p.ForgetBackup(ctx, testTo, "v1", "r1"); err != nil || done {
			t.Errorf("later: done %v, %v", done, err)
		}
	}
	if o := f.objects[forgetAt]; o.Kind != "Job" || len(o.Status) != 0 {
		t.Error("it wasn't started again")
	}
}

// A pod that's still going after its Job was deleted may be writing.
func TestVolumeBusy_PodLeft(t *testing.T) {
	f, p := newCluster(t)
	pod := kubernetes.Object{Metadata: kubernetes.ObjectMeta{Labels: map[string]string{volumeLabel: "v1"}}, Status: json.RawMessage(`{"phase":"Running"}`)}
	f.objects[podAt] = pod
	if busy, err := p.VolumeBusy(context.Background(), "v1"); err != nil || !busy {
		t.Errorf("with its pod running: %v, %v", busy, err)
	}
	pod.Status = json.RawMessage(`{"phase":"Succeeded"}`)
	f.objects[podAt] = pod
	if busy, err := p.VolumeBusy(context.Background(), "v1"); err != nil || busy {
		t.Errorf("with its pod ended: %v, %v", busy, err)
	}
}

// Without an ID the tool would be asked to delete everything.
func TestForgetBackup_NeedsAnID(t *testing.T) {
	_, p := newCluster(t)
	if done, err := p.ForgetBackup(context.Background(), testTo, "v1", ""); err == nil || done {
		t.Errorf("done %v, %v", done, err)
	}
}
