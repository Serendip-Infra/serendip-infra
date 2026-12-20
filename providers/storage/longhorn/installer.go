package longhorn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/internal/helm"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// Namespace holds the package.
	Namespace = "longhorn-system"
	// Copies of each volume (ADR 0002).
	Copies = 2
	// MinNodes is how many ready nodes the package needs: with two, losing
	// one leaves nowhere to make the second copy again.
	MinNodes = 3

	release      = "longhorn"
	chartRepo    = "https://charts.longhorn.io"
	chartVersion = "1.13.1"

	helmTimeout = "10m"

	namespacePath  = "/api/v1/namespaces/" + Namespace
	daemonSetsPath = "/apis/apps/v1/namespaces/" + Namespace + "/daemonsets/"
	classPath      = "/apis/storage.k8s.io/v1/storageclasses/"
	flagPath       = apiPath + "/settings/deleting-confirmation-flag"

	managedLabel = "app.kubernetes.io/managed-by"
	managedBy    = "serendip"
)

// values are what the trial ran with (profiles/small-3/bench/longhorn),
// as Helm's --set-json takes them.
var values = []string{
	`persistence.defaultClass=false`, // local storage stays the default
	`persistence.defaultClassReplicaCount=2`,
	`csi.attacherReplicaCount=1`,
	`csi.provisionerReplicaCount=1`,
	`csi.resizerReplicaCount=1`,
	`csi.snapshotterReplicaCount=1`,
	`longhornUI.replicas=0`,
	`defaultSettings.defaultReplicaCount="{\"v1\":\"2\",\"v2\":\"2\"}"`,
	`defaultSettings.guaranteedInstanceManagerCPU="{\"v1\":\"5\",\"v2\":\"5\"}"`,
	`defaultSettings.concurrentReplicaRebuildPerNodeLimit=1`,
	// Without it a dead node's pod keeps the volume, and the app never moves.
	`defaultSettings.nodeDownPodDeletionPolicy="delete-both-statefulset-and-deployment-pod"`,
	`defaultSettings.allowCollectingLonghornUsageMetrics=false`,
	`defaultSettings.upgradeChecker=false`,
}

// fingerprint is what a full install applies.
func fingerprint() string {
	h := sha256.Sum256([]byte(chartRepo + "\x00" + chartVersion + "\x00" + strings.Join(values, "\x00")))
	return "longhorn-" + hex.EncodeToString(h[:8])
}

// daemonSets run on every node: the manager, and the driver that mounts
// volumes, which the manager makes once it's up.
var daemonSets = []struct{ name, what string }{
	{"longhorn-manager", "the storage manager"},
	{"longhorn-csi-plugin", "the part that mounts volumes"},
}

// Installer installs and removes the package. Core runs one job at a time
// per package, so Install and Uninstall never overlap.
type Installer struct {
	run    helm.Runner
	client *kubernetes.Client
	links  LinkSpeeds
	now    func() time.Time

	mu    sync.Mutex
	space reconcile.StorageSpace // the last one read
	// spaceGen goes up when the package is installed or removed.
	spaceGen int
}

var (
	_ reconcile.PackageInstaller = (*Installer)(nil)
	_ reconcile.PackageSpace     = (*Installer)(nil)
)

// NewInstaller builds an Installer, failing fast if `helm` isn't on $PATH
// (ADR 0010). links may be nil.
func NewInstaller(client *kubernetes.Client, kubeconfigPath string, links LinkSpeeds) (*Installer, error) {
	if err := helm.CheckAvailable(); err != nil {
		return nil, fmt.Errorf("longhorn: %w", err)
	}
	return newInstaller(helm.WithKubeconfig(helm.Run, kubeconfigPath), client, links), nil
}

func newInstaller(run helm.Runner, client *kubernetes.Client, links LinkSpeeds) *Installer {
	return &Installer{run: run, client: client, links: links, now: time.Now}
}

// Fits says why the cluster can't take the package, or nil.
func (i *Installer) Fits(ctx context.Context) error {
	nodes, err := i.nodes(ctx)
	if err != nil {
		log.Printf("longhorn: does it fit: %v", err)
		return errors.New("the cluster's nodes couldn't be read now; try again")
	}
	n := len(usableNodes(nodes))
	if n >= MinNodes {
		return nil
	}
	return fmt.Errorf("it needs %d ready nodes that take workloads, and this cluster has %d. With fewer, a lost node leaves nowhere to make the second copy again; use local storage with backups", MinNodes, n)
}

