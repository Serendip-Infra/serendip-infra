package resource_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const (
	uidA = "6f1c2a8e-1b7d-4f7e-9a51-0c2d3e4f5a6b"
	uidB = "0a9b8c7d-6e5f-4a3b-2c1d-0e9f8a7b6c5d"
)

func TestValidateExpense(t *testing.T) {
	asset := resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: 600, Salvage: 120, LifetimeMonths: 24, From: "2026-03-01",
		NodeLinks: []resource.NodeLink{{NodeName: "l480", NodeUID: uidA, From: "2026-03-01"}},
	}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		edit  func(s *resource.ExpenseSpec)
		field string
	}{
		{"an asset", nil, func(*resource.ExpenseSpec) {}, ""},
		{"a disposed asset", nil, func(s *resource.ExpenseSpec) { s.Until = "2027-01-15" }, ""},
		{"disposed on its purchase day", nil, func(s *resource.ExpenseSpec) { s.Until = s.From }, ""},
		{"a oneOff repair", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindOneOff, Category: cost.CategoryMaintenance, Amount: 90, From: "2026-03-10"}
		}, ""},
		{"an open recurring plan", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 30, From: "2026-01-01"}
		}, ""},
		{"an electricity bill", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindBill, Category: cost.CategoryElectricity, Amount: 41.20, From: "2026-03-01", Until: "2026-03-31"}
		}, ""},
		{"owned", []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}, func(*resource.ExpenseSpec) {}, "metadata.ownerRefs"},
		{"unknown type", nil, func(s *resource.ExpenseSpec) { s.Type = "lease" }, "type"},
		{"unknown category", nil, func(s *resource.ExpenseSpec) { s.Category = "software" }, "category"},
		// Criterion 2: the type decides the class, and only equipment can
		// be an asset.
		{"electricity as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryElectricity }, "type"},
		{"internet as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryInternet }, "type"},
		{"maintenance as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryMaintenance }, "type"},
		{"other as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryOther }, "type"},
		{"network equipment as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryNetworkEquipment }, ""},
		{"power equipment as an asset", nil, func(s *resource.ExpenseSpec) { s.Category = cost.CategoryPowerEquipment }, ""},
		// No credits in v1.
		{"negative amount", nil, func(s *resource.ExpenseSpec) { s.Amount = -1 }, "amount"},
		{"negative salvage", nil, func(s *resource.ExpenseSpec) { s.Salvage = -1 }, "salvage"},
		{"amount past the limit", nil, func(s *resource.ExpenseSpec) { s.Amount = 2e9 }, "amount"},
		{"salvage above the price", nil, func(s *resource.ExpenseSpec) { s.Salvage = 601 }, "salvage"},
		{"no lifetime", nil, func(s *resource.ExpenseSpec) { s.LifetimeMonths = 0 }, "lifetimeMonths"},
		{"lifetime past 50 years", nil, func(s *resource.ExpenseSpec) { s.LifetimeMonths = 601 }, "lifetimeMonths"},
		{"disposed before purchase", nil, func(s *resource.ExpenseSpec) { s.Until = "2026-02-28" }, "until"},
		{"no from", nil, func(s *resource.ExpenseSpec) { s.From = "" }, "from"},
		{"a timestamp, not a day", nil, func(s *resource.ExpenseSpec) { s.From = "2026-03-01T00:00:00Z" }, "from"},
		{"a one-digit month", nil, func(s *resource.ExpenseSpec) { s.From = "2026-3-01" }, "from"},
		{"a year past 2100", nil, func(s *resource.ExpenseSpec) { s.Until = "9999-12-31" }, "until"},
		{"a year before 1970", nil, func(s *resource.ExpenseSpec) { s.From = "0001-01-01" }, "from"},
		{"a lifetime on a bill", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindBill, Category: cost.CategoryElectricity, Amount: 1, From: "2026-03-01", Until: "2026-03-31", LifetimeMonths: 12}
		}, "lifetimeMonths"},
		{"salvage on a recurring", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindRecurring, Category: cost.CategoryInternet, Amount: 30, Salvage: 1, From: "2026-01-01"}
		}, "salvage"},
		{"a bill with no end", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindBill, Category: cost.CategoryElectricity, Amount: 1, From: "2026-03-01"}
		}, "until"},
		{"a bill ending before it starts", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindBill, Category: cost.CategoryElectricity, Amount: 1, From: "2026-03-01", Until: "2026-02-01"}
		}, "until"},
		{"a oneOff with an until", nil, func(s *resource.ExpenseSpec) {
			*s = resource.ExpenseSpec{Type: cost.KindOneOff, Category: cost.CategoryMaintenance, Amount: 90, From: "2026-03-10", Until: "2026-03-11"}
		}, "until"},
		{"a bad link", nil, func(s *resource.ExpenseSpec) { s.NodeLinks[0].NodeUID = "" }, "nodeLinks[0].nodeUID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := asset
			s.NodeLinks = append([]resource.NodeLink(nil), asset.NodeLinks...)
			tt.edit(&s)
			checkField(t, resource.ValidateExpense(resource.Metadata{OwnerRefs: tt.owner}, s), tt.field)
		})
	}
}

