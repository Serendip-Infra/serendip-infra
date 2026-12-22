package restic

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// A platform backup is one Job per part, all in the install's own
// repository (spec 038). Each opens the vault and then waits, so what's
// slow is done before a service stops. Serendip copies a part's files into
// the Job's scratch space through exec, starts the service again, and only
// then lets the Job upload.

const (
	platformLabel = "serendip.dev/platform-backup-id"
	partLabel     = "serendip.dev/platform-part"
	partPrefix    = "part-"
	// platformContainer is the one container of every Job here.
	platformContainer = "platform"
	// endGrace is the seconds a stopped pod gets. It has nothing to save.
	endGrace = 5
	// scratchLimit keeps a copy from filling the node's disk. A part is
	// about 20 MB.
	scratchLimit = "4Gi"
	// exitNotCopied is an upload's, before there was anything to upload.
	exitNotCopied = 90
)

// sumsOf lists the SHA-256 of every file under the working directory.
const sumsOf = `find . -type f -print0 | xargs -0 -r sha256sum`

const platformBegin = `set -u
m=/dev/termination-log
trap 'exit 143' TERM
echo step=open >$m
`

// openRepository makes the repository if there's none, and removes a killed
// Job's locks. Only the host part's Job does it, before the others start:
// two that make it at once would leave one neither can open.
const openRepository = `timeout 60 restic --no-lock cat config >/dev/null 2>&1; rc=$?
if [ "$rc" = 10 ]; then echo step=init >$m; timeout 60 restic init >/dev/null 2>&1; rc=$?; fi
if [ "$rc" != 0 ]; then exit "$rc"; fi
timeout 60 restic unlock --remove-all >/dev/null 2>&1 || exit $?
`

const checkRepository = `timeout 60 restic --no-lock cat config >/dev/null 2>&1 || exit $?
`

// platformWait waits for UploadPlatformPart, then uploads. The marker
// /scratch/copied is the last thing a copy makes. The host part's tag says
// what the backup is, and is the last thing sent. The tool keeps a snapshot
// that missed files, so a failed host part is deleted at once: with it, the
// backup would be listed.
const platformWait = `echo step=wait >$m
touch /tmp/ready
while [ ! -f /tmp/upload ]; do sleep 1; done
rm -f /tmp/ready
[ -f /scratch/copied ] || exit 90
echo step=backup >$m
set -- /scratch/state
if [ "$SERENDIP_PART" = part-host ]; then set -- --tag "$(cat /private/about)" /scratch/state /private/state; fi
restic backup --json --quiet --host serendip --tag "$SERENDIP_BACKUP" --tag "$SERENDIP_PART" "$@" >/tmp/out 2>/tmp/err; rc=$?
grep '"message_type":"summary"' /tmp/out | tail -n 1 | head -c 2000 >>$m
if [ "$rc" != 0 ] && [ "$SERENDIP_PART" = part-host ]; then
  timeout 60 restic forget --quiet --tag "$SERENDIP_BACKUP,part-host" --unsafe-allow-remove-all >/dev/null 2>&1
fi
exit "$rc"
`

// copyScript copies the stopped service's volumes and reads both sides
// back.
const copyScript = `set -eu
set -o pipefail
rm -rf /scratch/copied /scratch/state
mkdir /scratch/state
cp -a /state/. /scratch/state/
cd /state; ` + sumsOf + ` | sort >/tmp/from
cd /scratch/state; ` + sumsOf + ` | sort >/tmp/to
cmp -s /tmp/from /tmp/to || exit 91
touch /scratch/copied
cat /tmp/to
`

// receiveScript writes $2 bytes of its input to $1 and answers the
// checksum of what it wrote. The host part isn't whole again until
// aboutScript says so.
const receiveScript = `set -eu
rm -f /scratch/copied
mkdir -p "${1%/*}"
head -c "$2" >"$1"
sha256sum <"$1"
`

// aboutScript takes what the backup is, $1 bytes, and marks the host part
// whole.
const aboutScript = `set -eu
head -c "$1" >/private/about
[ "$(wc -c </private/about)" -eq "$1" ]
mkdir -p /scratch/state /private/state
touch /scratch/copied
`

const uploadScript = `[ -f /scratch/copied ] || exit 90; touch /tmp/upload`

