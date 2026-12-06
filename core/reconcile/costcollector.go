package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	// CostSampleEvery is the collector's period, aligned to :00, :05 and
	// so on, UTC (specs/030 plan decision 8).
	CostSampleEvery = 5 * time.Minute
	// CostMaxInterval caps an interval: a stored last sample this old or
	// older isn't reused after a restart, and a longer interval in a run
	// (a failed sample, a forward clock jump) applies only its last 10
	// minutes; the rest is uncovered (plan decisions 8 and 10).
	CostMaxInterval = 10 * time.Minute
	// costSampleTimeout bounds one sample's cluster reads, and
	// costHoldersTimeout its holder snapshot reads.
	costSampleTimeout  = time.Minute
	costHoldersTimeout = 30 * time.Second
)

// CostHolderResolver gives the attribution snapshots of the Deployments
// with the given IDs. A Deployment that's gone is left out: its earlier
// snapshot stays valid.
type CostHolderResolver interface {
	CostHolders(ctx context.Context, deploymentIDs []string) ([]store.CostHolder, error)
}

// CostCollector samples the cluster every 5 minutes and applies each
// interval, reconciled per node, to the cost store (specs/030 plan
// decision 8). It's one goroutine beside the engine, like the alert
// evaluator. Everything one sample writes is one ApplySample transaction,
// so a crash or a replay never counts twice.
type CostCollector struct {
	sampler ResourceSampler
	costs   store.CostStore
	holders CostHolderResolver
	now     func() time.Time

	// mu serializes Tick: Run is its only caller in serendipd (one
	// goroutine), but Tick is exported and tests call it directly. It's
	// held across the sample and its write, which is fine for one caller.
	mu sync.Mutex
	// prev is the sample that starts the next interval; nil before the
	// first, and after a gap.
	prev *ClusterSample
	// loaded is set once the stored last sample has been considered.
	loaded bool
	// onApplied see each sample's time and what it applied, in order
	// (tests, T011's use fill after a close, T022's budget evaluator).
	// They run after the lock is released.
	onApplied []func(ctx context.Context, at time.Time, applied store.CostApplied)

	// retention, when set, is the daily pass (T012), and passDue when it
	// next runs; both are used on the collector's goroutine only.
	retention *CostRetention
	passDue   time.Time
}

// NewCostCollector builds a collector. now is the wall clock (time.Now
// outside tests).
func NewCostCollector(sampler ResourceSampler, costs store.CostStore, holders CostHolderResolver, now func() time.Time) *CostCollector {
	if now == nil {
		now = time.Now
	}
	return &CostCollector{sampler: sampler, costs: costs, holders: holders, now: now}
}

// OnApplied adds a hook run after each committed sample with the sample's
// time (its 5-minute mark, UTC) and what it applied and closed; hooks run
// in the order added. Add them before Run. A hook that needs "now" in the
// sample's terms uses at, never the wall clock: a sample can be applied
// after its mark, and an earlier hook can run long.
func (c *CostCollector) OnApplied(f func(ctx context.Context, at time.Time, applied store.CostApplied)) *CostCollector {
	c.onApplied = append(c.onApplied, f)
	return c
}

