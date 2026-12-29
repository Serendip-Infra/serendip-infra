package analysis

import (
	"context"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// MonthEnd is a month so far's data quality and what it comes to by its
// end (spec 030 items 6 and 7). A budget and the cost page both use it, so
// they never show two forecasts for the same scope.
type MonthEnd struct {
	Quality cost.Quality
	// Forecast is nil when the quality is insufficient, or there's no
	// rate.
	Forecast *cost.ForecastParts
}

// ForecastMonth works out month's end from month, q's answer from the
// month's start up to q.To, the end of its last closed hour, and from the
// 28 days before that.
//
//   - The forecast's observed part leaves out the unobserved-hours line
//     at "/" (the gaps' known expense cost): its estimated gaps replace
//     that line, never add to it. The lookback's rate leaves it out too,
//     as it's a rate per observed and priced hour.
func ForecastMonth(ctx context.Context, src Source, q Query, month Result, qs cost.QualitySettings) (MonthEnd, error) {
	end := cost.MonthStart(q.From).AddDate(0, 1, 0)
	q.From, q.GroupBy, q.PartDays = q.To.AddDate(0, 0, -cost.LookbackDays), ByProject, false
	lookback, err := Analyze(ctx, src, q)
	if err != nil {
		return MonthEnd{}, fmt.Errorf("the lookback: %w", err)
	}
	observed := func(r Result) cost.Micro { return max(r.Money.Amount-r.Unobserved, 0) }
	cov := cost.Coverage{Observed: month.Coverage.Priced, Elapsed: month.Coverage.Elapsed}
	out := MonthEnd{Quality: cost.DataQuality(cov, lookback.Coverage.Priced, qs)}
	if out.Quality.Forecastable() {
		if rate, ok := cost.Rate(observed(lookback), lookback.Coverage.Priced); ok {
			p := cost.Forecast(observed(month), rate, cov.Gap(), end.Sub(q.To))
			out.Forecast = &p
		}
	}
	return out, nil
}