// platformForgetScript deletes the host part first. A backup without it is
// never listed, so one that's cut short here can't be taken for a good one.
const platformForgetScript = `set -u
[ -n "$SERENDIP_BACKUP" ] || exit 2
timeout 60 restic --no-lock cat config >/dev/null 2>&1; rc=$?
if [ "$rc" = 10 ]; then exit 0; fi
if [ "$rc" != 0 ]; then exit "$rc"; fi
restic unlock --remove-all >/dev/null 2>&1 || exit $?
restic forget --quiet --tag "$SERENDIP_BACKUP,part-host" --unsafe-allow-remove-all >/dev/null 2>&1 || exit $?
restic forget --quiet --tag "$SERENDIP_BACKUP" --unsafe-allow-remove-all >/dev/null 2>&1 || exit $?
restic prune --quiet >/dev/null 2>&1
`

var (
	_ reconcile.PlatformBackupRunner = (*Provider)(nil)
	// fileRE is what a host file or a service's volume may be called.
	fileRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	// sumRE is a SHA-256 in hex, which a snapshot's ID is too.
	sumRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func platformFolder(install string) string { return "platform/" + install }

func platformName(part resource.PlatformPart, id string) string {
	return "platform-" + string(part) + "-" + id
}

// partOf is run's part, and the namespace its Job goes in.
func partOf(run reconcile.PlatformRun, part resource.PlatformPart) (reconcile.PlatformService, string, error) {
	if part == resource.PartHost {
		return reconcile.PlatformService{Part: part}, forgetNamespace, nil
	}
	for _, s := range run.Services {
		if s.Part == part {
			place, err := placeOf(s)
			return s, place, err
		}
	}
	return reconcile.PlatformService{}, "", fmt.Errorf("restic: the platform backup has no part %q", part)
}

// placeOf is the one namespace of s's volumes: a pod mounts no other's.
func placeOf(s reconcile.PlatformService) (string, error) {
	if len(s.Volumes) == 0 {
		return "", fmt.Errorf("restic: the part %q has no volumes", s.Part)
	}
	for _, v := range s.Volumes {
		if v.Partition != s.Volumes[0].Partition {
			return "", fmt.Errorf("restic: the volumes of the part %q are in different namespaces", s.Part)
		}
		if !fileRE.MatchString(v.Name) {
			return "", fmt.Errorf("restic: the part %q has a volume whose name can't be used", s.Part)
		}
	}
	return s.Volumes[0].Partition, nil
}

// PreparePlatform implements reconcile.PlatformBackupRunner.
func (p *Provider) PreparePlatform(ctx context.Context, a reconcile.BackupAccess, run reconcile.PlatformRun) error {
	if p.cluster == nil {
		return reconcile.ErrBackupsUnsupported
	}
	if !uuidRE.MatchString(run.ID) || !installRE.MatchString(run.Install) || run.Limit <= 0 {
		return errors.New("restic: a platform backup takes its ID, the install's and a limit")
	}
	if busy, err := p.busy(ctx, run.Install, platformLabel, run.ID); err != nil {
		return err
	} else if busy {
		return reconcile.ErrVolumeBusy
	}
	if err := p.ownNamespace(ctx); err != nil {
		return err
	}
	if err := p.startPart(ctx, a, run, resource.PartHost, openRepository); err != nil {
		return err
	}
	// The others need the repository it opens.
	if host, err := p.ObservePlatformPart(ctx, run, resource.PartHost); err != nil || !host.Ready {
		return err
	}
	for _, s := range run.Services {
		if err := p.startPart(ctx, a, run, s.Part, checkRepository); err != nil {
			return err
		}
	}
	return nil
}

func (p *Provider) startPart(ctx context.Context, a reconcile.BackupAccess, run reconcile.PlatformRun, part resource.PlatformPart, open string) error {
	s, place, err := partOf(run, part)
	if err != nil {
		return err
	}
	name := platformName(part, run.ID)
	if _, err := p.cluster.Get(ctx, jobsPath(place)+"/"+name); err == nil {
		return nil
	} else if !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("restic: read the Job %s: %w", name, err)
	}
	j := platformJob{name: name, place: place, id: run.ID, install: run.Install, part: part,
		script: platformBegin + open + platformWait, limit: run.Limit}
	for _, v := range s.Volumes {
		j.claims = append(j.claims, mount{claim: v.Claim, at: "/state/" + v.Name, readOnly: true})
		node, err := p.userNode(ctx, place, v.Claim)
		if err != nil {
			return err
		}
		if node != "" && j.node != "" && node != j.node {
			return fmt.Errorf("%w: the volumes of the part %s are used on two machines", reconcile.ErrBackupRefused, part)
		}
		j.node = cmp.Or(j.node, node)
	}
	return p.startPlatformJob(ctx, a, j)
}

