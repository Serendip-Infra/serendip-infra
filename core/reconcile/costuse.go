package reconcile

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Measured use (specs/030 plan decisions 8 and 9): after an hour closes,
// one call reads every Deployment's use in it, which is shown beside the
// requests and never charged.

// WorkloadKey names one Deployment's pods by Serendip IDs: its Component
// and the Environment it runs in.
type WorkloadKey struct {
	ComponentID, EnvironmentID string
}

// UsageReader is optional on an ObservabilityProvider that stores the
// pods' CPU and memory (plan decision 9). It returns each key's measured
// use over [from, to), integrated (millicore-seconds and byte-seconds)
// and summed over its pods, a pod counting only while it ran. It's one
// grouped read, never one per key. A key with nothing stored is absent
// from the answer. It answers ErrNotCollected when the package doesn't
// store the pods' use.
type UsageReader interface {
	UsageByWorkload(ctx context.Context, keys []WorkloadKey, from, to time.Time) (map[WorkloadKey]cost.Quantities, error)
}

const (
	// costUseDelay is how long after an hour's end its first read waits,
	// so the metrics store has the hour's last scrapes. With samples every
	// 5 minutes, the read happens at the sample after the one that closed
	// the hour.
	costUseDelay = 2 * time.Minute
	// costUseRetry is when a failed or partial read is tried again: at the
	// next close, an hour on. It's tried twice in all.
	costUseRetry = time.Hour
	// costUseBudget bounds one call. OnApplied runs on the collector's
	// goroutine, after a sample, so it must end well before the next one
	// (CostSampleEvery): what's left of a backlog waits for the next sample.
	costUseBudget = 2 * time.Minute
	// costUseTimeout bounds one hour's read and write.
	costUseTimeout = time.Minute
	// costUseKeep is how many hours back a filled hour is remembered, so
	// a node that's gone closing the hour 10 minutes later doesn't cause a
	// second read.
	costUseKeep = 48
)

// CostUse fills cpu_used and mem_used for each hour that closes. Every
// node's rows in an hour are final by its first close: the closing sample
// applies every node it sees in one transaction, and a node no longer
// sampled gets no more intervals. So the hour is read once.
//
// A failed read leaves the use null ("not measured") and is tried once
// more an hour later, as is a package that isn't Ready yet (quietly: it
// may not be installed). An answer missing some Deployments writes what it
// has and is read once more an hour later; a Deployment with no pods
// running stays unmeasured. A package that doesn't store use leaves the
// hour unmeasured with no retry. The pending hours are kept in memory
// only: a restart forgets them (RP-154).
//
// OnApplied is called from one goroutine (the collector's); the lock
// covers the queue, never a read.
type CostUse struct {
	reader UsageReader
	costs  store.CostStore
	now    func() time.Time

	mu sync.Mutex
	// done are the hours filled or given up on.
	done map[int64]bool
	// pending are the hours to read, with the attempts so far and when the
	// next may start.
	pending map[int64]*costUsePending
}

type costUsePending struct {
	attempts int
	due      time.Time
}

// NewCostUse builds the filler; its OnApplied is the collector's hook.
// now is the wall clock (time.Now outside tests).
func NewCostUse(reader UsageReader, costs store.CostStore, now func() time.Time) *CostUse {
	if now == nil {
		now = time.Now
	}
	return &CostUse{reader: reader, costs: costs, now: now, done: map[int64]bool{}, pending: map[int64]*costUsePending{}}
}

// OnApplied queues the hours a sample closed, and reads the pending hours
// that are due, oldest first, within costUseBudget. Retries are timed by
// the wall clock, so the sample's time isn't used.
func (u *CostUse) OnApplied(ctx context.Context, _ time.Time, applied store.CostApplied) {
	now := u.now()
	bctx, cancel := context.WithTimeout(ctx, costUseBudget)
	defer cancel()
	for _, h := range u.queue(applied, now) {
		if bctx.Err() != nil {
			break // the rest waits for the next sample
		}
		asked, missing, err := u.fill(bctx, h)
		u.settle(h, now, asked, missing, err, err != nil && bctx.Err() != nil)
	}
}

// queue adds the hours applied closed, prunes old ones, and returns the
// pending hours due at now, oldest first.
func (u *CostUse) queue(applied store.CostApplied, now time.Time) []int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, k := range applied.Closed {
		if !u.done[k.Hour] && u.pending[k.Hour] == nil {
			u.pending[k.Hour] = &costUsePending{due: hourTime(k.Hour + 1).Add(costUseDelay)}
		}
	}
	var newest int64
	for h := range u.done {
		newest = max(newest, h)
	}
	for h := range u.pending {
		newest = max(newest, h)
	}
	for h := range u.done {
		if h < newest-costUseKeep {
			delete(u.done, h)
		}
	}
	var due []int64
	for h, p := range u.pending {
		switch {
		case h < newest-costUseKeep:
			delete(u.pending, h)
		case !now.Before(p.due):
			due = append(due, h)
		}
	}
	slices.Sort(due)
	return due
}