// errNotOurs refuses to take over, or remove, an install someone else made.
var errNotOurs = errors.New("longhorn: the namespace " + Namespace + " exists and Serendip didn't make it, so what's in it is left alone")

// namespace reports whether the package's namespace exists, whether it's
// being deleted, and an error if it isn't Serendip's.
func (i *Installer) namespace(ctx context.Context) (exists, going bool, err error) {
	ns, err := i.client.Get(ctx, namespacePath)
	switch {
	case errors.Is(err, kubernetes.ErrNotFound):
		return false, false, nil
	case err != nil:
		return false, false, fmt.Errorf("longhorn: read namespace %s: %w", Namespace, err)
	case ns.Metadata.Labels[managedLabel] != managedBy:
		return true, false, errNotOurs
	}
	return true, ns.Metadata.DeletionTimestamp != "", nil
}

// Install brings the package towards installed: the chart when what it
// applies has changed or a part is missing, then the state of its parts.
func (i *Installer) Install(ctx context.Context, inst resource.ProviderInstance) (reconcile.PackageState, error) {
	exists, going, err := i.namespace(ctx)
	if errors.Is(err, errNotOurs) {
		return reconcile.PackageState{Message: "Longhorn's namespace (" + Namespace + ") is already in this cluster, and Serendip didn't make it. Serendip won't take it over; remove it first"}, nil
	}
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if going {
		return reconcile.PackageState{Message: "the previous removal is still deleting the package's namespace"}, nil
	}
	// An uninstall cut short leaves the flag set, and with it anyone's
	// "helm uninstall" would erase every volume.
	if err := i.confirmRemoval(ctx, false); err != nil {
		return reconcile.PackageState{}, err
	}
	want := fingerprint()
	msg, ready, missing, err := i.state(ctx)
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if !exists || inst.Status.Applied != want || missing {
		if _, err := i.client.Apply(ctx, namespacePath, kubernetes.Object{APIVersion: "v1", Kind: "Namespace",
			Metadata: kubernetes.ObjectMeta{Name: Namespace, Labels: map[string]string{managedLabel: managedBy}}}, kubernetes.FieldManager); err != nil {
			return reconcile.PackageState{}, fmt.Errorf("longhorn: apply namespace %s: %w", Namespace, err)
		}
		if err := i.helmInstall(ctx); err != nil {
			return reconcile.PackageState{}, fmt.Errorf("longhorn: install: %w", err)
		}
		i.forgetSpace()
		if msg, ready, _, err = i.state(ctx); err != nil {
			return reconcile.PackageState{}, err
		}
	}
	if ready {
		nodes, err := i.nodes(ctx)
		if err != nil {
			return reconcile.PackageState{}, err
		}
		if n := len(usableNodes(nodes)); n < MinNodes {
			msg += fmt.Sprintf(". Only %d nodes take workloads now: if one more is lost, there may be nowhere to make a second copy again", n)
		}
	}
	return reconcile.PackageState{Ready: ready, Message: msg, Applied: want}, nil
}

func (i *Installer) helmInstall(ctx context.Context) error {
	args := append([]string{"upgrade", "--install", release, "longhorn"}, helm.RepoChart(chartRepo)...)
	args = append(args, "--version", chartVersion, "--namespace", Namespace, "--timeout", helmTimeout)
	for _, v := range values {
		args = append(args, "--set-json", v)
	}
	out, err := i.run(ctx, args...)
	if !helm.IsBusy(out, err) {
		return err
	}
	did, rerr := helm.RecoverPending(ctx, i.run, release, Namespace, helmTimeout)
	if rerr != nil {
		return fmt.Errorf("%w; recovering the release left mid-operation: %v", err, rerr)
	}
	log.Printf("longhorn: the release was left mid-operation: %s", did)
	_, err = i.run(ctx, args...)
	return err
}

