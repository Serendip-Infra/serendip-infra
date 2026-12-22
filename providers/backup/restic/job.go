package restic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// A backup is one Job in the app's own namespace (ADR 0031), since a pod
// can only mount a claim of its namespace. A Secret beside it holds the
// credentials while it runs.

const (
	image    = "docker.io/restic/restic:0.20.0"
	runLabel = "serendip.dev/backup-id"
	// keptFor is how long the cluster keeps a finished Job nobody read.
	keptFor = 24 * time.Hour
	caFile  = "/etc/serendip-backup/ca.crt"
)

// script makes the repository if there's none, then backs /data up. Only
// the exit code decides the result. The termination message has the step
// it got to, the summary line and the names of files it couldn't read,
// never the tool's own error text, which can quote the store's answer.
//
// The first contact gets 60 s: the tool itself retries for many minutes,
// and the app may be stopped meanwhile. Locks left by a killed Job are
// removed (forgetScript says why that's safe).
//
// The tool keeps a backup that missed files, and nothing in it says so. It's
// deleted again, or a search of the vault would take it for a good one. If
// that fails three times, the backup's message says it's still there.
const script = `set -u
m=/dev/termination-log
echo step=open >$m
timeout 60 restic --no-lock cat config >/dev/null 2>&1; rc=$?
if [ "$rc" = 10 ]; then echo step=init >$m; timeout 60 restic init >/dev/null 2>&1; rc=$?; fi
if [ "$rc" != 0 ]; then exit "$rc"; fi
timeout 60 restic unlock --remove-all >/dev/null 2>&1; rc=$?
if [ "$rc" != 0 ]; then exit "$rc"; fi
echo step=backup >$m
restic backup --json --quiet --host serendip --tag "$SERENDIP_BACKUP" --tag "$SERENDIP_ABOUT" /data >/tmp/out 2>/tmp/err; rc=$?
grep '"message_type":"summary"' /tmp/out | tail -n 1 | head -c 2000 >>$m
echo >>$m
if [ "$rc" = 3 ]; then grep -o '"item":"[^"]*"' /tmp/err | sort -u | head -n 5 | head -c 1500 >>$m
  for i in 1 2 3; do
    timeout 60 restic forget --quiet --tag "$SERENDIP_BACKUP" --unsafe-allow-remove-all >/dev/null 2>&1; left=$?
    if [ "$left" = 0 ]; then break; fi
    timeout 60 restic unlock --remove-all >/dev/null 2>&1
  done
  if [ "$left" != 0 ]; then echo >>$m; echo left=yes >>$m; fi
fi
exit "$rc"
`

var _ reconcile.BackupRunner = (*Provider)(nil)

// WithCluster lets p run backups on the cluster c reaches.
func (p *Provider) WithCluster(c *kubernetes.Client) *Provider {
	p.cluster = c
	return p
}

// NewRunner is a Provider that only reaches the cluster c: it runs and
// removes backups, and can't check a vault.
func NewRunner(c *kubernetes.Client) *Provider { return (&Provider{}).WithCluster(c) }

func runName(id string) string { return "backup-" + id }

func jobsPath(ns string) string    { return "/apis/batch/v1/namespaces/" + ns + "/jobs" }
func secretsPath(ns string) string { return "/api/v1/namespaces/" + ns + "/secrets" }
func selector(id string) string    { return labelled(runLabel, id) }
func labelled(key, value string) string {
	return "?labelSelector=" + url.QueryEscape(key+"="+value)
}

// volumeFolder is a volume's own repository, so clean-up of one never
// blocks another. With no volume it's the folder of them all.
func volumeFolder(volumeID string) string { return "volumes/" + volumeID }

func repository(a reconcile.BackupAccess, folder string) string {
	path := strings.TrimPrefix(a.Prefix+"/"+folder, "/")
	return "s3:" + strings.TrimSuffix(a.Endpoint, "/") + "/" + a.Bucket + "/" + path
}

func (p *Provider) StartBackup(ctx context.Context, a reconcile.BackupAccess, run reconcile.BackupRun) error {
	if p.cluster == nil {
		return reconcile.ErrBackupsUnsupported
	}
	name := runName(run.ID)
	_, err := p.cluster.Get(ctx, jobsPath(run.Place)+"/"+name)
	if err == nil {
		return nil
	}
	if !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("restic: read the backup's Job: %w", err)
	}
	if busy, err := p.busy(ctx, run.VolumeID, runLabel, run.ID); err != nil {
		return err
	} else if busy {
		return reconcile.ErrVolumeBusy
	}
	meta := kubernetes.ObjectMeta{Name: name, Namespace: run.Place,
		Labels: map[string]string{"app.kubernetes.io/managed-by": "serendip", runLabel: run.ID, volumeLabel: run.VolumeID}}
	if err := p.applyAccess(ctx, a, meta, volumeFolder(run.VolumeID)); err != nil {
		return err
	}
	about, err := aboutTag(run.About)
	if err != nil {
		return err
	}
	node, err := p.userNode(ctx, run.Place, run.Claim)
	if err != nil {
		return err
	}
	spec, err := json.Marshal(jobSpec(a, run, about, node, meta.Labels))
	if err != nil {
		return fmt.Errorf("restic: encode the backup's Job: %w", err)
	}
	if _, err := p.cluster.Create(ctx, jobsPath(run.Place), kubernetes.Object{
		APIVersion: "batch/v1", Kind: "Job", Metadata: meta, Spec: spec}); err != nil {
		return fmt.Errorf("restic: start the backup's Job: %w", refused(err))
	}
	return nil
}

