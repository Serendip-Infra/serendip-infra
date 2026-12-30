package openbao

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/internal/helm"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The secret-files package (specs/036-workload-identity plan decision 6):
// the Secrets Store CSI driver, and OpenBao's provider for it (OpenBao's
// chart with only its CSI part on), in FilesNamespace. A pod with secret
// files mounts a CSI volume; the node's driver asks the provider, which
// signs in to OpenBao with a token for the pod's own ServiceAccount and
// writes the values as files in the pod's volume. No value is kept in a
// cluster Secret: syncSecret is off. Installed with Helm (ADR 0010), at
// the versions T001 checked (VERSIONS.md).

const (
	// FilesNamespace holds the package: both charts, and the CA its
	// provider trusts (CAConfigMapName).
	FilesNamespace = "serendip-secretfiles"
	// FilesCADir is where the provider's pods mount CAConfigMapName. A
	// SecretProviderClass names FilesCADir+"/ca.crt" as baoCACertPath.
	FilesCADir = "/serendip/ca"
	// FilesDriver is the CSI driver a pod's secret-files volume names.
	FilesDriver = "secrets-store.csi.k8s.io"

	filesDriverRelease   = "secrets-store-csi-driver"
	filesDriverChart     = "secrets-store-csi-driver"
	filesDriverRepo      = "https://kubernetes-sigs.github.io/secrets-store-csi-driver/charts"
	filesDriverVersion   = "1.6.2"
	filesProviderRelease = "openbao-csi-provider"
	filesProviderChart   = "openbao"
	filesProviderRepo    = "https://openbao.github.io/openbao-helm"
	filesProviderVersion = "0.30.8"
	// filesProviderFullname is the provider chart's fullnameOverride, so
	// its DaemonSet is "openbao-csi-provider" rather than the release's
	// name twice.
	filesProviderFullname = "openbao"
	// filesProvidersDir is where the driver looks for providers' sockets:
	// the driver chart's default. The provider chart's default differs,
	// and no mount works until they match (T001).
	filesProvidersDir = "/var/run/secrets-store-csi-providers"
	// filesCAVolume names the CA's volume in the provider's pods.
	filesCAVolume = "serendip-ca"

	// filesHelmTimeout bounds one release's install, including the
	// driver's CRD hook Job; filesUninstallTimeout one release's removal.
	filesHelmTimeout      = "10m"
	filesUninstallTimeout = "5m"

	filesNamespacePath = "/api/v1/namespaces/" + FilesNamespace
	filesDaemonSetPath = "/apis/apps/v1/namespaces/" + FilesNamespace + "/daemonsets/"

	// The provider chart's ClusterRoleBinding lets its pods create a token
	// for any ServiceAccount in the cluster. The chart has no value to
	// leave it out, and the provider doesn't use it: the driver passes
	// each pod's own token (tokenRequests), and T008 mounted and refreshed
	// files with it gone. So every pass deletes every ClusterRoleBinding
	// the provider's release made, found by the release's label so a
	// renamed one goes too; with the server off, that's the token grant
	// only. A chart apply puts it back (RP-219).
	filesClusterBindings    = "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings"
	filesProviderReleaseSel = "app.kubernetes.io/instance=" + filesProviderRelease
)

// filesDaemonSets are the package's two DaemonSets: one pod each per node.
var filesDaemonSets = []struct{ name, what string }{
	{filesDriverRelease, "the Secrets Store CSI driver"},
	{filesProviderFullname + "-csi-provider", "OpenBao's CSI provider"},
}

// The file refresh (plan decisions 5 and 6). The driver reads a mount's
// values again only when the kubelet republishes the volume, about every
// 90 s, and the poll interval has passed since its last read. So a
// change reaches the file within the interval plus one republish (T001:
// 134 s at 2 m, 93 s at 30 s; T016: 177 s at 2 m).
const (
	DefaultPollInterval = 2 * time.Minute
	MinPollInterval     = time.Minute
	MaxPollInterval     = time.Hour
	kubeletRepublish    = 90 * time.Second
)

