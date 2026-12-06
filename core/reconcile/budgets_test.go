package reconcile_test

import (
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// budgetRun is the alert fixture's delivery loop and channel, with a cost
// collector sampling one node whose only expense is 744 a month (December:
// 1 an hour), and the budget evaluator on the collector's hook.
type budgetRun struct {
	*alertFixture
	cf      *costFixture
	c       *reconcile.CostCollector
	budgets *sqlite.Store[resource.BudgetSpec, resource.BudgetStatus]
	at      time.Time
	// lag puts the wall clock after the sample's mark: a sample applied
	// late.
	lag time.Duration
}

func newBudgetRun(t *testing.T) *budgetRun {
	t.Helper()
	f := newAlertFixture(t)
	r := &budgetRun{alertFixture: f, at: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	r.cf = &costFixture{t: t, ctx: f.ctx, db: f.db, costs: sqlite.NewCosts(f.db), sampler: &fakeSampler{s: cores(1)}}
	settings := sqlite.NewStore[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus](f.db, resource.KindInsightsSettings)
	spec := resource.DefaultInsightsSettingsSpec()
	spec.Currency = "EUR"
	mustV(settings.Create(f.ctx, resource.InsightsSettings{Metadata: resource.Metadata{Name: "settings"}, Spec: spec}))
	expenses := sqlite.NewStore[resource.ExpenseSpec, resource.ExpenseStatus](f.db, resource.KindExpense)
	mustV(expenses.Create(f.ctx, resource.Expense{Metadata: resource.Metadata{Name: "laptop"}, Spec: resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware, Amount: 744, LifetimeMonths: 1, From: "2026-12-01",
		NodeLinks: []resource.NodeLink{{NodeName: "node-a", NodeUID: "uid-a", From: "2026-12-01"}},
	}}))
	r.budgets = sqlite.NewStore[resource.BudgetSpec, resource.BudgetStatus](f.db, resource.KindBudget)
	now := func() time.Time { return r.at.Add(r.lag) }
	e := reconcile.NewBudgetEvaluator(reconcile.BudgetStores{
		Budgets: r.budgets, Settings: settings, Expenses: expenses,
		Projects: sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](f.db, resource.KindProject),
		Costs:    r.cf.costs,
	}, f.d, now)
	r.c = reconcile.NewCostCollector(r.cf.sampler, r.cf.costs, noHolders{}, now).OnApplied(e.OnApplied)
	return r
}

// until samples every 5 minutes from r.at up to and including end; r.at
// is then the next mark.
func (r *budgetRun) until(end time.Time) {
	r.t.Helper()
	for ; !r.at.After(end); r.at = r.at.Add(reconcile.CostSampleEvery) {
		r.cf.tick(r.c, r.at)
	}
}

func (r *budgetRun) budget(id string) resource.Budget {
	r.t.Helper()
	return mustV(r.budgets.Get(r.ctx, id))
}

