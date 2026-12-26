package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The alert evaluator (specs/024-alerts plan decision 2): one loop in
// serendipd, beside the engine, that evaluates every due rule through the
// observability capability, keeps one Alert per fingerprint, and hands
// firings and resolutions to the delivery loop (delivery.go). It's an ops
// loop, not a resource reconcile, as package jobs are.

// Evaluator settings (decisions 2 and 11).
const (
	AlertTick           = 15 * time.Second
	AlertQueryWorkers   = 2
	AlertQueryTimeout   = 20 * time.Second
	AlertReopenWindow   = 5 * time.Minute
	AlertFlushEvery     = time.Minute
	AlertRetention      = 30 * 24 * time.Hour
	AlertRetentionBatch = 500
	// alertStaleEvaluated: a rule whose value hasn't changed still has its
	// lastEvaluated written this often, so the store's copy isn't left far
	// behind while nothing changes. Hourly, not more often: each write is
	// an audit row (RP-080, the user's option a, 2026-11-16); the API
	// answers the live time from LastEvaluated.
	alertStaleEvaluated = time.Hour
	alertRetentionEvery = time.Hour
	// alertRetentionBatches bounds one retention run: 20 × 500 Alerts.
	alertRetentionBatches = 20
	// alertMaxJitter bounds the spread of rules' first evaluations.
	alertMaxJitter = 10 * time.Second
)

// AlertsActor is who the evaluator's and delivery loop's writes are
// recorded as.
const AlertsActor = "system:alerts"

// OwnerReader reads a resource's direct owners (the resource graph).
type OwnerReader interface {
	Owners(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

// AlertStores are the stores the evaluator and delivery loop read.
type AlertStores struct {
	Rules        store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus]
	Alerts       store.Store[resource.AlertSpec, resource.AlertStatus]
	Channels     store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus]
	SMTP         store.Store[resource.SMTPServerSpec, resource.SMTPServerStatus]
	Deployments  store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	Components   store.Store[resource.ComponentSpec, resource.ComponentStatus]
	Environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	Applications store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	Projects     store.Store[resource.ProjectSpec, resource.ProjectStatus]
	Owners       OwnerReader
	// Incidents, when set with AlertEvaluatorOptions.NextIncident, turns
	// on placing Alerts into Incidents (spec 028).
	Incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	// Investigations, with Incidents, turns on automatic Investigations
	// and their notification (spec 029).
	Investigations store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	// Nodes is read by nodeHealth rules (spec 031 plan decision 13), with
	// or without the observability package. Nil refuses them.
	Nodes store.Store[resource.NodeSpec, resource.NodeStatus]
	// Volumes is read by backupHealth rules (spec 032), with or without
	// the observability package. Nil refuses them.
	Volumes store.Store[resource.VolumeSpec, resource.VolumeStatus]
	// PlatformBackups answers how the platform's backups are doing, for
	// platformBackupHealth rules (spec 038). Nil refuses them.
	PlatformBackups func(context.Context) (PlatformBackupHealth, error)
	// Certificates are the served certificates as the HTTPS reconciler
	// last saw them, for certificateHealth rules (spec 034). Nil refuses
	// them.
	Certificates func(context.Context) ([]resource.CertificateStatus, error)
}

// alertWriter serialises the evaluator's and delivery loop's writes to
// Alerts, so neither loses the other's change: each write re-reads the
// Alert under the lock. Sends happen outside it.
type alertWriter struct {
	mu     sync.Mutex
	alerts store.Store[resource.AlertSpec, resource.AlertStatus]
}

// update applies mutate to the stored Alert and writes it if mutate
// reports a change. A conflict with another writer (the API's
// acknowledge) is retried on a fresh read.
func (w *alertWriter) update(ctx context.Context, id string, mutate func(*resource.Alert) bool) (resource.Alert, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for attempt := 0; ; attempt++ {
		a, err := w.alerts.Get(ctx, id)
		if err != nil {
			return a, err
		}
		if !mutate(&a) {
			return a, nil
		}
		got, err := w.alerts.Update(ctx, a)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		return got, err
	}
}

func (w *alertWriter) create(ctx context.Context, a resource.Alert) (resource.Alert, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.alerts.Create(ctx, a)
}

// openAlert is the evaluator's memory of one fingerprint's latest Alert:
// a firing one, or one resolved within the reopen window.
type openAlert struct {
	id     string
	ruleID string
	// subject is the Component (or, for a nodeHealth rule, the Node) the
	// Alert is about.
	subject    string
	state      string
	resolvedAt time.Time
	value      float64
	valueDirty bool
}

// ruleMemory is what the evaluator holds for a rule between writes.
type ruleMemory struct {
	nextDue    time.Time
	value      *float64
	evaluated  time.Time
	valueDirty bool
	flushedAt  time.Time
}

// AlertEvaluator evaluates rules on each tick.
type AlertEvaluator struct {
	s         AlertStores
	writer    *alertWriter
	provider  ObservabilityProvider
	tracing   TracingProvider
	requests  func(ctx context.Context) (bool, string)
	installed func(ctx context.Context) (bool, error)
	purge     func(ctx context.Context, cutoff time.Time, limit int) (int, error)
	// purgeIncidents removes closed Incidents past IncidentRetention.
	purgeIncidents func(ctx context.Context, cutoff time.Time, limit int) (int, error)
	deliver        func(alertID string)
	now            func() time.Time
	// incidents places Alerts into Incidents (spec 028); nil without the
	// Incident store.
	incidents       *IncidentCorrelator
	investigations  *InvestigationWriter
	deliverIncident func(incidentID string)

	loaded    bool
	rules     map[string]*ruleMemory
	open      map[string]*openAlert // by fingerprint
	lastFlush time.Time
	lastPurge time.Time
	lastTick  atomic.Int64
	// evaluatedAt is each rule's latest evaluation time (rule ID →
	// time.Time), read by the API between the store's hourly refreshes.
	evaluatedAt sync.Map
	removedDone bool
	stats       evalStats
}

// WhyTracingNotInstalled is a trace condition's refusal while the tracing
// package isn't installed.
const WhyTracingNotInstalled = "trace conditions need the tracing package installed"

// AlertEvaluatorOptions wires an AlertEvaluator.
type AlertEvaluatorOptions struct {
	Stores   AlertStores
	Provider ObservabilityProvider
	// Tracing reads trace conditions (specs/025-networking plan decision
	// 13). Nil (a plain nil, never a typed nil pointer) means the tracing
	// package isn't installed: trace conditions are refused with that
	// reason. While it's installing, it returns ErrProviderNotReady.
	Tracing TracingProvider
	// RequestMetrics reports whether the network layer records HTTP
	// requests, and why not, in Serendip's words. Request conditions are
	// refused while it says no, and when it's nil: nothing is claimed
	// that wasn't checked (constitution 6).
	RequestMetrics func(ctx context.Context) (ok bool, why string)
	// Installed reports whether the observability package is installed
	// (whatever its readiness): when it's removed, open Alerts resolve
	// with packageRemoved.
	Installed func(ctx context.Context) (bool, error)
	// Purge removes resolved Alerts older than the cutoff (retention).
	Purge func(ctx context.Context, cutoff time.Time, limit int) (int, error)
	// NextIncident hands out Incident numbers (spec 028); with
	// Stores.Incidents it turns placing on.
	NextIncident func(ctx context.Context) (int64, error)
	// PurgeIncidents removes closed Incidents older than the cutoff, in
	// the same hourly pass as Alert retention (spec 028 T006).
	PurgeIncidents func(ctx context.Context, cutoff time.Time, limit int) (int, error)
	Now            func() time.Time
}