// Run samples at each 5-minute mark until ctx ends.
func (c *CostCollector) Run(ctx context.Context) {
	for {
		now := c.now().UTC()
		next := now.Truncate(CostSampleEvery).Add(CostSampleEvery)
		t := time.NewTimer(next.Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		// The mark the sample is really taken at: a timer that fired late
		// (a suspended laptop) mustn't stamp today's reads with an old
		// mark; the interval cap then handles the gap.
		at := c.now().UTC().Truncate(CostSampleEvery)
		if !at.Equal(next) {
			log.Printf("reconcile: costs: due at %s, sampling at %s", next.Format(time.RFC3339), at.Format(time.RFC3339))
		}
		if err := c.Tick(ctx, at); err != nil && ctx.Err() == nil {
			log.Printf("reconcile: costs: sample at %s: %v", at.Format(time.RFC3339), err)
		}
	}
}

// Tick takes the sample at at (a 5-minute mark) and applies the interval
// since the previous one. A failed sample or apply keeps the previous
// sample, so the next tick covers the span again, capped at 10 minutes.
// After it, the daily pass runs when it's due.
func (c *CostCollector) Tick(ctx context.Context, at time.Time) error {
	at = at.UTC()
	applied, ok, err := c.tick(ctx, at)
	if ok {
		for _, f := range c.onApplied {
			f(ctx, at, applied)
		}
	}
	c.maintain(ctx, at)
	return err
}

// tick does Tick's work under the lock; ok is set when a sample was
// applied.
func (c *CostCollector) tick(ctx context.Context, at time.Time) (store.CostApplied, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		if err := c.load(ctx, at); err != nil {
			return store.CostApplied{}, false, err
		}
		c.loaded = true
	}
	if c.prev != nil && !c.prev.At.Before(at) {
		// The wall clock went back (or the mark repeats): everything up to
		// the previous sample is applied already, and that sample stays
		// the next interval's start (plan decision 10).
		if c.prev.At.Equal(at) {
			log.Printf("reconcile: costs: the mark %s was sampled already: sample skipped", at.Format(time.RFC3339))
		} else {
			log.Printf("reconcile: costs: the clock went back from %s to %s: sample skipped",
				c.prev.At.Format(time.RFC3339), at.Format(time.RFC3339))
		}
		return store.CostApplied{}, false, nil
	}

	sctx, cancel := context.WithTimeout(ctx, costSampleTimeout)
	s, err := c.sampler.Sample(sctx)
	cancel()
	if err != nil {
		return store.CostApplied{}, false, fmt.Errorf("sample: %w", err)
	}
	// The interval runs mark to mark, whenever the reads finished.
	s.At = at

	in := store.CostSample{At: at}
	if c.prev != nil {
		switch from := c.prev.At; {
		case at.Sub(from) > CostMaxInterval:
			log.Printf("reconcile: costs: %s since the last sample: only the last %s applied",
				at.Sub(from), CostMaxInterval)
			in.From = at.Add(-CostMaxInterval)
		default:
			in.From = from
		}
		in.Nodes = CostIntervals(*c.prev)
	}
	for _, n := range s.Nodes {
		in.Seen = append(in.Seen, store.CostNodeRef{UID: n.UID, Name: n.Name})
	}
	if in.Last, err = json.Marshal(s); err != nil {
		return store.CostApplied{}, false, fmt.Errorf("encode the sample: %w", err)
	}
	// Snapshots matter only for Deployments new since the last refresh;
	// failing to read them mustn't lose the interval. The earlier
	// snapshots stay valid, and the next sample refreshes them.
	hctx, cancel := context.WithTimeout(ctx, costHoldersTimeout)
	in.Holders, err = c.holders.CostHolders(hctx, sampleDeployments(s))
	cancel()
	if err != nil {
		log.Printf("reconcile: costs: holder snapshots not refreshed: %v", err)
		in.Holders = nil
	}
	applied, err := c.costs.ApplySample(ctx, in)
	if err != nil {
		return store.CostApplied{}, false, fmt.Errorf("apply: %w", err)
	}
	c.prev = &s
	// A node whose interval was applied already gets 0 seconds: a clock
	// that went back across a restart (the in-memory check above can't
	// see it then), or a replay. Neither should be silent.
	if !in.From.IsZero() && in.From.Before(at) {
		var none []string
		for _, n := range in.Nodes {
			if applied.Seconds[n.UID] == 0 {
				none = append(none, n.UID)
			}
		}
		if len(none) > 0 {
			log.Printf("reconcile: costs: nothing applied for %d node(s) over [%s, %s), applied past it already (the clock went back?): %v",
				len(none), in.From.Format(time.RFC3339), at.Format(time.RFC3339), none)
		}
	}
	return applied, true, nil
}

// load starts from the stored last sample when it's newer than 10 minutes
// at at; otherwise the gap is uncovered (spec criterion 15).
func (c *CostCollector) load(ctx context.Context, at time.Time) error {
	last, ok, err := c.costs.LastSample(ctx)
	if err != nil {
		return fmt.Errorf("read the last sample: %w", err)
	}
	if !ok {
		return nil
	}
	if age := at.Sub(last.At); age <= 0 || age >= CostMaxInterval {
		log.Printf("reconcile: costs: the last sample (%s) is %s old: starting fresh", last.At.UTC().Format(time.RFC3339), age)
		return nil
	}
	var s ClusterSample
	if err := json.Unmarshal(last.Sample, &s); err != nil {
		// A sample this version can't read is a gap, not a stuck loop.
		log.Printf("reconcile: costs: the last sample can't be read, starting fresh: %v", err)
		return nil
	}
	s.At = last.At.UTC()
	c.prev = &s
	return nil
}