// FileSettings are the package's settings: its file refresh. AKS's
// analogue is the Key Vault add-on's --enable-secret-rotation and
// --rotation-poll-interval. AKS ships rotation off; it's on here, since
// spec 036 requires rotation.
type FileSettings struct {
	Rotation FileRotation `json:"rotation"`
}

// FileRotation is the file refresh.
type FileRotation struct {
	// Enabled turns it on; default true. Off, a file keeps its value until
	// its pod restarts.
	Enabled *bool `json:"enabled,omitempty"`
	// PollInterval is how often the driver reads each mount's values
	// again: a duration such as "2m" or "90s", 1m to 1h; default 2m.
	PollInterval string `json:"pollInterval,omitempty"`
}

// fileSettings are FileSettings checked, with the defaults filled in.
type fileSettings struct {
	rotate bool
	every  time.Duration
}

// settingsShape is how a settings error describes what's taken.
const settingsShape = `settings are {"rotation": {"enabled": true or false, "pollInterval": "2m"}}`

func parseFileSettings(raw json.RawMessage) (fileSettings, error) {
	out := fileSettings{rotate: true, every: DefaultPollInterval}
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return out, nil
	}
	var s FileSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return out, fmt.Errorf("%s: %s", settingsShape, strings.TrimPrefix(err.Error(), "json: "))
	}
	if dec.More() {
		return out, errors.New(settingsShape + ": one JSON object only")
	}
	if s.Rotation.Enabled != nil {
		out.rotate = *s.Rotation.Enabled
	}
	if p := s.Rotation.PollInterval; p != "" {
		d, err := time.ParseDuration(p)
		switch {
		case err != nil:
			return out, fmt.Errorf("rotation.pollInterval: %q isn't a duration such as 2m or 90s", p)
		case d < MinPollInterval || d > MaxPollInterval:
			return out, fmt.Errorf("rotation.pollInterval: %s is outside 1m to 1h (a file changes within the interval plus about 90s, the kubelet's own refresh)", formatInterval(d))
		case d%time.Second != 0:
			return out, fmt.Errorf("rotation.pollInterval: %q: whole seconds only", p)
		}
		out.every = d
	}
	return out, nil
}

// document is s as FileSettings, every field stated.
func (s fileSettings) document() json.RawMessage {
	rotate := s.rotate
	b, _ := json.Marshal(FileSettings{Rotation: FileRotation{Enabled: &rotate, PollInterval: formatInterval(s.every)}})
	return b
}

// refresh says how a changed value reaches a mounted file.
func (s fileSettings) refresh() string {
	if !s.rotate {
		return "file refresh is off: a file keeps its value until its pod restarts"
	}
	return "files refresh within about " + formatBound(s.every+kubeletRepublish) + " of a change"
}

// formatBound writes d in hours, minutes and seconds, leaving out zero
// parts: 3m30s, 4m or 1h1m30s.
func formatBound(d time.Duration) string {
	out := ""
	if h := d / time.Hour; h > 0 {
		out += strconv.FormatInt(int64(h), 10) + "h"
	}
	if m := d % time.Hour / time.Minute; m > 0 {
		out += strconv.FormatInt(int64(m), 10) + "m"
	}
	if s := d % time.Minute / time.Second; s > 0 || out == "" {
		out += strconv.FormatInt(int64(s), 10) + "s"
	}
	return out
}

// formatInterval writes d in its largest whole unit: 1h, 2m or 90s.
func formatInterval(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	default:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
}

// filesRelease is one of the package's Helm releases.
type filesRelease struct {
	name, chart, repo, version, what string
	sets, strings                    []string
}