// NewAlertEvaluator returns the evaluator and its delivery loop, sharing
// one Alert writer.
func NewAlertEvaluator(o AlertEvaluatorOptions, d DeliveryOptions) (*AlertEvaluator, *DeliveryLoop) {
	if o.Now == nil {
		// UTC, as every other stored time is (spec 024 T010).
		o.Now = func() time.Time { return time.Now().UTC() }
	}
	w := &alertWriter{alerts: o.Stores.Alerts}
	loop := newDeliveryLoop(o.Stores, w, d, o.Now)
	e := &AlertEvaluator{
		s: o.Stores, writer: w, provider: o.Provider, tracing: o.Tracing, requests: o.RequestMetrics,
		installed: o.Installed, purge: o.Purge, purgeIncidents: o.PurgeIncidents,
		deliver: loop.Enqueue, deliverIncident: loop.EnqueueIncident, now: o.Now,
		rules: map[string]*ruleMemory{}, open: map[string]*openAlert{},
	}
	if o.Stores.Incidents != nil && o.NextIncident != nil {
		e.incidents = NewIncidentCorrelator(IncidentCorrelatorOptions{
			Incidents: o.Stores.Incidents, Owners: o.Stores.Owners, Next: o.NextIncident, Now: o.Now,
			Rules: o.Stores.Rules, Channels: o.Stores.Channels,
			ClearAlertIncident: func(ctx context.Context, alertID, incidentID string) error {
				_, err := w.update(ctx, alertID, func(a *resource.Alert) bool {
					if a.Status.IncidentID != incidentID {
						return false
					}
					a.Status.IncidentID = ""
					return true
				})
				if errors.Is(err, store.ErrNotFound) {
					return nil
				}
				return err
			},
			SetAlertIncident: func(ctx context.Context, alertID, incidentID string) error {
				_, err := w.update(ctx, alertID, func(a *resource.Alert) bool {
					if a.Status.IncidentID == incidentID {
						return false
					}
					a.Status.IncidentID = incidentID
					return true
				})
				return err
			},
		})
		loop.incidents = e.incidents.writer
		if o.Stores.Investigations != nil {
			e.investigations = NewInvestigationWriter(InvestigationWriterOptions{
				Investigations: o.Stores.Investigations, EditIncident: e.incidents.Edit, Deliver: loop.EnqueueIncident, Now: o.Now,
			})
			e.incidents.o.Investigate = e.investigations.CreateAutomatic
		}
	}
	return e, loop
}

// Investigations is the Investigation writer (nil when Incidents or
// Investigations are off), for the API and the reaper (its Run).
func (e *AlertEvaluator) Investigations() *InvestigationWriter { return e.investigations }

// Incidents is the evaluator's correlator (nil when Incidents are off),
// for the API to share its Incident writer.
func (e *AlertEvaluator) Incidents() *IncidentCorrelator { return e.incidents }

// placeOrNotify puts a firing Alert of r into an Incident when r makes
// them. If it doesn't, or placing fails, the Alert gets its own
// deliveries: a missed Incident never loses an alert (plan decision 5).
func (e *AlertEvaluator) placeOrNotify(ctx context.Context, r resource.AlertRule, a resource.Alert, channels []string, now time.Time) {
	if e.incidents.Wants(r) {
		p, err := e.incidents.Place(ctx, r, a, channels)
		if p.IncidentID != "" {
			if err != nil {
				log.Printf("reconcile: alerts: Alert %s is in Incident %s, but its record of it wasn't written: %v", a.Metadata.ID, p.IncidentID, err)
			}
			e.deliverIncident(p.IncidentID)
			return
		}
		log.Printf("reconcile: alerts: Alert %s: no Incident, notifying by itself: %v", a.Metadata.ID, err)
	}
	if _, err := e.writer.update(ctx, a.Metadata.ID, func(x *resource.Alert) bool {
		addDeliveries(&x.Status, channels, resource.DeliveryEventFiring, now)
		return len(channels) > 0
	}); err != nil {
		log.Printf("reconcile: alerts: deliveries for %s: %v", a.Metadata.ID, err)
		return
	}
	e.deliver(a.Metadata.ID)
}

