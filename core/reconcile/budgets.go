package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/cost/analysis"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The budget evaluator (specs/030 plan decision 21): after each hour
// closes, on the cost collector's goroutine (its OnApplied hook, no new
// loop), each budget's month is analysed for its scope, with the data
// quality and the forecast. Its status is written only when it changes,
// and a threshold crossed for the first time that month is recorded and
// enqueued on the alerts' DeliveryLoop under a budget/ key, so channels,
// retries and the delivery record are reused.

// BudgetsActor is who the evaluator's writes are audited as.
const BudgetsActor = "system:budgets"

// budgetEvalTimeout bounds one pass: it runs on the collector's goroutine,
// so it must end well before the next sample (CostSampleEvery). Budgets
// not reached wait for the next sample.
const budgetEvalTimeout = 2 * time.Minute

// budgetKey prefixes a Budget's ID in the delivery queue, beside
// incidentKey.
const budgetKey = "budget/"

// BudgetStores are what the evaluator reads and writes.
type BudgetStores struct {
	Budgets  store.Store[resource.BudgetSpec, resource.BudgetStatus]
	Settings store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]
	Expenses store.Store[resource.ExpenseSpec, resource.ExpenseStatus]
	// Projects names a Project's budget in its notification.
	Projects store.Store[resource.ProjectSpec, resource.ProjectStatus]
	// Costs is what the cost query reads (store.CostStore).
	Costs analysis.Source
}

// BudgetEvaluator evaluates budgets after each hour closes.
type BudgetEvaluator struct {
	s       BudgetStores
	writer  *budgetWriter
	deliver func(budgetID string)
	now     func() time.Time

	// evaluated is the hour every budget was last evaluated for; between
	// closes, only budgets never evaluated (just created) are.
	mu        sync.Mutex
	evaluated time.Time
}

// NewBudgetEvaluator builds the evaluator and gives loop the budgets'
// deliveries: loop sends them and records the results on the budget. A
// nil loop records crossings with nothing to send. now is the wall clock
// (time.Now outside tests).
func NewBudgetEvaluator(s BudgetStores, loop *DeliveryLoop, now func() time.Time) *BudgetEvaluator {
	if now == nil {
		now = time.Now
	}
	e := &BudgetEvaluator{s: s, writer: &budgetWriter{budgets: s.Budgets}, now: now, deliver: func(string) {}}
	if loop != nil {
		loop.budgets = &budgetSource{writer: e.writer, settings: s.Settings, projects: s.Projects}
		e.deliver = loop.EnqueueBudget
	}
	return e
}

// OnApplied is the collector's hook: after a sample, it evaluates every
// budget once per closed hour, and budgets not yet evaluated at any
// sample. The hour comes from the sample's time, not the wall clock: a
// sample applied late (a resumed laptop, a slow earlier hook) must not
// evaluate an hour it hasn't closed and then skip that hour's close.
func (e *BudgetEvaluator) OnApplied(ctx context.Context, at time.Time, _ store.CostApplied) {
	if err := e.Evaluate(ctx, at); err != nil && ctx.Err() == nil {
		log.Printf("reconcile: budgets: %v", err)
	}
}