// state is how the package's parts are doing. missing says the chart has to
// be applied again: the driver's own absence doesn't, since the manager
// makes it.
func (i *Installer) state(ctx context.Context) (msg string, ready, missing bool, err error) {
	on, of := -1, 0
	for n, ds := range daemonSets {
		obj, err := i.client.Get(ctx, daemonSetsPath+ds.name)
		if errors.Is(err, kubernetes.ErrNotFound) {
			return "starting " + ds.what + hostHint, false, n == 0, nil
		}
		if err != nil {
			return "", false, false, fmt.Errorf("longhorn: read DaemonSet %s: %w", ds.name, err)
		}
		var st struct {
			Observed  int64 `json:"observedGeneration"`
			Desired   int   `json:"desiredNumberScheduled"`
			Available int   `json:"numberAvailable"`
		}
		if err := decode(obj, nil, &st); err != nil {
			return "", false, false, err
		}
		if st.Observed < obj.Metadata.Generation || st.Available < min(Copies, max(st.Desired, 1)) {
			return fmt.Sprintf("starting %s (%d of %d nodes)", ds.what, st.Available, st.Desired) + hostHint, false, false, nil
		}
		if on < 0 || st.Available < on {
			on = st.Available
		}
		of = max(of, st.Desired)
	}
	if _, err := i.client.Get(ctx, classPath+className); errors.Is(err, kubernetes.ErrNotFound) {
		return "starting: its storage class isn't there yet", false, false, nil
	} else if err != nil {
		return "", false, false, fmt.Errorf("longhorn: read its storage class: %w", err)
	}
	if on < of {
		return fmt.Sprintf("volumes can be kept on several nodes; it's running on %d of %d, and an app with one can't run on the others yet", on, of), true, false, nil
	}
	return fmt.Sprintf("volumes can be kept on several nodes, %d copies of each", Copies), true, false, nil
}

const hostHint = ". Every node needs iscsid: apply the topology plan prepareReplicatedStorage, which waits for a person under Topology plans. " +
	"A node with no such plan may need a newer agent, or the package open-iscsi"

// Uninstall removes the package. Core refuses it while a Volume is on
// replicated storage; this also refuses while the cluster has any volume
// of it, whoever made it, since removing the package erases them.
func (i *Installer) Uninstall(ctx context.Context, _ string) error {
	exists, going, err := i.namespace(ctx)
	if errors.Is(err, errNotOurs) || (err == nil && !exists) {
		return nil // nothing of ours
	}
	if err != nil {
		return err
	}
	if going {
		return errors.New("longhorn: its namespace is still being deleted")
	}
	left, err := i.volumesLeft(ctx)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		named := left[:min(len(left), 5)]
		return fmt.Errorf("longhorn: %d volumes are still on it (%s); removing it would erase them, so it waits until they're deleted", len(left), strings.Join(named, ", "))
	}
	if err := i.forgetGoneNodes(ctx); err != nil {
		return err
	}
	if err := i.confirmRemoval(ctx, true); err != nil {
		return err
	}
	if _, err := i.run(ctx, "uninstall", release, "--namespace", Namespace, "--ignore-not-found", "--wait", "--timeout", helmTimeout); err != nil {
		return fmt.Errorf("longhorn: uninstall: %w", err)
	}
	i.forgetSpace()
	// The uninstall leaves these two (T002).
	for _, path := range []string{classPath + "longhorn-static", namespacePath} {
		if err := i.client.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: delete %s: %w", path, err)
		}
	}
	return nil
}