// LastTick is when the evaluator last completed a tick (the heartbeat's
// health check).
func (e *AlertEvaluator) LastTick() time.Time {
	n := e.lastTick.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// LastEvaluated is when the rule was last evaluated, live: the store's
// lastEvaluated is refreshed only hourly while the value holds (RP-080).
// ok is false for a rule not evaluated since serendipd started.
func (e *AlertEvaluator) LastEvaluated(id string) (t time.Time, ok bool) {
	v, ok := e.evaluatedAt.Load(id)
	if !ok {
		return time.Time{}, false
	}
	return v.(time.Time), true
}

// Run ticks until ctx ends.
func (e *AlertEvaluator) Run(ctx context.Context) {
	ctx = audit.WithInterface(audit.WithActor(ctx, AlertsActor), InterfaceName)
	t := time.NewTicker(AlertTick)
	defer t.Stop()
	for {
		if err := e.Tick(ctx); err != nil && ctx.Err() == nil {
			log.Printf("reconcile: alerts: tick: %v", err)
		}
		select {
		case <-ctx.Done():
			// Held values aren't lost on a clean stop.
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			e.flush(fctx, e.now())
			cancel()
			return
		case <-t.C:
		}
	}
}

// evalJob is one query: one rule for one target. A nodeHealth job
// names its Node instead. It has its answer before the queries run, and so
// has a backupHealth job.
type evalJob struct {
	rule   resource.AlertRule
	target LogTarget
	fp     string
	comp   string
	node   string
	value  ConditionValue
	err    error
	took   time.Duration
}

// Tick evaluates the due rules once.
func (e *AlertEvaluator) Tick(ctx context.Context) error {
	began := time.Now()
	now := e.now()
	if !e.loaded {
		if err := e.load(ctx, now); err != nil {
			return err
		}
		e.loaded = true
	}
	rules, err := e.s.Rules.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	e.forgetDeleted(rules)

	installed, err := e.installed(ctx)
	if err != nil {
		return err
	}
	// nodeHealth and backupHealth rules read Serendip's own records, not
	// the observability package: they're evaluated without it too.
	if !installed {
		e.packageRemoved(ctx, slices.DeleteFunc(slices.Clone(rules), readsOwnRecords), now)
	} else {
		e.removedDone = false
	}
	nodes := e.nodeLister(ctx)

	var jobs, local []*evalJob
	var late time.Duration
	for _, r := range rules {
		if !installed && !readsOwnRecords(r) {
			continue
		}
		mem := e.memory(r, now)
		if !r.Spec.IsEnabled() {
			// Due as soon as it's enabled again: the time it spent
			// disabled isn't lateness.
			mem.nextDue = now
			e.disabled(ctx, r, now)
			continue
		}
		if now.Before(mem.nextDue) {
			continue
		}
		late = max(late, now.Sub(mem.nextDue))
		// The next run counts from the due time, not from this tick, so
		// a rule picked up a tick late still runs every Interval (spec
		// 024 T011 measured 66 s for 1 minute when it counted from now:
		// a tick a few ms early waited one more AlertTick). A rule more
		// than an Interval behind starts over from now.
		mem.nextDue = mem.nextDue.Add(r.Spec.Interval())
		if !mem.nextDue.After(now) {
			mem.nextDue = now.Add(r.Spec.Interval())
		}
		if isNodeRule(r) {
			js, reason, msg, err := nodeJobs(r, nodes, now)
			if err != nil {
				log.Printf("reconcile: alerts: rule %s: nodes: %v", r.Metadata.ID, err)
				continue
			}
			keep := map[string]bool{}
			for _, j := range js {
				keep[j.node] = true
			}
			if reason != "" {
				e.setRule(ctx, r, true, "", resource.ConditionFalse, reason, msg, now)
				keep = nil
			}
			// A Node that left (or no longer exists): its Alert resolves.
			e.resolveRule(ctx, r, keep, resource.ResolvedNodeGone, now)
			local = append(local, js...)
			continue
		}
		if r.Spec.Condition.CertificateHealth != nil {
			j, reason, msg := e.certificateJob(ctx, r)
			if reason != "" {
				e.setRule(ctx, r, true, "", resource.ConditionFalse, reason, msg, now)
				continue
			}
			local = append(local, j)
			continue
		}
		if r.Spec.Condition.PlatformBackupHealth != nil {
			j, reason, msg := e.platformBackupJob(ctx, r)
			if reason != "" {
				e.setRule(ctx, r, true, "", resource.ConditionFalse, reason, msg, now)
				continue
			}
			local = append(local, j)
			continue
		}
		if r.Spec.Condition.BackupHealth != nil {
			js, reason, msg, err := e.backupJobs(ctx, r)
			if err != nil {
				log.Printf("reconcile: alerts: rule %s: volumes: %v", r.Metadata.ID, err)
				continue
			}
			if reason != "" {
				e.setRule(ctx, r, true, "", resource.ConditionFalse, reason, msg, now)
			}
			keep := map[string]bool{}
			for _, j := range js {
				keep[j.comp] = true
			}
			e.resolveRule(ctx, r, keep, resource.ResolvedComponentGone, now)
			local = append(local, js...)
			continue
		}
		targets, reason, msg, err := e.targets(ctx, r)
		if err != nil {
			log.Printf("reconcile: alerts: rule %s: targets: %v", r.Metadata.ID, err)
			continue
		}
		if reason != "" {
			e.setRule(ctx, r, true, "", resource.ConditionFalse, reason, msg, now)
			e.resolveRule(ctx, r, nil, resource.ResolvedComponentGone, now)
			continue
		}
		for _, t := range targets {
			jobs = append(jobs, &evalJob{rule: r, target: t, comp: t.Component.Metadata.ID,
				fp: resource.AlertFingerprint(r.Metadata.ID, t.Component.Metadata.ID, t.Environment.Metadata.ID)})
		}
		// An Application's Component that no longer runs here: its Alert
		// resolves.
		keep := map[string]bool{}
		for _, t := range targets {
			keep[t.Component.Metadata.ID] = true
		}
		e.resolveRule(ctx, r, keep, resource.ResolvedComponentGone, now)
	}
	e.evaluate(ctx, jobs)
	if err := ctx.Err(); err != nil {
		// Stopping: the cancelled queries weren't failures, and no rule
		// was evaluated (T012 review). Run's final flush keeps what's held.
		return err
	}
	// The queries can take a while: transitions are timed when the
	// answers are in.
	now = e.now()
	e.apply(ctx, append(slices.Clip(jobs), local...), now)
	// The stats are the queries' (their timing and lateness): node jobs
	// run no query, so they aren't counted.
	if len(jobs) > 0 {
		e.stats.add(jobs, time.Since(began), late)
	}
	e.finishTick(ctx, now)
	return nil
}

// finishTick flushes held values once a minute and runs retention hourly.
func (e *AlertEvaluator) finishTick(ctx context.Context, now time.Time) {
	if now.Sub(e.lastFlush) >= AlertFlushEvery {
		e.flush(ctx, now)
		e.lastFlush = now
	}
	if e.purge != nil && now.Sub(e.lastPurge) >= alertRetentionEvery {
		// Batches until caught up (at most alertRetentionBatches a run),
		// so a backlog can't outgrow the hourly pass.
		total, failed := 0, false
		for range alertRetentionBatches {
			n, err := e.purge(ctx, now.Add(-AlertRetention), AlertRetentionBatch)
			if err != nil {
				log.Printf("reconcile: alerts: retention: %v", err)
				failed = true
				break
			}
			total += n
			if n < AlertRetentionBatch {
				break
			}
		}
		if e.purgeIncidents != nil && !failed {
			n, err := e.purgeIncidents(ctx, now.Add(-IncidentRetention), IncidentRetentionBatch)
			switch {
			case err != nil:
				log.Printf("reconcile: incidents: retention: %v", err)
				failed = true
			case n > 0:
				log.Printf("reconcile: incidents: retention removed %d closed Incidents", n)
			}
		}
		if !failed {
			e.lastPurge = now
		}
		if total > 0 {
			log.Printf("reconcile: alerts: retention removed %d resolved Alerts", total)
		}
	}
	// A resolved Alert past the reopen window can't reopen: forget it.
	for fp, o := range e.open {
		if o.state != resource.AlertFiring && now.Sub(o.resolvedAt) > AlertReopenWindow {
			delete(e.open, fp)
		}
	}
	e.stats.maybeLog(now)
	e.lastTick.Store(now.UnixNano())
}

// load reads the open Alerts after a restart: evaluation resumes on them,
// and their pending deliveries are the delivery loop's.
func (e *AlertEvaluator) load(ctx context.Context, now time.Time) error {
	all, err := e.s.Alerts.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	for _, a := range all {
		e.remember(a, now)
	}
	return nil
}

// remember keeps a in memory if it's firing, or resolved recently enough
// to reopen.
func (e *AlertEvaluator) remember(a resource.Alert, now time.Time) {
	fp := a.Spec.Fingerprint
	var resolvedAt time.Time
	if a.Status.ResolvedAt != nil {
		resolvedAt = *a.Status.ResolvedAt
	}
	if a.Status.State != resource.AlertFiring && now.Sub(resolvedAt) > AlertReopenWindow {
		return
	}
	// On load, a fingerprint's firing Alert wins over an older resolved
	// one; the same Alert always replaces its own memory.
	if cur, ok := e.open[fp]; ok && cur.id != a.Metadata.ID && cur.state == resource.AlertFiring && a.Status.State != resource.AlertFiring {
		return
	}
	e.open[fp] = &openAlert{id: a.Metadata.ID, ruleID: a.Spec.RuleID, subject: cmp.Or(a.Spec.ComponentID, a.Spec.NodeID),
		state: a.Status.State, resolvedAt: resolvedAt, value: a.Status.Value}
}

func (e *AlertEvaluator) memory(r resource.AlertRule, now time.Time) *ruleMemory {
	m, ok := e.rules[r.Metadata.ID]
	if !ok {
		m = &ruleMemory{nextDue: now.Add(jitter(r.Metadata.ID, r.Spec.Interval())), flushedAt: now}
		if v := r.Status.LastValue; v != nil {
			x := *v
			m.value = &x
		}
		if r.Status.LastEvaluated != nil {
			m.flushedAt = *r.Status.LastEvaluated
		}
		e.rules[r.Metadata.ID] = m
	}
	return m
}

// jitter spreads rules' first evaluations, the same for a rule on every
// start: up to a tenth of its interval, at most alertMaxJitter.
func jitter(id string, interval time.Duration) time.Duration {
	span := min(interval/10, alertMaxJitter)
	if span <= 0 {
		return 0
	}
	h := fnv.New64a()
	h.Write([]byte(id))
	return time.Duration(h.Sum64() % uint64(span))
}

// forgetDeleted drops memory of rules that are gone. Their Alerts went
// with them (a rule's delete cascades to its Alerts).
func (e *AlertEvaluator) forgetDeleted(rules []resource.AlertRule) {
	live := map[string]bool{}
	for _, r := range rules {
		live[r.Metadata.ID] = true
	}
	for id := range e.rules {
		if !live[id] {
			delete(e.rules, id)
			e.evaluatedAt.Delete(id)
		}
	}
	for fp, a := range e.open {
		if !live[a.ruleID] {
			delete(e.open, fp)
		}
	}
}

// targets is what r watches: each Deployment of its Component (or of its
// Application's Components) in its Environment. A built-in rule watches
// its package, with no target. reason is set when there's nothing to
// watch.
func (e *AlertEvaluator) targets(ctx context.Context, r resource.AlertRule) (out []LogTarget, reason, msg string, err error) {
	if r.Spec.BuiltIn {
		return []LogTarget{{}}, "", "", nil
	}
	env, comps, reason, msg, err := e.watched(ctx, r)
	if err != nil || reason != "" {
		return nil, reason, msg, err
	}
	deps, err := e.s.Deployments.List(ctx, store.ListOptions{OwnerID: env.Metadata.ID})
	if err != nil {
		return nil, "", "", err
	}
	for _, d := range deps {
		if c, ok := comps[d.Spec.Component]; ok {
			out = append(out, LogTarget{Deployment: d, Component: c, Environment: env})
		}
	}
	if len(out) == 0 {
		return nil, resource.ReasonNotDeployed, "nothing it watches runs in Environment " + env.Metadata.Name, nil
	}
	return out, "", "", nil
}

// watched is the Environment r watches, and its Component or its
// Application's Components by ID. reason is set when one is gone.
func (e *AlertEvaluator) watched(ctx context.Context, r resource.AlertRule) (env resource.Environment, comps map[string]resource.Component, reason, msg string, err error) {
	gone := func(msg string) (resource.Environment, map[string]resource.Component, string, string, error) {
		return env, nil, resource.ReasonComponentGone, msg, nil
	}
	if len(r.Metadata.OwnerRefs) != 1 {
		return gone("the rule has no Component or Application")
	}
	owner := r.Metadata.OwnerRefs[0]
	env, err = e.s.Environments.Get(ctx, r.Spec.EnvironmentID)
	if errors.Is(err, store.ErrNotFound) {
		return gone("its Environment no longer exists")
	}
	if err != nil {
		return env, nil, "", "", err
	}
	comps = map[string]resource.Component{}
	switch owner.Kind {
	case resource.KindComponent:
		c, err := e.s.Components.Get(ctx, owner.ID)
		if errors.Is(err, store.ErrNotFound) {
			return gone("its Component no longer exists")
		}
		if err != nil {
			return env, nil, "", "", err
		}
		comps[c.Metadata.ID] = c
	case resource.KindApplication:
		list, err := e.s.Components.List(ctx, store.ListOptions{OwnerID: owner.ID})
		if err != nil {
			return env, nil, "", "", err
		}
		for _, c := range list {
			comps[c.Metadata.ID] = c
		}
	default:
		return gone("the rule has no Component or Application")
	}
	return env, comps, "", "", nil
}

// backupJobs is what a backupHealth rule watches, each answer already in:
// for each Component with a backed-up volume, how many have a failed or
// overdue backup. It goes by the Volumes, not the Deployments, since an app
// that's undeployed keeps its data. reason is set when there's nothing to
// watch.
func (e *AlertEvaluator) backupJobs(ctx context.Context, r resource.AlertRule) (out []*evalJob, reason, msg string, err error) {
	if e.s.Volumes == nil {
		return nil, resource.ReasonConditionRefused, "this server makes no backups", nil
	}
	env, comps, reason, msg, err := e.watched(ctx, r)
	if err != nil || reason != "" {
		return nil, reason, msg, err
	}
	vols, err := e.s.Volumes.List(ctx, store.ListOptions{OwnerID: env.Metadata.ID})
	if err != nil {
		return nil, "", "", err
	}
	jobs := map[string]*evalJob{}
	for _, v := range vols {
		comp, ok := comps[v.Spec.Component]
		named := r.Spec.Condition.BackupHealth.Volume
		c := findCondition(v.Status.Conditions, conditionBackedUp)
		if !ok || c == nil || (named != "" && v.Spec.Name != named) {
			continue
		}
		j := jobs[comp.Metadata.ID]
		if j == nil {
			j = &evalJob{rule: r, comp: comp.Metadata.ID, target: LogTarget{Component: comp, Environment: env},
				fp: resource.AlertFingerprint(r.Metadata.ID, comp.Metadata.ID, env.Metadata.ID)}
			jobs[comp.Metadata.ID] = j
			out = append(out, j)
		}
		if c.Status == resource.ConditionFalse {
			j.value.Value++
			j.value.Current++
		}
	}
	if len(out) == 0 {
		return nil, resource.ReasonNoData, "no volume it watches has a backup or a backup policy", nil
	}
	return out, "", "", nil
}

// readsOwnRecords reports whether r needs nothing but Serendip's records.
func readsOwnRecords(r resource.AlertRule) bool {
	return r.Spec.Condition.PlatformWide() || r.Spec.Condition.BackupHealth != nil
}

func isNodeRule(r resource.AlertRule) bool { return r.Spec.Condition.NodeHealth != nil }

// platformBackupJob is a platformBackupHealth rule's one job, its answer
// already in: 1 while the platform's backups need attention, 0 while
// they're good. Before the first good one there's no data, so nothing
// fires on a new install. reason is set when nothing can be watched.
func (e *AlertEvaluator) platformBackupJob(ctx context.Context, r resource.AlertRule) (j *evalJob, reason, msg string) {
	if e.s.PlatformBackups == nil {
		return nil, resource.ReasonConditionRefused, "this server makes no platform backups"
	}
	j = &evalJob{rule: r, fp: resource.AlertFingerprint(r.Metadata.ID, "", "")} // one per rule, naming nothing
	h, err := e.s.PlatformBackups(ctx)
	switch {
	case err != nil:
		j.err = err
	case h.Status == resource.ConditionFalse:
		j.value = ConditionValue{Value: 1, Current: 1}
	case h.Status == resource.ConditionUnknown:
		j.err = ErrNoData
	}
	return j, "", ""
}

// certificateJob is a certificateHealth rule's one job, its answer
// already in: how many served certificates failed to renew, are near
// their end or have ended. None before HTTPS is on, so nothing fires.
// reason is set when nothing can be watched.
func (e *AlertEvaluator) certificateJob(ctx context.Context, r resource.AlertRule) (j *evalJob, reason, msg string) {
	if e.s.Certificates == nil {
		return nil, resource.ReasonConditionRefused, "this server serves no certificates"
	}
	j = &evalJob{rule: r, fp: resource.AlertFingerprint(r.Metadata.ID, "", "")} // one per rule, naming nothing
	certs, err := e.s.Certificates(ctx)
	if err != nil {
		j.err = err
		return j, "", ""
	}
	n := float64(len(CertificatesNeedingAttention(certs)))
	j.value = ConditionValue{Value: n, Current: n}
	return j, "", ""
}

// CertificatesNeedingAttention names the certificates whose
// RenewalFailed, Expiring or Expired condition is True.
func CertificatesNeedingAttention(certs []resource.CertificateStatus) []string {
	var out []string
	for _, c := range certs {
		for _, typ := range []string{resource.CertificateRenewalFailed, resource.CertificateExpiring, resource.CertificateExpired} {
			if cond := findCondition(c.Conditions, typ); cond != nil && cond.Status == resource.ConditionTrue {
				out = append(out, c.Name)
				break
			}
		}
	}
	return out
}

// nodeLister reads the Node records at most once a tick, and only when a
// nodeHealth rule asks. kept is false without a Node store.
func (e *AlertEvaluator) nodeLister(ctx context.Context) func() (nodes []resource.Node, kept bool, err error) {
	var (
		nodes []resource.Node
		err   error
		read  bool
	)
	return func() ([]resource.Node, bool, error) {
		if e.s.Nodes == nil {
			return nil, false, nil
		}
		if !read {
			nodes, err = e.s.Nodes.List(ctx, store.ListOptions{})
			read = true
		}
		return nodes, true, err
	}
}

// nodeWatched reports whether a Node in phase p is in the cluster, so its
// health is watched: joined, or joined and draining.
func nodeWatched(p resource.NodePhase) bool {
	return p == resource.NodeJoined || p == resource.NodeDraining
}

// unhealthyMinutes is how many whole minutes n's Healthy condition has
// been False, 0 while it's True. Unknown, or not set yet, is no data: no
// data never resolves a firing Alert (the Node reconciler keeps False
// over Unknown too, so this guards rather than happens).
func unhealthyMinutes(n resource.Node, now time.Time) (float64, error) {
	c := findCondition(n.Status.Conditions, resource.NodeConditionHealthy)
	switch {
	case c == nil || c.Status == resource.ConditionUnknown:
		return 0, ErrNoData
	case c.Status != resource.ConditionFalse:
		return 0, nil
	}
	return math.Floor(max(now.Sub(c.LastTransitionTime), 0).Minutes()), nil
}

// nodeJobs is what a nodeHealth rule watches, each answer already in: its
// Node, or every Node in the cluster. reason is set when there's nothing
// to watch.
func nodeJobs(r resource.AlertRule, list func() ([]resource.Node, bool, error), now time.Time) (out []*evalJob, reason, msg string, err error) {
	c := r.Spec.Condition.NodeHealth
	nodes, kept, err := list()
	if err != nil {
		return nil, "", "", err
	}
	if !kept {
		return nil, resource.ReasonConditionRefused, "this server keeps no Node records", nil
	}
	job := func(n resource.Node) *evalJob {
		m, err := unhealthyMinutes(n, now)
		return &evalJob{rule: r, node: n.Metadata.ID, fp: resource.NodeAlertFingerprint(r.Metadata.ID, n.Metadata.ID),
			value: ConditionValue{Value: m, Current: m}, err: err}
	}
	if c.NodeID == "" {
		for _, n := range nodes {
			if nodeWatched(n.Status.Phase) {
				out = append(out, job(n))
			}
		}
		if len(out) == 0 {
			return nil, resource.ReasonNotJoined, "no Node is in the cluster", nil
		}
		return out, "", "", nil
	}
	i := slices.IndexFunc(nodes, func(n resource.Node) bool { return n.Metadata.ID == c.NodeID })
	if i < 0 {
		return nil, resource.ReasonNodeGone, "its Node no longer exists", nil
	}
	n := nodes[i]
	switch p := n.Status.Phase; {
	case nodeWatched(p):
		return []*evalJob{job(n)}, "", "", nil
	case p == resource.NodeRemoving || p == resource.NodeRemoved || p == resource.NodeRejected:
		return nil, resource.ReasonNodeGone, fmt.Sprintf("Node %s is %s", n.Metadata.Name, strings.ToLower(string(p))), nil
	default:
		return nil, resource.ReasonNotJoined, fmt.Sprintf("Node %s isn't in the cluster (%s)", n.Metadata.Name, p), nil
	}
}

// evaluate runs jobs, at most AlertQueryWorkers at once, each with its own
// timeout.
func (e *AlertEvaluator) evaluate(ctx context.Context, jobs []*evalJob) {
	sem := make(chan struct{}, AlertQueryWorkers)
	var wg sync.WaitGroup
	for _, j := range jobs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			j.err = ctx.Err()
			continue
		}
		wg.Add(1)
		go func(j *evalJob) {
			defer func() { <-sem; wg.Done() }()
			qctx, cancel := context.WithTimeout(ctx, AlertQueryTimeout)
			defer cancel()
			began := time.Now()
			j.value, j.err = e.query(qctx, j)
			j.took = time.Since(began)
		}(j)
	}
	wg.Wait()
}

