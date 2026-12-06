package resource

import (
	"fmt"
	"math"
	"strconv"
	"time"
)

// KindBudget is a monthly cost budget (spec 030 item 7): owned by a
// Project (its Deployments' cost) or by nothing at "/" (the total
// platform operating cost), served at /v1/budgets. Azure's analogue is a
// Cost Management budget, with notification channels as its action
// groups. A budget only notifies: it never stops or scales anything.
const KindBudget Kind = "Budget"

// Budget limits, as Azure allows: one to five thresholds of 0.01–1000%.
const (
	MinBudgetThresholds = 1
	MaxBudgetThresholds = 5
	MinBudgetPercent    = 0.01
	MaxBudgetPercent    = 1000
)

// Threshold types.
const (
	// ThresholdActual fires on the observed actual, a lower bound, so the
	// crossing is real.
	ThresholdActual = "actual"
	// ThresholdForecast fires on the month-end forecast, and never while
	// the data quality is insufficient.
	ThresholdForecast = "forecast"
)

// BudgetThreshold is one notification point.
type BudgetThreshold struct {
	// Percent of the budget's amount, 0.01–1000.
	Percent float64 `json:"percent"`
	// Type is actual or forecast.
	Type string `json:"type"`
}

// BudgetSpec is what a Contributor on the owner (or an Owner at "/")
// sets.
type BudgetSpec struct {
	// Amount is a month's budget in the settings' currency, more than 0.
	Amount     float64           `json:"amount"`
	Thresholds []BudgetThreshold `json:"thresholds"`
	// ChannelIDs are the NotificationChannels it notifies (spec 024).
	ChannelIDs []string `json:"channelIds,omitempty"`
}

// BudgetForecast is the month-end forecast's parts (spec item 6), in the
// settings' currency.
type BudgetForecast struct {
	Observed       float64 `json:"observed"`
	EstimatedGaps  float64 `json:"estimatedGaps"`
	Projected      float64 `json:"projected"`
	Total          float64 `json:"total"`
	ProjectionOnly float64 `json:"projectionOnly"`
}

// DeliveryEventBudgetThreshold is a budget delivery's event: a threshold
// was crossed. Its delivery's Ref is BudgetNotified.Ref, naming which.
const DeliveryEventBudgetThreshold = "thresholdCrossed"

// MaxBudgetDeliveries bounds a budget's status.deliveries: the oldest
// settled ones go first. Five thresholds a month to 20 channels is 100.
const MaxBudgetDeliveries = 100

// BudgetNotified is one threshold already notified in one month, so each
// threshold notifies once a month.
type BudgetNotified struct {
	Month     string          `json:"month"` // YYYY-MM, UTC
	Threshold BudgetThreshold `json:"threshold"`
	At        time.Time       `json:"at"`
	// Value is what crossed it: the actual, or the forecast, then.
	Value float64 `json:"value"`
}

// Ref names the crossing in its deliveries (AlertDelivery.Ref), such as
// "2026-12/actual/80".
func (n BudgetNotified) Ref() string {
	return n.Month + "/" + n.Threshold.Type + "/" + strconv.FormatFloat(n.Threshold.Percent, 'f', -1, 64)
}

// BudgetStatus is written by the budget evaluator (plan decision 21) after
// each hour closes, and only when it changes. Its amounts are for display,
// rendered from micro-units (core/cost); never sum them.
type BudgetStatus struct {
	Status
	// Month is the UTC month the figures are for, YYYY-MM.
	Month string `json:"month,omitempty"`
	// Spend is the month's observed actual: "at least" when Quality is
	// partial.
	Spend    float64         `json:"spend"`
	Forecast *BudgetForecast `json:"forecast,omitempty"`
	// Quality is complete, partial or insufficient (cost.Quality).
	Quality    string           `json:"quality,omitempty"`
	Notified   []BudgetNotified `json:"notified,omitempty"`
	Deliveries []AlertDelivery  `json:"deliveries,omitempty"`
}

type Budget = Resource[BudgetSpec, BudgetStatus]

// ValidateBudget checks a budget: no owner or one Project; an amount
// above 0; one to five distinct thresholds of 0.01–1000%, each actual or
// forecast; and the channels it names.
func ValidateBudget(m Metadata, s BudgetSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) > 1 || (len(m.OwnerRefs) == 1 && m.OwnerRefs[0].Kind != KindProject) {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a budget belongs to the platform (no owner) or to one Project"})
	}
	// At least one millionth, the smallest amount kept, so a budget is
	// never 0 once rounded.
	if math.IsNaN(s.Amount) || ToMicro(s.Amount) < 1 || s.Amount > MaxAmount {
		errs = append(errs, FieldError{"amount", fmt.Sprintf("0.000001 to %.0f", float64(MaxAmount))})
	}
	if n := len(s.Thresholds); n < MinBudgetThresholds || n > MaxBudgetThresholds {
		errs = append(errs, FieldError{"thresholds", fmt.Sprintf("%d to %d thresholds", MinBudgetThresholds, MaxBudgetThresholds)})
	}
	seen := map[BudgetThreshold]bool{}
	for i, t := range s.Thresholds {
		f := fmt.Sprintf("thresholds[%d]", i)
		if math.IsNaN(t.Percent) || t.Percent < MinBudgetPercent || t.Percent > MaxBudgetPercent {
			errs = append(errs, FieldError{f + ".percent", fmt.Sprintf("%g to %d", MinBudgetPercent, MaxBudgetPercent)})
		}
		if t.Type != ThresholdActual && t.Type != ThresholdForecast {
			errs = append(errs, FieldError{f + ".type", "actual or forecast"})
		}
		if seen[t] {
			errs = append(errs, FieldError{f, "the same threshold is named twice"})
		}
		seen[t] = true
	}
	if len(s.ChannelIDs) > MaxRuleChannels {
		errs = append(errs, FieldError{"channelIds", fmt.Sprintf("at most %d", MaxRuleChannels)})
	}
	ids := map[string]bool{}
	for i, id := range s.ChannelIDs {
		f := fmt.Sprintf("channelIds[%d]", i)
		switch {
		case !validRefID(id):
			errs = append(errs, FieldError{f, "a NotificationChannel's ID"})
		case ids[id]:
			errs = append(errs, FieldError{f, id + " is named twice"})
		}
		ids[id] = true
	}
	return orNil(errs)
}

// BudgetRelationships declares that a budget depends on each channel it
// names, so deleting a channel still in use is refused.
func BudgetRelationships(s BudgetSpec) []Relationship {
	out := make([]Relationship, 0, len(s.ChannelIDs))
	for _, id := range s.ChannelIDs {
		out = append(out, Relationship{Type: EdgeDependsOn, TargetKind: KindNotificationChannel, TargetID: id})
	}
	return out
}
