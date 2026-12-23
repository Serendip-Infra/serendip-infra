// Package kubernetes is the Compute capability's default provider (spec
// 031 plan decision 15): reconcile.NodeCluster over the Kubernetes API,
// through providers/kubernetes's client (no new dependency).
//
// Capability: compute. It installs nothing, so it costs nothing beyond
// serendipd's own reads (requirements: none; measured with the rest of
// the node reads in T027). Health: the API server's, as every Kubernetes
// provider's. Upgrades: it reads the core/v1, apps/v1 and policy/v1 APIs
// only, stable since Kubernetes 1.21 (VERSIONS.md).
package kubernetes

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

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	kube "github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Labels and annotations read (VERSIONS.md).
const (
	labelHostname        = "kubernetes.io/hostname"
	labelRolePrefix      = "node-role.kubernetes.io/"
	roleControlPlane     = "control-plane"
	roleMaster           = "master"
	roleEtcd             = "etcd"
	labelPodTemplateHash = "pod-template-hash"
	annotationMirror     = "kubernetes.io/config.mirror"
)

// Config says which objects are Serendip's.
type Config struct {
	// PlatformNamespaces maps each platform namespace to the packages
	// that own it (kube-system's name included). Workloads there are the
	// platform's.
	PlatformNamespaces map[string][]string
	// ManagedLabels are label keys that mark an object Serendip manages
	// outside the platform namespaces (a Component's workloads). A
	// namespace carrying one makes everything inside it Serendip's.
	ManagedLabels []string
	// ComponentLabel is the label key whose value names the Component a
	// workload runs (one of ManagedLabels). Empty: ComponentWorkloads
	// can't tell Components apart and answers an error.
	ComponentLabel string
}

// Provider implements reconcile.NodeCluster.
type Provider struct {
	client *kube.Client
	cfg    Config
	// The DNS check (RefreshWatchers): asked dnsTries times, dnsWait
	// apart, as the cluster's DNS takes a moment to see a new Service;
	// few, as the pass runs on the engine's goroutine and the runner
	// asks again on its next pass.
	dnsTries int
	dnsWait  time.Duration
	lookup   func(ctx context.Context, addr, host string) (bool, error)
	now      func() time.Time
}

var _ reconcile.NodeCluster = (*Provider)(nil)

// NewProvider returns a Provider over client.
func NewProvider(client *kube.Client, cfg Config) *Provider {
	return &Provider{client: client, cfg: cfg,
		dnsTries: 3, dnsWait: time.Second, lookup: lookupDNS, now: time.Now}
}

// Wire shapes: only the fields read.
type (
	condition struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}
	nodeSpec struct {
		Unschedulable bool `json:"unschedulable"`
	}
	nodeStatus struct {
		Conditions []condition `json:"conditions"`
		Addresses  []struct {
			Type    string `json:"type"`
			Address string `json:"address"`
		} `json:"addresses"`
		NodeInfo struct {
			KubeletVersion string `json:"kubeletVersion"`
			OSImage        string `json:"osImage"`
			KernelVersion  string `json:"kernelVersion"`
			Architecture   string `json:"architecture"`
		} `json:"nodeInfo"`
		Capacity    map[string]string `json:"capacity"`
		Allocatable map[string]string `json:"allocatable"`
	}
	podSpec struct {
		NodeName string `json:"nodeName"`
		Volumes  []struct {
			Name                  string `json:"name"`
			PersistentVolumeClaim *struct {
				ClaimName string `json:"claimName"`
			} `json:"persistentVolumeClaim"`
			// An ephemeral volume's claim is <pod>-<volume>.
			Ephemeral json.RawMessage `json:"ephemeral"`
		} `json:"volumes"`
	}
	podStatus struct {
		Phase      string      `json:"phase"`
		Conditions []condition `json:"conditions"`
	}
	volumeSpec struct {
		ClaimRef *struct {
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
		} `json:"claimRef"`
		NodeAffinity struct {
			Required struct {
				NodeSelectorTerms []struct {
					MatchExpressions []struct {
						Key      string   `json:"key"`
						Operator string   `json:"operator"`
						Values   []string `json:"values"`
					} `json:"matchExpressions"`
				} `json:"nodeSelectorTerms"`
			} `json:"required"`
		} `json:"nodeAffinity"`
	}
	volumeStatus struct {
		Phase string `json:"phase"`
	}
)

