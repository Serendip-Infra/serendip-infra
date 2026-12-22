package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Deleting a backup is a Job too. It touches no volume, and the app's
// namespace may be gone, so it runs in one of Serendip's own.

const (
	forgetNamespace = "serendip-backups"
	forgetLabel     = "serendip.dev/backup-forget"
	// volumeLabel is on everything that works in a volume's repository.
	volumeLabel = "serendip.dev/backup-volume"
	forgetLimit = time.Hour
	// forgetRetry is how long after a failed try the next one starts.
	forgetRetry = 15 * time.Minute
)

// forgetScript deletes the one backup with this tag, then the data nothing
// uses any more. Pruning is a step of its own, so a run after one that was
// cut short still frees the space. A repository that was never made (exit
// code 10) holds nothing to delete.
//
// Every lock is removed first: StartBackup and ForgetBackup let only one
// Job at a time work in a repository, so any lock is a killed one's.
const forgetScript = `set -u
[ -n "$SERENDIP_BACKUP" ] || exit 2
timeout 60 restic --no-lock cat config >/dev/null 2>&1; rc=$?
if [ "$rc" = 10 ]; then exit 0; fi
if [ "$rc" != 0 ]; then exit "$rc"; fi
restic unlock --remove-all >/dev/null 2>&1 || exit $?
restic forget --quiet --tag "$SERENDIP_BACKUP" --unsafe-allow-remove-all >/dev/null 2>&1 || exit $?
restic prune --quiet >/dev/null 2>&1
`

func forgetName(id string) string { return "forget-" + id }

// finished reports whether a Job ended, how, and when.
func finished(job kubernetes.Object) (done, ok bool, at time.Time, err error) {
	var st struct {
		Conditions []struct {
			Type               string    `json:"type"`
			Status             string    `json:"status"`
			LastTransitionTime time.Time `json:"lastTransitionTime"`
		} `json:"conditions"`
	}
	if len(job.Status) == 0 {
		return false, false, at, nil
	}
	if err := json.Unmarshal(job.Status, &st); err != nil {
		return false, false, at, fmt.Errorf("restic: decode Job %s: %w", job.Metadata.Name, err)
	}
	for _, c := range st.Conditions {
		if c.Status == "True" && (c.Type == "Complete" || c.Type == "Failed") {
			return true, c.Type == "Complete", c.LastTransitionTime, nil
		}
	}
	return false, false, at, nil
}

// VolumeBusy implements reconcile.BackupRunner.
func (p *Provider) VolumeBusy(ctx context.Context, volumeID string) (bool, error) {
	return p.busy(ctx, volumeID, "", "")
}

// busy reports whether a Job or pod still works in volumeID's repository,
// other than the one whose label key has value.
func (p *Provider) busy(ctx context.Context, volumeID, key, value string) (bool, error) {
	if p.cluster == nil {
		return false, reconcile.ErrBackupsUnsupported
	}
	jobs, err := p.cluster.List(ctx, "/apis/batch/v1/jobs"+labelled(volumeLabel, volumeID))
	if err != nil {
		return false, fmt.Errorf("restic: list volume %s's Jobs: %w", volumeID, err)
	}
	for _, j := range jobs {
		if key != "" && j.Metadata.Labels[key] == value {
			continue
		}
		if done, _, _, err := finished(j); err != nil || !done {
			return true, err
		}
	}
	// A deleted Job's pod takes a while to go.
	pods, err := p.cluster.List(ctx, "/api/v1/pods"+labelled(volumeLabel, volumeID))
	if err != nil {
		return false, fmt.Errorf("restic: list volume %s's backup pods: %w", volumeID, err)
	}
	for _, o := range pods {
		if key != "" && o.Metadata.Labels[key] == value {
			continue
		}
		var st struct {
			Phase string `json:"phase"`
		}
		if len(o.Status) > 0 {
			if err := json.Unmarshal(o.Status, &st); err != nil {
				return false, fmt.Errorf("restic: decode pod %s: %w", o.Metadata.Name, err)
			}
		}
		if st.Phase != "Succeeded" && st.Phase != "Failed" {
			return true, nil
		}
	}
	return false, nil
}

// ForgetBackup implements reconcile.BackupRunner.
func (p *Provider) ForgetBackup(ctx context.Context, a reconcile.BackupAccess, volumeID, id string) (bool, error) {
	if volumeID == "" || id == "" {
		return false, errors.New("restic: deleting a backup takes its volume's ID and its own")
	}
	return p.forget(ctx, a, volumeFolder(volumeID), volumeID, id, forgetScript)
}

