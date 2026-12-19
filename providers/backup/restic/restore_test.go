package restic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

var testRestore = reconcile.RestoreRun{ID: "x1", VolumeID: "v2", SourceVolume: "v1", Snapshot: "34d1", Place: "dp-shop", Claim: "vol-v2-1", Limit: time.Hour}

func TestStartRestore(t *testing.T) {
	ctx := context.Background()
	f, p := newCluster(t)
	run := testRestore
	run.Nodes, run.OnlyNodes = []string{"n1"}, true
	for range 2 { // the second, after a crash, starts nothing
		if err := p.StartRestore(ctx, testTo, run); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(f.writes, ","); got != "Secret,Job" {
		t.Errorf("writes = %s", got)
	}
	job := f.objects["/apis/batch/v1/namespaces/dp-shop/jobs/restore-x1"]
	for _, want := range []string{`{"claimName":"vol-v2-1"}`, `"value":"34d1"`, `"add":["CHOWN","DAC_OVERRIDE","FOWNER","FSETID"]`, `"drop":["ALL"]`,
		`"backoffLimit":0`, `"requiredDuringScheduling`, `"values":["n1"]`, `"readOnlyRootFilesystem":true`} {
		if !strings.Contains(string(job.Spec), want) {
			t.Errorf("the Job lacks %s", want)
		}
	}
	for _, secret := range []string{testAccess, testSecret, testKey} {
		if strings.Contains(string(job.Spec), secret) {
			t.Error("the Job holds a credential")
		}
	}
	// While it runs, nothing else works on the backups it reads.
	if busy, err := p.VolumeBusy(ctx, "v1"); err != nil || !busy {
		t.Errorf("busy = %t, %v", busy, err)
	}
	if err := p.StartBackup(ctx, testTo, testRun); !errors.Is(err, reconcile.ErrVolumeBusy) {
		t.Errorf("a backup beside it: %v", err)
	}
	if done, err := p.ForgetBackup(ctx, testTo, "v1", "r0"); done || err != nil || len(f.writes) != 2 {
		t.Errorf("a delete beside it: %t, %v, %v", done, err, f.writes)
	}
	if gone, err := p.RemoveRestores(ctx, "v2"); gone || err != nil {
		t.Errorf("first removal: %t, %v", gone, err)
	}
	if gone, err := p.RemoveRestores(ctx, "v2"); !gone || err != nil || len(f.objects) != 0 {
		t.Errorf("second removal: %t, %v, left %d", gone, err, len(f.objects))
	}
}

func TestStartRestore_WaitsItsTurn(t *testing.T) {
	_, p := newCluster(t)
	if err := p.StartBackup(context.Background(), testTo, testRun); err != nil {
		t.Fatal(err)
	}
	if err := p.StartRestore(context.Background(), testTo, testRestore); !errors.Is(err, reconcile.ErrVolumeBusy) {
		t.Errorf("err = %v", err)
	}
}

func TestObserveRestore(t *testing.T) {
	const whole = `{"message_type":"summary","total_files":7,"files_restored":7,"total_bytes":5,"bytes_restored":5}`
	for name, tc := range map[string]struct{ pod, reason string }{
		"good":          {exit(0, "", "step=restore\n"+whole), ""},
		"says nothing":  {exit(0, "", "step=restore\n"), reconcile.ReasonRestoreFailed},
		"not every one": {exit(0, "", "step=restore\n"+strings.Replace(whole, `restored":7`, `restored":6`, 1)), reconcile.ReasonRestoreFailed},
		"failed":        {exit(1, "", "step=restore\n"+whole), reconcile.ReasonRestoreFailed},
		"killed":        {exit(137, "", "step=restore\n"), reconcile.ReasonRestoreFailed},
		"no memory":     {exit(137, "OOMKilled", "step=restore\n"), reconcile.ReasonOutOfMemory},
		"wrong key":     {exit(12, "", "step=open\n"), reconcile.ReasonWrongKey},
		"no repository": {exit(10, "", "step=open\n"), reconcile.ReasonBackupMissing},
		"can't open":    {exit(143, "", "step=open\n"), reconcile.ReasonUnreachable},
		"not there":     {exit(1, "", "step=find\n"), reconcile.ReasonBackupMissing},
	} {
		t.Run(name, func(t *testing.T) {
			f, p := newCluster(t)
			f.objects["/apis/batch/v1/namespaces/dp-shop/jobs/restore-x1"] = kubernetes.Object{}
			f.objects["/api/v1/namespaces/dp-shop/pods/restore-x1-y"] = kubernetes.Object{
				Metadata: kubernetes.ObjectMeta{Labels: map[string]string{restoreLabel: "x1"}}, Status: []byte(tc.pod)}
			got, err := p.ObserveRestore(context.Background(), testRestore)
			if err != nil || !got.Done || got.Reason != tc.reason || (tc.reason == "" && (got.SizeBytes != 5 || got.Files != 7)) {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
}
