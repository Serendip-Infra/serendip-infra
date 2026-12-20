package longhorn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// movedAnnotation marks a node record whose copies Serendip asked to move,
// for an approved drain or removal: only those are undone or forgotten
// later, never a person's own setting. Its value says whether scheduling was
// on before.
const (
	movedAnnotation = "serendip.dev/moving-copies"
	wasOn, wasOff   = "scheduling-was-on", "scheduling-was-off"
)

const podsPath = "/api/v1/namespaces/" + Namespace + "/pods"

const diskNote = "What its disk still has of volumes' copies is in /var/lib/longhorn: delete that folder before the machine is used for something else"

var _ reconcile.VolumeCopies = (*Claims)(nil)

// listOwn is the items at one of the package's own paths; found is false
// when its resource types aren't in the cluster.
func listOwn(ctx context.Context, c *kubernetes.Client, path string) (items []kubernetes.Object, found bool, err error) {
	items, err = c.List(ctx, path)
	if se, ok := errors.AsType[*kubernetes.StatusError](err); errors.Is(err, kubernetes.ErrNotFound) || (ok && se.Code == http.StatusNotFound) {
		return nil, false, nil
	}
	return items, err == nil, err
}

// record is the package's record of a machine.
type record struct {
	name     string
	allowed  bool // scheduling is on
	evicting bool
	mark     string    // movedAnnotation's value
	takes    bool      // allowed, and the package says it can take copies now
	present  bool      // the cluster has the machine
	usable   bool      // the machine takes workloads
	since    time.Time // when the package last saw it come or go
}

// replica is one copy of a volume.
type replica struct {
	name, volume, machine string
	whole                 bool
	data                  bool // it has held the volume's data
	building              bool
}

// survey is every copy and every machine, read once.
type survey struct {
	installed bool
	records   map[string]record
	replicas  []replica
	ready     map[string]bool // the cluster's machines
	volumes   map[string]reconcile.VolumeRef
}

func readRecords(ctx context.Context, c *kubernetes.Client) (out map[string]record, ready map[string]bool, installed bool, err error) {
	items, installed, err := listOwn(ctx, c, apiPath+"/nodes")
	if err != nil {
		return nil, nil, false, fmt.Errorf("longhorn: list its nodes: %w", err)
	}
	if !installed {
		return nil, nil, false, nil
	}
	machines, err := c.List(ctx, "/api/v1/nodes")
	if err != nil {
		return nil, nil, false, fmt.Errorf("longhorn: list the cluster's nodes: %w", err)
	}
	known, ready := map[string]node{}, map[string]bool{}
	for _, o := range machines {
		n, err := readNode(o)
		if err != nil {
			return nil, nil, false, err
		}
		known[n.name], ready[n.name] = n, n.ready
	}
	out = map[string]record{}
	for _, o := range items {
		var spec struct {
			AllowScheduling   bool `json:"allowScheduling"`
			EvictionRequested bool `json:"evictionRequested"`
		}
		var st struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
				Since  string `json:"lastTransitionTime"`
			} `json:"conditions"`
		}
		if err := decode(o, &spec, &st); err != nil {
			return nil, nil, false, err
		}
		n, present := known[o.Metadata.Name]
		r := record{name: o.Metadata.Name, allowed: spec.AllowScheduling, evicting: spec.EvictionRequested,
			mark: o.Metadata.Annotations[movedAnnotation], present: present, usable: n.usable}
		r.takes = r.allowed && r.usable
		for _, c := range st.Conditions {
			if c.Type == "Ready" {
				r.since, _ = time.Parse(time.RFC3339, c.Since) // zero: unknown
			}
			if (c.Type == "Ready" || c.Type == "Schedulable") && c.Status != "True" {
				r.takes = false
			}
		}
		out[r.name] = r
	}
	return out, ready, true, nil
}