// settle records hour h's read: asked Deployments were asked for, missing
// of them weren't in the answer, err is the read's error, and cancelled
// means it was cut short (out of budget, or shutting down), which isn't
// counted as an attempt.
func (u *CostUse) settle(h int64, now time.Time, asked, missing int, err error, cancelled bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	p := u.pending[h]
	if p == nil {
		return
	}
	at := hourTime(h).Format(time.RFC3339)
	switch {
	case cancelled:
	case errors.Is(err, ErrNotCollected), err == nil && missing == 0:
		u.finish(h)
	case p.attempts == 0:
		switch {
		case errors.Is(err, ErrProviderNotReady): // quiet: the package may not be installed
		case err != nil:
			log.Printf("reconcile: costs: use for %s: %v: trying again in an hour", at, err)
		default:
			log.Printf("reconcile: costs: use for %s: %d of %d Deployments not in the answer: reading again in an hour", at, missing, asked)
		}
		p.attempts, p.due = 1, now.Add(costUseRetry)
	default:
		if err != nil && !errors.Is(err, ErrProviderNotReady) {
			log.Printf("reconcile: costs: use for %s: %v: left unmeasured", at, err)
		}
		u.finish(h)
	}
}

// finish marks h filled or given up on.
func (u *CostUse) finish(h int64) {
	u.done[h] = true
	delete(u.pending, h)
}

// fill reads hour h's Deployments' use and writes what it got. It returns
// how many Deployment keys it asked for and how many the answer lacked.
//
// Two holders can share a key: a Deployment deleted and made again for
// the same Component and Environment within the hour. The key's use is
// split between them by their requests in the hour.
func (u *CostUse) fill(ctx context.Context, h int64) (asked, missing int, err error) {
	rows, err := u.costs.Rows(ctx, store.CostQuery{From: h, To: h + 1})
	if err != nil {
		return 0, 0, err
	}
	type holderReq struct {
		holder string
		req    cost.Quantities
	}
	holders := map[WorkloadKey][]holderReq{}
	for _, r := range rows {
		if r.Snapshot == nil || r.Snapshot.ComponentID == "" || r.Snapshot.EnvironmentID == "" {
			continue
		}
		k := WorkloadKey{ComponentID: r.Snapshot.ComponentID, EnvironmentID: r.Snapshot.EnvironmentID}
		hs := holders[k]
		i := slices.IndexFunc(hs, func(x holderReq) bool { return x.holder == r.Holder })
		if i < 0 {
			hs, i = append(hs, holderReq{holder: r.Holder}), len(hs)
		}
		hs[i].req = hs[i].req.Add(r.Requests)
		holders[k] = hs
	}
	if len(holders) == 0 {
		return 0, 0, nil
	}
	keys := make([]WorkloadKey, 0, len(holders))
	for k := range holders {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b WorkloadKey) int {
		return cmp.Or(strings.Compare(a.ComponentID, b.ComponentID), strings.Compare(a.EnvironmentID, b.EnvironmentID))
	})
	ctx, cancel := context.WithTimeout(ctx, costUseTimeout)
	defer cancel()
	got, err := u.reader.UsageByWorkload(ctx, keys, hourTime(h), hourTime(h+1))
	if err != nil {
		return len(keys), 0, err
	}
	used := map[string]cost.Quantities{}
	for _, k := range keys {
		q, ok := got[k]
		if !ok {
			missing++
			continue
		}
		hs := holders[k]
		cpuW, memW := make([]int64, len(hs)), make([]int64, len(hs))
		for i, x := range hs {
			cpuW[i], memW[i] = x.req.CPUMilli, x.req.MemoryBytes
		}
		cpu, mem := cost.Split(q.CPUMilli, cpuW), cost.Split(q.MemoryBytes, memW)
		for i, x := range hs {
			used[x.holder] = cost.Quantities{CPUMilli: cpu[i], MemoryBytes: mem[i]}
		}
	}
	return len(keys), missing, u.costs.SetUsed(ctx, h, used)
}

// hourTime is the start of hour h (Unix seconds / 3600), UTC.
func hourTime(h int64) time.Time { return time.Unix(h*3600, 0).UTC() }