func (r filesRelease) args() []string {
	a := append([]string{"upgrade", "--install", r.name, r.chart}, helm.RepoChart(r.repo)...)
	a = append(a, "--version", r.version, "--namespace", FilesNamespace, "--timeout", filesHelmTimeout)
	for _, s := range r.sets {
		a = append(a, "--set", s)
	}
	for _, s := range r.strings {
		a = append(a, "--set-string", s)
	}
	return a
}

// filesReleases are the driver, with s's refresh, then the provider.
func filesReleases(s fileSettings) []filesRelease {
	return []filesRelease{
		{
			name: filesDriverRelease, chart: filesDriverChart, repo: filesDriverRepo, version: filesDriverVersion,
			what: "the Secrets Store CSI driver",
			sets: []string{
				// Values never land in a cluster Secret (spec 036 item 4).
				"syncSecret.enabled=false",
				"enableSecretRotation=" + strconv.FormatBool(s.rotate),
				// The kubelet gives the provider a token for the pod's
				// ServiceAccount with this audience, which only OpenBao's
				// roles accept.
				"tokenRequests[0].audience=" + workloadAudience,
				"linux.providersDir=" + filesProvidersDir,
			},
			strings: []string{"rotationPollInterval=" + formatInterval(s.every)},
		},
		{
			name: filesProviderRelease, chart: filesProviderChart, repo: filesProviderRepo, version: filesProviderVersion,
			what: "OpenBao's CSI provider",
			sets: []string{
				"fullnameOverride=" + filesProviderFullname,
				"server.enabled=false",
				// Without these the chart still makes the server's
				// ServiceAccount and binds it to system:auth-delegator,
				// unused (T008's render).
				"server.serviceAccount.create=false",
				"server.authDelegator.enabled=false",
				"injector.enabled=false",
				"csi.enabled=true",
				// No agent sidecar: the provider talks to OpenBao itself.
				"csi.agent.enabled=false",
				"csi.daemonSet.providersDir=" + filesProvidersDir,
				"csi.volumes[0].name=" + filesCAVolume,
				"csi.volumes[0].configMap.name=" + CAConfigMapName,
				"csi.volumeMounts[0].name=" + filesCAVolume,
				"csi.volumeMounts[0].mountPath=" + FilesCADir,
				"csi.volumeMounts[0].readOnly=true",
			},
		},
	}
}

// filesFingerprint is what a full install with s applies.
func filesFingerprint(s fileSettings) string {
	// What's installed: each chart, its version and its values. Not the
	// command, whose repository-list path differs per process.
	h := sha256.New()
	for _, r := range filesReleases(s) {
		parts := append([]string{r.name, r.chart, r.repo, r.version}, r.sets...)
		parts = append(append(parts, "\x01"), r.strings...)
		h.Write([]byte(strings.Join(parts, "\x00") + "\x00\x00"))
	}
	return "secretfiles-" + hex.EncodeToString(h.Sum(nil)[:8])
}

// FilesInstaller installs and removes the secret-files package. It's a
// reconcile.PackageInstaller that takes settings (reconcile.PackageSettings).
// Core runs one job at a time per package, so its Install and Uninstall
// never overlap.
type FilesInstaller struct {
	run    helm.Runner
	client *kubernetes.Client
}

var (
	_ reconcile.PackageInstaller = (*FilesInstaller)(nil)
	_ reconcile.PackageSettings  = (*FilesInstaller)(nil)
)

// NewFilesInstaller builds a FilesInstaller, failing fast if `helm` isn't
// on $PATH (ADR 0010).
func NewFilesInstaller(client *kubernetes.Client, kubeconfigPath string) (*FilesInstaller, error) {
	if err := helm.CheckAvailable(); err != nil {
		return nil, fmt.Errorf("openbao secret files: %w", err)
	}
	return newFilesInstaller(helm.WithKubeconfig(helm.Run, kubeconfigPath), client), nil
}

func newFilesInstaller(run helm.Runner, client *kubernetes.Client) *FilesInstaller {
	return &FilesInstaller{run: run, client: client}
}