// query reads one job's condition from the source its type needs.
func (e *AlertEvaluator) query(ctx context.Context, j *evalJob) (ConditionValue, error) {
	c := j.rule.Spec.Condition
	window := conditionWindow(c)
	switch {
	case c.TraceErrors != nil:
		if e.tracing == nil {
			return ConditionValue{}, &ConditionRefusedError{Why: WhyTracingNotInstalled}
		}
		return e.tracing.EvaluateCondition(ctx, j.target, c, window)
	case c.RequestErrorRate != nil, c.RequestLatency != nil:
		if e.requests == nil {
			return ConditionValue{}, &ConditionRefusedError{Why: "request metrics aren't available on this server"}
		}
		if ok, why := e.requests(ctx); !ok {
			return ConditionValue{}, &ConditionRefusedError{Why: why}
		}
	}
	return e.provider.EvaluateCondition(ctx, j.target, c, window)
}

// conditionWindow is the time a condition reads over.
func conditionWindow(c resource.AlertCondition) time.Duration {
	switch {
	case c.Metric != nil:
		return time.Duration(c.Metric.ForMinutes) * time.Minute
	case c.Restarts != nil:
		return time.Duration(c.Restarts.WindowMinutes) * time.Minute
	case c.LogMatch != nil:
		return time.Duration(c.LogMatch.WindowMinutes) * time.Minute
	case c.RequestErrorRate != nil:
		return time.Duration(c.RequestErrorRate.WindowMinutes) * time.Minute
	case c.RequestLatency != nil:
		return time.Duration(c.RequestLatency.WindowMinutes) * time.Minute
	case c.TraceErrors != nil:
		return time.Duration(c.TraceErrors.WindowMinutes) * time.Minute
	}
	return 0
}

