package cost

import "time"

// Durations are used for hours throughout, because an hour can be partly
// observed (coverage is covered seconds ÷ 3600, spec item 2), so "hours
// observed" is a sum of fractions, not a count.

// LookbackDays is the forecast rate's lookback, Azure's 28 days (spec item 6).
const LookbackDays = 28

// Rate is the average cost per observed and priced hour over the lookback:
// cost ÷ hours, rounded down to a millionth. ok is false when nothing in
// the lookback was observed and priced, so there's no rate.
func Rate(lookbackCost Micro, observed time.Duration) (rate Micro, ok bool) {
	if observed <= 0 {
		return 0, false
	}
	if lookbackCost <= 0 {
		return 0, true
	}
	return Micro(mulDiv(int64(lookbackCost), int64(time.Hour), int64(observed))), true
}

// ForecastParts is a month-end forecast, each part shown and labelled
// separately (spec item 6). Forecast = Observed + EstimatedGaps + Projected;
// FutureOnly = Observed + Projected, the gaps left out, for comparison.
type ForecastParts struct {
	// Observed is this month's actual over hours observed and priced
	// (measured units, priced).
	Observed Micro
	// EstimatedGaps is the rate × this month's elapsed hours that weren't
	// observed or priced (estimated).
	EstimatedGaps Micro
	// Projected is the rate × the month's remaining hours (estimated).
	Projected  Micro
	Forecast   Micro
	FutureOnly Micro
}

// Labels are the parts' labels, in the answer's vocabulary.
func (ForecastParts) Labels() map[string]Label {
	return map[string]Label{
		"observed":      LabelMeasured,
		"estimatedGaps": LabelEstimated,
		"projected":     LabelEstimated,
		"forecast":      LabelEstimated,
		"futureOnly":    LabelEstimated,
	}
}

// Forecast is the straight-line month-end estimate: observed + rate × the
// elapsed gaps + rate × the remaining time. Negative durations count as 0.
func Forecast(observed, rate Micro, gap, remaining time.Duration) ForecastParts {
	p := ForecastParts{
		Observed:      observed,
		EstimatedGaps: atRate(rate, gap),
		Projected:     atRate(rate, remaining),
	}
	p.FutureOnly = sat(p.Observed, p.Projected)
	p.Forecast = sat(p.FutureOnly, p.EstimatedGaps)
	return p
}

func atRate(rate Micro, d time.Duration) Micro {
	return Micro(mulDiv(int64(rate), int64(d), int64(time.Hour)))
}

// sat adds without wrapping past the largest amount.
func sat(a, b Micro) Micro {
	if b > 0 && a > maxMicro-b {
		return maxMicro
	}
	return a + b
}

const maxMicro = Micro(1<<63 - 1)

// Quality is a budget's data-quality state (spec item 7).
type Quality string

const (
	// QualityComplete: at least the complete-coverage setting of the
	// month's elapsed hours were observed and priced.
	QualityComplete Quality = "complete"
	// QualityPartial: below that. The actual is a lower bound ("at
	// least") and the forecast runs, labelled partial, with its gaps shown.
	QualityPartial Quality = "partial"
	// QualityInsufficient: fewer observed and priced hours in the lookback
	// than the forecast minimum, or nothing priced this month. No
	// forecast, and forecast thresholds don't fire.
	QualityInsufficient Quality = "insufficient"
)

// QualitySettings are the data-quality parts of the insights settings.
type QualitySettings struct {
	// CompleteCoveragePercent is the share of the month's elapsed hours
	// that must be observed and priced for complete data. Default 95.
	CompleteCoveragePercent int
	// MinForecastHours is the observed and priced hours the lookback needs
	// before a forecast. Default 24, one daily cycle.
	MinForecastHours int
}

// DefaultQualitySettings are the defaults and the reasons the spec gives:
// 95% allows about a day and a half missing in a month; 24 hours is one
// full daily cycle.
var DefaultQualitySettings = QualitySettings{CompleteCoveragePercent: 95, MinForecastHours: 24}

// Coverage is the month so far: the hours observed and priced against the
// hours elapsed.
type Coverage struct {
	Observed time.Duration
	Elapsed  time.Duration
}

// Gap is the elapsed time that wasn't observed or priced.
func (c Coverage) Gap() time.Duration {
	return max(c.Elapsed-c.Observed, 0)
}

// DataQuality gives the state for a month's coverage, the observed and
// priced hours in the 28-day lookback, and the settings.
func DataQuality(c Coverage, lookback time.Duration, s QualitySettings) Quality {
	if c.Observed <= 0 || lookback < time.Duration(s.MinForecastHours)*time.Hour {
		return QualityInsufficient
	}
	if c.Elapsed <= 0 || c.Observed*100 >= c.Elapsed*time.Duration(s.CompleteCoveragePercent) {
		return QualityComplete
	}
	return QualityPartial
}

// Forecastable reports whether a forecast runs (and forecast thresholds
// can fire) in this state.
func (q Quality) Forecastable() bool { return q == QualityComplete || q == QualityPartial }