// Settings checks raw and returns the settings in effect, every field
// stated.
func (i *FilesInstaller) Settings(raw json.RawMessage) (json.RawMessage, error) {
	s, err := parseFileSettings(raw)
	if err != nil {
		return nil, err
	}
	return s.document(), nil
}

// Install brings the package towards installed with inst's settings. It
// applies the namespace and the CA ConfigMap every time (a no-op when
// unchanged), and both charts when what it applies differs from
// inst.Status.Applied or a DaemonSet is missing. A changed setting
// restarts the driver's pods but no workload's, and mounts in place keep
// working (T001).
func (i *FilesInstaller) Install(ctx context.Context, inst resource.ProviderInstance) (reconcile.PackageState, error) {
	s, err := parseFileSettings(inst.Spec.Settings)
	if err != nil {
		return reconcile.PackageState{}, fmt.Errorf("openbao secret files: settings: %w", err)
	}
	if terminating, err := i.terminating(ctx); err != nil || terminating {
		return reconcile.PackageState{Message: "the previous removal is still deleting the package's namespace"}, err
	}
	ca, err := i.issuedCA(ctx)
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if _, err := i.client.Apply(ctx, filesNamespacePath, filesNamespace(), kubernetes.FieldManager); err != nil {
		return reconcile.PackageState{}, fmt.Errorf("openbao secret files: apply namespace %s: %w", FilesNamespace, err)
	}
	// Before the provider's pods, which mount it.
	if err := applyCAConfigMap(ctx, i.client, FilesNamespace, ca); err != nil {
		return reconcile.PackageState{}, err
	}
	want := filesFingerprint(s)
	sets, err := i.daemonSets(ctx)
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if inst.Status.Applied != want || anyMissing(sets) {
		for _, r := range filesReleases(s) {
			if err := i.helmInstall(ctx, r); err != nil {
				// A failed apply can still have bound the grant.
				if derr := i.dropTokenGrant(ctx); derr != nil {
					log.Printf("openbao secret files: %v", derr)
				}
				return reconcile.PackageState{}, fmt.Errorf("openbao secret files: install %s: %w", r.what, err)
			}
		}
		if sets, err = i.daemonSets(ctx); err != nil {
			return reconcile.PackageState{}, err
		}
	}
	if err := i.dropTokenGrant(ctx); err != nil {
		return reconcile.PackageState{}, err
	}
	msg, ready := filesReadiness(sets, s)
	return reconcile.PackageState{Ready: ready, Message: msg, Applied: want}, nil
}

// issuedCA is the CA OpenBao's certificate chains to. Not issued yet, the
// Secrets setup hasn't finished: the install waits for the platform.
func (i *FilesInstaller) issuedCA(ctx context.Context) (string, error) {
	sec, err := readTLSSecret(ctx, i.client)
	switch {
	case errors.Is(err, kubernetes.ErrNotFound):
		return "", fmt.Errorf("%w: OpenBao's certificate isn't issued yet", reconcile.ErrProviderNotReady)
	case err != nil:
		return "", fmt.Errorf("openbao secret files: read Secret %s: %w", TLSSecretName, err)
	case !sec.issued():
		return "", fmt.Errorf("%w: OpenBao's certificate isn't issued yet", reconcile.ErrProviderNotReady)
	}
	return string(sec.ca), nil
}

// dropTokenGrant deletes the ClusterRoleBindings the provider's release
// made (filesClusterBindings): one LIST, and a DELETE only after a chart
// apply put the grant back.
func (i *FilesInstaller) dropTokenGrant(ctx context.Context) error {
	bindings, err := i.client.List(ctx, filesClusterBindings+"?labelSelector="+url.QueryEscape(filesProviderReleaseSel))
	var se *kubernetes.StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("openbao secret files: find the provider's cluster-wide token grant: %w", err)
	}
	for _, b := range bindings {
		if err := i.client.Delete(ctx, filesClusterBindings+"/"+b.Metadata.Name); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("openbao secret files: remove the provider's cluster-wide token grant %s: %w", b.Metadata.Name, err)
		}
	}
	return nil
}

