package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// A restore is a Job in the app's namespace, like a backup, with the new
// claim mounted. It's that claim's first pod, so the storage is made on the
// node the Job lands on.

const (
	restoreLabel = "serendip.dev/restore-id"
	// intoLabel is the Volume restored into; volumeLabel is the one whose
	// repository is read.
	intoLabel = "serendip.dev/restore-into"
)

// restoreScript writes the snapshot's /data onto the claim mounted there,
// with every owner and mode, the top directory's included. --verify then
// reads each file back and compares it with the backup. The locks it removes
// are killed Jobs' (forgetScript).
const restoreScript = `set -u
m=/dev/termination-log
echo step=open >$m
timeout 60 restic --no-lock cat config >/dev/null 2>&1 || exit $?
timeout 60 restic unlock --remove-all >/dev/null 2>&1 || exit $?
echo step=find >$m
timeout 60 restic --no-lock cat snapshot "$SERENDIP_SNAPSHOT" >/dev/null 2>&1 || exit $?
echo step=restore >$m
restic restore "$SERENDIP_SNAPSHOT" --target / --verify --json --quiet >/tmp/out 2>/dev/null; rc=$?
grep '"message_type":"summary"' /tmp/out | tail -n 1 | head -c 2000 >>$m
exit "$rc"
`

var _ reconcile.RestoreRunner = (*Provider)(nil)

func restoreName(id string) string { return "restore-" + id }

// StartRestore implements reconcile.RestoreRunner.
func (p *Provider) StartRestore(ctx context.Context, a reconcile.BackupAccess, run reconcile.RestoreRun) error {
	if p.cluster == nil {
		return reconcile.ErrBackupsUnsupported
	}
	name := restoreName(run.ID)
	_, err := p.cluster.Get(ctx, jobsPath(run.Place)+"/"+name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("restic: read the restore's Job: %w", err)
	}
	if busy, err := p.busy(ctx, run.SourceVolume, restoreLabel, run.ID); err != nil {
		return err
	} else if busy {
		return reconcile.ErrVolumeBusy
	}
	meta := kubernetes.ObjectMeta{Name: name, Namespace: run.Place, Labels: map[string]string{
		"app.kubernetes.io/managed-by": "serendip", restoreLabel: run.ID, intoLabel: run.VolumeID, volumeLabel: run.SourceVolume}}
	if err := p.applyAccess(ctx, a, meta, volumeFolder(run.SourceVolume)); err != nil {
		return err
	}
	spec, err := json.Marshal(restoreSpec(a, run, meta.Labels))
	if err != nil {
		return fmt.Errorf("restic: encode the restore's Job: %w", err)
	}
	if _, err := p.cluster.Create(ctx, jobsPath(run.Place), kubernetes.Object{
		APIVersion: "batch/v1", Kind: "Job", Metadata: meta, Spec: spec}); err != nil {
		return fmt.Errorf("restic: start the restore's Job: %w", refused(err))
	}
	return nil
}

func restoreSpec(a reconcile.BackupAccess, run reconcile.RestoreRun, labels map[string]string) object {
	access := accessOf(a, restoreName(run.ID), run.ID)
	pod := object{
		"restartPolicy":                "Never",
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false,
		"securityContext":              object{"seccompProfile": object{"type": "RuntimeDefault"}},
		"volumes":                      append(access.volumes, object{"name": "data", "persistentVolumeClaim": object{"claimName": run.Claim}}),
		"containers": []object{{
			"name": "restore", "image": image,
			"command":      []string{"sh", "-c", restoreScript},
			"env":          append(access.env, object{"name": "SERENDIP_SNAPSHOT", "value": run.Snapshot}),
			"volumeMounts": append(access.mounts, object{"name": "data", "mountPath": "/data"}),
			// Root, with only what giving files their owners and modes takes.
			"securityContext": object{
				"runAsUser": 0, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
				"capabilities": object{"drop": []string{"ALL"}, "add": []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"}},
			},
			"resources": containerResources,
		}},
	}
	if len(run.Nodes) > 0 {
		term := object{"matchExpressions": []object{{"key": "kubernetes.io/hostname", "operator": "In", "values": run.Nodes}}}
		if run.OnlyNodes {
			pod["affinity"] = object{"nodeAffinity": object{"requiredDuringSchedulingIgnoredDuringExecution": object{"nodeSelectorTerms": []object{term}}}}
		} else {
			pod["affinity"] = object{"nodeAffinity": object{"preferredDuringSchedulingIgnoredDuringExecution": []object{{"weight": 100, "preference": term}}}}
		}
	}
	return object{
		"backoffLimit":            0,
		"activeDeadlineSeconds":   max(int64(run.Limit/time.Second), 1),
		"ttlSecondsAfterFinished": int64(keptFor / time.Second),
		"template":                object{"metadata": object{"labels": labels}, "spec": pod},
	}
}

// ObserveRestore implements reconcile.RestoreRunner.
func (p *Provider) ObserveRestore(ctx context.Context, run reconcile.RestoreRun) (reconcile.BackupObservation, error) {
	if p.cluster == nil {
		return reconcile.BackupObservation{}, reconcile.ErrBackupsUnsupported
	}
	return p.observe(ctx, run.Place, restoreName(run.ID), labelled(restoreLabel, run.ID), restoreOutcome)
}

// RemoveRestores implements reconcile.RestoreRunner.
func (p *Provider) RemoveRestores(ctx context.Context, volumeID string) (bool, error) {
	if p.cluster == nil {
		return false, reconcile.ErrBackupsUnsupported
	}
	return p.remove(ctx, intoLabel, volumeID)
}

// restoreOutcome reads how a restore's container ended.
func restoreOutcome(t terminated) reconcile.BackupObservation {
	obs := reconcile.BackupObservation{Found: true, Done: true}
	failed := func(reason, message string) reconcile.BackupObservation {
		obs.Reason, obs.Message = reason, message
		return obs
	}
	lines := strings.Split(t.Message, "\n")
	switch {
	case t.Reason == "OOMKilled":
		return failed(reconcile.ReasonOutOfMemory, "the restore ran out of memory")
	case t.ExitCode == 12:
		return failed(reconcile.ReasonWrongKey, "the backup was made with another encryption key than the vault has now")
	case t.ExitCode == 10:
		return failed(reconcile.ReasonBackupMissing, "the vault holds no backups of this volume")
	case t.ExitCode != 0 && slices.Contains(lines, "step=open"):
		return failed(reconcile.ReasonUnreachable, fmt.Sprintf("the restore couldn't open the vault from the node it ran on (exit code %d)", t.ExitCode))
	case t.ExitCode == 1 && slices.Contains(lines, "step=find"):
		return failed(reconcile.ReasonBackupMissing, "the backup can't be read from the vault; it may have been deleted there")
	case t.ExitCode != 0:
		return failed(reconcile.ReasonRestoreFailed, fmt.Sprintf("the restore stopped with exit code %d", t.ExitCode))
	}
	for _, l := range lines {
		var s struct {
			Type     string `json:"message_type"`
			Total    int64  `json:"total_files"`
			Restored int64  `json:"files_restored"`
			Bytes    int64  `json:"total_bytes"`
		}
		if json.Unmarshal([]byte(l), &s) == nil && s.Type == "summary" && s.Restored == s.Total {
			obs.SizeBytes, obs.Files = s.Bytes, s.Total
			return obs
		}
	}
	return failed(reconcile.ReasonRestoreFailed, "the restore ended without saying that every file was restored")
}