// CostIntervals turns the sample that starts an interval into its amounts
// per node, reconciled (core/cost.ReconcileInterval): each holder's
// requests and shares, the idle and non-allocatable lines, and claimed
// storage on its owner's line. Claims bound to no sampled node go on
// store.CostNoNode, so none is lost.
func CostIntervals(s ClusterSample) []store.CostNodeInterval {
	nodes := make(map[string]bool, len(s.Nodes))
	for _, n := range s.Nodes {
		nodes[n.UID] = true
	}
	storage := map[string]map[string]int64{} // node UID → holder → bytes
	for _, cl := range s.Claims {
		node := cl.NodeUID
		if !nodes[node] {
			node = store.CostNoNode
		}
		if storage[node] == nil {
			storage[node] = map[string]int64{}
		}
		storage[node][cl.Holder] += max(cl.Bytes, 0)
	}

	out := make([]store.CostNodeInterval, 0, len(s.Nodes)+1)
	for _, n := range s.Nodes {
		in := cost.IntervalSample{Capacity: n.Capacity, Allocatable: n.Allocatable}
		for _, h := range n.Holders {
			in.Holders = append(in.Holders, cost.HolderRequest{Holder: h.Holder, Requests: h.Requests})
		}
		r := cost.ReconcileInterval(in)
		iv := store.CostNodeInterval{
			CostNodeRef: store.CostNodeRef{UID: n.UID, Name: n.Name},
			Capacity:    n.Capacity, Allocatable: n.Allocatable, Overcommitment: r.Overcommitment,
		}
		claimed := storage[n.UID]
		for _, h := range r.Holders {
			req := cost.Quantities{CPUMilli: h.Requests.CPUMilli, MemoryBytes: h.Requests.MemoryBytes, StorageBytes: claimed[h.Holder]}
			delete(claimed, h.Holder)
			iv.Lines = append(iv.Lines, store.CostLine{Holder: h.Holder, Requests: req, Shares: h.Shares})
		}
		iv.Lines = append(iv.Lines, storageLines(claimed)...)
		iv.Lines = append(iv.Lines,
			store.CostLine{Holder: cost.HolderIdle, Shares: r.Idle},
			store.CostLine{Holder: cost.HolderNonAllocatable, Shares: r.NonAllocatable})
		out = append(out, iv)
	}
	if lines := storageLines(storage[store.CostNoNode]); len(lines) > 0 {
		out = append(out, store.CostNodeInterval{CostNodeRef: store.CostNodeRef{UID: store.CostNoNode}, Lines: lines})
	}
	return out
}

// storageLines are the claim-only lines, by holder, sorted.
func storageLines(claimed map[string]int64) []store.CostLine {
	out := make([]store.CostLine, 0, len(claimed))
	for holder, bytes := range claimed {
		out = append(out, store.CostLine{Holder: holder, Requests: cost.Quantities{StorageBytes: bytes}})
	}
	slices.SortFunc(out, func(a, b store.CostLine) int { return strings.Compare(a.Holder, b.Holder) })
	return out
}

// sampleDeployments are the Deployment IDs a sample attributes anything
// to, sorted, each once.
func sampleDeployments(s ClusterSample) []string {
	seen := map[string]bool{}
	add := func(h string) {
		if h != cost.HolderPlatform && h != cost.HolderUnattributed && h != "" {
			seen[h] = true
		}
	}
	for _, n := range s.Nodes {
		for _, h := range n.Holders {
			add(h.Holder)
		}
	}
	for _, cl := range s.Claims {
		add(cl.Holder)
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// StoreCostHolders resolves snapshots from the resource stores: a
// Deployment's Component (its spec) and Environment (its owner), the
// Component's Application (its owner) and the Application's Project.
type StoreCostHolders struct {
	Deployments  store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	Components   store.Store[resource.ComponentSpec, resource.ComponentStatus]
	Applications store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	Environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	Projects     store.Store[resource.ProjectSpec, resource.ProjectStatus]
}

// CostHolders implements CostHolderResolver. A link that's gone leaves its
// IDs and names empty rather than failing the sample.
func (h StoreCostHolders) CostHolders(ctx context.Context, ids []string) ([]store.CostHolder, error) {
	names := map[string]string{} // resource ID → name, per call
	owners := map[string]string{}
	get := func(id string, read func(context.Context, string) (resource.Metadata, error), ownerKind resource.Kind) (string, error) {
		if id == "" {
			return "", nil
		}
		if _, ok := names[id]; ok {
			return owners[id], nil
		}
		m, err := read(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			names[id] = ""
			return "", nil
		}
		if err != nil {
			return "", err
		}
		names[id], owners[id] = m.Name, ownerOf(m, ownerKind)
		return owners[id], nil
	}
	out := make([]store.CostHolder, 0, len(ids))
	for _, id := range ids {
		d, err := h.Deployments.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s := store.CostHolder{DeploymentID: id, ComponentID: d.Spec.Component,
			EnvironmentID: ownerOf(d.Metadata, resource.KindEnvironment)}
		if s.ApplicationID, err = get(s.ComponentID, metadataOf(h.Components.Get), resource.KindApplication); err != nil {
			return nil, err
		}
		if s.ProjectID, err = get(s.ApplicationID, metadataOf(h.Applications.Get), resource.KindProject); err != nil {
			return nil, err
		}
		envProject, err := get(s.EnvironmentID, metadataOf(h.Environments.Get), resource.KindProject)
		if err != nil {
			return nil, err
		}
		if s.ProjectID == "" {
			s.ProjectID = envProject
		}
		if _, err := get(s.ProjectID, metadataOf(h.Projects.Get), ""); err != nil {
			return nil, err
		}
		s.ComponentName, s.ApplicationName = names[s.ComponentID], names[s.ApplicationID]
		s.EnvironmentName, s.ProjectName = names[s.EnvironmentID], names[s.ProjectID]
		out = append(out, s)
	}
	return out, nil
}

// metadataOf adapts a typed store's Get to a metadata read.
func metadataOf[S, St any](get func(context.Context, string) (resource.Resource[S, St], error)) func(context.Context, string) (resource.Metadata, error) {
	return func(ctx context.Context, id string) (resource.Metadata, error) {
		r, err := get(ctx, id)
		return r.Metadata, err
	}
}