// helmInstall runs r's install. A release left locked mid-operation (a
// process stopped half-way) is recovered once, then installed again.
func (i *FilesInstaller) helmInstall(ctx context.Context, r filesRelease) error {
	out, err := i.run(ctx, r.args()...)
	if !helm.IsBusy(out, err) {
		return err
	}
	did, rerr := helm.RecoverPending(ctx, i.run, r.name, FilesNamespace, filesHelmTimeout)
	if rerr != nil {
		return fmt.Errorf("%w; recovering the release left mid-operation: %v", err, rerr)
	}
	log.Printf("openbao secret files: release %s was left mid-operation: %s", r.name, did)
	_, err = i.run(ctx, r.args()...)
	return err
}

// daemonSetState is one of the package's DaemonSets as read.
type daemonSetState struct {
	what      string
	missing   bool
	current   bool // the controller has seen its latest spec
	desired   int
	available int
}

func anyMissing(sets []daemonSetState) bool {
	for _, d := range sets {
		if d.missing {
			return true
		}
	}
	return false
}

func (i *FilesInstaller) daemonSets(ctx context.Context) ([]daemonSetState, error) {
	out := make([]daemonSetState, 0, len(filesDaemonSets))
	for _, ds := range filesDaemonSets {
		st := daemonSetState{what: ds.what}
		obj, err := i.client.Get(ctx, filesDaemonSetPath+ds.name)
		switch {
		case errors.Is(err, kubernetes.ErrNotFound):
			st.missing = true
		case err != nil:
			return nil, fmt.Errorf("openbao secret files: read DaemonSet %s: %w", ds.name, err)
		default:
			var s struct {
				ObservedGeneration     int64 `json:"observedGeneration"`
				DesiredNumberScheduled int   `json:"desiredNumberScheduled"`
				NumberAvailable        int   `json:"numberAvailable"`
			}
			if len(obj.Status) > 0 {
				if err := json.Unmarshal(obj.Status, &s); err != nil {
					return nil, fmt.Errorf("openbao secret files: read DaemonSet %s's status: %w", ds.name, err)
				}
			}
			st.current = s.ObservedGeneration >= obj.Metadata.Generation
			st.desired, st.available = s.DesiredNumberScheduled, s.NumberAvailable
		}
		out = append(out, st)
	}
	return out, nil
}

// filesReadiness is the package's state: Ready once both DaemonSets run
// their latest spec on at least one node. Nodes without them are named
// by count: their pods can't mount secret files yet.
func filesReadiness(sets []daemonSetState, s fileSettings) (string, bool) {
	nodes, desired := -1, 0
	for _, d := range sets {
		switch {
		case d.missing:
			return d.what + " isn't installed yet", false
		case !d.current || d.available == 0:
			return "starting " + d.what, false
		}
		if nodes < 0 || d.available < nodes {
			nodes = d.available
		}
		desired = max(desired, d.desired)
	}
	if nodes < desired {
		return fmt.Sprintf("running on %d of %d nodes, so pods on the others can't mount secret files yet; %s", nodes, desired, s.refresh()), true
	}
	return "pods can mount secret files; " + s.refresh(), true
}

// terminating says whether the namespace is still being deleted by an
// earlier removal: applying into it would fail until it's gone.
func (i *FilesInstaller) terminating(ctx context.Context) (bool, error) {
	ns, err := i.client.Get(ctx, filesNamespacePath)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("openbao secret files: read namespace %s: %w", FilesNamespace, err)
	}
	return ns.Metadata.DeletionTimestamp != "", nil
}

func filesNamespace() kubernetes.Object {
	return kubernetes.Object{
		APIVersion: "v1", Kind: "Namespace",
		Metadata: kubernetes.ObjectMeta{Name: FilesNamespace, Labels: map[string]string{"app.kubernetes.io/managed-by": "serendip"}},
	}
}

