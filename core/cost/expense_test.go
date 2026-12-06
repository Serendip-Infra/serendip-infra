package cost_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func units(f float64) cost.Micro { return cost.Micro(f*1e6 + 0.5) }

// sumHours sums HourAmount over [from, to).
func sumHours(e cost.Expense, from, to time.Time) cost.Micro {
	var s cost.Micro
	for h := from; h.Before(to); h = h.Add(time.Hour) {
		s += cost.HourAmount(e, h)
	}
	return s
}

func monthSum(e cost.Expense, y int, m time.Month) cost.Micro {
	return sumHours(e, day(y, m, 1), day(y, m, 1).AddDate(0, 1, 0))
}

func TestKindDecidesClass(t *testing.T) {
	for _, tc := range []struct {
		k    cost.ExpenseKind
		want cost.Class
	}{
		{cost.KindAsset, cost.ClassCAPEX},
		{cost.KindOneOff, cost.ClassOPEX},
		{cost.KindRecurring, cost.ClassOPEX},
		{cost.KindBill, cost.ClassOPEX},
		{"lease", ""},
	} {
		if got := tc.k.Class(); got != tc.want {
			t.Errorf("%q.Class() = %q, want %q", tc.k, got, tc.want)
		}
	}
	for _, c := range cost.Categories {
		want := c == cost.CategoryComputeHardware || c == cost.CategoryNetworkEquipment || c == cost.CategoryPowerEquipment
		if c.Equipment() != want {
			t.Errorf("%q.Equipment() = %v", c, !want)
		}
	}
}

// Criterion 1.
func TestAmortize(t *testing.T) {
	laptop := cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: units(600), LifetimeMonths: 24, From: day(2026, 3, 17)}
	salvaged := laptop
	salvaged.Salvage = units(120)
	disposed := laptop
	disposed.Until = day(2026, 5, 16) // 15 days of May amortize

	for _, tc := range []struct {
		name  string
		e     cost.Expense
		month time.Time
		state cost.AmortState
		amt   cost.Micro
	}{
		{"before purchase", laptop, day(2026, 2, 1), cost.AmortNotYet, 0},
		{"purchase month counts in full", laptop, day(2026, 3, 1), cost.AmortActive, units(25)},
		{"last month", laptop, day(2028, 2, 1), cost.AmortActive, units(25)},
		{"after lifetime", laptop, day(2028, 3, 1), cost.AmortFullyDepreciated, 0},
		{"with salvage", salvaged, day(2026, 6, 1), cost.AmortActive, units(20)},
		{"disposal month, part", disposed, day(2026, 5, 1), cost.AmortActive, units(25) * 15 * 24 / (31 * 24)},
		{"after disposal", disposed, day(2026, 6, 1), cost.AmortDisposed, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cost.Amortize(tc.e, tc.month)
			if got.State != tc.state || got.Amount != tc.amt {
				t.Fatalf("Amortize = %+v, want {%s %d}", got, tc.state, tc.amt)
			}
			if s := monthSum(tc.e, tc.month.Year(), tc.month.Month()); s != tc.amt {
				t.Fatalf("hours sum to %d, want %d", s, tc.amt)
			}
		})
	}

	// Over the whole lifetime, only amortization adds up: never the price
	// as well.
	if s := sumHours(laptop, day(2026, 1, 1), day(2029, 1, 1)); s != units(600) {
		t.Errorf("lifetime total %d, want 600", s)
	}
	if s := sumHours(salvaged, day(2026, 1, 1), day(2029, 1, 1)); s != units(480) {
		t.Errorf("salvaged lifetime total %d, want 480", s)
	}
	// Disposal: amortized + not amortized = price.
	amortized := sumHours(disposed, day(2026, 1, 1), day(2029, 1, 1))
	if rest := cost.NotAmortized(disposed); amortized+rest != units(600) || rest <= 0 {
		t.Errorf("amortized %d + not amortized %d != 600", amortized, rest)
	}
	if cost.NotAmortized(laptop) != 0 {
		t.Error("NotAmortized without disposal should be 0")
	}
}

func TestAmortizeRemainderInLastMonth(t *testing.T) {
	e := cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: units(100), LifetimeMonths: 3, From: day(2026, 1, 1)}
	var total cost.Micro
	for m := 1; m <= 3; m++ {
		total += cost.Amortize(e, day(2026, time.Month(m), 1)).Amount
	}
	if total != units(100) {
		t.Errorf("months sum to %d, want exactly 100", total)
	}
	if got := cost.Amortize(e, day(2026, 3, 1)).Amount; got != 33_333_334 {
		t.Errorf("last month %d, want 33333334", got)
	}
}