// Evaluate evaluates the budgets for the hours closed by at: the month of
// the last closed hour, up to its end.
func (e *BudgetEvaluator) Evaluate(ctx context.Context, at time.Time) error {
	ctx = audit.WithInterface(audit.WithActor(ctx, BudgetsActor), InterfaceName)
	ctx, cancel := context.WithTimeout(ctx, budgetEvalTimeout)
	defer cancel()
	hour := cost.Hour(at)
	e.mu.Lock()
	defer e.mu.Unlock()
	all := !e.evaluated.Equal(hour)

	budgets, err := e.s.Budgets.List(ctx, store.ListOptions{})
	if err != nil {
		return fmt.Errorf("list: %w", err)
	}
	var due []resource.Budget
	for _, b := range budgets {
		if all || b.Status.Month == "" {
			due = append(due, b)
		}
	}
	if len(due) == 0 {
		e.evaluated = hour
		return nil
	}
	base, settings, err := e.query(ctx)
	if err != nil {
		return err
	}
	figures := map[string]budgetFigures{} // by owner Project ("" at /)
	// A Project whose analysis failed isn't asked again in this pass: its
	// other budgets fail with it, and the shared deadline is left for
	// the other Projects.
	failedProjects := map[string]error{}
	failed := 0
	for i, b := range due {
		if ctx.Err() != nil {
			return fmt.Errorf("%d of %d budget(s) wait for the next sample: %w", len(due)-i, len(due), ctx.Err())
		}
		project := ownerOf(b.Metadata, resource.KindProject)
		f, ok := figures[project]
		if !ok {
			perr, known := failedProjects[project]
			if !known {
				f, perr = budgetMonth(ctx, e.s.Costs, base, store.CostFilter{ProjectID: project}, hour, settings.Quality())
			}
			if perr != nil {
				failedProjects[project] = perr
				log.Printf("reconcile: budgets: %s: %v", b.Metadata.ID, perr)
				failed++
				e.failed(ctx, b.Metadata.ID)
				continue
			}
			figures[project] = f
		}
		// A write that fails (a conflict past its retries) saves no
		// crossing, so nothing is sent; the hour isn't marked evaluated,
		// and the next sample finds the crossing again.
		if err := e.apply(ctx, b.Metadata.ID, f); err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("reconcile: budgets: %s: %v", b.Metadata.ID, err)
			failed++
		}
	}
	if failed > 0 {
		// Tried again at the next sample, not an hour on.
		return fmt.Errorf("%d of %d budget(s) not evaluated", failed, len(due))
	}
	e.evaluated = hour
	return nil
}

// query reads the settings and expenses every budget's analysis shares.
func (e *BudgetEvaluator) query(ctx context.Context) (analysis.Query, resource.InsightsSettingsSpec, error) {
	spec, err := insightsSettings(ctx, e.s.Settings)
	if err != nil {
		return analysis.Query{}, spec, err
	}
	expenses, err := e.s.Expenses.List(ctx, store.ListOptions{})
	if err != nil {
		return analysis.Query{}, spec, fmt.Errorf("the expenses: %w", err)
	}
	q := analysis.Query{Settings: spec.Pricing(), MilliWatts: map[string]int64{}}
	for uid := range spec.NodeWatts {
		q.MilliWatts[uid] = spec.MilliWatts(uid)
	}
	for _, x := range expenses {
		q.Expenses = append(q.Expenses, x.Spec.Pricing())
	}
	return q, spec, nil
}

// insightsSettings is the singleton's spec, or the defaults when none is
// stored.
func insightsSettings(ctx context.Context, st store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]) (resource.InsightsSettingsSpec, error) {
	list, err := st.List(ctx, store.ListOptions{})
	if err != nil {
		return resource.DefaultInsightsSettingsSpec(), fmt.Errorf("the insights settings: %w", err)
	}
	if len(list) == 0 {
		return resource.DefaultInsightsSettingsSpec(), nil
	}
	return list[0].Spec, nil
}

// budgetFigures are one scope's month.
type budgetFigures struct {
	Month   string
	Spend   cost.Micro
	Quality cost.Quality
	// Forecast is nil when the quality is insufficient, or there's no
	// rate.
	Forecast *cost.ForecastParts
}

// budgetMonth analyses filter's month up to hour, the end of the last
// closed hour, and its 28-day lookback (spec items 6 and 7).
//
//   - The spend is the month's actual: a lower bound when hours are
//     missing.
//   - The forecast's observed part leaves out the unobserved-hours line
//     at "/" (the gaps' known expense cost): its estimated gaps replace
//     that line, never add to it. The lookback's rate leaves it out too,
//     as it's a rate per observed and priced hour.
func budgetMonth(ctx context.Context, src analysis.Source, base analysis.Query, filter store.CostFilter, hour time.Time, qs cost.QualitySettings) (budgetFigures, error) {
	last := hour.Add(-time.Hour)
	from := cost.MonthStart(last)
	end := from.AddDate(0, 1, 0)
	q := base
	q.Filter, q.GroupBy = filter, analysis.ByProject
	q.From, q.To = from, hour
	month, err := analysis.Analyze(ctx, src, q)
	if err != nil {
		return budgetFigures{}, fmt.Errorf("the month: %w", err)
	}
	q.From = hour.AddDate(0, 0, -cost.LookbackDays)
	lookback, err := analysis.Analyze(ctx, src, q)
	if err != nil {
		return budgetFigures{}, fmt.Errorf("the lookback: %w", err)
	}
	observed := func(r analysis.Result) cost.Micro { return max(r.Money.Amount-r.Unobserved, 0) }
	cov := cost.Coverage{Observed: month.Coverage.Priced, Elapsed: month.Coverage.Elapsed}
	f := budgetFigures{
		Month:   from.Format("2006-01"),
		Spend:   month.Money.Amount,
		Quality: cost.DataQuality(cov, lookback.Coverage.Priced, qs),
	}
	if f.Quality.Forecastable() {
		if rate, ok := cost.Rate(observed(lookback), lookback.Coverage.Priced); ok {
			p := cost.Forecast(observed(month), rate, cov.Gap(), end.Sub(hour))
			f.Forecast = &p
		}
	}
	return f, nil
}