// userNode is the node of the pod that has claim mounted, "" for none. One
// node at a time may mount it, so a backup of a running app goes there.
func (p *Provider) userNode(ctx context.Context, place, claim string) (string, error) {
	pods, err := p.cluster.List(ctx, "/api/v1/namespaces/"+place+"/pods")
	if err != nil {
		return "", fmt.Errorf("restic: find the app's pod: %w", err)
	}
	for _, pod := range pods {
		var spec struct {
			NodeName string `json:"nodeName"`
			Volumes  []struct {
				Claim struct {
					Name string `json:"claimName"`
				} `json:"persistentVolumeClaim"`
			} `json:"volumes"`
		}
		var status struct {
			Phase string `json:"phase"`
		}
		if len(pod.Spec) > 0 {
			if err := json.Unmarshal(pod.Spec, &spec); err != nil {
				return "", fmt.Errorf("restic: decode pod %s: %w", pod.Metadata.Name, err)
			}
		}
		if len(pod.Status) > 0 {
			if err := json.Unmarshal(pod.Status, &status); err != nil {
				return "", fmt.Errorf("restic: decode pod %s: %w", pod.Metadata.Name, err)
			}
		}
		if spec.NodeName == "" || status.Phase == "Succeeded" || status.Phase == "Failed" {
			continue
		}
		for _, v := range spec.Volumes {
			if v.Claim.Name == claim {
				return spec.NodeName, nil
			}
		}
	}
	return "", nil
}

// applyAccess writes the Secret a Job reaches folder's repository with.
// It has the Job's name and labels.
func (p *Provider) applyAccess(ctx context.Context, a reconcile.BackupAccess, meta kubernetes.ObjectMeta, folder string) error {
	values := map[string][]byte{
		"AWS_ACCESS_KEY_ID":     []byte(a.AccessKey),
		"AWS_SECRET_ACCESS_KEY": []byte(a.SecretKey),
		"AWS_DEFAULT_REGION":    []byte(regionOf(a)),
		"RESTIC_PASSWORD":       []byte(a.EncryptionKey),
		"RESTIC_REPOSITORY":     []byte(repository(a, folder)),
	}
	if a.CACertificate != "" {
		values["ca.crt"] = []byte(a.CACertificate)
	}
	data, err := json.Marshal(values)
	if err != nil {
		return fmt.Errorf("restic: encode the backup's Secret: %w", err)
	}
	if _, err := p.cluster.Apply(ctx, secretsPath(meta.Namespace)+"/"+meta.Name, kubernetes.Object{
		APIVersion: "v1", Kind: "Secret", Metadata: meta, Data: data}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("restic: write the backup's Secret: %w", refused(err))
	}
	return nil
}

// refused marks an answer that asking again won't change.
func refused(err error) error {
	se, ok := errors.AsType[*kubernetes.StatusError](err)
	if !ok || se.Code < 400 || se.Code >= 500 ||
		slices.Contains([]int{http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests}, se.Code) {
		return err
	}
	return fmt.Errorf("%w: %w", reconcile.ErrBackupRefused, err)
}

type object = map[string]any

// containerResources are every Job's.
var containerResources = object{
	"requests": object{"cpu": "50m", "memory": "64Mi"},
	"limits":   object{"memory": "512Mi"},
}

// podAccess is what a container needs to use the repository.
type podAccess struct{ env, mounts, volumes []object }

// accessOf reads applyAccess's Secret name, for the backup id.
func accessOf(a reconcile.BackupAccess, name, id string) podAccess {
	env := []object{
		{"name": "SERENDIP_BACKUP", "value": "rp-" + id},
		{"name": "RESTIC_CACHE_DIR", "value": "/tmp/cache"},
		{"name": "GOMEMLIMIT", "value": "200MiB"},
	}
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "RESTIC_PASSWORD", "RESTIC_REPOSITORY"} {
		env = append(env, object{"name": k, "valueFrom": object{"secretKeyRef": object{"name": name, "key": k}}})
	}
	mounts := []object{{"name": "tmp", "mountPath": "/tmp"}}
	volumes := []object{{"name": "tmp", "emptyDir": object{}}}
	if a.CACertificate != "" {
		env = append(env, object{"name": "RESTIC_CACERT", "value": caFile})
		mounts = append(mounts, object{"name": "ca", "mountPath": "/etc/serendip-backup", "readOnly": true})
		volumes = append(volumes, object{"name": "ca", "secret": object{"secretName": name,
			"items": []object{{"key": "ca.crt", "path": "ca.crt"}}}})
	}
	return podAccess{env: env, mounts: mounts, volumes: volumes}
}