// Threshold is the value a condition fires above.
func Threshold(c resource.AlertCondition) float64 {
	switch {
	case c.Metric != nil:
		return c.Metric.Above
	case c.Restarts != nil:
		return float64(c.Restarts.Above)
	case c.LogMatch != nil:
		return float64(c.LogMatch.Above)
	case c.PackageDisk != nil:
		return c.PackageDisk.PercentOfBudget
	case c.RequestErrorRate != nil:
		return c.RequestErrorRate.AbovePercent
	case c.RequestLatency != nil:
		return c.RequestLatency.AboveMs
	case c.TraceErrors != nil:
		return float64(c.TraceErrors.Above)
	case c.NodeHealth != nil:
		return float64(c.NodeHealth.ForMinutes)
	case c.BackupHealth != nil, c.PlatformBackupHealth != nil, c.CertificateHealth != nil:
		return 0
	}
	return math.Inf(1)
}

// fires reports whether value crosses a condition's threshold: above it,
// or for nodeHealth, unhealthy for at least its minutes.
func fires(c resource.AlertCondition, value, threshold float64) bool {
	if c.NodeHealth != nil {
		return value >= threshold
	}
	return value > threshold
}

// apply turns the answers into rule and Alert state, in order. Errors
// never change an Alert: no "resolved" is sent for missing data.
func (e *AlertEvaluator) apply(ctx context.Context, jobs []*evalJob, now time.Time) {
	type outcome struct {
		rule          resource.AlertRule
		reason, msg   string
		notReady, any bool
		value         *float64
	}
	byRule := map[string]*outcome{}
	var order []string
	var refused *ConditionRefusedError
	for _, j := range jobs {
		o, ok := byRule[j.rule.Metadata.ID]
		if !ok {
			o = &outcome{rule: j.rule}
			byRule[j.rule.Metadata.ID] = o
			order = append(order, j.rule.Metadata.ID)
		}
		switch {
		case errors.Is(j.err, ErrProviderNotReady):
			o.notReady = true
			continue
		case errors.Is(j.err, ErrNoData):
			o.reason, o.msg = resource.ReasonNoData, "no data in the condition's window yet"
			continue
		case errors.As(j.err, &refused):
			o.reason, o.msg = resource.ReasonConditionRefused, refused.Why
			continue
		case j.err != nil:
			// The provider's error can name backend internals: logged,
			// not stored.
			log.Printf("reconcile: alerts: rule %s: %v", j.rule.Metadata.ID, j.err)
			o.reason, o.msg = resource.ReasonQueryFailed, "the condition's query failed; see serendipd's log"
			continue
		}
		o.any = true
		v := j.value.Value
		if o.value == nil || v > *o.value {
			o.value = &v
		}
		e.transition(ctx, j, now)
	}
	for _, id := range order {
		o := byRule[id]
		mem := e.rules[id]
		mem.evaluated = now
		e.evaluatedAt.Store(id, now)
		if o.value != nil && (mem.value == nil || *mem.value != *o.value) {
			mem.value, mem.valueDirty = o.value, true
		}
		switch {
		case o.notReady:
			e.setRule(ctx, o.rule, false, resource.ReasonPackageNotReady, resource.ConditionFalse, resource.ReasonPackageNotReady,
				notReadyMessage(o.rule.Spec.Condition), now)
		case o.reason != "":
			e.setRule(ctx, o.rule, true, "", resource.ConditionFalse, o.reason, o.msg, now)
		default:
			e.setRule(ctx, o.rule, true, "", resource.ConditionTrue, "Evaluated", "", now)
		}
	}
}