// Criteria 19 and 21 end to end: an 80% actual threshold of a 10-a-month
// platform budget notifies its channel once when 8 hours have cost 8, not
// again that month; a forecast threshold waits for 24 hours of lookback
// (insufficient before), then fires on the month-end forecast. Each send
// is recorded on the budget.
func TestBudgets_NotifyOnceAndForecastWaits(t *testing.T) {
	r := newBudgetRun(t)
	b := mustV(r.budgets.Create(r.ctx, resource.Budget{Metadata: resource.Metadata{Name: "platform"}, Spec: resource.BudgetSpec{
		Amount: 10, ChannelIDs: []string{r.channel},
		Thresholds: []resource.BudgetThreshold{{Percent: 80, Type: resource.ThresholdActual}, {Percent: 200, Type: resource.ThresholdForecast}},
	}}))
	id := b.Metadata.ID

	t0 := r.at
	r.until(t0.Add(7 * time.Hour))
	got := r.budget(id)
	if got.Status.Month != "2026-12" || got.Status.Spend != 7 || len(got.Status.Notified) != 0 {
		t.Fatalf("after 7 hours: %+v", got.Status)
	}
	// Criterion 21: 7 hours of lookback is below the 24-hour minimum, so
	// no forecast, and the forecast threshold (a forecast of 744) is quiet.
	if got.Status.Quality != string(cost.QualityInsufficient) || got.Status.Forecast != nil {
		t.Errorf("quality %q, forecast %+v: want insufficient, none", got.Status.Quality, got.Status.Forecast)
	}

	r.until(t0.Add(8 * time.Hour))
	got = r.budget(id)
	if n := got.Status.Notified; len(n) != 1 || n[0].Threshold.Percent != 80 || n[0].Value != 8 || n[0].Month != "2026-12" {
		t.Fatalf("after 8 hours: notified %+v", n)
	}
	r.d.Pass(r.ctx)
	if r.notifier.count() != 1 {
		t.Fatalf("sent %d, want 1", r.notifier.count())
	}
	m := r.notifier.sent[0]
	if m.Event != notify.EventBudgetThreshold || m.Budget == nil || m.Budget.Percent != 80 || m.Budget.Value != 8 || m.Budget.Currency != "EUR" ||
		m.Summary != "Budget platform reached 80% of 10.00 EUR in 2026-12: 8.00 EUR spent" || m.ConsoleURL != "http://localhost:8080/costs?tab=budgets" {
		t.Errorf("message = %+v, budget %+v", m, m.Budget)
	}
	// Criterion 32: recorded on the budget.
	if ds := r.budget(id).Status.Deliveries; len(ds) != 1 || ds[0].State != resource.DeliverySent || ds[0].ChannelID != r.channel || ds[0].Ref != "2026-12/actual/80" {
		t.Fatalf("deliveries = %+v", ds)
	}

	// Not again that month: the next hours cross 80% still.
	r.until(t0.Add(10 * time.Hour))
	r.d.Pass(r.ctx)
	if got := r.budget(id); r.notifier.count() != 1 || len(got.Status.Notified) != 1 || got.Status.Spend != 10 {
		t.Fatalf("after 10 hours: sent %d, status %+v", r.notifier.count(), got.Status)
	}

	// With 24 hours observed the forecast runs: 24 + 720 remaining = 744,
	// above 200% of 10.
	r.now = r.now.Add(time.Minute) // the delivery loop's clock: past the channel's 1 s gap
	r.until(t0.Add(24 * time.Hour))
	got = r.budget(id)
	if got.Status.Quality != string(cost.QualityComplete) || got.Status.Forecast == nil || got.Status.Forecast.Total != 744 {
		t.Fatalf("after 24 hours: quality %q, forecast %+v", got.Status.Quality, got.Status.Forecast)
	}
	if n := got.Status.Notified; len(n) != 2 || n[1].Threshold.Type != resource.ThresholdForecast || n[1].Value != 744 {
		t.Fatalf("notified = %+v", n)
	}
	r.d.Pass(r.ctx)
	if r.notifier.count() != 2 || r.notifier.sent[1].Budget.Type != resource.ThresholdForecast {
		t.Fatalf("sent %d", r.notifier.count())
	}
}

// A budget is written only when its figures change (the reconciler
// idempotence rule): a Project budget whose Project runs nothing reads the
// same every hour, so new hours closing don't rewrite it.
func TestBudgets_WrittenOnlyOnChange(t *testing.T) {
	r := newBudgetRun(t)
	b := mustV(r.budgets.Create(r.ctx, resource.Budget{
		Metadata: resource.Metadata{Name: "shop", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: r.project.Metadata.ID}}},
		Spec:     resource.BudgetSpec{Amount: 1000, Thresholds: []resource.BudgetThreshold{{Percent: 50, Type: resource.ThresholdActual}}},
	}))
	t0 := r.at
	r.until(t0.Add(2 * time.Hour))
	before := r.budget(b.Metadata.ID)
	if before.Status.Month != "2026-12" || before.Status.Spend != 0 || before.Status.Quality != string(cost.QualityInsufficient) {
		t.Fatalf("status = %+v", before.Status)
	}
	r.until(t0.Add(5 * time.Hour))
	if after := r.budget(b.Metadata.ID); after.Metadata.ResourceVersion != before.Metadata.ResourceVersion {
		t.Errorf("rewritten with nothing changed: version %d → %d", before.Metadata.ResourceVersion, after.Metadata.ResourceVersion)
	}
}

