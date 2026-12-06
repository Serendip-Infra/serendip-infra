package reconcile

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// budgetStatus is the evaluator's pure part (spec 030 T022): thresholds
// notify once a month, a forecast threshold never fires while the data is
// insufficient, and each crossing gets one delivery per channel.
func TestBudgetStatus(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	actual80 := resource.BudgetThreshold{Percent: 80, Type: resource.ThresholdActual}
	actual100 := resource.BudgetThreshold{Percent: 100, Type: resource.ThresholdActual}
	forecast100 := resource.BudgetThreshold{Percent: 100, Type: resource.ThresholdForecast}
	spec := resource.BudgetSpec{Amount: 100, Thresholds: []resource.BudgetThreshold{actual80, actual100, forecast100}, ChannelIDs: []string{"ch-1", "ch-2"}}
	m := func(v float64) cost.Micro { return resource.ToMicro(v) }
	parts := func(total float64) *cost.ForecastParts {
		return &cost.ForecastParts{Observed: m(80), Projected: m(total - 80), Forecast: m(total), FutureOnly: m(total)}
	}
	notified := func(month string, th resource.BudgetThreshold) resource.BudgetNotified {
		return resource.BudgetNotified{Month: month, Threshold: th, At: at.Add(-time.Hour), Value: 80}
	}

	tests := []struct {
		name      string
		figures   budgetFigures
		cur       resource.BudgetStatus
		wantFired []resource.BudgetThreshold
		wantKept  int // notified entries carried over
	}{
		{name: "below every threshold",
			figures: budgetFigures{Month: "2026-12", Spend: m(79.99), Quality: cost.QualityComplete, Forecast: parts(99)}},
		{name: "criterion 19: 80% actual crosses",
			figures:   budgetFigures{Month: "2026-12", Spend: m(80), Quality: cost.QualityComplete, Forecast: parts(99)},
			wantFired: []resource.BudgetThreshold{actual80}},
		{name: "criterion 19: not again that month",
			figures:  budgetFigures{Month: "2026-12", Spend: m(90), Quality: cost.QualityComplete, Forecast: parts(99)},
			cur:      resource.BudgetStatus{Notified: []resource.BudgetNotified{notified("2026-12", actual80)}},
			wantKept: 1},
		{name: "again the next month",
			figures:   budgetFigures{Month: "2027-01", Spend: m(85), Quality: cost.QualityComplete, Forecast: parts(99)},
			cur:       resource.BudgetStatus{Notified: []resource.BudgetNotified{notified("2026-12", actual80)}},
			wantFired: []resource.BudgetThreshold{actual80}},
		{name: "criterion 21: insufficient, a forecast threshold doesn't fire",
			figures: budgetFigures{Month: "2026-12", Spend: m(10), Quality: cost.QualityInsufficient, Forecast: parts(500)}},
		{name: "partial: a forecast threshold fires, labelled partial",
			figures:   budgetFigures{Month: "2026-12", Spend: m(10), Quality: cost.QualityPartial, Forecast: parts(120)},
			wantFired: []resource.BudgetThreshold{forecast100}},
		{name: "two thresholds in one hour",
			figures:   budgetFigures{Month: "2026-12", Spend: m(100), Quality: cost.QualityComplete, Forecast: parts(100)},
			wantFired: []resource.BudgetThreshold{actual80, actual100, forecast100}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := budgetStatus(spec, tt.cur, tt.figures, at)
			var fired []resource.BudgetNotified
			for _, n := range got.Notified {
				if n.At.Equal(at) {
					fired = append(fired, n)
				}
			}
			if len(fired) != len(tt.wantFired) || len(got.Notified)-len(fired) != tt.wantKept {
				t.Fatalf("notified = %+v, want %v fired and %d kept", got.Notified, tt.wantFired, tt.wantKept)
			}
			refs := map[string]bool{}
			for i, n := range fired {
				if n.Threshold != tt.wantFired[i] || n.Month != tt.figures.Month {
					t.Errorf("fired[%d] = %+v, want %+v in %s", i, n, tt.wantFired[i], tt.figures.Month)
				}
				refs[n.Ref()] = true
			}
			if len(got.Deliveries) != 2*len(fired) {
				t.Fatalf("deliveries = %+v, want one per channel per crossing", got.Deliveries)
			}
			for _, d := range got.Deliveries {
				if d.State != resource.DeliveryPending || d.Event != resource.DeliveryEventBudgetThreshold || !refs[d.Ref] || !d.At.Equal(at) {
					t.Errorf("delivery %+v", d)
				}
			}
			if got.Month != tt.figures.Month || got.Quality != string(tt.figures.Quality) || got.Spend != resource.FromMicro(tt.figures.Spend) {
				t.Errorf("status = %+v", got)
			}
			if c := got.Conditions; len(c) != 1 || c[0].Type != BudgetEvaluated || c[0].Status != resource.ConditionTrue || c[0].Reason != qualityReasons[tt.figures.Quality][0] {
				t.Errorf("conditions = %+v", c)
			}
			// Idempotent: evaluating the same figures again changes nothing.
			if again := budgetStatus(spec, got, tt.figures, at.Add(time.Hour)); len(again.Notified) != len(got.Notified) || len(again.Deliveries) != len(got.Deliveries) || again.Conditions[0] != got.Conditions[0] {
				t.Errorf("second evaluation changed it: %+v", again)
			}
		})
	}
}