// transition moves one fingerprint's Alert on one successful answer.
func (e *AlertEvaluator) transition(ctx context.Context, j *evalJob, now time.Time) {
	r, cur := j.rule, e.open[j.fp]
	threshold := Threshold(r.Spec.Condition)
	firing := fires(r.Spec.Condition, j.value.Value, threshold)
	switch {
	case firing && cur != nil && cur.state == resource.AlertFiring:
		if cur.value != j.value.Current {
			cur.value, cur.valueDirty = j.value.Current, true
		}
	case firing && cur != nil && now.Sub(cur.resolvedAt) <= AlertReopenWindow:
		// A flap: the same Alert fires again.
		channels, err := e.channelsFor(ctx, r)
		if err != nil {
			log.Printf("reconcile: alerts: rule %s: channels: %v", r.Metadata.ID, err)
			return
		}
		a, err := e.writer.update(ctx, cur.id, func(a *resource.Alert) bool {
			a.Status.State, a.Status.ResolvedAt, a.Status.ResolvedReason = resource.AlertFiring, nil, ""
			a.Status.Value, a.Status.Threshold = j.value.Current, threshold
			if a.Status.IncidentID == "" && !e.incidents.Wants(r) {
				addDeliveries(&a.Status, channels, resource.DeliveryEventFiring, now)
			}
			return true
		})
		if err != nil {
			log.Printf("reconcile: alerts: reopen %s: %v", cur.id, err)
			return
		}
		e.remember(a, now)
		switch {
		case a.Status.IncidentID != "":
			// Its Incident takes it back (a resolved one goes active);
			// a closed or deleted one doesn't, so it's placed again.
			took, err := e.incidents.AlertChanged(ctx, a, channels)
			if err != nil {
				log.Printf("reconcile: alerts: reopen %s: incident: %v", a.Metadata.ID, err)
			}
			if !took {
				e.placeOrNotify(ctx, r, a, channels, now)
			} else {
				e.deliverIncident(a.Status.IncidentID)
			}
		case e.incidents.Wants(r):
			e.placeOrNotify(ctx, r, a, channels, now)
		default:
			e.deliver(a.Metadata.ID)
		}
	case firing:
		channels, err := e.channelsFor(ctx, r)
		if err != nil {
			log.Printf("reconcile: alerts: rule %s: channels: %v", r.Metadata.ID, err)
			return
		}
		a := resource.Alert{
			Metadata: resource.Metadata{Name: r.Metadata.Name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindAlertRule, ID: r.Metadata.ID}}},
			Spec: resource.AlertSpec{RuleID: r.Metadata.ID, ComponentID: j.comp, EnvironmentID: j.target.Environment.Metadata.ID,
				NodeID: j.node, Severity: r.Spec.Severity, Summary: r.Spec.Summary, Fingerprint: j.fp},
			Status: resource.AlertStatus{State: resource.AlertFiring, StartedAt: now, Value: j.value.Current, Threshold: threshold},
		}
		// An Alert going into an Incident queues no deliveries of its own
		// (spec 028 plan decision 5): the Incident notifies.
		incident := e.incidents.Wants(r)
		if !incident {
			addDeliveries(&a.Status, channels, resource.DeliveryEventFiring, now)
		}
		if err := resource.ValidateAlert(a.Metadata, a.Spec, a.Status); err != nil {
			log.Printf("reconcile: alerts: rule %s: %v", r.Metadata.ID, err)
			return
		}
		created, err := e.writer.create(ctx, a)
		if err != nil {
			log.Printf("reconcile: alerts: open for rule %s: %v", r.Metadata.ID, err)
			return
		}
		e.remember(created, now)
		if incident {
			e.placeOrNotify(ctx, r, created, channels, now)
			return
		}
		e.deliver(created.Metadata.ID)
	case cur != nil && cur.state == resource.AlertFiring:
		e.resolve(ctx, cur, resource.ResolvedClear, &j.value.Current, now)
	}
}

