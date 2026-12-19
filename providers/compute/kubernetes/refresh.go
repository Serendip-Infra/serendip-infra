package kubernetes

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	kube "github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// After a datastore conversion (spec 031 plan Amendment 2, T026 F11): K3s
// copies the old datastore's rows into a new etcd whose revision starts
// lower, so a client that ran through the restart resumes its watch at a
// revision not reached yet and hears nothing. Leader-elected controllers
// lose their lease and restart; CoreDNS, the CNI's agents, ingress
// controllers and the like don't. RefreshWatchers restarts every workload
// whose pods are older than the conversion.
const (
	// annotationRestartedFor marks a pod template restarted for one
	// conversion (its start, RFC 3339), so a pass asks each workload once.
	annotationRestartedFor = "serendip.io/restarted-for"
	// annotationUnavailableFor marks a workload (its own metadata) that
	// had no available replica when it was restarted for one conversion:
	// it wasn't serving before, so it's named, not waited for (T028: a
	// crash-looping workload would hold the step for 30 minutes, then
	// stop the plan). Kept on the workload because each pass reads the
	// cluster afresh, and a rollout may have replaced its pods since.
	annotationUnavailableFor = "serendip.io/unavailable-for"
	// labelDNSCheck marks the canary Service, so a leftover is removed.
	labelDNSCheck = "serendip.io/dns-check"
	// systemNamespace's workloads (DNS, the CNI) restart first: the rest
	// need them to come back.
	systemNamespace = "kube-system"
	// dnsService is the cluster DNS's Service in systemNamespace.
	dnsService = "kube-dns"
	// clusterDomain is the cluster's DNS suffix (K3s's default).
	clusterDomain = "cluster.local"
)

// workload is one Deployment, DaemonSet, StatefulSet or ReplicaSet
// without a Deployment, as RefreshWatchers reads it.
type workload struct {
	kind, plural, namespace, name string
	marker                        string // annotationRestartedFor's value
	unavailable                   string // annotationUnavailableFor's value
	rolls                         bool   // a template change replaces its pods
	held                          string // why a rollout won't finish (paused, a partition): named, not waited for
	refused                       string // the last eviction's refusal
	want, ready                   int
	stale                         []kube.ObjectMeta
}

func (w *workload) key() string { return w.kind + " " + w.namespace + "/" + w.name }

// workloadKinds are read cluster-wide; a ReplicaSet a Deployment owns is
// its Deployment's.
var workloadKinds = []struct{ kind, plural string }{
	{"Deployment", "deployments"},
	{"DaemonSet", "daemonsets"},
	{"StatefulSet", "statefulsets"},
	{"ReplicaSet", "replicasets"},
}

type workloadWire struct {
	Replicas       *int `json:"replicas"`
	Paused         bool `json:"paused"`
	UpdateStrategy struct {
		Type          string `json:"type"`
		RollingUpdate struct {
			Partition int `json:"partition"`
		} `json:"rollingUpdate"`
	} `json:"updateStrategy"`
	Template struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
	} `json:"template"`
}

type workloadStatusWire struct {
	AvailableReplicas      int `json:"availableReplicas"`
	ReadyReplicas          int `json:"readyReplicas"`
	DesiredNumberScheduled int `json:"desiredNumberScheduled"`
	NumberReady            int `json:"numberReady"`
}