func readSurvey(ctx context.Context, c *kubernetes.Client) (survey, error) {
	s := survey{volumes: map[string]reconcile.VolumeRef{}}
	var err error
	if s.records, s.ready, s.installed, err = readRecords(ctx, c); err != nil || !s.installed {
		return s, err
	}
	vols, _, err := listOwn(ctx, c, apiPath+"/volumes")
	if err != nil {
		return s, fmt.Errorf("longhorn: list its volumes: %w", err)
	}
	for _, o := range vols {
		if o.Metadata.DeletionTimestamp != "" {
			continue
		}
		var st struct {
			Kubernetes struct {
				PVName    string `json:"pvName"`
				Namespace string `json:"namespace"`
				PVCName   string `json:"pvcName"`
			} `json:"kubernetesStatus"`
		}
		if err := decode(o, nil, &st); err != nil {
			return s, err
		}
		ref := reconcile.VolumeRef{Volume: o.Metadata.Name, ClaimNamespace: st.Kubernetes.Namespace, Claim: st.Kubernetes.PVCName, Replicated: true}
		if st.Kubernetes.PVName != "" {
			ref.Volume = st.Kubernetes.PVName
		}
		s.volumes[o.Metadata.Name] = ref
	}
	reps, _, err := listOwn(ctx, c, apiPath+"/replicas")
	if err != nil {
		return s, fmt.Errorf("longhorn: list its copies: %w", err)
	}
	for _, o := range reps {
		var r struct {
			Volume        string `json:"volumeName"`
			NodeID        string `json:"nodeID"`
			HealthyAt     string `json:"healthyAt"`
			LastHealthyAt string `json:"lastHealthyAt"`
			FailedAt      string `json:"failedAt"`
		}
		if err := decode(o, &r, nil); err != nil {
			return s, err
		}
		going := o.Metadata.DeletionTimestamp != ""
		s.replicas = append(s.replicas, replica{name: o.Metadata.Name, volume: r.Volume, machine: r.NodeID,
			whole:    r.HealthyAt != "" && r.FailedAt == "" && !going,
			data:     (r.HealthyAt != "" || r.LastHealthyAt != "" || r.FailedAt != "") && !going,
			building: r.NodeID != "" && r.HealthyAt == "" && r.FailedAt == "" && !going})
	}
	return s, nil
}

// safeWithout reports whether a volume has a whole copy on a machine other
// than this one that's ready and isn't giving its copies up too.
func (s survey) safeWithout(volume, machine string) bool {
	return slices.ContainsFunc(s.replicas, func(r replica) bool {
		return r.volume == volume && r.machine != machine && r.whole && s.ready[r.machine] && !s.records[r.machine].evicting
	})
}

// place reports whether another machine could take a copy of a volume: one
// that takes copies, and has no whole copy of this one.
func (s survey) place(volume, machine string) bool {
	for _, m := range s.records {
		if m.name != machine && m.takes && !slices.ContainsFunc(s.replicas, func(r replica) bool {
			return r.volume == volume && r.machine == m.name && r.whole
		}) {
			return true
		}
	}
	return false
}