// platformJob is a Job that works in an install's repository. id is its
// platformLabel.
type platformJob struct {
	name, place, id, install string
	part                     resource.PlatformPart
	script                   string
	claims                   []mount
	node                     string
	limit                    time.Duration
}

type mount struct {
	claim, at string
	readOnly  bool
}

func (p *Provider) startPlatformJob(ctx context.Context, a reconcile.BackupAccess, j platformJob) error {
	meta := kubernetes.ObjectMeta{Name: j.name, Namespace: j.place, Labels: map[string]string{
		"app.kubernetes.io/managed-by": "serendip", platformLabel: j.id, partLabel: string(j.part), volumeLabel: j.install}}
	if err := p.applyAccess(ctx, a, meta, platformFolder(j.install)); err != nil {
		return err
	}
	spec, err := json.Marshal(platformSpec(a, j, meta.Labels))
	if err != nil {
		return fmt.Errorf("restic: encode the Job %s: %w", j.name, err)
	}
	if _, err := p.cluster.Create(ctx, jobsPath(j.place), kubernetes.Object{
		APIVersion: "batch/v1", Kind: "Job", Metadata: meta, Spec: spec}); err != nil {
		return fmt.Errorf("restic: start the Job %s: %w", j.name, refused(err))
	}
	return nil
}