// Criterion 2.
func TestOneOffAndBills(t *testing.T) {
	repair := cost.Expense{Kind: cost.KindOneOff, Category: cost.CategoryMaintenance,
		Amount: units(90), From: day(2026, 3, 20)}
	if got := monthSum(repair, 2026, 3); got != units(90) {
		t.Errorf("March %d, want 90", got)
	}
	for _, m := range []time.Month{2, 4} {
		if got := monthSum(repair, 2026, m); got != 0 {
			t.Errorf("month %d got %d, want 0", m, got)
		}
	}
	// Spread over March's hours, including before its own day.
	if cost.HourAmount(repair, day(2026, 3, 1)) == 0 {
		t.Error("one-off should spread over its month's hours")
	}

	march := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: units(41.20), From: day(2026, 3, 1), Until: day(2026, 3, 31)}
	april := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: units(37.85), From: day(2026, 4, 1), Until: day(2026, 4, 30)}
	for _, tc := range []struct {
		e    cost.Expense
		m    time.Month
		want cost.Micro
	}{
		{march, 3, units(41.20)}, {march, 4, 0}, {march, 2, 0},
		{april, 4, units(37.85)}, {april, 3, 0}, {april, 5, 0},
	} {
		if got := monthSum(tc.e, 2026, tc.m); got != tc.want {
			t.Errorf("bill %d in month %d = %d, want %d", tc.e.Amount, tc.m, got, tc.want)
		}
	}
	// A bill across a month edge spreads evenly over its own hours.
	cross := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryInternet,
		Amount: units(30), From: day(2026, 3, 16), Until: day(2026, 4, 14)} // 30 days
	if got := monthSum(cross, 2026, 3); got != units(16) {
		t.Errorf("cross-month bill March %d, want 16", got)
	}
	if got := monthSum(cross, 2026, 4); got != units(14) {
		t.Errorf("cross-month bill April %d, want 14", got)
	}
}

// Criterion 4.
func TestRecurring(t *testing.T) {
	internet := cost.Expense{Kind: cost.KindRecurring, Category: cost.CategoryInternet,
		Amount: units(30), From: day(2026, 1, 1)}
	for _, tc := range []struct {
		m     time.Month
		hours int64
	}{{2, 28 * 24}, {4, 30 * 24}, {3, 31 * 24}} {
		if got := cost.HoursInMonth(day(2026, tc.m, 1)); got != tc.hours {
			t.Fatalf("HoursInMonth(%d) = %d", tc.m, got)
		}
		if got := monthSum(internet, 2026, tc.m); got != units(30) {
			t.Errorf("month %d sums to %d, want 30 exactly", tc.m, got)
		}
		h := cost.HourAmount(internet, day(2026, tc.m, 10))
		want := units(30) / cost.Micro(tc.hours)
		if h != want && h != want+1 {
			t.Errorf("month %d hour %d, want 30/%d ≈ %d", tc.m, h, tc.hours, want)
		}
	}
	// From and Until bound it; Until is the last day, inclusive.
	bounded := internet
	bounded.From, bounded.Until = day(2026, 3, 16), day(2026, 4, 15)
	if got := monthSum(bounded, 2026, 2); got != 0 {
		t.Errorf("before From: %d", got)
	}
	if got := monthSum(bounded, 2026, 3); got != units(30)*16/31 && got != units(30)*16/31+1 {
		t.Errorf("half March %d", got)
	}
	if got := monthSum(bounded, 2026, 4); got != units(15) {
		t.Errorf("1–15 April %d, want 15", got)
	}
	if got := monthSum(bounded, 2026, 5); got != 0 {
		t.Errorf("after Until: %d", got)
	}
}

// Criterion 35, the pricing half: a relink on 15 March prices 1–14 March to
// A and 15 March onward to B.
func TestLinkAt(t *testing.T) {
	links := []cost.NodeLink{
		{NodeName: "a", NodeUID: "uid-a", From: day(2026, 3, 1), Until: day(2026, 3, 15)},
		{NodeName: "b", NodeUID: "uid-b", From: day(2026, 3, 15)},
	}
	for _, tc := range []struct {
		at   time.Time
		uid  string
		live bool
	}{
		{day(2026, 2, 28).Add(23 * time.Hour), "", false},
		{day(2026, 3, 1), "uid-a", true},
		{day(2026, 3, 14).Add(23 * time.Hour), "uid-a", true},
		{day(2026, 3, 15), "uid-b", true},
		{day(2027, 1, 1), "uid-b", true},
	} {
		l, ok := cost.LinkAt(links, tc.at)
		if ok != tc.live || l.NodeUID != tc.uid {
			t.Errorf("LinkAt(%s) = %q %v, want %q %v", tc.at, l.NodeUID, ok, tc.uid, tc.live)
		}
	}
	if _, ok := cost.LinkAt(nil, day(2026, 3, 1)); ok {
		t.Error("no links should link nothing")
	}
}

func TestQuantities(t *testing.T) {
	a := cost.Quantities{CPUMilli: 2000, MemoryBytes: 1 << 30, StorageBytes: 5}
	b := cost.Quantities{CPUMilli: 500, MemoryBytes: 1 << 29, StorageBytes: 2}
	if got := a.Add(b).Sub(b); got != a {
		t.Errorf("Add/Sub round trip %+v", got)
	}
}