// apply writes a budget's status from its scope's figures, recording the
// thresholds crossed for the first time this month, and enqueues their
// deliveries.
func (e *BudgetEvaluator) apply(ctx context.Context, id string, f budgetFigures) error {
	now := e.now().UTC()
	crossed := false
	_, err := e.writer.update(ctx, id, func(b *resource.Budget) bool {
		next := budgetStatus(b.Spec, b.Status, f, now)
		crossed = len(next.Deliveries) > 0 && slices.ContainsFunc(next.Deliveries, func(x resource.AlertDelivery) bool {
			return x.State == resource.DeliveryPending && x.At.Equal(now)
		})
		if reflect.DeepEqual(next, b.Status) {
			return false
		}
		b.Status = next
		return true
	})
	if err == nil && crossed {
		e.deliver(id)
	}
	return err
}

// failed marks a budget whose figures couldn't be read, so it doesn't look
// like one that's fine; its last figures stay.
func (e *BudgetEvaluator) failed(ctx context.Context, id string) {
	now := e.now().UTC()
	_, err := e.writer.update(ctx, id, func(b *resource.Budget) bool {
		return setEvaluated(&b.Status, resource.ConditionFalse, "AnalysisFailed",
			"The month's cost couldn't be read; the figures shown are the last ones read, and it's tried again at the next sample.", now)
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
		log.Printf("reconcile: budgets: %s: marking it not evaluated: %v", id, err)
	}
}

// BudgetEvaluated is a Budget's condition: True once its month was read,
// with the data quality as the reason; False when it couldn't be.
const BudgetEvaluated = "Evaluated"

// setEvaluated sets the Evaluated condition, keeping its transition time
// while status and reason stay, and reports whether anything changed.
func setEvaluated(st *resource.BudgetStatus, status resource.ConditionStatus, reason, msg string, now time.Time) bool {
	c := resource.Condition{Type: BudgetEvaluated, Status: status, Reason: reason, Message: msg, LastTransitionTime: now}
	for i, cur := range st.Conditions {
		if cur.Type != BudgetEvaluated {
			continue
		}
		if cur.Status == status && cur.Reason == reason {
			c.LastTransitionTime = cur.LastTransitionTime
		}
		if cur == c {
			return false
		}
		st.Conditions = slices.Clone(st.Conditions)
		st.Conditions[i] = c
		return true
	}
	st.Conditions = append(slices.Clone(st.Conditions), c)
	return true
}

// qualityReasons are the Evaluated condition's reason and message per
// data-quality state (spec item 7).
var qualityReasons = map[cost.Quality][2]string{
	cost.QualityComplete: {"Complete", "Evaluated on complete data."},
	cost.QualityPartial: {"Partial", "Evaluated on partial data: some of the month's hours weren't observed or priced, " +
		"so the actual is a lower bound and the forecast estimates the gaps."},
	cost.QualityInsufficient: {"InsufficientData", "Too few observed and priced hours for a forecast, or none priced this month: " +
		"forecast thresholds don't fire."},
}

// budgetStatus is the status a budget gets from its scope's figures at
// now: pure, so it's tested without a store.
func budgetStatus(spec resource.BudgetSpec, cur resource.BudgetStatus, f budgetFigures, now time.Time) resource.BudgetStatus {
	next := cur
	next.Month, next.Quality = f.Month, string(f.Quality)
	r := qualityReasons[f.Quality]
	setEvaluated(&next, resource.ConditionTrue, r[0], r[1], now)
	next.Spend = resource.FromMicro(f.Spend)
	next.Forecast = nil
	if p := f.Forecast; p != nil {
		next.Forecast = &resource.BudgetForecast{
			Observed: resource.FromMicro(p.Observed), EstimatedGaps: resource.FromMicro(p.EstimatedGaps),
			Projected: resource.FromMicro(p.Projected), Total: resource.FromMicro(p.Forecast),
			ProjectionOnly: resource.FromMicro(p.FutureOnly),
		}
	}
	// Only this month's crossings decide what fires: each threshold
	// notifies once a month. An earlier month's crossing stays while a
	// delivery of it is pending, so a send retried after the month turns
	// still has the figures it crossed with.
	next.Notified = nil
	for _, n := range cur.Notified {
		if n.Month == f.Month || pendingRef(cur.Deliveries, n.Ref()) {
			next.Notified = append(next.Notified, n)
		}
	}
	next.Deliveries = slices.Clone(cur.Deliveries)
	amount := resource.ToMicro(spec.Amount)
	for _, t := range spec.Thresholds {
		if slices.ContainsFunc(next.Notified, func(n resource.BudgetNotified) bool { return n.Month == f.Month && n.Threshold == t }) {
			continue
		}
		var value cost.Micro
		switch t.Type {
		case resource.ThresholdActual:
			// The observed actual is a lower bound, so the crossing is real.
			value = f.Spend
		case resource.ThresholdForecast:
			if f.Forecast == nil || !f.Quality.Forecastable() {
				continue
			}
			value = f.Forecast.Forecast
		default:
			continue
		}
		if float64(value)*100 < float64(amount)*t.Percent {
			continue
		}
		n := resource.BudgetNotified{Month: f.Month, Threshold: t, At: now, Value: resource.FromMicro(value)}
		next.Notified = append(next.Notified, n)
		for _, ch := range spec.ChannelIDs {
			next.Deliveries = append(next.Deliveries, resource.AlertDelivery{
				ChannelID: ch, Event: resource.DeliveryEventBudgetThreshold, State: resource.DeliveryPending, At: now, Ref: n.Ref(),
			})
		}
	}
	next.Deliveries = trimBudgetDeliveries(next.Deliveries)
	if len(next.Notified) == 0 {
		next.Notified = nil
	}
	if len(next.Deliveries) == 0 {
		next.Deliveries = nil
	}
	return next
}

// pendingRef reports whether a delivery of the crossing ref is pending.
func pendingRef(ds []resource.AlertDelivery, ref string) bool {
	return slices.ContainsFunc(ds, func(d resource.AlertDelivery) bool {
		return d.Ref == ref && d.State == resource.DeliveryPending
	})
}

// trimBudgetDeliveries keeps at most MaxBudgetDeliveries, dropping the
// oldest settled ones; a pending one is never dropped.
func trimBudgetDeliveries(ds []resource.AlertDelivery) []resource.AlertDelivery {
	over := len(ds) - resource.MaxBudgetDeliveries
	if over <= 0 {
		return ds
	}
	out := make([]resource.AlertDelivery, 0, len(ds))
	for _, x := range ds {
		if over > 0 && x.State != resource.DeliveryPending {
			over--
			continue
		}
		out = append(out, x)
	}
	return out
}

// budgetWriter re-reads a Budget under a lock before each change and
// retries a conflict with the API's writes twice, as incidentWriter. The
// evaluator and the delivery loop share it.
type budgetWriter struct {
	mu      sync.Mutex
	budgets store.Store[resource.BudgetSpec, resource.BudgetStatus]
}

func (w *budgetWriter) update(ctx context.Context, id string, mutate func(*resource.Budget) bool) (resource.Budget, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for attempt := 0; ; attempt++ {
		b, err := w.budgets.Get(ctx, id)
		if err != nil {
			return b, err
		}
		if !mutate(&b) {
			return b, nil
		}
		got, err := w.budgets.Update(ctx, b)
		if errors.Is(err, store.ErrConflict) && attempt < 2 {
			continue
		}
		return got, err
	}
}

// budgetSource is what the delivery loop needs for budgets: the writer,
// the currency, and the owner Project's name.
type budgetSource struct {
	writer   *budgetWriter
	settings store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]
	projects store.Store[resource.ProjectSpec, resource.ProjectStatus]
}
