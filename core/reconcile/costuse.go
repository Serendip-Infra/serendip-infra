package reconcile

import (
	"context"
	"errors"
	"log"
	"sort"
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
	// costUseRetry is when a failed read is tried again: at the next
	// close, an hour on. It's tried twice in all.
	costUseRetry = time.Hour
	// costUseBudget bounds one call, so a backlog after a long gap can't
	// hold up the next sample; what's left waits for the next one.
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
// more an hour later. A package that isn't Ready, or doesn't store use,
// leaves the hour unmeasured with no retry. The pending hours are kept in
// memory only: a restart forgets them (RP-154).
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
// that are due, oldest first, within costUseBudget.
func (u *CostUse) OnApplied(ctx context.Context, applied store.CostApplied) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, k := range applied.Closed {
		if !u.done[k.Hour] && u.pending[k.Hour] == nil {
			u.pending[k.Hour] = &costUsePending{due: hourTime(k.Hour + 1).Add(costUseDelay)}
		}
	}
	now := u.now()
	var due []int64
	for h, p := range u.pending {
		if !now.Before(p.due) {
			due = append(due, h)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i] < due[j] })
	bctx, cancel := context.WithTimeout(ctx, costUseBudget)
	defer cancel()
	for _, h := range due {
		if bctx.Err() != nil {
			break // the rest waits for the next sample
		}
		p := u.pending[h]
		err := u.fill(bctx, h)
		switch {
		case err == nil, errors.Is(err, ErrProviderNotReady), errors.Is(err, ErrNotCollected):
			u.finish(h)
		case bctx.Err() != nil:
			// Out of budget, or shutting down: not counted as an attempt.
		case p.attempts == 0:
			log.Printf("reconcile: costs: use for %s: %v: trying again in an hour", hourTime(h).Format(time.RFC3339), err)
			p.attempts, p.due = 1, now.Add(costUseRetry)
		default:
			log.Printf("reconcile: costs: use for %s: %v: left unmeasured", hourTime(h).Format(time.RFC3339), err)
			u.finish(h)
		}
	}
	var newest int64
	for h := range u.done {
		newest = max(newest, h)
	}
	for h := range u.done {
		if h < newest-costUseKeep {
			delete(u.done, h)
		}
	}
	for h := range u.pending {
		if h < newest-costUseKeep {
			delete(u.pending, h)
		}
	}
}

// finish marks h filled or given up on.
func (u *CostUse) finish(h int64) {
	u.done[h] = true
	delete(u.pending, h)
}

// fill reads hour h's Deployments' use and writes it.
func (u *CostUse) fill(ctx context.Context, h int64) error {
	rows, err := u.costs.Rows(ctx, store.CostQuery{From: h, To: h + 1})
	if err != nil {
		return err
	}
	holders := map[WorkloadKey]string{}
	for _, r := range rows {
		if r.Snapshot == nil || r.Snapshot.ComponentID == "" || r.Snapshot.EnvironmentID == "" {
			continue
		}
		holders[WorkloadKey{ComponentID: r.Snapshot.ComponentID, EnvironmentID: r.Snapshot.EnvironmentID}] = r.Holder
	}
	if len(holders) == 0 {
		return nil
	}
	keys := make([]WorkloadKey, 0, len(holders))
	for k := range holders {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].ComponentID != keys[j].ComponentID {
			return keys[i].ComponentID < keys[j].ComponentID
		}
		return keys[i].EnvironmentID < keys[j].EnvironmentID
	})
	ctx, cancel := context.WithTimeout(ctx, costUseTimeout)
	defer cancel()
	got, err := u.reader.UsageByWorkload(ctx, keys, hourTime(h), hourTime(h+1))
	if err != nil {
		return err
	}
	used := make(map[string]cost.Quantities, len(got))
	for k, q := range got {
		if holder, ok := holders[k]; ok {
			used[holder] = q
		}
	}
	return u.costs.SetUsed(ctx, h, used)
}

// hourTime is the start of hour h (Unix seconds / 3600), UTC.
func hourTime(h int64) time.Time { return time.Unix(h*3600, 0).UTC() }