func TestValidateNodeLinks(t *testing.T) {
	a := func(from, until string) resource.NodeLink {
		return resource.NodeLink{NodeName: "node-a", NodeUID: uidA, From: from, Until: until}
	}
	b := func(from, until string) resource.NodeLink {
		return resource.NodeLink{NodeName: "node-b", NodeUID: uidB, From: from, Until: until}
	}
	tests := []struct {
		name  string
		links []resource.NodeLink
		field string
	}{
		{"none", nil, ""},
		{"one open", []resource.NodeLink{a("2026-03-01", "")}, ""},
		{"a relink: periods meet on one day", []resource.NodeLink{a("2026-03-01", "2026-03-15"), b("2026-03-15", "")}, ""},
		{"out of order, with a gap", []resource.NodeLink{b("2026-04-01", ""), a("2026-03-01", "2026-03-15")}, ""},
		// Criterion 35: overlapping periods are refused.
		{"overlap", []resource.NodeLink{a("2026-03-01", "2026-03-16"), b("2026-03-15", "")}, "nodeLinks[1]"},
		{"a closed period inside an open one", []resource.NodeLink{a("2026-03-01", ""), b("2026-04-01", "2026-05-01")}, "nodeLinks[1]"},
		{"the same start", []resource.NodeLink{a("2026-03-01", "2026-04-01"), b("2026-03-01", "2026-04-01")}, "nodeLinks[1]"},
		{"two open", []resource.NodeLink{a("2026-03-01", ""), b("2026-03-01", "")}, "nodeLinks"},
		{"until not after from", []resource.NodeLink{a("2026-03-01", "2026-03-01")}, "nodeLinks[0].until"},
		{"no node name", []resource.NodeLink{{NodeUID: uidA, From: "2026-03-01"}}, "nodeLinks[0].nodeName"},
		{"an upper-case node name", []resource.NodeLink{{NodeName: "L480", NodeUID: uidA, From: "2026-03-01"}}, "nodeLinks[0].nodeName"},
		{"no from", []resource.NodeLink{{NodeName: "a", NodeUID: uidA}}, "nodeLinks[0].from"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkField(t, resource.ValidateNodeLinks(nil, tt.links, time.Time{}), tt.field)
		})
	}
	many := make([]resource.NodeLink, resource.MaxExpenseNodeLinks+1)
	checkField(t, resource.ValidateNodeLinks(nil, many, time.Time{}), "nodeLinks")
}