func jobSpec(a reconcile.BackupAccess, run reconcile.BackupRun, about, node string, labels map[string]string) object {
	access := accessOf(a, runName(run.ID), run.ID)
	mounts := append(access.mounts, object{"name": "data", "mountPath": "/data", "readOnly": true})
	volumes := append(access.volumes, object{"name": "data", "persistentVolumeClaim": object{"claimName": run.Claim, "readOnly": true}})
	pod := object{
		"restartPolicy":                "Never",
		"automountServiceAccountToken": false,
		"enableServiceLinks":           false,
		"securityContext":              object{"seccompProfile": object{"type": "RuntimeDefault"}},
		"volumes":                      volumes,
		"containers": []object{{
			"name": "backup", "image": image,
			"command": []string{"sh", "-c", script},
			"env":     append(access.env, object{"name": "SERENDIP_ABOUT", "value": about}), "volumeMounts": mounts,
			// Root without its powers, but for reading every file.
			"securityContext": object{
				"runAsUser": 0, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true,
				"capabilities": object{"drop": []string{"ALL"}, "add": []string{"DAC_READ_SEARCH"}},
			},
			"resources": containerResources,
		}},
	}
	if node != "" {
		pod["affinity"] = onNode(node)
	}
	return object{
		// Never tried again by the cluster: Serendip decides that.
		"backoffLimit":            0,
		"activeDeadlineSeconds":   max(int64(run.Limit/time.Second), 1),
		"ttlSecondsAfterFinished": int64(keptFor / time.Second),
		"template":                object{"metadata": object{"labels": labels}, "spec": pod},
	}
}

func onNode(node string) object {
	return object{"nodeAffinity": object{"requiredDuringSchedulingIgnoredDuringExecution": object{
		"nodeSelectorTerms": []object{{"matchFields": []object{{"key": "metadata.name", "operator": "In", "values": []string{node}}}}}}}}
}

