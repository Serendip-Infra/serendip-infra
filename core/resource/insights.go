package resource

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// KindInsightsSettings is the install's cost and delivery insights
// settings (spec 030, plan decision 1): a singleton at "/", served at
// /v1/insights/settings, Owner at "/" to write. A missing record means
// DefaultInsightsSettingsSpec. Azure's analogue is Cost Management's
// scope settings (currency and the allocation rules).
const KindInsightsSettings Kind = "InsightsSettings"

// Defaults, each with the reason the spec gives (spec model layer 3).
const (
	// DefaultCPUWeightPercent is the share of a node's cost allocated to
	// CPU, memory getting the rest: the even split when nothing else is
	// known. It's an allocation policy, not a claim about what either
	// cost to buy.
	DefaultCPUWeightPercent = 50
	// DefaultCompleteCoveragePercent is the share of a month's elapsed
	// hours that must be observed and priced for a budget's data to be
	// complete. 95% allows about a day and a half of missing hours in a
	// month (updates, restarts) before a budget calls its data partial.
	DefaultCompleteCoveragePercent = 95
	// DefaultMinForecastHours is the observed and priced hours the 28-day
	// lookback needs before a forecast: one full daily cycle. Fewer hours
	// over-weight whatever part of the day was seen.
	DefaultMinForecastHours = 24
	// DefaultDeployReadyMinutes is the deploy readiness deadline. It's
	// longer than Kubernetes' default progress deadline (10 minutes) and
	// than anything seen on the L480 (nginx Ready in 35 s; a cold image
	// pull on its 100 Mb/s link takes minutes). A platform default with
	// no per-Deployment value in v1.
	DefaultDeployReadyMinutes = 15
)

// Bounds.
const (
	// MaxForecastHours is the 28-day lookback: a larger minimum could
	// never be met, so no forecast would ever run.
	MaxForecastHours      = 28 * 24
	MaxDeployReadyMinutes = 24 * 60
	// MaxKWhPrice and MaxNodeWatts are sanity limits, far above any real
	// tariff or a small cluster's node.
	MaxKWhPrice    = 1000
	MaxNodeWatts   = 100_000
	MaxNodeWattsN  = 1000
	maxNodeNameLen = 253
	maxNodeUIDLen  = 128
)

// MaxAmount is the largest entered amount, in currency units. Amounts
// are kept in millionths (cost.Micro), so 1e9 units is 1e15 micro-units,
// with room to sum thousands of them in an int64.
const MaxAmount = 1e9

// currencyRE is the shape of an ISO 4217 alphabetic code. The code is
// only shown, never converted (spec layer 2), so the shape is the check:
// a list of active codes would need updating as codes change.
var currencyRE = regexp.MustCompile(`^[A-Z]{3}$`)

// nodeNameRE is a Kubernetes node name (a DNS-1123 subdomain).
var nodeNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// InsightsSettingsSpec is what an Owner at "/" sets. A zero number means
// its default; the accessors return the effective values.
type InsightsSettingsSpec struct {
	// Currency is an ISO 4217 code such as EUR or LKR; shown, never
	// converted. Empty means not set. Once any Expense or Budget exists it
	// can't change (plan decision 11a; the API enforces that, as it needs
	// the store).
	Currency string `json:"currency,omitempty"`
	// KWhPrice is the price of one kWh in Currency; 0 means not set, so
	// estimated electricity is unavailable.
	KWhPrice float64 `json:"kWhPrice,omitempty"`
	// NodeWatts is each node's average draw in watts, keyed by the
	// Kubernetes node UID (interim node identity until spec 031). It's
	// entered, and labelled estimated wherever it's used.
	NodeWatts map[string]float64 `json:"nodeWatts,omitempty"`
	// CPUWeightPercent is the CPU share of a node's cost, 1–99; memory
	// gets the rest. 0 means DefaultCPUWeightPercent. 0% and 100% are
	// refused: either would make one resource free.
	CPUWeightPercent int `json:"cpuWeightPercent,omitempty"`
	// CompleteCoveragePercent is 1–100; 0 means the default.
	CompleteCoveragePercent int `json:"completeCoveragePercent,omitempty"`
	// MinForecastHours is 1 to MaxForecastHours; 0 means the default.
	MinForecastHours int `json:"minForecastHours,omitempty"`
	// DeployReadyMinutes is 1 to MaxDeployReadyMinutes; 0 means the
	// default.
	DeployReadyMinutes int `json:"deployReadyMinutes,omitempty"`
}

// DefaultInsightsSettingsSpec is the settings before anyone sets them,
// with every default spelled out.
func DefaultInsightsSettingsSpec() InsightsSettingsSpec {
	return InsightsSettingsSpec{
		CPUWeightPercent:        DefaultCPUWeightPercent,
		CompleteCoveragePercent: DefaultCompleteCoveragePercent,
		MinForecastHours:        DefaultMinForecastHours,
		DeployReadyMinutes:      DefaultDeployReadyMinutes,
	}
}