func platformSpec(a reconcile.BackupAccess, j platformJob, labels map[string]string) object {
	access := accessOf(a, j.name, j.id)
	mounts := append(access.mounts,
		object{"name": "scratch", "mountPath": "/scratch"}, object{"name": "private", "mountPath": "/private"})
	volumes := append(access.volumes, object{"name": "scratch", "emptyDir": object{"sizeLimit": scratchLimit}},
		object{"name": "private", "emptyDir": object{"medium": "Memory", "sizeLimit": "32Mi"}})
	for i, c := range j.claims {
		name := "state-" + strconv.Itoa(i)
		mounts = append(mounts, object{"name": name, "mountPath": c.at, "readOnly": c.readOnly})
		volumes = append(volumes, object{"name": name, "persistentVolumeClaim": object{"claimName": c.claim, "readOnly": c.readOnly}})
	}
	podSecurity := object{"seccompProfile": object{"type": "RuntimeDefault"}}
	security := object{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": object{"drop": []string{"ALL"}}}
	if len(j.claims) > 0 {
		// Root, with only what copying files with their owners and modes takes.
		security["runAsUser"] = 0
		security["capabilities"] = object{"drop": []string{"ALL"}, "add": []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"}}
	} else {
		podSecurity["runAsNonRoot"] = true
		for _, k := range []string{"runAsUser", "runAsGroup", "fsGroup"} {
			podSecurity[k] = 65534
		}
	}
	pod := object{
		"restartPolicy":                 "Never",
		"automountServiceAccountToken":  false,
		"enableServiceLinks":            false,
		"terminationGracePeriodSeconds": endGrace,
		"securityContext":               podSecurity,
		"volumes":                       volumes,
		"containers": []object{{
			"name": platformContainer, "image": image,
			"command":         []string{"sh", "-c", j.script},
			"env":             append(access.env, object{"name": "SERENDIP_PART", "value": partPrefix + string(j.part)}),
			"volumeMounts":    mounts,
			"securityContext": security,
			"resources":       containerResources,
			"readinessProbe":  object{"exec": object{"command": []string{"test", "-f", "/tmp/ready"}}, "periodSeconds": 1, "timeoutSeconds": 5},
		}},
	}
	if j.node != "" {
		pod["affinity"] = onNode(j.node)
	}
	return object{
		"backoffLimit":            0,
		"activeDeadlineSeconds":   max(int64(j.limit/time.Second), 1),
		"ttlSecondsAfterFinished": int64(keptFor / time.Second),
		"template":                object{"metadata": object{"labels": labels}, "spec": pod},
	}
}

// ObservePlatformPart implements reconcile.PlatformBackupRunner.
func (p *Provider) ObservePlatformPart(ctx context.Context, run reconcile.PlatformRun, part resource.PlatformPart) (reconcile.PlatformObservation, error) {
	if p.cluster == nil {
		return reconcile.PlatformObservation{}, reconcile.ErrBackupsUnsupported
	}
	_, place, err := partOf(run, part)
	if err != nil {
		return reconcile.PlatformObservation{}, err
	}
	return p.observePlatform(ctx, place, run.ID, part)
}

func platformSelector(id string, part resource.PlatformPart) string {
	return "?labelSelector=" + url.QueryEscape(platformLabel+"="+id+","+partLabel+"="+string(part))
}

func (p *Provider) observePlatform(ctx context.Context, place, id string, part resource.PlatformPart) (reconcile.PlatformObservation, error) {
	obs, err := p.observe(ctx, place, platformName(part, id), platformSelector(id, part), platformOutcome)
	out := reconcile.PlatformObservation{BackupObservation: obs}
	if err != nil || !obs.Begun || obs.Done {
		return out, err
	}
	pod, err := p.partPod(ctx, place, id, part, true)
	out.Ready = pod != ""
	return out, err
}

// partPod is the part's pod that runs, "" for none. With ready, only one
// that waits for work.
func (p *Provider) partPod(ctx context.Context, place, id string, part resource.PlatformPart, ready bool) (string, error) {
	pods, err := p.cluster.List(ctx, "/api/v1/namespaces/"+place+"/pods"+platformSelector(id, part))
	if err != nil {
		return "", fmt.Errorf("restic: find the pod of the part %s: %w", part, err)
	}
	for _, pod := range pods {
		if pod.Metadata.DeletionTimestamp != "" {
			continue
		}
		var st struct {
			ContainerStatuses []struct {
				Ready bool `json:"ready"`
				State struct {
					Running *struct{} `json:"running"`
				} `json:"state"`
			} `json:"containerStatuses"`
		}
		if len(pod.Status) > 0 {
			if err := json.Unmarshal(pod.Status, &st); err != nil {
				return "", fmt.Errorf("restic: decode pod %s: %w", pod.Metadata.Name, err)
			}
		}
		if cs := st.ContainerStatuses; len(cs) == 1 && cs[0].State.Running != nil && (cs[0].Ready || !ready) {
			return pod.Metadata.Name, nil
		}
	}
	return "", nil
}

// platformOutcome reads how a part's container ended.
func platformOutcome(t terminated) reconcile.BackupObservation {
	obs := outcome(t)
	switch {
	case t.Reason == "OOMKilled":
	case t.ExitCode == 12:
		obs.Message = "the vault holds platform backups of this install made with another encryption key"
	case t.ExitCode == exitNotCopied:
		obs.Message = "there was no copy to upload"
	case obs.Reason == reconcile.ReasonUnreachable:
		// Also when "timeout" ended a try to open it, which looks like a signal.
	case t.ExitCode > 128:
		obs.Reason, obs.Message = reconcile.ReasonBackupFailed, fmt.Sprintf("it was stopped before it ended (exit code %d)", t.ExitCode)
	}
	return obs
}

// partExec runs a script in the part's waiting pod. Its arguments are part
// of a URL that the API server may log, so none may be a secret.
func (p *Provider) partExec(ctx context.Context, place, id string, part resource.PlatformPart, stdio kubernetes.ExecIO, script string, args ...string) error {
	// Running is enough: a slow node can fail the readiness check of a Job
	// that waits. Each script finds out itself whether it may work.
	pod, err := p.partPod(ctx, place, id, part, false)
	if err != nil {
		return err
	}
	if pod == "" {
		return fmt.Errorf("restic: the part %s has no running pod", part)
	}
	return p.cluster.ExecStream(ctx, place, pod, platformContainer, append([]string{"sh", "-c", script, "sh"}, args...), stdio)
}

// CopyPlatformPart implements reconcile.PlatformBackupRunner.
func (p *Provider) CopyPlatformPart(ctx context.Context, run reconcile.PlatformRun, part resource.PlatformPart) (reconcile.PlatformFiles, error) {
	if p.cluster == nil {
		return nil, reconcile.ErrBackupsUnsupported
	}
	if part == resource.PartHost {
		return nil, errors.New("restic: the host part is sent, not copied")
	}
	_, place, err := partOf(run, part)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := p.partExec(ctx, place, run.ID, part, kubernetes.ExecIO{Stdout: &out}, copyScript); err != nil {
		return nil, fmt.Errorf("restic: copy the part %s: %w", part, err)
	}
	return readSums(out.String())
}

// readSums reads sumsOf's output.
func readSums(s string) (reconcile.PlatformFiles, error) {
	files := reconcile.PlatformFiles{}
	for line := range strings.Lines(s) {
		sum, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "  ./")
		if !ok || !sumRE.MatchString(sum) || name == "" {
			return nil, errors.New("restic: the checksums of the files can't be read")
		}
		files[name] = sum
	}
	if len(files) == 0 {
		return nil, errors.New("restic: there are no files")
	}
	return files, nil
}

// SendPlatformHost implements reconcile.PlatformBackupRunner.
func (p *Provider) SendPlatformHost(ctx context.Context, run reconcile.PlatformRun, about reconcile.PlatformAbout, files []reconcile.PlatformFile) error {
	if p.cluster == nil {
		return reconcile.ErrBackupsUnsupported
	}
	if len(files) == 0 {
		return errors.New("restic: the host part has no files")
	}
	for _, part := range resource.PlatformParts() {
		if part != resource.PartHost && !sumRE.MatchString(about.Parts[part]) {
			return fmt.Errorf("restic: the part %s isn't in the vault, so the backup isn't whole", part)
		}
	}
	tag, err := platformTag(about)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range files {
		if !fileRE.MatchString(f.Name) || !sumRE.MatchString(f.SHA256) || seen[f.Name] {
			return fmt.Errorf("restic: the host file %q can't be sent: check its name and checksum", f.Name)
		}
		seen[f.Name] = true
		if err := p.sendFile(ctx, run.ID, f); err != nil {
			return fmt.Errorf("restic: send the host file %s: %w", f.Name, err)
		}
	}
	// Last, so an upload never starts with a file missing.
	if err := p.partExec(ctx, forgetNamespace, run.ID, resource.PartHost,
		kubernetes.ExecIO{Stdin: strings.NewReader(tag), StdinBytes: int64(len(tag))}, aboutScript, strconv.Itoa(len(tag))); err != nil {
		return fmt.Errorf("restic: say what the backup is: %w", err)
	}
	return nil
}

func (p *Provider) sendFile(ctx context.Context, id string, f reconcile.PlatformFile) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	at := "/scratch/state/"
	if f.Private {
		at = "/private/state/"
	}
	var out bytes.Buffer
	if err := p.partExec(ctx, forgetNamespace, id, resource.PartHost,
		kubernetes.ExecIO{Stdin: in, StdinBytes: f.SizeBytes, Stdout: &out},
		receiveScript, at+f.Name, strconv.FormatInt(f.SizeBytes, 10)); err != nil {
		return err
	}
	if sum, _, _ := strings.Cut(out.String(), " "); sum != f.SHA256 {
		return errors.New("what arrived isn't what was sent")
	}
	return nil
}