// RefreshWatchers makes one pass (reconcile.NodeCluster).
func (p *Provider) RefreshWatchers(ctx context.Context, since time.Time) (reconcile.WatchRefresh, error) {
	marker := since.UTC().Format(time.RFC3339)
	byKey := map[string]*workload{}
	rsOwner := map[string]string{} // namespace/name of a ReplicaSet → its Deployment's key
	for _, k := range workloadKinds {
		items, err := p.client.List(ctx, "/apis/apps/v1/"+k.plural)
		if err != nil {
			return reconcile.WatchRefresh{}, fmt.Errorf("list %s: %w", k.plural, err)
		}
		for _, o := range items {
			if k.kind == "ReplicaSet" {
				if c := controller(o.Metadata); c.Kind == "Deployment" {
					rsOwner[o.Metadata.Namespace+"/"+o.Metadata.Name] = "Deployment " + o.Metadata.Namespace + "/" + c.Name
					continue
				}
			}
			w, err := readWorkload(k.kind, k.plural, o)
			if err != nil {
				return reconcile.WatchRefresh{}, err
			}
			byKey[w.key()] = w
		}
	}
	pods, err := p.client.List(ctx, "/api/v1/pods")
	if err != nil {
		return reconcile.WatchRefresh{}, fmt.Errorf("list pods: %w", err)
	}
	var out reconcile.WatchRefresh
	for _, pod := range pods {
		var st struct {
			Phase string `json:"phase"`
		}
		if err := decode(pod.Status, &st); err != nil {
			return out, fmt.Errorf("decode pod %s/%s: %w", pod.Metadata.Namespace, pod.Metadata.Name, err)
		}
		// Its creation time, the API server's clock: serendipd's own on
		// the primary, so no skew between machines (a kubelet's
		// startTime is the worker's clock).
		created, err := time.Parse(time.RFC3339, pod.Metadata.CreationTimestamp)
		if err != nil || !created.Before(since) || st.Phase == "Succeeded" || st.Phase == "Failed" ||
			pod.Metadata.Annotations[annotationMirror] != "" {
			continue // not running since before the conversion, or the node's own
		}
		key := ""
		switch c := controller(pod.Metadata); c.Kind {
		case "ReplicaSet":
			key = cmp.Or(rsOwner[pod.Metadata.Namespace+"/"+c.Name], "ReplicaSet "+pod.Metadata.Namespace+"/"+c.Name)
		case "DaemonSet", "StatefulSet":
			key = c.Kind + " " + pod.Metadata.Namespace + "/" + c.Name
		case "Job":
			// A run to completion: it ends, or its Job retries it, and a
			// crash-looping container starts its process (and its watches)
			// again anyway. Not a long-running watcher to name.
			continue
		}
		w, ok := byKey[key]
		if !ok {
			out.Unmanaged = append(out.Unmanaged, pod.Metadata.Namespace+"/"+pod.Metadata.Name)
			continue
		}
		w.stale = append(w.stale, pod.Metadata)
	}

	var system, rest []*workload
	for _, k := range slices.Sorted(maps.Keys(byKey)) {
		w := byKey[k]
		if len(w.stale) == 0 && w.marker != marker {
			continue // not touched by this conversion
		}
		if w.namespace == systemNamespace {
			system = append(system, w)
		} else {
			rest = append(rest, w)
		}
	}
	for _, group := range [][]*workload{system, rest} {
		group = slices.DeleteFunc(group, func(w *workload) bool {
			if w.held != "" && len(w.stale) > 0 {
				// Its rollout won't replace every pod: named, left alone.
				out.Unmanaged = append(out.Unmanaged, fmt.Sprintf("%s (%s)", w.key(), w.held))
			}
			return w.held != ""
		})
		if len(out.Waiting) > 0 {
			// The system isn't back: the rest waits, not restarted yet.
			for _, w := range group {
				out.Waiting = append(out.Waiting, w.key()+" (not restarted yet)")
			}
			continue
		}
		for _, w := range group {
			if err := p.restart(ctx, w, marker); err != nil {
				return out, err
			}
			out.Restarted = append(out.Restarted, w.key())
			if w.unavailable == marker {
				out.Unavailable = append(out.Unavailable, w.key())
				continue
			}
			if len(w.stale) > 0 || w.ready < w.want {
				msg := fmt.Sprintf("%s (%d of %d ready, %d from before", w.key(), w.ready, w.want, len(w.stale))
				if w.refused != "" {
					msg += "; eviction refused: " + w.refused
				}
				out.Waiting = append(out.Waiting, msg+")")
			}
		}
	}
	slices.Sort(out.Restarted)
	slices.Sort(out.Unmanaged)
	slices.Sort(out.Unavailable)
	if len(out.Waiting) == 0 {
		out.DNS, out.DNSMessage = p.dnsCheck(ctx)
	}
	return out, nil
}