// volumesLeft names the cluster's volumes that are on the package, by their
// claim where they have one.
func (i *Installer) volumesLeft(ctx context.Context) ([]string, error) {
	names := map[string]string{}
	own, err := i.list(ctx, apiPath+"/volumes")
	if err != nil {
		return nil, fmt.Errorf("longhorn: list its volumes: %w", err)
	}
	for _, o := range own {
		names[o.Metadata.Name] = o.Metadata.Name
	}
	pvs, err := i.client.List(ctx, "/api/v1/persistentvolumes")
	if err != nil {
		return nil, fmt.Errorf("longhorn: list the cluster's volumes: %w", err)
	}
	for _, o := range pvs {
		var spec struct {
			CSI struct {
				Driver string `json:"driver"`
			} `json:"csi"`
			ClaimRef struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"claimRef"`
		}
		if err := decode(o, &spec, nil); err != nil {
			return nil, err
		}
		if spec.CSI.Driver == Driver {
			names[o.Metadata.Name] = spec.ClaimRef.Namespace + "/" + spec.ClaimRef.Name
		}
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}

// list is the items at one of the package's own paths, none once its
// resource types are gone.
func (i *Installer) list(ctx context.Context, path string) ([]kubernetes.Object, error) {
	items, err := i.client.List(ctx, path)
	if se, ok := errors.AsType[*kubernetes.StatusError](err); errors.Is(err, kubernetes.ErrNotFound) || (ok && se.Code == http.StatusNotFound) {
		return nil, nil
	}
	return items, err
}

// forgetGoneNodes deletes the package's records of machines that left the
// cluster. Its uninstall would otherwise try for ever: its own webhook
// refuses to delete one until scheduling on it is off (T002).
func (i *Installer) forgetGoneNodes(ctx context.Context) error {
	records, err := i.list(ctx, apiPath+"/nodes")
	if err != nil {
		return fmt.Errorf("longhorn: list its nodes: %w", err)
	}
	for _, r := range records {
		_, err := i.client.Get(ctx, "/api/v1/nodes/"+r.Metadata.Name)
		if err == nil {
			continue
		}
		if !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: read node %s: %w", r.Metadata.Name, err)
		}
		path := apiPath + "/nodes/" + r.Metadata.Name
		if _, err := i.client.Patch(ctx, path, map[string]any{"spec": map[string]any{"allowScheduling": false}}); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: turn off its record of node %s, which is gone: %w", r.Metadata.Name, err)
		}
		if err := i.client.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: delete its record of node %s, which is gone: %w", r.Metadata.Name, err)
		}
	}
	return nil
}

// confirmRemoval sets the flag without which the package refuses to be
// uninstalled. Not there, there's nothing to set.
func (i *Installer) confirmRemoval(ctx context.Context, on bool) error {
	raw, err := i.client.GetRaw(ctx, flagPath)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("longhorn: read its removal flag: %w", err)
	}
	var cur struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &cur); err != nil {
		return fmt.Errorf("longhorn: decode its removal flag: %w", err)
	}
	if cur.Value == fmt.Sprint(on) {
		return nil
	}
	if _, err := i.client.Patch(ctx, flagPath, map[string]any{"value": fmt.Sprint(on)}); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("longhorn: set its removal flag: %w", err)
	}
	return nil
}

// nodes are the cluster's.
func (i *Installer) nodes(ctx context.Context) ([]node, error) {
	items, err := i.client.List(ctx, "/api/v1/nodes")
	if err != nil {
		return nil, fmt.Errorf("the cluster's nodes can't be read: %w", err)
	}
	out := make([]node, 0, len(items))
	for _, o := range items {
		n, err := readNode(o)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	slices.SortFunc(out, func(a, b node) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// node is what the package needs to know of a machine.
type node struct {
	name        string
	ready       bool
	usable      bool // ready, and takes ordinary workloads
	cpus        int64
	memoryBytes int64
}

func readNode(o kubernetes.Object) (node, error) {
	var spec struct {
		Unschedulable bool `json:"unschedulable"`
		Taints        []struct {
			Effect string `json:"effect"`
		} `json:"taints"`
	}
	var st struct {
		Capacity   map[string]json.RawMessage `json:"capacity"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	}
	if err := decode(o, &spec, &st); err != nil {
		return node{}, err
	}
	n := node{name: o.Metadata.Name, cpus: wholeCPUs(st.Capacity["cpu"]), memoryBytes: kibibytes(st.Capacity["memory"])}
	for _, c := range st.Conditions {
		n.ready = n.ready || (c.Type == "Ready" && c.Status == "True")
	}
	n.usable = n.ready && !spec.Unschedulable
	for _, t := range spec.Taints {
		n.usable = n.usable && t.Effect != "NoSchedule" && t.Effect != "NoExecute"
	}
	return n, nil
}

func usableNodes(nodes []node) []node {
	return slices.DeleteFunc(slices.Clone(nodes), func(n node) bool { return !n.usable })
}
