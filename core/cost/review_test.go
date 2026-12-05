package cost_test

import (
	"math"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// The M1 review's findings (spec 030 T005), each pinned.

func monthTotal(e cost.Expense, y int, m time.Month) cost.Micro {
	var sum cost.Micro
	for h := day(y, m, 1); h.Before(day(y, m, 1).AddDate(0, 1, 0)); h = h.Add(time.Hour) {
		sum += cost.Spread(e, h)
	}
	return sum
}

// Electricity linked to a node pricing doesn't know goes to Unassigned.
func TestLinkedElectricityNeverDisappears(t *testing.T) {
	bill := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: units(30), From: day(2026, 3, 1), Until: day(2026, 3, 31)}
	known := node("a", 15, day(2020, 1, 1), day(2030, 1, 1))
	s := cost.Settings{CPUWeightPercent: 50, KWhPrice: units(0.20)}
	for _, uid := range []string{"gone", ""} {
		_, unassigned := elecMonth([]cost.NodeInfo{known}, s, []cost.Expense{linked(bill, uid, day(2026, 1, 1))}, 2026, time.March)
		if unassigned != units(30) {
			t.Errorf("linked to %q: unassigned %d; want %d", uid, unassigned, units(30))
		}
	}
}

// An expense whose links don't cover the hour is unlinked there, and shared.
func TestElectricityLinkGapIsShared(t *testing.T) {
	bill := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: units(31), From: day(2026, 3, 1), Until: day(2026, 3, 31)}
	bill.Links = []cost.NodeLink{{NodeName: "a", NodeUID: "a", From: day(2026, 3, 16)}}
	nodes := []cost.NodeInfo{node("a", 10, day(2020, 1, 1), day(2030, 1, 1)), node("b", 10, day(2020, 1, 1), day(2030, 1, 1))}
	r := cost.Electricity(day(2026, 3, 2), nodes, cost.Settings{CPUWeightPercent: 50}, []cost.Expense{bill})
	if r.Nodes["a"].Source != cost.ElecSharedBill || r.Nodes["b"].Source != cost.ElecSharedBill {
		t.Errorf("before the link: %+v", r.Nodes)
	}
	r = cost.Electricity(day(2026, 3, 20), nodes, cost.Settings{CPUWeightPercent: 50}, []cost.Expense{bill})
	if r.Nodes["a"].Source != cost.ElecOwnBill {
		t.Errorf("after the link: %+v", r.Nodes["a"])
	}
}

// A node is priced only while its hardware is in effect.
func TestPricedOnlyWhileHardwareInEffect(t *testing.T) {
	laptop := cost.Expense{Kind: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: units(600), LifetimeMonths: 2, From: day(2026, 3, 17), Until: day(2026, 7, 10)}
	laptop = linked(laptop, "a", day(2026, 1, 1))
	for _, tc := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"before the purchase month", day(2026, 2, 10), false},
		{"amortizing", day(2026, 3, 20), true},
		{"fully depreciated, still owned", day(2026, 6, 1), true},
		{"disposal day", day(2026, 7, 10), false},
		{"after disposal", day(2026, 8, 1), false},
	} {
		if got := cost.NodeCost("a", tc.at, []cost.Expense{laptop}, cost.NodeElectricity{}).Priced; got != tc.want {
			t.Errorf("%s: priced %v; want %v", tc.name, got, tc.want)
		}
	}
}

// Spreads stay exact for negative and very large amounts.
func TestSpreadSignAndSize(t *testing.T) {
	for _, amt := range []cost.Micro{-units(30), cost.Micro(math.MaxInt64 / 2)} {
		e := cost.Expense{Kind: cost.KindRecurring, Category: cost.CategoryInternet, Amount: amt, From: day(2026, 1, 1)}
		if got := monthTotal(e, 2026, time.March); got != amt {
			t.Errorf("amount %d: month total %d", amt, got)
		}
	}
	// A negative unlinked bill splits over nodes and still adds up.
	bill := cost.Expense{Kind: cost.KindBill, Category: cost.CategoryElectricity,
		Amount: -units(10), From: day(2026, 3, 1), Until: day(2026, 3, 31)}
	nodes := []cost.NodeInfo{node("a", 15, day(2020, 1, 1), day(2030, 1, 1)), node("b", 45, day(2020, 1, 1), day(2030, 1, 1))}
	tot, un := elecMonth(nodes, cost.Settings{CPUWeightPercent: 50}, []cost.Expense{bill}, 2026, time.March)
	if tot["a"]+tot["b"]+un != -units(10) || tot["a"] > -units(2.49) || tot["a"] < -units(2.51) {
		t.Errorf("negative split %v + %d", tot, un)
	}
}