type terminated struct {
	ExitCode int    `json:"exitCode"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
}

func (p *Provider) ObserveBackup(ctx context.Context, run reconcile.BackupRun) (reconcile.BackupObservation, error) {
	if p.cluster == nil {
		return reconcile.BackupObservation{}, reconcile.ErrBackupsUnsupported
	}
	return p.observe(ctx, run.Place, runName(run.ID), selector(run.ID), outcome)
}

// observe reads how the Job name in place is doing. outcome reads how its
// container ended.
func (p *Provider) observe(ctx context.Context, place, name, pod string, outcome func(terminated) reconcile.BackupObservation) (reconcile.BackupObservation, error) {
	job, err := p.cluster.Get(ctx, jobsPath(place)+"/"+name)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.BackupObservation{}, nil
	}
	if err != nil {
		return reconcile.BackupObservation{}, fmt.Errorf("restic: read the Job %s: %w", name, err)
	}
	pods, err := p.cluster.List(ctx, "/api/v1/namespaces/"+place+"/pods"+pod)
	if err != nil {
		return reconcile.BackupObservation{}, fmt.Errorf("restic: list the pods of %s: %w", name, err)
	}
	begun := false
	for _, pod := range pods {
		var st struct {
			ContainerStatuses []struct {
				State struct {
					Running    *struct{}   `json:"running"`
					Terminated *terminated `json:"terminated"`
				} `json:"state"`
			} `json:"containerStatuses"`
		}
		if len(pod.Status) > 0 {
			if err := json.Unmarshal(pod.Status, &st); err != nil {
				return reconcile.BackupObservation{}, fmt.Errorf("restic: decode the pod of %s: %w", name, err)
			}
		}
		for _, c := range st.ContainerStatuses {
			if c.State.Terminated != nil {
				return outcome(*c.State.Terminated), nil
			}
			begun = begun || c.State.Running != nil
		}
	}
	// The cluster removes the pod of a Job past its deadline.
	var st struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
	}
	if len(job.Status) > 0 {
		if err := json.Unmarshal(job.Status, &st); err != nil {
			return reconcile.BackupObservation{}, fmt.Errorf("restic: decode the Job %s: %w", name, err)
		}
	}
	obs := reconcile.BackupObservation{Found: true, Begun: begun}
	for _, c := range st.Conditions {
		if c.Status != "True" || (c.Type != "Failed" && c.Type != "Complete") {
			continue
		}
		obs.Done = true
		if c.Reason == "DeadlineExceeded" {
			obs.Reason, obs.Message = reconcile.ReasonBackupTimedOut, "it took longer than it may and was ended"
		} else {
			obs.Reason, obs.Message = reconcile.ReasonBackupLost, "its pod is gone, so how it ended isn't known"
		}
	}
	return obs, nil
}

// outcome reads how the backup's container ended.
func outcome(t terminated) reconcile.BackupObservation {
	obs := reconcile.BackupObservation{Found: true, Done: true}
	failed := func(reason, message string) reconcile.BackupObservation {
		obs.Reason, obs.Message = reason, message
		return obs
	}
	lines := strings.Split(t.Message, "\n")
	left := ""
	if slices.Contains(lines, "left=yes") {
		left = ". What was saved couldn't be deleted from the vault again: don't restore it if a search of the vault finds it"
	}
	opening := slices.Contains(lines, "step=open") || slices.Contains(lines, "step=init")
	switch {
	case t.Reason == "OOMKilled":
		return failed(reconcile.ReasonOutOfMemory, "the backup ran out of memory")
	case t.ExitCode == 12:
		return failed(reconcile.ReasonWrongKey, "the vault holds backups of this volume made with another encryption key")
	case t.ExitCode == 3:
		return failed(reconcile.ReasonFilesUnreadable, "some files couldn't be read, so the backup isn't complete"+unread(lines)+left)
	case t.ExitCode != 0 && opening:
		return failed(reconcile.ReasonUnreachable, fmt.Sprintf("the backup couldn't open the vault from the node it ran on (exit code %d)", t.ExitCode))
	case t.ExitCode != 0:
		return failed(reconcile.ReasonBackupFailed, fmt.Sprintf("the backup stopped with exit code %d", t.ExitCode))
	}
	for _, l := range lines {
		var s struct {
			Type     string `json:"message_type"`
			Snapshot string `json:"snapshot_id"`
			Bytes    int64  `json:"total_bytes_processed"`
			Files    int64  `json:"total_files_processed"`
			Added    int64  `json:"data_added_packed"`
		}
		if json.Unmarshal([]byte(l), &s) == nil && s.Type == "summary" && s.Snapshot != "" {
			obs.Snapshot, obs.SizeBytes, obs.Files, obs.AddedBytes = s.Snapshot, s.Bytes, s.Files, s.Added
			return obs
		}
	}
	// Nothing to restore by: not a good backup, whatever the code says.
	return failed(reconcile.ReasonBackupFailed, "the backup ended without naming what it saved")
}

// unread names the files a backup couldn't read, as paths in the volume.
func unread(lines []string) string {
	var names []string
	for _, l := range lines {
		quoted, ok := strings.CutPrefix(l, `"item":`)
		var name string
		if !ok || json.Unmarshal([]byte(quoted), &name) != nil {
			continue // cut short
		}
		// An app names its files, so a name can hold anything.
		name = strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return '?'
			}
			return r
		}, strings.TrimPrefix(name, "/data"))
		if r := []rune(name); len(r) > 200 {
			name = string(r[:200]) + "..."
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	return ": " + strings.Join(names, ", ")
}

// RemoveBackup finds the run by its label, in any namespace: the Volume it
// was of may be gone.
func (p *Provider) RemoveBackup(ctx context.Context, id string) (bool, error) {
	return p.remove(ctx, runLabel, id)
}

// remove deletes the Jobs and Secrets whose label key has value, and
// reports whether they and their pods are gone.
func (p *Provider) remove(ctx context.Context, key, value string) (bool, error) {
	if p.cluster == nil {
		return false, reconcile.ErrBackupsUnsupported
	}
	gone := true
	for _, of := range []struct {
		all string
		in  func(ns string) string
	}{{"/apis/batch/v1/jobs", jobsPath}, {"/api/v1/secrets", secretsPath}} {
		objs, err := p.cluster.List(ctx, of.all+labelled(key, value))
		if err != nil {
			return false, fmt.Errorf("restic: list what %s=%s left: %w", key, value, err)
		}
		for _, o := range objs {
			gone = false
			// Without the policy, a Job's pod would be left running.
			path := of.in(o.Metadata.Namespace) + "/" + o.Metadata.Name + "?propagationPolicy=Background"
			if err := p.cluster.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
				return false, fmt.Errorf("restic: remove %s: %w", o.Metadata.Name, err)
			}
		}
	}
	pods, err := p.cluster.List(ctx, "/api/v1/pods"+labelled(key, value))
	if err != nil {
		return false, fmt.Errorf("restic: list the pods of %s=%s: %w", key, value, err)
	}
	return gone && len(pods) == 0, nil
}