// TestValidateNodeLinksUpdate is criterion 35's validation half: a period
// already in effect is history.
func TestValidateNodeLinksUpdate(t *testing.T) {
	now := time.Date(2026, 3, 20, 9, 0, 0, 0, time.UTC)
	a := resource.NodeLink{NodeName: "node-a", NodeUID: uidA, From: "2026-03-01"}
	b := resource.NodeLink{NodeName: "node-b", NodeUID: uidB, From: "2026-03-15"}
	ended := func(l resource.NodeLink, until string) resource.NodeLink { l.Until = until; return l }
	future := resource.NodeLink{NodeName: "node-b", NodeUID: uidB, From: "2026-04-01"}

	relinkDay := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		at       time.Time // now, when not 20 March
		old, new []resource.NodeLink
		field    string
	}{
		{"unchanged", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{a}, ""},
		{"a relink on 15 March", relinkDay, []resource.NodeLink{a}, []resource.NodeLink{ended(a, "2026-03-15"), b}, ""},
		{"a relink on 20 March, backdated to 15 March", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{ended(a, "2026-03-15"), b}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"ending without relinking", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{ended(a, "2026-03-20")}, ""},
		{"a future period changes node", time.Time{}, []resource.NodeLink{ended(a, "2026-04-01"), future},
			[]resource.NodeLink{ended(a, "2026-04-01"), {NodeName: "node-c", NodeUID: "c-uid", From: "2026-04-01"}}, ""},
		{"a future period is removed", time.Time{}, []resource.NodeLink{ended(a, "2026-04-01"), future}, []resource.NodeLink{ended(a, "2026-04-01")}, ""},
		{"a link added from today", time.Time{}, nil, []resource.NodeLink{{NodeName: "node-a", NodeUID: uidA, From: "2026-03-20"}}, ""},
		{"a backdated link added to an unlinked expense", time.Time{}, nil, []resource.NodeLink{a}, "nodeLinks[0].from"},
		{"ending a period before today", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{ended(a, "2026-03-19")}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"moving a scheduled end earlier", time.Time{}, []resource.NodeLink{ended(a, "2026-04-01")}, []resource.NodeLink{ended(a, "2026-03-25")}, ""},
		{"reopening a scheduled end", time.Time{}, []resource.NodeLink{ended(a, "2026-04-01")}, []resource.NodeLink{a}, ""},
		{"moving a scheduled end into history", time.Time{}, []resource.NodeLink{ended(a, "2026-04-01")}, []resource.NodeLink{ended(a, "2026-03-10")}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"changing the 1–14 March period's node", time.Time{}, []resource.NodeLink{ended(a, "2026-03-15"), b},
			[]resource.NodeLink{{NodeName: "node-c", NodeUID: "c-uid", From: "2026-03-01", Until: "2026-03-15"}, b}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"renaming a past period's node", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{{NodeName: "renamed", NodeUID: uidA, From: "2026-03-01"}}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"moving a past period's start", time.Time{}, []resource.NodeLink{a}, []resource.NodeLink{{NodeName: "node-a", NodeUID: uidA, From: "2026-03-02"}}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"removing a past period", time.Time{}, []resource.NodeLink{ended(a, "2026-03-15"), b}, []resource.NodeLink{b}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"moving an ended period's end", time.Time{}, []resource.NodeLink{ended(a, "2026-03-15"), b}, []resource.NodeLink{ended(a, "2026-03-14"), b}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
		{"reopening an ended period", time.Time{}, []resource.NodeLink{ended(a, "2026-03-15")}, []resource.NodeLink{a}, "nodeLinks (the period from 2026-03-01 on node node-a)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := resource.ExpenseSpec{NodeLinks: tt.old}
			s := resource.ExpenseSpec{NodeLinks: tt.new}
			at := now
			if !tt.at.IsZero() {
				at = tt.at
			}
			checkField(t, resource.ValidateExpenseUpdate(old, s, at), tt.field)
		})
	}
}

// TestExpensePricing checks the conversion to core/cost, and through it
// criterion 35's relink: 1–14 March is node A's, 15 March on is B's.
func TestExpensePricing(t *testing.T) {
	s := resource.ExpenseSpec{
		Type: cost.KindAsset, Category: cost.CategoryComputeHardware,
		Amount: 600, Salvage: 120.5, LifetimeMonths: 24, From: "2026-03-01", Until: "2027-01-15",
		NodeLinks: []resource.NodeLink{
			{NodeName: "node-a", NodeUID: uidA, From: "2026-03-01", Until: "2026-03-15"},
			{NodeName: "node-b", NodeUID: uidB, From: "2026-03-15"},
		},
	}
	if err := resource.ValidateExpense(resource.Metadata{}, s); err != nil {
		t.Fatal(err)
	}
	e := s.Pricing()
	day := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 0, 0, 0, 0, time.UTC) }
	if e.Kind != cost.KindAsset || e.Amount != 600_000_000 || e.Salvage != 120_500_000 || e.LifetimeMonths != 24 ||
		!e.From.Equal(day(3, 1)) || !e.Until.Equal(time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)) || len(e.Links) != 2 {
		t.Fatalf("pricing = %+v", e)
	}
	for _, c := range []struct {
		at   time.Time
		want string
	}{{day(3, 1), uidA}, {day(3, 14).Add(23 * time.Hour), uidA}, {day(3, 15), uidB}, {day(6, 1), uidB}} {
		if l, ok := cost.LinkAt(e.Links, c.at); !ok || l.NodeUID != c.want {
			t.Errorf("LinkAt(%v) = %+v, %v; want %s", c.at, l, ok, c.want)
		}
	}
	if _, ok := cost.LinkAt(e.Links, day(2, 28)); ok {
		t.Error("LinkAt before the first period: linked, want none")
	}
}