func readWorkload(kind, plural string, o kube.Object) (*workload, error) {
	var spec workloadWire
	var st workloadStatusWire
	if err := decode(o.Spec, &spec); err != nil {
		return nil, fmt.Errorf("decode %s %s/%s: %w", kind, o.Metadata.Namespace, o.Metadata.Name, err)
	}
	if err := decode(o.Status, &st); err != nil {
		return nil, fmt.Errorf("decode %s %s/%s: %w", kind, o.Metadata.Namespace, o.Metadata.Name, err)
	}
	w := &workload{kind: kind, plural: plural, namespace: o.Metadata.Namespace, name: o.Metadata.Name,
		marker: spec.Template.Metadata.Annotations[annotationRestartedFor], want: 1,
		unavailable: o.Metadata.Annotations[annotationUnavailableFor]}
	if spec.Replicas != nil {
		w.want = *spec.Replicas
	}
	switch kind {
	case "Deployment":
		w.rolls, w.ready = true, st.AvailableReplicas
		if spec.Paused {
			w.held = "paused"
		}
	case "StatefulSet":
		w.rolls, w.ready = spec.UpdateStrategy.Type != "OnDelete", st.ReadyReplicas
		if w.rolls && spec.UpdateStrategy.RollingUpdate.Partition > 0 {
			w.held = "a rollout partition"
		}
	case "DaemonSet":
		w.rolls, w.want, w.ready = spec.UpdateStrategy.Type != "OnDelete", st.DesiredNumberScheduled, st.NumberReady
	case "ReplicaSet":
		w.ready = st.ReadyReplicas // a bare ReplicaSet never rolls
	}
	return w, nil
}

// restart asks a workload to restart for this conversion, once: its pod
// template gets the marker (a rollout, as kubectl rollout restart does).
// One that doesn't roll on a template change has its old pods evicted,
// each through its disruption budget, again on each pass until gone.
func (p *Provider) restart(ctx context.Context, w *workload, marker string) error {
	if w.marker != marker {
		patch := map[string]any{"spec": map[string]any{"template": map[string]any{
			"metadata": map[string]any{"annotations": map[string]string{annotationRestartedFor: marker}}}}}
		if w.want > 0 && w.ready == 0 {
			// Nothing of it was available before this restart: noted with
			// the restart, in the same write, so a later pass knows.
			patch["metadata"] = map[string]any{"annotations": map[string]string{annotationUnavailableFor: marker}}
			w.unavailable = marker
		}
		path := "/apis/apps/v1/namespaces/" + w.namespace + "/" + w.plural + "/" + w.name
		if _, err := p.client.Patch(ctx, path, patch); err != nil && !errors.Is(err, kube.ErrNotFound) {
			return fmt.Errorf("restart %s: %w", w.key(), err)
		}
		w.marker = marker
	}
	if w.rolls {
		return nil
	}
	for _, m := range w.stale {
		if m.DeletionTimestamp != "" {
			continue
		}
		out, msg, err := p.evict(ctx, reconcile.PodRef{Namespace: m.Namespace, Name: m.Name})
		if err != nil {
			return fmt.Errorf("restart %s: %w", w.key(), err)
		}
		if out == evictBudget || out == evictRefused {
			w.refused = msg
		}
	}
	return nil
}