// on are the volumes with a copy on a machine that passes keep, sorted.
func (s survey) on(machine string, keep func(replica) bool) []string {
	var out []string
	for _, r := range s.replicas {
		if _, known := s.volumes[r.volume]; known && r.machine == machine && keep(r) {
			out = append(out, r.volume)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s survey) lastOn(machine string) []reconcile.VolumeRef {
	var out []reconcile.VolumeRef
	// A failed copy counts: it may be all that's left to recover from.
	for _, v := range s.on(machine, func(r replica) bool { return r.data }) {
		if !s.safeWithout(v, machine) {
			out = append(out, s.volumes[v])
		}
	}
	return out
}

// LastCopies are the volumes whose only usable copy is on the machine.
func (p *Claims) LastCopies(ctx context.Context, machine string) ([]reconcile.VolumeRef, error) {
	s, err := readSurvey(ctx, p.client)
	if err != nil {
		return nil, err
	}
	return s.lastOn(machine), nil
}

// MoveCopies turns the machine's eviction on, once, and reports what's left.
// The package makes each copy elsewhere before it deletes the one here.
func (p *Claims) MoveCopies(ctx context.Context, machine string) (reconcile.CopyMove, error) {
	s, err := readSurvey(ctx, p.client)
	if err != nil {
		return reconcile.CopyMove{}, err
	}
	rec, ok := s.records[machine]
	if ok && !rec.evicting {
		// Its webhook wants scheduling off in the same change.
		mark := wasOff
		if rec.allowed {
			mark = wasOn
		}
		patch := map[string]any{
			"metadata": map[string]any{"annotations": map[string]any{movedAnnotation: mark}},
			"spec":     map[string]any{"allowScheduling": false, "evictionRequested": true},
		}
		if _, err := p.client.Patch(ctx, apiPath+"/nodes/"+machine, patch); err != nil {
			return reconcile.CopyMove{}, fmt.Errorf("longhorn: ask for node %s's copies to move: %w", machine, err)
		}
	}
	var out reconcile.CopyMove
	for _, v := range s.on(machine, func(r replica) bool { return r.data }) {
		safe := s.safeWithout(v, machine)
		// A failed copy of a volume that's safe elsewhere needs no moving.
		if safe && !slices.Contains(s.on(machine, func(r replica) bool { return r.whole }), v) {
			continue
		}
		building := slices.ContainsFunc(s.replicas, func(r replica) bool { return r.volume == v && r.machine != machine && r.building })
		out.Moving = out.Moving || building
		out.Left = append(out.Left, reconcile.CopyLeft{VolumeRef: s.volumes[v], Last: !safe, NoPlace: !building && !s.place(v, machine)})
	}
	return out, nil
}

// KeepCopies undoes MoveCopies, if it was Serendip that asked.
func (p *Claims) KeepCopies(ctx context.Context, machine string) error {
	records, _, _, err := readRecords(ctx, p.client)
	if err != nil {
		return err
	}
	if records[machine].mark == "" {
		return nil
	}
	return keepCopies(ctx, p.client, records[machine])
}

func keepCopies(ctx context.Context, c *kubernetes.Client, rec record) error {
	if _, err := c.Patch(ctx, apiPath+"/nodes/"+rec.name, map[string]any{
		"metadata": map[string]any{"annotations": map[string]any{movedAnnotation: nil}},
		"spec":     map[string]any{"allowScheduling": rec.mark == wasOn, "evictionRequested": false},
	}); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("longhorn: let node %s hold copies again: %w", rec.name, err)
	}
	return nil
}

// ForgetMachine deletes the package's records of a machine that left the
// cluster, the copies first: its webhook refuses a node that has any.
func (p *Claims) ForgetMachine(ctx context.Context, machine string, acknowledged []string) (left string, done bool, err error) {
	s, err := readSurvey(ctx, p.client)
	if err != nil {
		return "", false, err
	}
	if !s.installed {
		return "", true, nil
	}
	rec, ok := s.records[machine]
	if !ok {
		return diskNote, true, nil
	}
	if rec.present {
		return diskNote, false, nil // never a machine the cluster still has
	}
	var last []string
	for _, v := range s.lastOn(machine) {
		if !slices.Contains(acknowledged, v.Volume) {
			last = append(last, v.Volume)
		}
	}
	if len(last) > 0 {
		// The other copy was lost after the last check. What's on the
		// machine's disk may be all there is.
		return "It had the only usable copy of " + strings.Join(last, ", ") + " by the time it left: keep its disk, whose /var/lib/longhorn has the data", true, nil
	}
	err = forget(ctx, p.client, s, rec)
	if errors.Is(err, errCopiesGoing) {
		return diskNote, false, nil
	}
	return diskNote, err == nil, err
}

// goneFor is how long a machine is out of the cluster before settle forgets it.
const goneFor = time.Hour

var errCopiesGoing = errors.New("longhorn: its copies are still being deleted")

// forget deletes the record of a machine that's gone, and those of its
// copies. errCopiesGoing: again later.
func forget(ctx context.Context, c *kubernetes.Client, s survey, rec record) error {
	path := apiPath + "/nodes/" + rec.name
	if rec.allowed {
		// The only change its webhook allows once the machine is gone.
		if _, err := c.Patch(ctx, path, map[string]any{"spec": map[string]any{"allowScheduling": false}}); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: turn off its record of node %s, which is gone: %w", rec.name, err)
		}
	}
	going := false
	for _, r := range s.replicas {
		if r.machine != rec.name {
			continue
		}
		going = true
		if err := c.Delete(ctx, apiPath+"/replicas/"+r.name); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("longhorn: delete its record of copy %s on node %s, which is gone: %w", r.name, rec.name, err)
		}
	}
	if going {
		return errCopiesGoing
	}
	if err := c.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("longhorn: delete its record of node %s, which is gone: %w", rec.name, err)
	}
	return nil
}