// decode reads a raw spec or status; an absent one leaves into zero.
func decode(raw json.RawMessage, into any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, into)
}

// Nodes lists the cluster's machines.
func (p *Provider) Nodes(ctx context.Context) ([]reconcile.ClusterNode, error) {
	items, err := p.client.List(ctx, "/api/v1/nodes")
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	out := make([]reconcile.ClusterNode, 0, len(items))
	for _, o := range items {
		n, err := clusterNode(o)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func clusterNode(o kube.Object) (reconcile.ClusterNode, error) {
	var spec nodeSpec
	var st nodeStatus
	if err := decode(o.Spec, &spec); err != nil {
		return reconcile.ClusterNode{}, fmt.Errorf("decode node %s: %w", o.Metadata.Name, err)
	}
	if err := decode(o.Status, &st); err != nil {
		return reconcile.ClusterNode{}, fmt.Errorf("decode node %s: %w", o.Metadata.Name, err)
	}
	n := reconcile.ClusterNode{
		Name: o.Metadata.Name, UID: o.Metadata.UID,
		Version: st.NodeInfo.KubeletVersion, Unschedulable: spec.Unschedulable,
		OS: st.NodeInfo.OSImage, Kernel: st.NodeInfo.KernelVersion, Arch: st.NodeInfo.Architecture,
		CPUMillicores:     quantity(st.Capacity["cpu"], 1000),
		AllocatableMemory: quantity(st.Allocatable["memory"], 1),
		MemoryCapacity:    quantity(st.Capacity["memory"], 1),
		DiskCapacity:      quantity(st.Capacity["ephemeral-storage"], 1),
	}
	for k := range o.Metadata.Labels {
		role, ok := strings.CutPrefix(k, labelRolePrefix)
		switch {
		case !ok:
		case role == roleControlPlane, role == roleMaster:
			n.ControlPlane = true
		case role == roleEtcd:
			n.DatastoreMember = true
		}
	}
	n.Ready = ready(st.Conditions)
	for _, kind := range []string{"InternalIP", "ExternalIP"} {
		for _, a := range st.Addresses {
			if a.Type == kind {
				n.Addresses = append(n.Addresses, a.Address)
			}
		}
	}
	return n, nil
}

// ready reports a Ready condition that is True.
func ready(cs []condition) bool {
	return slices.ContainsFunc(cs, func(c condition) bool { return c.Type == "Ready" && c.Status == "True" })
}

func nodePath(name string) string { return "/api/v1/nodes/" + url.PathEscape(name) }

// SetSchedulable patches the machine's spec.unschedulable.
func (p *Provider) SetSchedulable(ctx context.Context, name string, on bool) error {
	_, err := p.client.Patch(ctx, nodePath(name), map[string]any{"spec": map[string]any{"unschedulable": !on}})
	if errors.Is(err, kube.ErrNotFound) {
		return fmt.Errorf("%w: %s", reconcile.ErrNotInCluster, name)
	}
	if err != nil {
		return fmt.Errorf("set node %s schedulable=%t: %w", name, on, err)
	}
	return nil
}

// DeleteNode deletes the machine's Node object; one already gone is fine.
func (p *Provider) DeleteNode(ctx context.Context, name string) error {
	err := p.client.Delete(ctx, nodePath(name))
	if err != nil && !errors.Is(err, kube.ErrNotFound) {
		return fmt.Errorf("delete node %s: %w", name, err)
	}
	return nil
}

// LocalVolumes are the bound PersistentVolumes whose required node
// affinity pins them to this machine, by its name or its hostname label.
func (p *Provider) LocalVolumes(ctx context.Context, name string) ([]reconcile.VolumeRef, error) {
	hosts := map[string]bool{name: true}
	node, err := p.client.Get(ctx, nodePath(name))
	switch {
	case err == nil:
		if h := node.Metadata.Labels[labelHostname]; h != "" {
			hosts[h] = true
		}
	case !errors.Is(err, kube.ErrNotFound):
		return nil, fmt.Errorf("get node %s: %w", name, err)
	}
	pvs, err := p.client.List(ctx, "/api/v1/persistentvolumes")
	if err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	var out []reconcile.VolumeRef
	for _, pv := range pvs {
		var spec volumeSpec
		var st volumeStatus
		if err := decode(pv.Spec, &spec); err != nil {
			return nil, fmt.Errorf("decode volume %s: %w", pv.Metadata.Name, err)
		}
		if err := decode(pv.Status, &st); err != nil {
			return nil, fmt.Errorf("decode volume %s: %w", pv.Metadata.Name, err)
		}
		if st.Phase != "Bound" || spec.ClaimRef == nil || !pinnedTo(spec, hosts) {
			continue
		}
		out = append(out, reconcile.VolumeRef{Volume: pv.Metadata.Name, ClaimNamespace: spec.ClaimRef.Namespace, Claim: spec.ClaimRef.Name})
	}
	slices.SortFunc(out, func(a, b reconcile.VolumeRef) int {
		return strings.Compare(a.ClaimNamespace+"/"+a.Claim, b.ClaimNamespace+"/"+b.Claim)
	})
	return out, nil
}

// pinnedTo reports whether every required term pins the volume to one of
// hosts by hostname: such a volume can't be read from any other machine.
// A volume any machine can mount (no affinity) isn't local.
func pinnedTo(spec volumeSpec, hosts map[string]bool) bool {
	terms := spec.NodeAffinity.Required.NodeSelectorTerms
	if len(terms) == 0 {
		return false
	}
	for _, t := range terms {
		pinned := false
		for _, e := range t.MatchExpressions {
			if e.Key == labelHostname && e.Operator == "In" && len(e.Values) > 0 &&
				!slices.ContainsFunc(e.Values, func(v string) bool { return !hosts[v] }) {
				pinned = true
			}
		}
		if !pinned {
			return false
		}
	}
	return true
}

// drainable: the pod is on the machine and a drain would move it. The
// field selector is the server's; the machine is checked anyway, so a
// server that ignored it can't drain another machine. Finished pods,
// static pods and per-machine daemons stay, as with kubectl drain.
func drainable(name string, m kube.ObjectMeta, spec podSpec, st podStatus) bool {
	return spec.NodeName == name && st.Phase != "Succeeded" && st.Phase != "Failed" &&
		m.Annotations[annotationMirror] == "" && controller(m).Kind != "DaemonSet"
}

// PodsOn names the pods a drain of the machine would move, as
// namespace/name, sorted: the drain preview's list (spec 031 T023). It
// only reads; whether each could leave is Evict's to find out. Not part
// of reconcile.NodeCluster: only the approval preview reads it.
func (p *Provider) PodsOn(ctx context.Context, name string) ([]string, error) {
	pods, err := p.client.List(ctx, "/api/v1/pods?fieldSelector="+url.QueryEscape("spec.nodeName="+name))
	if err != nil {
		return nil, fmt.Errorf("list pods on %s: %w", name, err)
	}
	var out []string
	for _, pod := range pods {
		var spec podSpec
		var st podStatus
		if err := decode(pod.Spec, &spec); err != nil {
			return nil, fmt.Errorf("decode pod %s/%s: %w", pod.Metadata.Namespace, pod.Metadata.Name, err)
		}
		if err := decode(pod.Status, &st); err != nil {
			return nil, fmt.Errorf("decode pod %s/%s: %w", pod.Metadata.Namespace, pod.Metadata.Name, err)
		}
		if drainable(name, pod.Metadata, spec, st) {
			out = append(out, pod.Metadata.Namespace+"/"+pod.Metadata.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// Evict makes one eviction pass over the machine's pods, asking each once:
// a pod its disruption budget holds is asked again on the caller's next
// pass. Waiting here would hold up every other reconcile.
func (p *Provider) Evict(ctx context.Context, name string, acknowledged []string) ([]reconcile.PodRef, error) {
	local, err := p.LocalVolumes(ctx, name)
	if err != nil {
		return nil, err
	}
	localClaims := map[string]string{} // namespace/claim → volume
	for _, v := range local {
		localClaims[v.ClaimNamespace+"/"+v.Claim] = v.Volume
	}
	pods, err := p.client.List(ctx, "/api/v1/pods?fieldSelector="+url.QueryEscape("spec.nodeName="+name))
	if err != nil {
		return nil, fmt.Errorf("list pods on %s: %w", name, err)
	}
	var remaining, asked []reconcile.PodRef
	for _, pod := range pods {
		var spec podSpec
		var st podStatus
		if err := decode(pod.Spec, &spec); err != nil {
			return sortPods(remaining), fmt.Errorf("decode pod %s/%s: %w", pod.Metadata.Namespace, pod.Metadata.Name, err)
		}
		if err := decode(pod.Status, &st); err != nil {
			return sortPods(remaining), fmt.Errorf("decode pod %s/%s: %w", pod.Metadata.Namespace, pod.Metadata.Name, err)
		}
		if !drainable(name, pod.Metadata, spec, st) {
			continue
		}
		ref := reconcile.PodRef{Namespace: pod.Metadata.Namespace, Name: pod.Metadata.Name}
		switch vol := unacknowledged(pod.Metadata, spec, localClaims, acknowledged); {
		case pod.Metadata.DeletionTimestamp != "":
			ref.Reason, ref.Message = reconcile.PodTerminating, "stopping"
		case controller(pod.Metadata).Kind == "":
			ref.Reason, ref.Message = reconcile.PodUnmanaged, "no controller would start it again elsewhere"
		case vol != "":
			ref.Reason, ref.Message = reconcile.PodLocalVolume, "uses volume "+vol+" on this machine's disk"
		default:
			asked = append(asked, ref)
			continue
		}
		remaining = append(remaining, ref)
	}
	for i, ref := range asked {
		out, msg, err := p.evict(ctx, ref)
		if err != nil {
			return sortPods(append(remaining, asked[i:]...)), err
		}
		switch out {
		case evictGone:
			continue
		case evictLeaving:
			ref.Reason, ref.Message = reconcile.PodTerminating, "asked to leave"
		case evictBudget:
			ref.Reason, ref.Message = reconcile.PodDisruptionBudget, msg
		default:
			ref.Reason, ref.Message = reconcile.PodEvictionRefused, msg
		}
		remaining = append(remaining, ref)
	}
	return sortPods(remaining), nil
}

func sortPods(ps []reconcile.PodRef) []reconcile.PodRef {
	slices.SortFunc(ps, func(a, b reconcile.PodRef) int { return strings.Compare(a.String(), b.String()) })
	return ps
}

// unacknowledged names the first local volume the pod uses (by a claim,
// or an ephemeral volume's claim) that isn't acknowledged.
func unacknowledged(m kube.ObjectMeta, spec podSpec, local map[string]string, acknowledged []string) string {
	for _, v := range spec.Volumes {
		claim := ""
		switch {
		case v.PersistentVolumeClaim != nil:
			claim = v.PersistentVolumeClaim.ClaimName
		case len(v.Ephemeral) > 0 && string(v.Ephemeral) != "null":
			claim = m.Name + "-" + v.Name
		default:
			continue
		}
		vol, ok := local[m.Namespace+"/"+claim]
		if ok && !slices.Contains(acknowledged, vol) {
			return vol
		}
	}
	return ""
}

// What one eviction request came to.
type evictOutcome int

const (
	evictLeaving evictOutcome = iota // accepted: the pod is stopping
	evictGone                        // the pod was already gone
	evictBudget                      // 429: its disruption budget holds it
	evictRefused                     // any other refusal
)

// evict asks one pod to leave through the Eviction API. msg is the
// cluster's reason for a refusal; err only when the cluster couldn't be
// asked.
func (p *Provider) evict(ctx context.Context, ref reconcile.PodRef) (out evictOutcome, msg string, err error) {
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/eviction", url.PathEscape(ref.Namespace), url.PathEscape(ref.Name))
	body := kube.Object{APIVersion: "policy/v1", Kind: "Eviction", Metadata: kube.ObjectMeta{Name: ref.Name, Namespace: ref.Namespace}}
	_, err = p.client.Create(ctx, path, body)
	var se *kube.StatusError
	switch {
	case err == nil:
		return evictLeaving, "", nil
	case !errors.As(err, &se):
		return 0, "", fmt.Errorf("evict pod %s: %w", ref, err)
	case se.Code == http.StatusNotFound:
		return evictGone, "", nil
	case se.Code == http.StatusTooManyRequests:
		return evictBudget, statusMessage(se), nil
	default:
		return evictRefused, statusMessage(se), nil
	}
}

// statusMessage is a Status answer's message, or its HTTP status.
func statusMessage(se *kube.StatusError) string {
	var st struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(se.Body), &st) == nil && st.Message != "" {
		return st.Message
	}
	return fmt.Sprintf("the cluster answered %d", se.Code)
}

// controller is m's managing owner, zero for none.
func controller(m kube.ObjectMeta) kube.OwnerReference {
	for _, o := range m.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			return o
		}
	}
	return kube.OwnerReference{}
}

// managedKinds are the kinds snapshotted, by their cluster-wide list path.
// ConfigMaps and Secrets are left out: Secrets would bring their values
// into memory, and both are re-made by their owners.
var managedKinds = []struct{ kind, path string }{
	{"Namespace", "/api/v1/namespaces"},
	{"Deployment", "/apis/apps/v1/deployments"},
	{"StatefulSet", "/apis/apps/v1/statefulsets"},
	{"DaemonSet", "/apis/apps/v1/daemonsets"},
	{"Service", "/api/v1/services"},
	{"PersistentVolumeClaim", "/api/v1/persistentvolumeclaims"},
	{"PersistentVolume", "/api/v1/persistentvolumes"},
}

// ManagedObjects snapshots the objects of managedKinds that are in a
// platform namespace (or are one), carry a managed label, or are in a
// namespace that carries one. A PersistentVolume counts when its claim
// does. The bundled ingress controller's own objects never count: they
// aren't Serendip's, and its removal deletes them (spec 037).
func (p *Provider) ManagedObjects(ctx context.Context) (reconcile.Snapshot, error) {
	var snap reconcile.Snapshot
	claims := map[string]bool{}
	namespaces := map[string]bool{} // managed namespaces (listed first)
	for _, k := range managedKinds {
		items, err := p.client.List(ctx, k.path)
		if err != nil {
			return reconcile.Snapshot{}, fmt.Errorf("list %s: %w", k.kind, err)
		}
		for _, o := range items {
			m := o.Metadata
			managed := p.managed(m) || namespaces[m.Namespace] || (k.kind == "Namespace" && p.isPlatform(m.Name))
			if bundledIngressObject(k.kind, m) {
				managed = false // the bundled controller's, not Serendip's
			}
			if k.kind == "PersistentVolume" {
				var spec volumeSpec
				if err := decode(o.Spec, &spec); err != nil {
					return reconcile.Snapshot{}, fmt.Errorf("decode volume %s: %w", m.Name, err)
				}
				managed = managed || (spec.ClaimRef != nil && claims[spec.ClaimRef.Namespace+"/"+spec.ClaimRef.Name])
			}
			if !managed {
				continue
			}
			switch k.kind {
			case "Namespace":
				namespaces[m.Name] = true
			case "PersistentVolumeClaim":
				claims[m.Namespace+"/"+m.Name] = true
			}
			snap.Objects = append(snap.Objects, reconcile.ObjectRef{Kind: k.kind, Namespace: m.Namespace, Name: m.Name, UID: m.UID})
		}
	}
	// The Gateway API's definitions (spec 037 plan decision 7).
	gw, err := p.gatewayObjects(ctx)
	if err != nil {
		return reconcile.Snapshot{}, err
	}
	snap.Objects = append(snap.Objects, gw...)
	slices.SortFunc(snap.Objects, reconcile.CompareObjectRef)
	return snap, nil
}

func (p *Provider) isPlatform(ns string) bool {
	_, ok := p.cfg.PlatformNamespaces[ns]
	return ok
}

func (p *Provider) managed(m kube.ObjectMeta) bool {
	if m.Namespace != "" && p.isPlatform(m.Namespace) {
		return true
	}
	for _, l := range p.cfg.ManagedLabels {
		if _, ok := m.Labels[l]; ok {
			return true
		}
	}
	return false
}

// PlatformWorkloads are the Deployments and StatefulSets in the platform
// namespaces, each with the machines of its ready pods. DaemonSets are
// left out: they run one replica on every machine by design.
func (p *Provider) PlatformWorkloads(ctx context.Context) ([]reconcile.WorkloadPlacement, error) {
	type key struct{ ns, kind, name string }
	idx := map[key]int{}
	var out []reconcile.WorkloadPlacement
	for _, k := range []struct{ kind, path string }{
		{"Deployment", "/apis/apps/v1/deployments"},
		{"StatefulSet", "/apis/apps/v1/statefulsets"},
	} {
		items, err := p.client.List(ctx, k.path)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", k.kind, err)
		}
		for _, o := range items {
			pkgs, ok := p.cfg.PlatformNamespaces[o.Metadata.Namespace]
			if !ok {
				continue
			}
			idx[key{o.Metadata.Namespace, k.kind, o.Metadata.Name}] = len(out)
			out = append(out, reconcile.WorkloadPlacement{Packages: slices.Clone(pkgs), Kind: k.kind,
				Workload: o.Metadata.Namespace + "/" + o.Metadata.Name})
		}
	}
	pods, err := p.client.List(ctx, "/api/v1/pods?fieldSelector="+url.QueryEscape("status.phase=Running"))
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	for _, pod := range pods {
		m := pod.Metadata
		if !p.isPlatform(m.Namespace) || m.DeletionTimestamp != "" {
			continue
		}
		var spec podSpec
		var st podStatus
		if err := decode(pod.Spec, &spec); err != nil {
			return nil, fmt.Errorf("decode pod %s/%s: %w", m.Namespace, m.Name, err)
		}
		if err := decode(pod.Status, &st); err != nil {
			return nil, fmt.Errorf("decode pod %s/%s: %w", m.Namespace, m.Name, err)
		}
		if !ready(st.Conditions) {
			continue
		}
		k := key{ns: m.Namespace}
		switch c := controller(m); c.Kind {
		case "ReplicaSet":
			// A Deployment's ReplicaSet is <deployment>-<template hash>;
			// one without that shape is no Deployment's, and isn't guessed.
			hash := m.Labels[labelPodTemplateHash]
			name, ok := strings.CutSuffix(c.Name, "-"+hash)
			if hash == "" || !ok {
				continue
			}
			k.kind, k.name = "Deployment", name
		case "StatefulSet":
			k.kind, k.name = "StatefulSet", c.Name
		}
		if i, ok := idx[k]; ok && spec.NodeName != "" {
			out[i].Nodes = append(out[i].Nodes, spec.NodeName)
		}
	}
	for i := range out {
		slices.Sort(out[i].Nodes)
	}
	slices.SortFunc(out, func(a, b reconcile.WorkloadPlacement) int {
		if c := strings.Compare(a.Workload, b.Workload); c != 0 {
			return c
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out, nil
}

// ComponentWorkloads counts the Components running outside the platform
// namespaces (spec 031 T023), each Component counted once per namespace
// it runs in (one per Environment): localVolume are those a workload of
// which uses a volume pinned to one machine, singleReplica those a
// workload of which asks for exactly one replica. It reads the
// Deployments' and StatefulSets' templates, not their pods: what a
// Component asks for, whether or not it's running now. Not part of
// reconcile.NodeCluster: only the availability report reads it.
func (p *Provider) ComponentWorkloads(ctx context.Context) (localVolume, singleReplica int, err error) {
	if p.cfg.ComponentLabel == "" {
		return 0, 0, errors.New("no component label configured")
	}
	local, err := p.localClaims(ctx)
	if err != nil {
		return 0, 0, err
	}
	type key struct{ ns, component string }
	tied, single := map[key]bool{}, map[key]bool{}
	for _, k := range []struct{ kind, path string }{
		{"Deployment", "/apis/apps/v1/deployments"},
		{"StatefulSet", "/apis/apps/v1/statefulsets"},
	} {
		items, err := p.client.List(ctx, k.path)
		if err != nil {
			return 0, 0, fmt.Errorf("list %s: %w", k.kind, err)
		}
		for _, o := range items {
			m := o.Metadata
			c := m.Labels[p.cfg.ComponentLabel]
			if c == "" || p.isPlatform(m.Namespace) {
				continue
			}
			var spec workloadSpec
			if err := decode(o.Spec, &spec); err != nil {
				return 0, 0, fmt.Errorf("decode %s %s/%s: %w", k.kind, m.Namespace, m.Name, err)
			}
			id := key{m.Namespace, c}
			// An unset replica count is one (the API's default).
			if spec.Replicas == nil || *spec.Replicas == 1 {
				single[id] = true
			}
			if usesLocal(k.kind, m, spec, local[m.Namespace]) {
				tied[id] = true
			}
		}
	}
	return len(tied), len(single), nil
}

// workloadSpec is a Deployment's or StatefulSet's spec: only the fields
// read.
type workloadSpec struct {
	Replicas *int `json:"replicas"`
	Template struct {
		Spec podSpec `json:"spec"`
	} `json:"template"`
	VolumeClaimTemplates []struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	} `json:"volumeClaimTemplates"`
}

// usesLocal: a workload's template names a claim bound to a volume pinned
// to one machine. A StatefulSet's claims are <template>-<set>-<ordinal>;
// an ephemeral volume's is <pod>-<volume>, with a StatefulSet's pod
// <set>-<ordinal> and a Deployment's <deployment>-<hash>-<suffix>, matched
// by those exact shapes so another workload's claims aren't taken for its
// own. An ephemeral claim exists only while its pod does: a Deployment
// with none running isn't counted as tied by one. claims are the
// namespace's local claims' names.
func usesLocal(kind string, m kube.ObjectMeta, spec workloadSpec, claims []string) bool {
	if len(claims) == 0 {
		return false
	}
	for _, v := range spec.Template.Spec.Volumes {
		switch {
		case v.PersistentVolumeClaim != nil:
			if slices.Contains(claims, v.PersistentVolumeClaim.ClaimName) {
				return true
			}
		case len(v.Ephemeral) > 0 && string(v.Ephemeral) != "null":
			if slices.ContainsFunc(claims, func(c string) bool {
				pod, ok := strings.CutSuffix(c, "-"+v.Name)
				return ok && podOf(kind, m.Name, pod)
			}) {
				return true
			}
		}
	}
	for _, t := range spec.VolumeClaimTemplates {
		if slices.ContainsFunc(claims, func(c string) bool {
			n, ok := strings.CutPrefix(c, t.Metadata.Name+"-"+m.Name+"-")
			return ok && ordinal(n)
		}) {
			return true
		}
	}
	return false
}

// podOf: pod is a name the workload's controller gives its pods.
func podOf(kind, workload, pod string) bool {
	rest, ok := strings.CutPrefix(pod, workload+"-")
	if !ok {
		return false
	}
	if kind == "StatefulSet" {
		return ordinal(rest)
	}
	hash, suffix, ok := strings.Cut(rest, "-")
	return ok && hash != "" && suffix != "" && !strings.Contains(suffix, "-")
}

// ordinal: s is a StatefulSet pod's ordinal.
func ordinal(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// localClaims are the claims bound to a volume pinned to one machine by
// its hostname, by namespace.
func (p *Provider) localClaims(ctx context.Context) (map[string][]string, error) {
	pvs, err := p.client.List(ctx, "/api/v1/persistentvolumes")
	if err != nil {
		return nil, fmt.Errorf("list volumes: %w", err)
	}
	out := map[string][]string{}
	for _, pv := range pvs {
		var spec volumeSpec
		var st volumeStatus
		if err := decode(pv.Spec, &spec); err != nil {
			return nil, fmt.Errorf("decode volume %s: %w", pv.Metadata.Name, err)
		}
		if err := decode(pv.Status, &st); err != nil {
			return nil, fmt.Errorf("decode volume %s: %w", pv.Metadata.Name, err)
		}
		if st.Phase != "Bound" || spec.ClaimRef == nil || !pinnedToOne(spec) {
			continue
		}
		out[spec.ClaimRef.Namespace] = append(out[spec.ClaimRef.Namespace], spec.ClaimRef.Name)
	}
	return out, nil
}

// pinnedToOne: every required term pins the volume, by hostname, to the
// same one machine.
func pinnedToOne(spec volumeSpec) bool {
	host := ""
	for _, t := range spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, e := range t.MatchExpressions {
			if e.Key != labelHostname || e.Operator != "In" {
				continue
			}
			for _, v := range e.Values {
				if host != "" && v != host {
					return false
				}
				host = v
			}
		}
	}
	return host != "" && pinnedTo(spec, map[string]bool{host: true})
}

// quantity is a node's reported quantity times scale; 0 (unknown) when
// it's absent or can't be read.
func quantity(q string, scale int64) int64 {
	v, err := kube.ParseQuantity(q, scale)
	if err != nil {
		return 0
	}
	return v
}