// platformTag is about as a tag on the host part's snapshot, like aboutTag.
func platformTag(about reconcile.PlatformAbout) (string, error) {
	b, err := json.Marshal(about)
	if err != nil {
		return "", fmt.Errorf("restic: encode what the backup is of: %w", err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	if len(s) > maxAbout {
		return "", errors.New("restic: what the backup is of is too long to keep with it")
	}
	return aboutPrefix + s, nil
}

// UploadPlatformPart implements reconcile.PlatformBackupRunner.
func (p *Provider) UploadPlatformPart(ctx context.Context, run reconcile.PlatformRun, part resource.PlatformPart) error {
	obs, err := p.ObservePlatformPart(ctx, run, part)
	if err != nil {
		return err
	}
	if obs.Done {
		return nil
	}
	// Asked again when it was started already: that changes nothing, and
	// "not ready" doesn't tell that from a slow node.
	_, place, err := partOf(run, part)
	if err != nil {
		return err
	}
	if err := p.partExec(ctx, place, run.ID, part, kubernetes.ExecIO{}, uploadScript); err != nil {
		return fmt.Errorf("restic: start the upload of the part %s: %w", part, err)
	}
	return nil
}

// RemovePlatform implements reconcile.PlatformBackupRunner.
func (p *Provider) RemovePlatform(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, errors.New("restic: removing a platform backup's Jobs takes its ID")
	}
	return p.remove(ctx, platformLabel, id)
}

// ForgetPlatform implements reconcile.PlatformBackupRunner.
func (p *Provider) ForgetPlatform(ctx context.Context, a reconcile.BackupAccess, install, id string) (bool, error) {
	if !installRE.MatchString(install) || !uuidRE.MatchString(id) {
		return false, errors.New("restic: deleting a platform backup takes the install's ID and its own")
	}
	return p.forget(ctx, a, platformFolder(install), install, id, platformForgetScript)
}
