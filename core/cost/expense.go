package cost

import (
	"slices"
	"time"
)

// Micro is an amount of money in millionths of the platform's currency.
type Micro int64

// MicroPerUnit is one whole currency unit in Micro.
const MicroPerUnit Micro = 1_000_000

// Quantities is a set of resource amounts at one instant: CPU in
// millicores, memory and storage in bytes. Integrated over an interval it
// becomes millicore-seconds and byte-seconds (plan decision 2).
type Quantities struct {
	CPUMilli     int64 `json:"cpuMilli"`
	MemoryBytes  int64 `json:"memoryBytes"`
	StorageBytes int64 `json:"storageBytes"`
}

// Add returns q + o.
func (q Quantities) Add(o Quantities) Quantities {
	return Quantities{q.CPUMilli + o.CPUMilli, q.MemoryBytes + o.MemoryBytes, q.StorageBytes + o.StorageBytes}
}

// Sub returns q - o.
func (q Quantities) Sub(o Quantities) Quantities {
	return Quantities{q.CPUMilli - o.CPUMilli, q.MemoryBytes - o.MemoryBytes, q.StorageBytes - o.StorageBytes}
}

// ExpenseKind is how an expense spreads over time. It decides the class;
// the class is never chosen separately (spec layer 2).
type ExpenseKind string

const (
	// KindAsset is equipment amortized straight-line over its lifetime.
	KindAsset ExpenseKind = "asset"
	// KindOneOff is counted once, in full, over the hours of its month.
	KindOneOff ExpenseKind = "oneOff"
	// KindRecurring is the same amount each month.
	KindRecurring ExpenseKind = "recurring"
	// KindBill is an actual bill spread evenly over its own period.
	KindBill ExpenseKind = "bill"
)

// Class is CAPEX or OPEX.
type Class string

const (
	ClassCAPEX Class = "CAPEX"
	ClassOPEX  Class = "OPEX"
)

// Class returns the kind's class: an asset is CAPEX, the rest OPEX. An
// unknown kind returns "".
func (k ExpenseKind) Class() Class {
	switch k {
	case KindAsset:
		return ClassCAPEX
	case KindOneOff, KindRecurring, KindBill:
		return ClassOPEX
	}
	return ""
}

// Valid reports whether k is one of the four kinds.
func (k ExpenseKind) Valid() bool { return k.Class() != "" }

// Category is what an expense is for.
type Category string

const (
	CategoryComputeHardware  Category = "computeHardware"
	CategoryNetworkEquipment Category = "networkEquipment"
	CategoryPowerEquipment   Category = "powerEquipment"
	CategoryInternet         Category = "internet"
	CategoryElectricity      Category = "electricity"
	CategoryMaintenance      Category = "maintenance"
	CategoryOther            Category = "other"
)

// Categories lists every category, in display order.
var Categories = []Category{
	CategoryComputeHardware, CategoryNetworkEquipment, CategoryPowerEquipment,
	CategoryInternet, CategoryElectricity, CategoryMaintenance, CategoryOther,
}

// Valid reports whether c is a known category.
func (c Category) Valid() bool { return slices.Contains(Categories, c) }

// Equipment reports whether c is one of the three equipment categories,
// the only ones that can be assets.
func (c Category) Equipment() bool {
	return c == CategoryComputeHardware || c == CategoryNetworkEquipment || c == CategoryPowerEquipment
}

// NodeLink ties an expense to one node for a period (plan decision 11a).
// Cost attaches only to a node with NodeUID; NodeName is a snapshot taken
// when the link was made. From is a UTC day; Until, when set, is the UTC
// day the link stops applying (exclusive), so relinking on 15 March is
// {A, From: 1 Mar, Until: 15 Mar} and {B, From: 15 Mar}.
type NodeLink struct {
	NodeName string    `json:"nodeName"`
	NodeUID  string    `json:"nodeUID"`
	From     time.Time `json:"from"`
	Until    time.Time `json:"until,omitzero"`
}

// Covers reports whether the link applies at t.
func (l NodeLink) Covers(t time.Time) bool {
	return !t.Before(l.From) && (l.Until.IsZero() || t.Before(l.Until))
}

