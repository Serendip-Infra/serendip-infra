package cost_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

func hours(n float64) time.Duration { return time.Duration(n * float64(time.Hour)) }

// Criterion 20: a 30-day month on day 15 (360 elapsed hours), 300 observed
// hours costing 300, a 28-day rate of 1 an hour.
func TestForecastWithGaps(t *testing.T) {
	rate, ok := cost.Rate(units(28*24), hours(28*24))
	if !ok || rate != units(1) {
		t.Fatalf("rate = %d, %v; want %d", rate, ok, units(1))
	}
	c := cost.Coverage{Observed: hours(300), Elapsed: hours(360)}
	month := hours(30 * 24)
	p := cost.Forecast(units(300), rate, c.Gap(), month-c.Elapsed)
	want := cost.ForecastParts{
		Observed: units(300), EstimatedGaps: units(60), Projected: units(360),
		Forecast: units(720), FutureOnly: units(660),
	}
	if p != want {
		t.Fatalf("forecast = %+v; want %+v", p, want)
	}
	labels := p.Labels()
	if labels["observed"] != cost.LabelMeasured {
		t.Errorf("observed label = %q", labels["observed"])
	}
	for _, k := range []string{"estimatedGaps", "projected", "forecast", "futureOnly"} {
		if labels[k] != cost.LabelEstimated {
			t.Errorf("%s label = %q; want estimated", k, labels[k])
		}
	}
}

func TestRateAndForecastEdges(t *testing.T) {
	if _, ok := cost.Rate(units(5), 0); ok {
		t.Error("a rate with nothing observed")
	}
	// Partial hours: 1.5 over 90 minutes is 1 an hour.
	if r, _ := cost.Rate(units(1.5), 90*time.Minute); r != units(1) {
		t.Errorf("rate = %d", r)
	}
	// Negative durations add nothing; huge ones saturate instead of wrapping.
	if p := cost.Forecast(units(10), units(1), -time.Hour, -time.Hour); p.Forecast != units(10) {
		t.Errorf("negative durations: %+v", p)
	}
	if p := cost.Forecast(cost.Micro(1<<62), cost.Micro(1<<62), hours(1), hours(1)); p.Forecast <= 0 {
		t.Errorf("overflow wrapped: %+v", p)
	}
	if g := (cost.Coverage{Observed: hours(10), Elapsed: hours(5)}).Gap(); g != 0 {
		t.Errorf("gap = %v", g)
	}
}

// Criterion 21: the three states, and the settings moving them.
func TestDataQuality(t *testing.T) {
	def := cost.DefaultQualitySettings
	month := func(pct float64) cost.Coverage {
		return cost.Coverage{Observed: hours(360 * pct / 100), Elapsed: hours(360)}
	}
	cases := []struct {
		name     string
		c        cost.Coverage
		lookback time.Duration
		s        cost.QualitySettings
		want     cost.Quality
	}{
		{"20 hours in the lookback", cost.Coverage{Observed: hours(20), Elapsed: hours(20)}, hours(20), def, cost.QualityInsufficient},
		{"nothing priced this month", month(0), hours(500), def, cost.QualityInsufficient},
		{"60% of the month", month(60), hours(500), def, cost.QualityPartial},
		{"full coverage", month(100), hours(600), def, cost.QualityComplete},
		{"exactly 95%", month(95), hours(600), def, cost.QualityComplete},
		{"just under 95%", month(94.9), hours(600), def, cost.QualityPartial},
		{"exactly 24 hours", cost.Coverage{Observed: hours(24), Elapsed: hours(24)}, hours(24), def, cost.QualityComplete},
		{"minimum lowered to 12", cost.Coverage{Observed: hours(20), Elapsed: hours(20)}, hours(20), cost.QualitySettings{CompleteCoveragePercent: 95, MinForecastHours: 12}, cost.QualityComplete},
		{"complete lowered to 50", month(60), hours(500), cost.QualitySettings{CompleteCoveragePercent: 50, MinForecastHours: 24}, cost.QualityComplete},
		{"complete raised to 100", month(99), hours(600), cost.QualitySettings{CompleteCoveragePercent: 100, MinForecastHours: 24}, cost.QualityPartial},
		{"minimum raised to 600", month(100), hours(500), cost.QualitySettings{CompleteCoveragePercent: 95, MinForecastHours: 600}, cost.QualityInsufficient},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cost.DataQuality(tc.c, tc.lookback, tc.s)
			if got != tc.want {
				t.Fatalf("got %s; want %s", got, tc.want)
			}
			if got.Forecastable() != (tc.want != cost.QualityInsufficient) {
				t.Errorf("forecastable = %v for %s", got.Forecastable(), got)
			}
		})
	}
}
