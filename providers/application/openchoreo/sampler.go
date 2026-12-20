package openchoreo

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Sampler reads what each node holds, for the cost collector (specs/030
// plan decision 7). It maps pods and claims to Serendip Deployments by the
// platform's component and environment labels (checked on 1.3.1, spec 030
// T009), which carry the object names Serendip derives from its IDs. An
// app's volume (spec 032) has no such labels on its claim: the pods that
// mount it say whose it is.
type Sampler struct {
	client      *kubernetes.Client
	deployments func(ctx context.Context) ([]resource.Deployment, error)
	platform    map[string]bool
	now         func() time.Time
}

var _ reconcile.ResourceSampler = (*Sampler)(nil)

// NewSampler returns a Sampler. deployments lists Serendip's Deployments,
// read once per sample. platformNamespaces are Serendip's own namespaces,
// the system's and those of installed packages: what runs there is the
// platform's. The sampler takes the list as given and never guesses it.
func NewSampler(client *kubernetes.Client, deployments func(ctx context.Context) ([]resource.Deployment, error), platformNamespaces []string) *Sampler {
	platform := make(map[string]bool, len(platformNamespaces))
	for _, ns := range platformNamespaces {
		platform[ns] = true
	}
	return &Sampler{client: client, deployments: deployments, platform: platform, now: time.Now}
}

// Wire shapes: only the fields the sampler reads.
type (
	resourceList map[string]string

	resourceRequirements struct {
		Requests resourceList `json:"requests"`
		Limits   resourceList `json:"limits"`
	}

	sampledContainer struct {
		Resources     resourceRequirements `json:"resources"`
		RestartPolicy string               `json:"restartPolicy"`
	}

	sampledPodSpec struct {
		podClaims
		NodeName       string               `json:"nodeName"`
		InitContainers []sampledContainer   `json:"initContainers"`
		Containers     []sampledContainer   `json:"containers"`
		Overhead       resourceList         `json:"overhead"`
		Resources      resourceRequirements `json:"resources"`
	}

	sampledNodeStatus struct {
		Capacity    resourceList `json:"capacity"`
		Allocatable resourceList `json:"allocatable"`
	}

	sampledClaimSpec struct {
		VolumeName string `json:"volumeName"`
		Resources  struct {
			Requests resourceList `json:"requests"`
		} `json:"resources"`
	}

	sampledVolumeSpec struct {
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
)

const (
	labelHostname = "kubernetes.io/hostname"
	// annotationSelectedNode is where the scheduler records the node a
	// late-binding claim is provisioned for.
	annotationSelectedNode = "volume.kubernetes.io/selected-node"
)

// fromCache asks for a list from the API server's watch cache.
const fromCache = "?resourceVersion=0"

// Sample lists nodes, pods, claims and volumes once each, and sums each
// holder's effective requests per node. Only scheduled pods that are
// Pending or Running hold anything, as for the scheduler. A pod on a node
// that isn't listed is left out.
func (s *Sampler) Sample(ctx context.Context) (reconcile.ClusterSample, error) {
	at := s.now().UTC()
	deps, err := s.deployments(ctx)
	if err != nil {
		return reconcile.ClusterSample{}, fmt.Errorf("list deployments: %w", err)
	}
	holders := holderIndex(deps)

	// Each list is served from the API server's watch cache
	// (resourceVersion=0), not read through to its datastore: on the L480
	// a pod list took 5 ms that way against 6–850 ms through K3s's SQLite
	// (spec 030 T025). The cache may trail the datastore by a moment,
	// which a 5-minute sample doesn't notice.
	nodes, err := s.client.List(ctx, "/api/v1/nodes"+fromCache)
	if err != nil {
		return reconcile.ClusterSample{}, fmt.Errorf("list nodes: %w", err)
	}
	pods, err := s.client.List(ctx, "/api/v1/pods"+fromCache)
	if err != nil {
		return reconcile.ClusterSample{}, fmt.Errorf("list pods: %w", err)
	}
	claims, err := s.client.List(ctx, "/api/v1/persistentvolumeclaims"+fromCache)
	if err != nil {
		return reconcile.ClusterSample{}, fmt.Errorf("list volume claims: %w", err)
	}
	volumes, err := s.client.List(ctx, "/api/v1/persistentvolumes"+fromCache)
	if err != nil {
		return reconcile.ClusterSample{}, fmt.Errorf("list volumes: %w", err)
	}

	out := reconcile.ClusterSample{At: at}
	// One object the sampler can't read is skipped, not the whole sample:
	// otherwise a single odd pod would stop all collection until it went
	// away (T017). Its share goes unattributed; the tick logs a count.
	var skipped int
	var firstSkip error
	skip := func(err error) {
		if skipped == 0 {
			firstSkip = err
		}
		skipped++
	}
	defer func() {
		if skipped > 0 {
			log.Printf("openchoreo: cost sample skipped %d unreadable object(s), first: %v", skipped, firstSkip)
		}
	}()
	byName := map[string]int{}
	nodeUIDByHost := map[string]string{}
	for _, n := range nodes {
		var st sampledNodeStatus
		if err := json.Unmarshal(orEmpty(n.Status), &st); err != nil {
			skip(fmt.Errorf("decode node %s: %w", n.Metadata.Name, err))
			continue
		}
		capacity, err := cpuMemory(st.Capacity)
		if err != nil {
			skip(fmt.Errorf("node %s capacity: %w", n.Metadata.Name, err))
			continue
		}
		allocatable, err := cpuMemory(st.Allocatable)
		if err != nil {
			skip(fmt.Errorf("node %s allocatable: %w", n.Metadata.Name, err))
			continue
		}
		byName[n.Metadata.Name] = len(out.Nodes)
		nodeUIDByHost[n.Metadata.Name] = n.Metadata.UID
		if h := n.Metadata.Labels[labelHostname]; h != "" {
			nodeUIDByHost[h] = n.Metadata.UID
		}
		out.Nodes = append(out.Nodes, reconcile.NodeSample{Name: n.Metadata.Name, UID: n.Metadata.UID,
			Capacity: capacity, Allocatable: allocatable})
	}

	sums := make([]map[string]cost.Quantities, len(out.Nodes))
	mounted := map[string]string{} // a claim's namespace/name to its Deployment
	for _, p := range pods {
		var spec sampledPodSpec
		if err := json.Unmarshal(orEmpty(p.Spec), &spec); err != nil {
			skip(fmt.Errorf("decode pod %s/%s: %w", p.Metadata.Namespace, p.Metadata.Name, err))
			continue
		}
		var st struct {
			Phase string `json:"phase"`
		}
		if err := json.Unmarshal(orEmpty(p.Status), &st); err != nil {
			skip(fmt.Errorf("decode pod %s/%s: %w", p.Metadata.Namespace, p.Metadata.Name, err))
			continue
		}
		if st.Phase != "Pending" && st.Phase != "Running" {
			continue
		}
		h := s.holder(holders, p.Metadata)
		if h != cost.HolderPlatform && h != cost.HolderUnattributed {
			for _, name := range spec.names() {
				key := p.Metadata.Namespace + "/" + name
				if other, ok := mounted[key]; ok && other != h {
					mounted[key] = cost.HolderUnattributed // two Deployments': never guessed
					continue
				}
				mounted[key] = h
			}
		}
		i, ok := byName[spec.NodeName]
		if spec.NodeName == "" || !ok {
			continue
		}
		req, err := effectiveRequest(spec)
		if err != nil {
			skip(fmt.Errorf("pod %s/%s: %w", p.Metadata.Namespace, p.Metadata.Name, err))
			continue
		}
		if sums[i] == nil {
			sums[i] = map[string]cost.Quantities{}
		}
		sums[i][h] = sums[i][h].Add(req)
	}
	for i, m := range sums {
		for _, h := range slices.Sorted(maps.Keys(m)) {
			out.Nodes[i].Holders = append(out.Nodes[i].Holders, reconcile.HolderSample{Holder: h, Requests: m[h]})
		}
	}

	volumeNode := map[string]string{}
	for _, v := range volumes {
		var spec sampledVolumeSpec
		if err := json.Unmarshal(orEmpty(v.Spec), &spec); err != nil {
			skip(fmt.Errorf("decode volume %s: %w", v.Metadata.Name, err))
			continue
		}
		if host := affinityHost(spec); host != "" {
			volumeNode[v.Metadata.Name] = nodeUIDByHost[host]
		}
	}
	for _, c := range claims {
		var spec sampledClaimSpec
		if err := json.Unmarshal(orEmpty(c.Spec), &spec); err != nil {
			skip(fmt.Errorf("decode claim %s/%s: %w", c.Metadata.Namespace, c.Metadata.Name, err))
			continue
		}
		bytes, err := parseQuantity(spec.Resources.Requests["storage"], 1)
		if err != nil {
			skip(fmt.Errorf("claim %s/%s storage: %w", c.Metadata.Namespace, c.Metadata.Name, err))
			continue
		}
		node := ""
		if spec.VolumeName != "" {
			node = volumeNode[spec.VolumeName]
		}
		if node == "" {
			node = nodeUIDByHost[c.Metadata.Annotations[annotationSelectedNode]]
		}
		h := s.holder(holders, c.Metadata)
		if by, ok := mounted[c.Metadata.Namespace+"/"+c.Metadata.Name]; ok && h == cost.HolderUnattributed {
			h = by
		}
		out.Claims = append(out.Claims, reconcile.ClaimSample{UID: c.Metadata.UID, NodeUID: node, Holder: h, Bytes: bytes})
	}
	slices.SortFunc(out.Claims, func(a, b reconcile.ClaimSample) int { return strings.Compare(a.UID, b.UID) })
	return out, nil
}

// holderKey is what the platform labels a Deployment's objects with: its
// component and environment object names.
type holderKey struct{ component, environment string }

// holderIndex maps each Deployment's platform labels to its ID. A
// Deployment with no Environment owner can't run, so it isn't indexed.
func holderIndex(deps []resource.Deployment) map[holderKey]string {
	idx := make(map[holderKey]string, len(deps))
	for _, d := range deps {
		env := ""
		for _, o := range d.Metadata.OwnerRefs {
			if o.Kind == resource.KindEnvironment {
				env = o.ID
			}
		}
		if env == "" || d.Spec.Component == "" {
			continue
		}
		idx[holderKey{componentName(d.Spec.Component), environmentObjectName(env)}] = d.Metadata.ID
	}
	return idx
}

// holder attributes an object: to the Deployment its platform labels name,
// else to the platform in a platform namespace, else unattributed. Labels
// that name no Deployment are never guessed from.
func (s *Sampler) holder(idx map[holderKey]string, m kubernetes.ObjectMeta) string {
	key := holderKey{m.Labels[labelPlatformComponent], m.Labels[labelPlatformEnvironment]}
	if key.component != "" && key.environment != "" {
		if id, ok := idx[key]; ok {
			return id
		}
	}
	if s.platform[m.Namespace] {
		return cost.HolderPlatform
	}
	return cost.HolderUnattributed
}

// affinityHost returns the one host a local volume's node affinity pins it
// to, "" when there isn't exactly one.
func affinityHost(spec sampledVolumeSpec) string {
	host := ""
	for _, term := range spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, e := range term.MatchExpressions {
			if e.Key != labelHostname || e.Operator != "In" || len(e.Values) != 1 {
				continue
			}
			if host != "" && host != e.Values[0] {
				return ""
			}
			host = e.Values[0]
		}
	}
	return host
}

// effectiveRequest is a pod's request per resource as the scheduler counts
// it (KEP-753 sidecars, KEP-2837 pod-level resources), plus its overhead:
//
//   - a pod-level request (or, without one, a pod-level limit) is the
//     pod's, for that resource;
//   - otherwise sidecars are init containers with restartPolicy Always;
//     the init peak is the largest regular init container's request plus
//     the sidecars declared before it; running is the app containers plus
//     every sidecar; the request is the larger of the two;
//   - a container's limit counts as its request when it sets none, as
//     Kubernetes defaults it; neither counts 0.
func effectiveRequest(spec sampledPodSpec) (cost.Quantities, error) {
	var out cost.Quantities
	for _, r := range []struct {
		name  string
		scale int64
		set   func(int64)
	}{
		{"cpu", 1000, func(v int64) { out.CPUMilli = v }},
		{"memory", 1, func(v int64) { out.MemoryBytes = v }},
	} {
		v, err := effectiveOne(spec, r.name, r.scale)
		if err != nil {
			return cost.Quantities{}, err
		}
		r.set(v)
	}
	return out, nil
}

func effectiveOne(spec sampledPodSpec, name string, scale int64) (int64, error) {
	overhead, err := parseQuantity(spec.Overhead[name], scale)
	if err != nil {
		return 0, fmt.Errorf("overhead %s: %w", name, err)
	}
	if q := firstSet(spec.Resources.Requests[name], spec.Resources.Limits[name]); q != "" {
		v, err := parseQuantity(q, scale)
		if err != nil {
			return 0, fmt.Errorf("pod-level %s: %w", name, err)
		}
		return v + overhead, nil
	}
	request := func(c sampledContainer) (int64, error) {
		v, err := parseQuantity(firstSet(c.Resources.Requests[name], c.Resources.Limits[name]), scale)
		if err != nil {
			return 0, fmt.Errorf("container %s: %w", name, err)
		}
		return v, nil
	}
	var sidecars, initPeak, running int64
	for _, c := range spec.InitContainers {
		v, err := request(c)
		if err != nil {
			return 0, err
		}
		if c.RestartPolicy == "Always" {
			sidecars += v
			continue
		}
		initPeak = max(initPeak, v+sidecars)
	}
	for _, c := range spec.Containers {
		v, err := request(c)
		if err != nil {
			return 0, err
		}
		running += v
	}
	return max(initPeak, running+sidecars) + overhead, nil
}

func firstSet(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// cpuMemory reads a node's CPU (in millicores) and memory (in bytes).
func cpuMemory(l resourceList) (cost.Quantities, error) {
	cpu, err := parseQuantity(l["cpu"], 1000)
	if err != nil {
		return cost.Quantities{}, fmt.Errorf("cpu: %w", err)
	}
	mem, err := parseQuantity(l["memory"], 1)
	if err != nil {
		return cost.Quantities{}, fmt.Errorf("memory: %w", err)
	}
	return cost.Quantities{CPUMilli: cpu, MemoryBytes: mem}, nil
}

// quantitySuffixes are Kubernetes' quantity suffixes, as multipliers.
var quantitySuffixes = map[string]*big.Rat{
	"n": big.NewRat(1, 1_000_000_000), "u": big.NewRat(1, 1_000_000), "m": big.NewRat(1, 1000), "": big.NewRat(1, 1),
	"k": big.NewRat(1e3, 1), "M": big.NewRat(1e6, 1), "G": big.NewRat(1e9, 1), "T": big.NewRat(1e12, 1),
	"P": big.NewRat(1e15, 1), "E": big.NewRat(1e18, 1),
	"Ki": big.NewRat(1<<10, 1), "Mi": big.NewRat(1<<20, 1), "Gi": big.NewRat(1<<30, 1), "Ti": big.NewRat(1<<40, 1),
	"Pi": big.NewRat(1<<50, 1), "Ei": big.NewRat(1<<60, 1),
}

// parseQuantity reads a Kubernetes quantity ("250m", "1.5Gi", "1e3") times
// scale (1000 for millicores), rounded up as Kubernetes rounds a milli or
// whole value. "" is 0; a negative value counts 0.
func parseQuantity(s string, scale int64) (int64, error) {
	if s == "" {
		return 0, nil
	}
	num, mult, err := splitQuantity(s)
	if err != nil {
		return 0, err
	}
	if num == "" || strings.ContainsAny(num, "eExXpP/_") {
		return 0, fmt.Errorf("bad quantity %q", s)
	}
	v, ok := new(big.Rat).SetString(num)
	if !ok {
		return 0, fmt.Errorf("bad quantity %q", s)
	}
	v.Mul(v, mult).Mul(v, big.NewRat(scale, 1))
	if v.Sign() <= 0 {
		return 0, nil
	}
	// Round up: numerator ÷ denominator, plus one on a remainder.
	q, r := new(big.Int).QuoRem(v.Num(), v.Denom(), new(big.Int))
	if r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("quantity %q out of range", s)
	}
	return q.Int64(), nil
}

// splitQuantity splits s into its number and its suffix's multiplier:
// binary suffixes first, then a decimal exponent (e or E followed by a
// signed integer), then decimal suffixes ("E" alone is exa).
func splitQuantity(s string) (string, *big.Rat, error) {
	for _, suf := range []string{"Ki", "Mi", "Gi", "Ti", "Pi", "Ei"} {
		if rest, ok := strings.CutSuffix(s, suf); ok {
			return rest, quantitySuffixes[suf], nil
		}
	}
	if i := strings.LastIndexAny(s, "eE"); i > 0 && i < len(s)-1 {
		e, err := strconv.ParseInt(s[i+1:], 10, 8)
		if err != nil || e > 30 || e < -30 {
			return "", nil, fmt.Errorf("bad quantity %q", s)
		}
		p := new(big.Int).Exp(big.NewInt(10), big.NewInt(max(e, -e)), nil)
		if e >= 0 {
			return s[:i], new(big.Rat).SetInt(p), nil
		}
		return s[:i], new(big.Rat).SetFrac(big.NewInt(1), p), nil
	}
	for _, suf := range []string{"n", "u", "m", "k", "M", "G", "T", "P", "E"} {
		if rest, ok := strings.CutSuffix(s, suf); ok {
			return rest, quantitySuffixes[suf], nil
		}
	}
	return s, quantitySuffixes[""], nil
}

// orEmpty lets an absent spec or status decode as an empty one.
func orEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}