// dnsCheck makes a Service now and asks the cluster's DNS for it. Run
// on a cluster machine (serendipd's place), the DNS Service's address is
// reachable; elsewhere the check is skipped as unreachable.
func (p *Provider) dnsCheck(ctx context.Context) (reconcile.DNSCheck, string) {
	dns, err := p.client.Get(ctx, "/api/v1/namespaces/"+systemNamespace+"/services/"+dnsService)
	if err != nil {
		return reconcile.DNSUnreachable, "the DNS check was skipped: the cluster's DNS Service can't be read (" + err.Error() + ")"
	}
	var spec struct {
		ClusterIP string `json:"clusterIP"`
	}
	if err := decode(dns.Spec, &spec); err != nil || net.ParseIP(spec.ClusterIP) == nil {
		return reconcile.DNSUnreachable, "the DNS check was skipped: the cluster's DNS Service has no address"
	}
	// A name that must exist first: failing that, either the DNS can't
	// be reached from here (skipped) or it answers wrongly (not resolved).
	known := "kubernetes.default.svc." + clusterDomain
	if found, err := p.lookup(ctx, spec.ClusterIP, known); !found {
		if ctx.Err() != nil { // this pass ran out of time, which says nothing about the DNS
			return reconcile.DNSNotResolved, "the DNS check was cut short: " + ctx.Err().Error()
		}
		if unreachable(err) {
			return reconcile.DNSUnreachable, "the DNS check was skipped: the cluster's DNS can't be asked from this server (" + errText(err) + ")"
		}
		return reconcile.DNSNotResolved, fmt.Sprintf("the cluster's DNS doesn't resolve %s (%s)", known, errText(err))
	}
	services := "/api/v1/namespaces/" + systemNamespace + "/services"
	p.removeCanaries(ctx, services)
	name := "serendip-dns-check-" + strconv.FormatInt(p.now().Unix(), 10)
	canary, _ := json.Marshal(map[string]any{"ports": []map[string]any{{"port": 80}}})
	if _, err := p.client.Create(ctx, services, kube.Object{APIVersion: "v1", Kind: "Service",
		Metadata: kube.ObjectMeta{Name: name, Namespace: systemNamespace, Labels: map[string]string{labelDNSCheck: "true"}},
		Spec:     canary}); err != nil {
		return reconcile.DNSNotResolved, "a Service made now couldn't be made: " + err.Error()
	}
	defer func() {
		// Even when ctx has ended, but not for long.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		p.removeCanaries(rctx, services)
	}()
	host := name + "." + systemNamespace + ".svc." + clusterDomain
	var last error
	for try := range p.dnsTries {
		if try > 0 {
			t := time.NewTimer(p.dnsWait)
			select {
			case <-ctx.Done():
				t.Stop()
				return reconcile.DNSNotResolved, "the DNS check was cut short: " + ctx.Err().Error()
			case <-t.C:
			}
		}
		found, err := p.lookup(ctx, spec.ClusterIP, host)
		if found {
			return reconcile.DNSResolved, "a Service made now resolves through the cluster's DNS"
		}
		last = err
	}
	// The DNS answered for a known name: any failure here is the stale
	// watch, or a DNS still coming back; the next pass asks again.
	return reconcile.DNSNotResolved, fmt.Sprintf("a Service made now doesn't resolve through the cluster's DNS (%s)", errText(last))
}

// unreachable is a lookup that never got an answer: no route, refused,
// or timed out. A "no such host" or a server failure is an answer.
func unreachable(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsTimeout || (!dnsErr.IsNotFound && !dnsErr.Temporary())
	}
	return err != nil
}

func errText(err error) string {
	if err == nil {
		return "no address"
	}
	return err.Error()
}

// removeCanaries deletes every canary Service, a leftover included.
func (p *Provider) removeCanaries(ctx context.Context, services string) {
	items, err := p.client.List(ctx, services+"?labelSelector="+url.QueryEscape(labelDNSCheck))
	if err != nil {
		return
	}
	for _, o := range items {
		_ = p.client.Delete(ctx, services+"/"+o.Metadata.Name)
	}
}

// lookupDNS asks the DNS server at addr for host, over UDP.
func lookupDNS(ctx context.Context, addr, host string) (bool, error) {
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 2 * time.Second}
		return d.DialContext(ctx, "udp", net.JoinHostPort(addr, "53"))
	}}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := r.LookupHost(ctx, host)
	return len(ips) > 0, err
}