// resolve resolves one open Alert and queues its resolution to the
// channels its firing went to.
func (e *AlertEvaluator) resolve(ctx context.Context, cur *openAlert, reason string, value *float64, now time.Time) {
	a, err := e.writer.update(ctx, cur.id, func(a *resource.Alert) bool {
		if a.Status.State != resource.AlertFiring {
			return false
		}
		t := now
		a.Status.State, a.Status.ResolvedAt, a.Status.ResolvedReason = resource.AlertResolved, &t, reason
		if value != nil {
			a.Status.Value = *value
		}
		var channels []string
		for _, d := range a.Status.Deliveries {
			if d.Event == resource.DeliveryEventFiring && !slices.Contains(channels, d.ChannelID) {
				channels = append(channels, d.ChannelID)
			}
		}
		addDeliveries(&a.Status, channels, resource.DeliveryEventResolved, now)
		return true
	})
	if errors.Is(err, store.ErrNotFound) {
		for fp, o := range e.open {
			if o.id == cur.id {
				delete(e.open, fp)
			}
		}
		return
	}
	if err != nil {
		log.Printf("reconcile: alerts: resolve %s: %v", cur.id, err)
		return
	}
	e.remember(a, now)
	if a.Status.IncidentID != "" {
		if _, err := e.incidents.AlertChanged(ctx, a, nil); err != nil {
			log.Printf("reconcile: alerts: resolve %s: incident: %v", a.Metadata.ID, err)
		}
	}
	e.deliver(a.Metadata.ID)
}

// resolveRule resolves r's firing Alerts, except those for the
// Components in keep (nil keeps none).
func (e *AlertEvaluator) resolveRule(ctx context.Context, r resource.AlertRule, keep map[string]bool, reason string, now time.Time) {
	for _, o := range e.firingOf(r.Metadata.ID) {
		if keep != nil && keep[o.subject] {
			continue
		}
		e.resolve(ctx, o, reason, nil, now)
	}
}

func (e *AlertEvaluator) firingOf(ruleID string) []*openAlert {
	var out []*openAlert
	for _, o := range e.open {
		if o.ruleID == ruleID && o.state == resource.AlertFiring {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b *openAlert) int { return compareStrings(a.id, b.id) })
	return out
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// disabled: a disabled rule's firing Alerts resolve, and it reads
// inactive.
func (e *AlertEvaluator) disabled(ctx context.Context, r resource.AlertRule, now time.Time) {
	e.resolveRule(ctx, r, nil, resource.ResolvedRuleDisabled, now)
	e.setRule(ctx, r, false, resource.ReasonDisabled, resource.ConditionFalse, resource.ReasonDisabled, "the rule is disabled", now)
}

// packageRemoved resolves every open Alert once the package is gone, and
// that resolution is delivered (spec IN 13).
func (e *AlertEvaluator) packageRemoved(ctx context.Context, rules []resource.AlertRule, now time.Time) {
	if !e.removedDone {
		left := false
		for _, r := range rules {
			e.resolveRule(ctx, r, nil, resource.ResolvedPackageRemoved, now)
			left = left || len(e.firingOf(r.Metadata.ID)) > 0
		}
		// Done only once nothing is left firing; a failed resolve is
		// retried on the next tick.
		e.removedDone = !left
	}
	for _, r := range rules {
		e.memory(r, now)
		e.setRule(ctx, r, false, resource.ReasonPackageNotReady, resource.ConditionFalse, resource.ReasonPackageNotReady,
			"the observability package isn't installed", now)
	}
}

// setRule writes r's active flag and Evaluating condition, only when they
// change; the held value goes with it.
func (e *AlertEvaluator) setRule(ctx context.Context, r resource.AlertRule, active bool, activeReason string,
	status resource.ConditionStatus, reason, msg string, now time.Time) {
	same := func(r resource.AlertRule) bool {
		c := findCondition(r.Status.Conditions, resource.AlertRuleConditionEvaluating)
		return r.Status.Active == active && r.Status.ActiveReason == activeReason &&
			c != nil && c.Status == status && c.Reason == reason && c.Message == msg
	}
	if same(r) {
		return
	}
	e.writeRule(ctx, r.Metadata.ID, now, func(r *resource.AlertRule) bool {
		if same(*r) {
			return false
		}
		r.Status.Active, r.Status.ActiveReason = active, activeReason
		r.Status.Conditions = setCondition(r.Status.Conditions, resource.AlertRuleConditionEvaluating, status, reason, msg, now)
		return true
	})
}

// writeRule re-reads the rule (a person may have changed its spec) and
// writes mutate's change, with the held value and time.
func (e *AlertEvaluator) writeRule(ctx context.Context, id string, now time.Time, mutate func(*resource.AlertRule) bool) {
	for attempt := 0; attempt < 3; attempt++ {
		r, err := e.s.Rules.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			log.Printf("reconcile: alerts: rule %s: %v", id, err)
			return
		}
		changed := mutate(&r)
		mem := e.rules[id]
		if mem != nil && mem.valueDirty {
			r.Status.LastValue, changed = mem.value, true
		}
		if !changed {
			return
		}
		if mem != nil && !mem.evaluated.IsZero() {
			t := mem.evaluated
			r.Status.LastEvaluated = &t
		}
		_, err = e.s.Rules.Update(ctx, r)
		if errors.Is(err, store.ErrConflict) {
			if attempt == 2 {
				log.Printf("reconcile: alerts: rule %s: status not written after %d conflicts; retried at the next flush", id, attempt+1)
			}
			continue
		}
		if err != nil {
			log.Printf("reconcile: alerts: rule %s: %v", id, err)
			return
		}
		if mem != nil {
			mem.valueDirty, mem.flushedAt = false, now
		}
		return
	}
}

// flush writes held values: a rule's when it changed (or its stored
// lastEvaluated is stale), an Alert's when it changed.
func (e *AlertEvaluator) flush(ctx context.Context, now time.Time) {
	ids := make([]string, 0, len(e.rules))
	for id := range e.rules {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		m := e.rules[id]
		stale := !m.evaluated.IsZero() && now.Sub(m.flushedAt) >= alertStaleEvaluated
		if !m.valueDirty && !stale {
			continue
		}
		e.writeRule(ctx, id, now, func(*resource.AlertRule) bool { return stale })
	}
	for _, o := range e.open {
		if !o.valueDirty || o.state != resource.AlertFiring {
			continue
		}
		v := o.value
		if _, err := e.writer.update(ctx, o.id, func(a *resource.Alert) bool {
			if a.Status.State != resource.AlertFiring || a.Status.Value == v {
				return false
			}
			a.Status.Value = v
			return true
		}); err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("reconcile: alerts: flush %s: %v", o.id, err)
			continue
		}
		o.valueDirty = false
	}
}

