package main

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// deploysPerDay is the plan's size estimate's rate (plan decision 6).
const deploysPerDay = 20

// yearResult is what runYear did.
type yearResult struct {
	From, To time.Time
	Ticks    int
	Deploys  int
	Elapsed  time.Duration
}

// yearStart is where a simulated year ending at end starts: 13 months and
// 2 days before it, at midnight, so the daily pass has purged once.
func yearStart(end time.Time) time.Time {
	return reconcile.MonthsBefore(end.UTC(), reconcile.CostKeepMonths).Add(-48 * time.Hour).Truncate(24 * time.Hour)
}

// runYear drives the real collector over [start, end] at 5-minute marks,
// on a fake clock, recording 20 deploys a day.
func runYear(ctx context.Context, db *sql.DB, w world, start, end time.Time, seed uint64) (yearResult, error) {
	start, end = start.UTC().Truncate(24*time.Hour), end.UTC().Truncate(reconcile.CostSampleEvery)
	res := yearResult{From: start, To: end}
	began := time.Now()

	var clock time.Time
	now := func() time.Time { return clock }
	costs := sqlite.NewCosts(db)
	deliveries := sqlite.NewDeliveries(db)
	holders := reconcile.StoreCostHolders{
		Deployments:  sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		Components:   sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		Applications: sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		Environments: sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		Projects:     sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
	}
	collector := reconcile.NewCostCollector(yearSampler{deps: w.Deployments}, costs, holders, now).
		OnApplied(reconcile.NewCostUse(newHalfUse(w.Deployments), costs, now).OnApplied).
		Retention(reconcile.CostRetention{PurgeDeliveries: deliveries.Purge})

	rec := newRecorder(db, deliveries, w.Deployments, seed)
	for at := start; !at.After(end); at = at.Add(reconcile.CostSampleEvery) {
		clock = at
		if at.Equal(at.Truncate(24 * time.Hour)) {
			rec.plan(at)
		}
		n, err := rec.due(ctx, at)
		if err != nil {
			return res, err
		}
		res.Deploys += n
		if err := collector.Tick(ctx, at); err != nil {
			return res, fmt.Errorf("tick %s: %w", at.Format(time.RFC3339), err)
		}
		res.Ticks++
		if res.Ticks%(288*30) == 0 {
			fmt.Printf("  %s: %d ticks, %d deploys, %s\n", at.Format("2006-01-02"), res.Ticks, res.Deploys, time.Since(began).Round(time.Second))
		}
	}
	res.Elapsed = time.Since(began)
	return res, nil
}

// recorder writes the day's deploys through the real delivery store as
// their times pass: most Ready in 1–5 minutes, one in ten failed, one in
// twenty past its deadline.
type recorder struct {
	db         *sqlite.DB
	deliveries *sqlite.Deliveries
	deps       []deployment
	rng        *rand.Rand
	queue      []time.Time
	versions   map[string]int64
}

func newRecorder(db *sql.DB, d *sqlite.Deliveries, deps []deployment, seed uint64) *recorder {
	return &recorder{db: sqlite.NewDB(db), deliveries: d, deps: deps, rng: rand.New(rand.NewPCG(seed, 30)), versions: map[string]int64{}}
}

// plan queues the day's deploy times.
func (r *recorder) plan(day time.Time) {
	for range deploysPerDay {
		r.queue = append(r.queue, day.Add(time.Duration(r.rng.Int64N(int64(24*time.Hour)))).Truncate(time.Second))
	}
	slices.SortFunc(r.queue, func(a, b time.Time) int { return a.Compare(b) })
}

// due writes the queued deploys requested by at.
func (r *recorder) due(ctx context.Context, at time.Time) (int, error) {
	n := 0
	for len(r.queue) > 0 && !r.queue[0].After(at) {
		if err := r.write(ctx, r.queue[0]); err != nil {
			return n, err
		}
		r.queue = r.queue[1:]
		n++
	}
	return n, nil
}

func (r *recorder) write(ctx context.Context, at time.Time) error {
	d := r.deps[r.rng.IntN(len(r.deps))]
	r.versions[d.ID]++
	v := r.versions[d.ID]
	in := store.DeliveryRecord{
		Record: delivery.Record{Deployment: d.ID, Component: d.Component, Environment: d.Environment,
			Release: fmt.Sprintf("bench-%d", v), Kind: delivery.KindNewRelease, RequestedAt: at,
			CommittedAt: at.Add(-time.Duration(5+r.rng.IntN(2880)) * time.Minute)},
		Via: delivery.ViaWrite, DeploymentVersion: v, ApplicationID: d.Application, ProjectID: d.Project,
	}
	switch {
	case v == 1:
		in.Kind = delivery.KindInitial
	case d.Prod:
		in.Kind, in.Via = delivery.KindPromotion, delivery.ViaPromote
	}
	var out store.DeliveryRecord
	if err := r.db.Atomically(ctx, func(tx store.Tx) error {
		var err error
		out, err = r.deliveries.OpenIn(ctx, tx, in)
		return err
	}); err != nil {
		return fmt.Errorf("open a delivery record: %w", err)
	}
	switch p := r.rng.IntN(20); {
	case p < 2:
		out.FailedAt = at.Add(2 * time.Minute)
	case p < 3:
		out.DeadlineAt = at.Add(15 * time.Minute)
	default:
		out.ReadyAt = at.Add(time.Duration(60+r.rng.IntN(240)) * time.Second)
	}
	if err := r.deliveries.Advance(ctx, out.Record); err != nil {
		return fmt.Errorf("advance a delivery record: %w", err)
	}
	return nil
}