// LinkAt returns the link covering hour, if any. Links are expected not to
// overlap (resource validation refuses that); the first match wins.
func LinkAt(links []NodeLink, hour time.Time) (NodeLink, bool) {
	for _, l := range links {
		if l.Covers(hour) {
			return l, true
		}
	}
	return NodeLink{}, false
}

// Expense is the pricing view of one entered expense. Which fields apply
// depends on Kind; all dates are UTC days (midnight UTC):
//
//   - asset: Amount is the purchase price, From the purchase date,
//     LifetimeMonths the lifetime, Salvage optional, Until the optional
//     disposal date (nothing amortizes from that day on);
//   - one-off: Amount on the day From;
//   - recurring: Amount a month, from From through Until (the last day,
//     inclusive) or open-ended when Until is zero;
//   - bill: Amount for the period From through Until (the last day,
//     inclusive).
type Expense struct {
	Kind           ExpenseKind
	Category       Category
	Amount         Micro
	Salvage        Micro
	LifetimeMonths int
	From           time.Time
	Until          time.Time
	Links          []NodeLink
}

// Hour truncates t to the start of its UTC hour.
func Hour(t time.Time) time.Time { return t.UTC().Truncate(time.Hour) }

// Day truncates t to the start of its UTC day.
func Day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// MonthStart returns the start of t's UTC month.
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// HoursInMonth returns the number of hours in t's UTC month.
func HoursInMonth(t time.Time) int64 {
	m := MonthStart(t)
	return int64(m.AddDate(0, 1, 0).Sub(m) / time.Hour)
}

// spreadHour returns hour i's part (0-based) of total spread evenly over n
// hours. The parts are floor((i+1)·total/n) − floor(i·total/n), so they
// add up to total exactly and differ by at most one millionth. It returns
// 0 for i outside [0, n).
func spreadHour(total Micro, n, i int64) Micro {
	if n <= 0 || i < 0 || i >= n {
		return 0
	}
	return floorDiv(int64(total)*(i+1), n) - floorDiv(int64(total)*i, n)
}

func floorDiv(a, b int64) Micro {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return Micro(q)
}

// hoursBetween returns the whole hours from a to b.
func hoursBetween(a, b time.Time) int64 { return int64(b.Sub(a) / time.Hour) }

// monthsBetween returns the whole UTC months from a's month to b's month.
func monthsBetween(a, b time.Time) int {
	a, b = a.UTC(), b.UTC()
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}

// AmortState says where an asset stands in a month.
type AmortState string

const (
	// AmortNotYet is before the purchase month.
	AmortNotYet AmortState = "notYetPurchased"
	// AmortActive is within the lifetime.
	AmortActive AmortState = "amortizing"
	// AmortFullyDepreciated is after the lifetime.
	AmortFullyDepreciated AmortState = "fullyDepreciated"
	// AmortDisposed is from the disposal date on.
	AmortDisposed AmortState = "disposed"
)

// Amortization is an asset's amortization in one UTC month.
type Amortization struct {
	State AmortState
	// Amount is what the month adds: the monthly amount, or the part of
	// it before the disposal date in the disposal month.
	Amount Micro
}

// MonthlyAmortization returns (price − salvage) ÷ lifetime, or 0 for an
// asset with no lifetime or nothing to amortize. Any remainder in
// millionths is added to the last month of the lifetime by Amortize, so
// the months add up to price − salvage exactly.
func MonthlyAmortization(e Expense) Micro {
	if e.Kind != KindAsset || e.LifetimeMonths <= 0 || e.Amount <= e.Salvage {
		return 0
	}
	return (e.Amount - e.Salvage) / Micro(e.LifetimeMonths)
}

// assetMonthAmount is lifetime month k's (0-based) full amount, with the
// division's remainder in the last month.
func assetMonthAmount(e Expense, k int) Micro {
	m := MonthlyAmortization(e)
	if e.Amount <= e.Salvage {
		return 0
	}
	if k == e.LifetimeMonths-1 {
		return (e.Amount - e.Salvage) - m*Micro(e.LifetimeMonths-1)
	}
	return m
}