func orDefault(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

// CPUWeight is the effective CPU weight in percent.
func (s InsightsSettingsSpec) CPUWeight() int {
	return orDefault(s.CPUWeightPercent, DefaultCPUWeightPercent)
}

// Pricing is the settings' pricing part for core/cost.
func (s InsightsSettingsSpec) Pricing() cost.Settings {
	return cost.Settings{CPUWeightPercent: s.CPUWeight(), KWhPrice: ToMicro(s.KWhPrice)}
}

// Quality is the settings' data-quality part for core/cost.
func (s InsightsSettingsSpec) Quality() cost.QualitySettings {
	return cost.QualitySettings{
		CompleteCoveragePercent: orDefault(s.CompleteCoveragePercent, DefaultCompleteCoveragePercent),
		MinForecastHours:        orDefault(s.MinForecastHours, DefaultMinForecastHours),
	}
}

// DeployReadyDeadline is the effective deploy readiness deadline.
func (s InsightsSettingsSpec) DeployReadyDeadline() time.Duration {
	return time.Duration(orDefault(s.DeployReadyMinutes, DefaultDeployReadyMinutes)) * time.Minute
}

// MilliWatts is a node's entered draw in milliwatts, 0 when none.
func (s InsightsSettingsSpec) MilliWatts(nodeUID string) int64 {
	return int64(math.Round(s.NodeWatts[nodeUID] * 1000))
}

// InsightsSettingsStatus is the server's.
type InsightsSettingsStatus struct {
	Status
}

type InsightsSettings = Resource[InsightsSettingsSpec, InsightsSettingsStatus]

// ValidateInsightsSettings checks the settings: owned by nothing (they're
// at "/"), a currency code's shape, and every number in its range. The
// currency lock needs the store, so the API checks it (T008).
func ValidateInsightsSettings(m Metadata, s InsightsSettingsSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 0 {
		errs = append(errs, FieldError{"metadata.ownerRefs", "the insights settings are at /, owned by nothing"})
	}
	if s.Currency != "" && !currencyRE.MatchString(s.Currency) {
		errs = append(errs, FieldError{"currency", "an ISO 4217 code: three capital letters, such as EUR"})
	}
	validAmountIn("kWhPrice", s.KWhPrice, MaxKWhPrice, &errs)
	if len(s.NodeWatts) > MaxNodeWattsN {
		errs = append(errs, FieldError{"nodeWatts", fmt.Sprintf("at most %d nodes", MaxNodeWattsN)})
	}
	for _, uid := range slices.Sorted(maps.Keys(s.NodeWatts)) {
		w := s.NodeWatts[uid]
		field := "nodeWatts[" + uid + "]"
		if !validNodeUID(uid) {
			errs = append(errs, FieldError{field, "keyed by a node UID"})
			continue
		}
		// Under a milliwatt would round to none at all.
		if math.IsNaN(w) || w < 0.001 || w > MaxNodeWatts {
			errs = append(errs, FieldError{field, fmt.Sprintf("0.001 to %d watts", MaxNodeWatts)})
		}
	}
	intIn("cpuWeightPercent", s.CPUWeightPercent, 1, 99, &errs)
	intIn("completeCoveragePercent", s.CompleteCoveragePercent, 1, 100, &errs)
	intIn("minForecastHours", s.MinForecastHours, 1, MaxForecastHours, &errs)
	intIn("deployReadyMinutes", s.DeployReadyMinutes, 1, MaxDeployReadyMinutes, &errs)
	return orNil(errs)
}

// intIn checks an optional number: 0 (the default) or lo–hi.
func intIn(field string, v, lo, hi int, errs *FieldErrors) {
	if v != 0 && (v < lo || v > hi) {
		*errs = append(*errs, FieldError{field, fmt.Sprintf("%d to %d (0 is the default)", lo, hi)})
	}
}

// ToMicro converts an entered amount to millionths, rounding to the
// nearest (spec layer 3). Validation keeps amounts in 0–MaxAmount, where
// a float64 holds every millionth exactly enough to round right.
func ToMicro(v float64) cost.Micro {
	return cost.Micro(math.Round(v * float64(cost.MicroPerUnit)))
}

// FromMicro is an amount for display: millionths back to a number, as
// the API renders them. Never sum the results; sum Micro.
func FromMicro(m cost.Micro) float64 {
	return float64(m) / float64(cost.MicroPerUnit)
}

// validAmountIn checks an entered amount: a number, never negative (there
// are no credits in v1), at most max.
func validAmountIn(field string, v, max float64, errs *FieldErrors) {
	if math.IsNaN(v) || v < 0 || v > max {
		*errs = append(*errs, FieldError{field, fmt.Sprintf("0 to %.0f; amounts are never negative", max)})
	}
}

// Dates outside these years are refused: pricing walks months and hours,
// so a span of millennia would be slow, and no real expense needs one.
const (
	MinExpenseYear = 1970
	MaxExpenseYear = 2100
)

// DateLayout is how expense and link dates are written: a UTC day.
const DateLayout = "2006-01-02"

// ParseDay parses a YYYY-MM-DD date as midnight UTC.
func ParseDay(s string) (time.Time, error) { return time.Parse(DateLayout, s) }

// day checks a date field and returns it; required says whether "" is a
// problem.
func day(field, s string, required bool, errs *FieldErrors) (time.Time, bool) {
	if s == "" {
		if required {
			*errs = append(*errs, FieldError{field, "required"})
		}
		return time.Time{}, false
	}
	t, err := ParseDay(s)
	if err != nil {
		*errs = append(*errs, FieldError{field, "a date as YYYY-MM-DD (a UTC day)"})
		return time.Time{}, false
	}
	if t.Year() < MinExpenseYear || t.Year() > MaxExpenseYear {
		*errs = append(*errs, FieldError{field, fmt.Sprintf("a year from %d to %d", MinExpenseYear, MaxExpenseYear)})
		return time.Time{}, false
	}
	return t, true
}

func validNodeUID(uid string) bool {
	return uid != "" && len(uid) <= maxNodeUIDLen && idRE.MatchString(uid)
}

func validNodeName(name string) bool {
	return len(name) <= maxNodeNameLen && nodeNameRE.MatchString(name)
}