// forget runs script for the backup id in folder's repository, whose Jobs
// have owner as their volumeLabel. A failed try is left for a while before
// the next, so a vault that can't be reached isn't asked again every few
// seconds.
func (p *Provider) forget(ctx context.Context, a reconcile.BackupAccess, folder, owner, id, script string) (bool, error) {
	if p.cluster == nil {
		return false, reconcile.ErrBackupsUnsupported
	}
	name, path := forgetName(id), jobsPath(forgetNamespace)+"/"+forgetName(id)
	job, err := p.cluster.Get(ctx, path)
	if err == nil {
		done, ok, at, err := finished(job)
		if err != nil || !done {
			return false, err
		}
		if !ok && time.Since(at) < forgetRetry {
			return false, fmt.Errorf("restic: deleting backup %s from the vault failed, and is tried again after %s", id, forgetRetry)
		}
		for _, o := range []string{secretsPath(forgetNamespace) + "/" + name, path + "?propagationPolicy=Background"} {
			if err := p.cluster.Delete(ctx, o); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
				return false, fmt.Errorf("restic: remove %s: %w", name, err)
			}
		}
		return ok, nil // a failed one is started again
	}
	if !errors.Is(err, kubernetes.ErrNotFound) {
		return false, fmt.Errorf("restic: read %s: %w", name, err)
	}
	if busy, err := p.busy(ctx, owner, forgetLabel, id); err != nil || busy {
		return false, err
	}
	labels := map[string]string{forgetLabel: id, volumeLabel: owner}
	if err := p.startOwn(ctx, a, name, folder, "forget", script, id, nil, labels); err != nil {
		return false, err
	}
	return false, nil
}

// startOwn starts a Job that touches no volume, in Serendip's own
// namespace. Its Secret opens folder's repository.
func (p *Provider) startOwn(ctx context.Context, a reconcile.BackupAccess, name, folder, container, script, id string, env []object, labels map[string]string) error {
	managed := map[string]string{"app.kubernetes.io/managed-by": "serendip"}
	if err := p.ownNamespace(ctx); err != nil {
		return err
	}
	maps.Copy(managed, labels)
	meta := kubernetes.ObjectMeta{Name: name, Namespace: forgetNamespace, Labels: managed}
	if err := p.applyAccess(ctx, a, meta, folder); err != nil {
		return err
	}
	access := accessOf(a, name, id)
	spec, err := json.Marshal(object{
		"backoffLimit":            0,
		"activeDeadlineSeconds":   int64(forgetLimit / time.Second),
		"ttlSecondsAfterFinished": int64(keptFor / time.Second),
		"template": object{
			"metadata": object{"labels": managed},
			"spec": object{
				"restartPolicy":                "Never",
				"automountServiceAccountToken": false,
				"enableServiceLinks":           false,
				"securityContext":              object{"seccompProfile": object{"type": "RuntimeDefault"}, "runAsNonRoot": true, "runAsUser": 65534, "runAsGroup": 65534, "fsGroup": 65534},
				"volumes":                      access.volumes,
				"containers": []object{{
					"name": container, "image": image, "command": []string{"sh", "-c", script},
					"env": append(access.env, env...), "volumeMounts": access.mounts,
					"securityContext": object{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": object{"drop": []string{"ALL"}}},
					"resources":       containerResources,
				}},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("restic: encode %s: %w", name, err)
	}
	if _, err := p.cluster.Create(ctx, jobsPath(forgetNamespace), kubernetes.Object{
		APIVersion: "batch/v1", Kind: "Job", Metadata: meta, Spec: spec}); err != nil {
		return fmt.Errorf("restic: start %s: %w", name, refused(err))
	}
	return nil
}

// ownNamespace makes the namespace for Jobs that aren't an app's.
func (p *Provider) ownNamespace(ctx context.Context) error {
	if _, err := p.cluster.Apply(ctx, "/api/v1/namespaces/"+forgetNamespace, kubernetes.Object{APIVersion: "v1", Kind: "Namespace",
		Metadata: kubernetes.ObjectMeta{Name: forgetNamespace, Labels: map[string]string{
			"app.kubernetes.io/managed-by": "serendip", "pod-security.kubernetes.io/enforce": "restricted"}}}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("restic: make the namespace %s: %w", forgetNamespace, err)
	}
	return nil
}