// channelsFor is where r's Alerts go: the channels it names; with none,
// its Project's default channels; with none of those (or for a built-in
// rule), the platform's default channels.
func (e *AlertEvaluator) channelsFor(ctx context.Context, r resource.AlertRule) ([]string, error) {
	return ruleChannels(ctx, e.s.Channels, e.s.Owners, r)
}

// ruleChannels is channelsFor over the given stores.
func ruleChannels(ctx context.Context, channels store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus], owners OwnerReader, r resource.AlertRule) ([]string, error) {
	if len(r.Spec.ChannelIDs) > 0 {
		return r.Spec.ChannelIDs, nil
	}
	project := ""
	if !r.Spec.BuiltIn {
		var err error
		if project, err = projectOf(ctx, owners, graph.ResourceRef{Kind: resource.KindAlertRule, ID: r.Metadata.ID}); err != nil {
			return nil, err
		}
	}
	return defaultChannels(ctx, channels, project)
}

// defaultChannels are the Project's default channels, or with none (or
// no Project), the platform's.
func defaultChannels(ctx context.Context, channels store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus], project string) ([]string, error) {
	all, err := channels.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	var mine, platform []string
	for _, c := range all {
		if !c.Spec.Default {
			continue
		}
		switch {
		case len(c.Metadata.OwnerRefs) == 0:
			platform = append(platform, c.Metadata.ID)
		case project != "" && c.Metadata.OwnerRefs[0].Kind == resource.KindProject && c.Metadata.OwnerRefs[0].ID == project:
			mine = append(mine, c.Metadata.ID)
		}
	}
	if len(mine) > 0 {
		return mine, nil
	}
	return platform, nil
}

// projectOf walks ref's owners up to its Project, or "" when there's none.
func projectOf(ctx context.Context, owners OwnerReader, ref graph.ResourceRef) (string, error) {
	seen := map[graph.ResourceRef]bool{}
	for depth := 0; depth < 16; depth++ {
		if seen[ref] {
			return "", nil
		}
		seen[ref] = true
		up, err := owners.Owners(ctx, ref)
		if err != nil || len(up) == 0 {
			return "", err
		}
		for _, o := range up {
			if o.Kind == resource.KindProject {
				return o.ID, nil
			}
		}
		ref = up[0]
	}
	return "", nil
}

// addDeliveries queues event to each channel.
func addDeliveries(st *resource.AlertStatus, channels []string, event string, now time.Time) {
	for _, ch := range channels {
		st.AddDelivery(resource.AlertDelivery{ChannelID: ch, Event: event, State: resource.DeliveryPending, At: now})
	}
}

// resolvedDetail is a resolution's line when the condition didn't clear:
// the Alert stopped being watched (spec 024 T010: a package removal read
// "back under 3 (now 24)"). "" for a cleared one.
func resolvedDetail(reason string, last float64, lasted time.Duration) string {
	why := map[string]string{
		resource.ResolvedPackageRemoved: "the observability package was removed",
		resource.ResolvedRuleDeleted:    "its rule was deleted",
		resource.ResolvedRuleDisabled:   "its rule was turned off",
		resource.ResolvedComponentGone:  "its component is gone",
		resource.ResolvedNodeGone:       "its Node left the cluster",
	}[reason]
	if why == "" {
		return ""
	}
	return fmt.Sprintf("No longer watched: %s (last value %.4g) after %s", why, last, lastedWords(lasted))
}

// lastedWords is how long an Alert fired: "less than a minute", "7 min",
// "2 h 5 min".
func lastedWords(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "less than a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// notReadyMessage names the package a not-ready condition waits for.
func notReadyMessage(c resource.AlertCondition) string {
	if c.TraceErrors != nil {
		return "the tracing package isn't ready"
	}
	return "the observability package isn't ready"
}

// conditionDetail is the condition line a notification carries.
func conditionDetail(c resource.AlertCondition, event string, current, threshold float64, lasted time.Duration) string {
	what, unit := "value", ""
	switch {
	case c.Metric != nil:
		what = map[string]string{resource.MetricCPU: "CPU", resource.MetricMemory: "Memory"}[c.Metric.Metric]
		switch c.Metric.As {
		case resource.MetricAsPercentOfLimit:
			unit = "% of limit"
		case resource.MetricAsPercentOfRequest:
			unit = "% of request"
		case resource.MetricAsValue:
			unit = map[string]string{resource.MetricCPU: " millicores", resource.MetricMemory: " MiB"}[c.Metric.Metric]
		}
	case c.Restarts != nil:
		what, unit = "Restarts", fmt.Sprintf(" in %d min", c.Restarts.WindowMinutes)
	case c.LogMatch != nil:
		what, unit = fmt.Sprintf("Log lines matching %q", c.LogMatch.Text), fmt.Sprintf(" in %d min", c.LogMatch.WindowMinutes)
	case c.PackageDisk != nil:
		what, unit = "Observability disk use", "% of budget"
	case c.RequestErrorRate != nil:
		what, unit = "Failed requests", fmt.Sprintf("%% over %d min", c.RequestErrorRate.WindowMinutes)
	case c.RequestLatency != nil:
		what, unit = fmt.Sprintf("p%d latency", c.RequestLatency.Percentile), fmt.Sprintf(" ms over %d min", c.RequestLatency.WindowMinutes)
	case c.TraceErrors != nil:
		what, unit = "Traces with errors", fmt.Sprintf(" in %d min", c.TraceErrors.WindowMinutes)
	}
	num := func(v float64) string { return fmt.Sprintf("%.4g", v) }
	if c.NodeHealth != nil {
		if event == resource.DeliveryEventResolved {
			return "Healthy again after " + lastedWords(lasted)
		}
		return fmt.Sprintf("Unhealthy for %s min (alerts after %d min)", num(current), c.NodeHealth.ForMinutes)
	}
	if c.CertificateHealth != nil {
		if event == resource.DeliveryEventResolved {
			return "Certificates good again after " + lastedWords(lasted)
		}
		return fmt.Sprintf("Certificates that failed to renew, are near their end or have ended: %s (GET /v1/platform/certificates says which)", num(current))
	}
	if c.PlatformBackupHealth != nil {
		if event == resource.DeliveryEventResolved {
			return "Platform backups good again after " + lastedWords(lasted)
		}
		return "The platform's backup failed, is overdue, or needs a person: GET /v1/availability says why"
	}
	if c.BackupHealth != nil {
		if event == resource.DeliveryEventResolved {
			return "Backups good again after " + lastedWords(lasted)
		}
		return fmt.Sprintf("Volumes whose last backup failed or is overdue: %s", num(current))
	}
	if event == resource.DeliveryEventResolved {
		return fmt.Sprintf("%s back under %s%s (now %s) after %s", what, num(threshold), unit, num(current), lastedWords(lasted))
	}
	s := fmt.Sprintf("%s above %s%s (now %s)", what, num(threshold), unit, num(current))
	if c.Metric != nil {
		s = fmt.Sprintf("%s above %s%s for %d min (now %s)", what, num(threshold), unit, c.Metric.ForMinutes, num(current))
	}
	return s
}