// Amortize returns an asset's amortization in the UTC month containing
// month: straight-line from the purchase month for LifetimeMonths months,
// stopping at the disposal date (spec layer 2, criterion 1). The purchase
// price itself is never an amount in any month.
func Amortize(e Expense, month time.Time) Amortization {
	if e.Kind != KindAsset {
		return Amortization{}
	}
	ms := MonthStart(month)
	k := monthsBetween(e.From, ms)
	switch {
	case k < 0:
		return Amortization{State: AmortNotYet}
	case !e.Until.IsZero() && !Day(e.Until).After(ms):
		return Amortization{State: AmortDisposed}
	case k >= e.LifetimeMonths:
		return Amortization{State: AmortFullyDepreciated}
	}
	full := assetMonthAmount(e, k)
	if e.Until.IsZero() || !Day(e.Until).Before(ms.AddDate(0, 1, 0)) {
		return Amortization{State: AmortActive, Amount: full}
	}
	// Disposed within this month: the hours before the disposal day.
	n := HoursInMonth(ms)
	var amt Micro
	for i := range hoursBetween(ms, Day(e.Until)) {
		amt += spreadHour(full, n, i)
	}
	return Amortization{State: AmortActive, Amount: amt}
}

// NotAmortized returns what a disposed asset leaves unamortized: price −
// salvage minus everything amortized before the disposal date. It's shown,
// never added, in v1. It is 0 for an asset with no disposal date or one
// disposed after its lifetime.
func NotAmortized(e Expense) Micro {
	if e.Kind != KindAsset || e.Until.IsZero() || e.Until.Before(e.From) || e.LifetimeMonths <= 0 || e.Amount <= e.Salvage {
		return 0
	}
	total := e.Amount - e.Salvage
	for m := MonthStart(e.From); m.Before(Day(e.Until)); m = m.AddDate(0, 1, 0) {
		total -= Amortize(e, m).Amount
	}
	return max(total, 0)
}

// Spread returns what an OPEX expense (one-off, recurring or bill) adds in
// the UTC hour containing hour, or 0 outside its time:
//
//   - one-off: its amount over the hours of the UTC month its day falls
//     in, never amortized;
//   - recurring: each month's amount over that month's hours, for the
//     hours from From to the end of Until's day;
//   - bill: its amount over the hours of its own period, From through the
//     end of Until's day.
func Spread(e Expense, hour time.Time) Micro {
	h := Hour(hour)
	switch e.Kind {
	case KindOneOff:
		ms := MonthStart(e.From)
		return spreadHour(e.Amount, HoursInMonth(ms), hoursBetween(ms, h))
	case KindRecurring:
		if h.Before(Day(e.From)) || (!e.Until.IsZero() && !h.Before(Day(e.Until).AddDate(0, 0, 1))) {
			return 0
		}
		ms := MonthStart(h)
		return spreadHour(e.Amount, HoursInMonth(ms), hoursBetween(ms, h))
	case KindBill:
		start, end := Day(e.From), Day(e.Until).AddDate(0, 0, 1)
		return spreadHour(e.Amount, hoursBetween(start, end), hoursBetween(start, h))
	}
	return 0
}

// HourAmount returns what any expense adds in the UTC hour containing
// hour: an asset's amortization for that hour (its month's amount over
// the month's hours, nothing from the disposal day on), or Spread for the
// rest. Summing it over a month's hours gives the month's amount exactly.
func HourAmount(e Expense, hour time.Time) Micro {
	if e.Kind != KindAsset {
		return Spread(e, hour)
	}
	h := Hour(hour)
	if !e.Until.IsZero() && !h.Before(Day(e.Until)) {
		return 0
	}
	ms := MonthStart(h)
	k := monthsBetween(e.From, ms)
	if k < 0 || k >= e.LifetimeMonths {
		return 0
	}
	return spreadHour(assetMonthAmount(e, k), HoursInMonth(ms), hoursBetween(ms, h))
}