// maxPodsNamed bounds how many pods a refused removal names.
const maxPodsNamed = 5

// Uninstall removes the package: both releases, then its namespace. The
// charts' CRDs stay, as Helm leaves them. Core refuses the removal while a
// Deployment has secret files; this also waits for every pod that still
// mounts a secret-files volume to go, because a pod whose driver is gone
// can't unmount it and sticks in Terminating (T001).
func (i *FilesInstaller) Uninstall(ctx context.Context, _ string) error {
	pods, err := i.mountingPods(ctx)
	if err != nil {
		return err
	}
	if len(pods) > 0 {
		named := pods[:min(len(pods), maxPodsNamed)]
		more := ""
		if len(pods) > len(named) {
			more = fmt.Sprintf(" and %d more", len(pods)-len(named))
		}
		return fmt.Errorf("openbao secret files: %d pods still mount secret files (%s%s); the package is removed once they have stopped",
			len(pods), strings.Join(named, ", "), more)
	}
	for _, r := range []string{filesProviderRelease, filesDriverRelease} {
		if _, err := i.run(ctx, "uninstall", r, "--namespace", FilesNamespace,
			"--ignore-not-found", "--wait", "--timeout", filesUninstallTimeout); err != nil {
			return fmt.Errorf("openbao secret files: uninstall %s: %w", r, err)
		}
	}
	if err := i.client.Delete(ctx, filesNamespacePath); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("openbao secret files: delete namespace %s: %w", FilesNamespace, err)
	}
	return nil
}

// mountingPods are the pods, in every namespace, with a volume of the
// secret-files driver, as "namespace/name". A pod that has finished
// (Succeeded or Failed) has had its volumes torn down.
func (i *FilesInstaller) mountingPods(ctx context.Context) ([]string, error) {
	pods, err := i.client.List(ctx, "/api/v1/pods")
	if err != nil {
		return nil, fmt.Errorf("openbao secret files: list pods: %w", err)
	}
	var out []string
	for _, p := range pods {
		var spec struct {
			Volumes []struct {
				CSI *struct {
					Driver string `json:"driver"`
				} `json:"csi"`
			} `json:"volumes"`
		}
		var status struct {
			Phase string `json:"phase"`
		}
		if len(p.Spec) > 0 && json.Unmarshal(p.Spec, &spec) != nil {
			continue
		}
		if len(p.Status) > 0 && json.Unmarshal(p.Status, &status) == nil && (status.Phase == "Succeeded" || status.Phase == "Failed") {
			continue
		}
		for _, v := range spec.Volumes {
			if v.CSI != nil && v.CSI.Driver == FilesDriver {
				out = append(out, p.Metadata.Namespace+"/"+p.Metadata.Name)
				break
			}
		}
	}
	return out, nil
}

// CAChanged applies the CA ConfigMap with ca while the package's
// namespace exists, so its provider trusts a changed CA without waiting
// for the next resync (a T005 contract-guardian finding). CertReloader
// calls it, and its first check does at start. Without the package there
// is nothing to do; a failure is logged, and the next install pass
// applies it again.
func (i *FilesInstaller) CAChanged(ca string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := i.client.Get(ctx, filesNamespacePath); errors.Is(err, kubernetes.ErrNotFound) {
		return
	} else if err != nil {
		log.Printf("openbao secret files: the CA changed, but namespace %s couldn't be read; the next install pass applies it: %v", FilesNamespace, err)
		return
	}
	if err := applyCAConfigMap(ctx, i.client, FilesNamespace, ca); err != nil {
		log.Printf("openbao secret files: the CA changed, but its ConfigMap wasn't applied; the next install pass applies it: %v", err)
	}
}

// Waiting says what holds the install up (reconcile.PackageWaiter).
func (i *FilesInstaller) Waiting(ctx context.Context) (string, error) {
	return kubernetes.WaitingFor(ctx, i.client, FilesNamespace)
}