// helpers are the pods the package runs one of (values) with a disruption
// budget of one, so no eviction ever moves them. They hold no data: while one
// restarts, attaching or making a volume waits.
var helpers = []string{"csi-attacher", "csi-provisioner"}

// MoveHelpers deletes the machine's helpers: their Deployments start them
// again on a machine that takes workloads. A pod with data (an instance
// manager) is never one.
func (p *Claims) MoveHelpers(ctx context.Context, machine string) error {
	for _, app := range helpers {
		pods, err := p.client.List(ctx, podsPath+"?labelSelector="+url.QueryEscape("app="+app))
		if err != nil {
			return fmt.Errorf("longhorn: list its %s: %w", app, err)
		}
		for _, o := range pods {
			var spec struct {
				NodeName string `json:"nodeName"`
			}
			if err := decode(o, &spec, nil); err != nil {
				return err
			}
			if spec.NodeName != machine || o.Metadata.Labels["app"] != app || o.Metadata.DeletionTimestamp != "" {
				continue
			}
			if err := p.client.Delete(ctx, podsPath+"/"+o.Metadata.Name); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
				return fmt.Errorf("longhorn: move %s off node %s: %w", o.Metadata.Name, machine, err)
			}
			log.Printf("longhorn: %s is restarted on another node, as %s is being drained", app, machine)
		}
	}
	return nil
}

// Owns reports whether a pod is the package's.
func (p *Claims) Owns(pod reconcile.PodRef) bool { return pod.Namespace == Namespace }

// settle finishes what an approved drain or removal (movedAnnotation)
// couldn't: it lets a machine that takes workloads again hold copies, and
// forgets one gone for over an hour, unless that has a volume's only copy. A
// machine that leaves to rejoin in another role is back long before.
func (i *Installer) settle(ctx context.Context) error {
	records, _, _, err := readRecords(ctx, i.client)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range sortedNames(records) {
		r := records[name]
		switch {
		case r.mark == "":
		case r.usable:
			errs = append(errs, keepCopies(ctx, i.client, r))
		case !r.present && !r.since.IsZero() && i.now().Sub(r.since) > goneFor:
			s, err := readSurvey(ctx, i.client)
			if err != nil {
				return err
			}
			if len(s.lastOn(name)) > 0 {
				continue
			}
			if err := forget(ctx, i.client, s, r); err != nil && !errors.Is(err, errCopiesGoing) {
				errs = append(errs, err)
			} else {
				log.Printf("longhorn: forgetting node %s, whose removal is done: its record and its copies' are deleted", name)
			}
		}
	}
	return errors.Join(errs...)
}

func sortedNames(m map[string]record) []string {
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	slices.SortFunc(out, strings.Compare)
	return out
}