// A forecast part only shows when there is one.
func TestBudgetStatus_ForecastParts(t *testing.T) {
	f := budgetFigures{Month: "2026-11", Spend: 300 * cost.MicroPerUnit, Quality: cost.QualityPartial,
		Forecast: &cost.ForecastParts{Observed: 300 * cost.MicroPerUnit, EstimatedGaps: 60 * cost.MicroPerUnit,
			Projected: 360 * cost.MicroPerUnit, Forecast: 720 * cost.MicroPerUnit, FutureOnly: 660 * cost.MicroPerUnit}}
	got := budgetStatus(resource.BudgetSpec{Amount: 1000, Thresholds: []resource.BudgetThreshold{{Percent: 100, Type: resource.ThresholdActual}}}, resource.BudgetStatus{}, f, time.Now())
	want := resource.BudgetForecast{Observed: 300, EstimatedGaps: 60, Projected: 360, Total: 720, ProjectionOnly: 660}
	if got.Forecast == nil || *got.Forecast != want {
		t.Errorf("forecast = %+v, want %+v", got.Forecast, want)
	}
	f.Forecast, f.Quality = nil, cost.QualityInsufficient
	if got := budgetStatus(resource.BudgetSpec{Amount: 1}, got, f, time.Now()); got.Forecast != nil {
		t.Errorf("forecast = %+v, want none", got.Forecast)
	}
}

// Settled deliveries are trimmed oldest first; pending ones never are.
func TestTrimBudgetDeliveries(t *testing.T) {
	var ds []resource.AlertDelivery
	ds = append(ds, resource.AlertDelivery{ChannelID: "pending-old", State: resource.DeliveryPending})
	for range resource.MaxBudgetDeliveries + 5 {
		ds = append(ds, resource.AlertDelivery{State: resource.DeliverySent})
	}
	got := trimBudgetDeliveries(ds)
	if len(got) != resource.MaxBudgetDeliveries || got[0].ChannelID != "pending-old" {
		t.Errorf("trimmed to %d, first %+v", len(got), got[0])
	}
}

// A crossing whose send is still pending when the month turns keeps its
// notified entry, so the retry has its figures; it doesn't stop the same
// threshold firing in the new month, and it goes once the send settles.
func TestBudgetStatus_PendingAcrossMonths(t *testing.T) {
	at := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	actual80 := resource.BudgetThreshold{Percent: 80, Type: resource.ThresholdActual}
	spec := resource.BudgetSpec{Amount: 10, Thresholds: []resource.BudgetThreshold{actual80}, ChannelIDs: []string{"ch-1"}}
	dec := resource.BudgetNotified{Month: "2026-12", Threshold: actual80, At: at.Add(-2 * time.Hour), Value: 8}
	cur := resource.BudgetStatus{
		Month:      "2026-12",
		Notified:   []resource.BudgetNotified{dec},
		Deliveries: []resource.AlertDelivery{{ChannelID: "ch-1", Event: resource.DeliveryEventBudgetThreshold, State: resource.DeliveryPending, At: dec.At, Ref: dec.Ref()}},
	}
	jan := budgetFigures{Month: "2027-01", Spend: resource.ToMicro(1), Quality: cost.QualityPartial}

	got := budgetStatus(spec, cur, jan, at)
	if len(got.Notified) != 1 || got.Notified[0] != dec {
		t.Fatalf("pending: notified = %+v, want December's kept", got.Notified)
	}
	// January crossing too: it fires beside December's, which doesn't count.
	jan.Spend = resource.ToMicro(9)
	got = budgetStatus(spec, cur, jan, at)
	if len(got.Notified) != 2 || got.Notified[1].Month != "2027-01" || len(got.Deliveries) != 2 {
		t.Fatalf("January's crossing: notified %+v, deliveries %+v", got.Notified, got.Deliveries)
	}
	// Once sent, December's entry goes.
	cur.Deliveries[0].State = resource.DeliverySent
	jan.Spend = resource.ToMicro(1)
	if got = budgetStatus(spec, cur, jan, at); len(got.Notified) != 0 {
		t.Fatalf("settled: notified = %+v, want none", got.Notified)
	}
}