// A sample applied after its mark (a resumed laptop, a slow earlier hook)
// evaluates the hour of its mark, not of the wall clock: the 07:55 sample
// seen at 08:01 doesn't count as 08:00, so the 08:00 sample, which closes
// hour 7, still evaluates and the crossing isn't an hour late.
func TestBudgets_LateSampleClosesItsHour(t *testing.T) {
	r := newBudgetRun(t)
	r.at = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) // 24 h unobserved first: spend starts at 24
	b := mustV(r.budgets.Create(r.ctx, resource.Budget{Metadata: resource.Metadata{Name: "platform"}, Spec: resource.BudgetSpec{
		Amount: 40, Thresholds: []resource.BudgetThreshold{{Percent: 80, Type: resource.ThresholdActual}},
	}}))
	r.lag = 6 * time.Minute
	t0 := r.at
	r.until(t0.Add(7*time.Hour + 55*time.Minute))
	if got := r.budget(b.Metadata.ID); got.Status.Spend != 31 || len(got.Status.Notified) != 0 {
		t.Fatalf("at the 07:55 sample: %+v", got.Status)
	}
	r.until(t0.Add(8 * time.Hour))
	if got := r.budget(b.Metadata.ID); got.Status.Spend != 32 || len(got.Status.Notified) != 1 {
		t.Fatalf("at the 08:00 sample: spend %v, notified %+v; want 32 and the 80%% crossing", got.Status.Spend, got.Status.Notified)
	}
}

// A send that fails on 31 December and is retried in January says what
// crossed in December, never January's spend or quality, and December's
// crossing is dropped once it's sent.
func TestBudgets_RetryAfterMonthTurns(t *testing.T) {
	r := newBudgetRun(t)
	r.at = time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
	b := mustV(r.budgets.Create(r.ctx, resource.Budget{Metadata: resource.Metadata{Name: "platform"}, Spec: resource.BudgetSpec{
		Amount: 10, ChannelIDs: []string{r.channel}, Thresholds: []resource.BudgetThreshold{{Percent: 80, Type: resource.ThresholdActual}},
	}}))
	id := b.Metadata.ID
	r.notifier.answers = []notify.Result{{Err: &notify.SendError{Host: "h", Retryable: true, Msg: "timeout"}}}
	r.until(r.at) // the first sample evaluates: December has cost 742 so far
	crossed := r.budget(id).Status.Notified
	if len(crossed) != 1 || crossed[0].Month != "2026-12" {
		t.Fatalf("notified = %+v", crossed)
	}
	r.d.Pass(r.ctx) // fails, retried later
	r.until(time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC))
	if got := r.budget(id); got.Status.Month != "2027-01" || len(got.Status.Notified) != 1 {
		t.Fatalf("in January with the send pending: month %q, notified %+v", got.Status.Month, got.Status.Notified)
	}
	r.now = r.now.Add(time.Hour) // past the retry's backoff
	r.d.Pass(r.ctx)
	if r.notifier.count() != 2 {
		t.Fatalf("sent %d, want the retry", r.notifier.count())
	}
	m := r.notifier.sent[1].Budget
	if m.Month != "2026-12" || m.Value != crossed[0].Value || m.Spend != m.Value || m.Quality != "" || m.Forecast != nil ||
		!strings.Contains(r.notifier.sent[1].Summary, "in 2026-12") {
		t.Fatalf("retried message = %+v, summary %q", m, r.notifier.sent[1].Summary)
	}
	r.until(time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC))
	if got := r.budget(id); len(got.Status.Notified) != 0 {
		t.Fatalf("after the send: notified = %+v, want December's gone", got.Status.Notified)
	}
}
