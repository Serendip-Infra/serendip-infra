package resource

import (
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// KindExpense is one entered expense (spec 030 layer 2, plan decision 1):
// platform-wide, owned by nothing, served at /v1/expenses, Owner at "/"
// to write, deletes through an Approval. Azure's analogue is a cost
// allocation's custom cost record, the on-premises costs Azure can't
// measure itself.
const KindExpense Kind = "Expense"

// Expense limits.
const (
	MaxExpenseLifetimeMonths = 600 // 50 years
	MaxExpenseNodeLinks      = 100
	maxExpenseDescription    = 1024
)

// ExpenseSpec is what an Owner at "/" enters. Type decides the class
// (cost.ExpenseKind.Class) and which fields apply; the class is never
// chosen separately, so the two can't disagree:
//
//   - asset: Amount is the purchase price, From the purchase date,
//     LifetimeMonths the lifetime, Salvage optional, Until the optional
//     disposal date (nothing amortizes from that day on);
//   - oneOff: Amount on the day From; no Until;
//   - recurring: Amount a month, from From through Until (the last day,
//     inclusive) or open-ended;
//   - bill: Amount for the period From through Until (both required, the
//     last day inclusive).
//
// Amounts are in the settings' currency, at most MaxAmount, never
// negative, and kept in millionths. Dates are YYYY-MM-DD UTC days.
type ExpenseSpec struct {
	Type           cost.ExpenseKind `json:"type"`
	Category       cost.Category    `json:"category"`
	Description    string           `json:"description,omitempty"`
	Amount         float64          `json:"amount"`
	Salvage        float64          `json:"salvage,omitempty"`
	LifetimeMonths int              `json:"lifetimeMonths,omitempty"`
	From           string           `json:"from"`
	Until          string           `json:"until,omitempty"`
	// NodeLinks ties the expense to nodes over time (plan decision 11a).
	// Unlinked, it's shared infrastructure.
	NodeLinks []NodeLink `json:"nodeLinks,omitempty"`
}

// NodeLink ties an expense to one node from From (a UTC day) until Until
// (exclusive; open when empty). Cost attaches only to a node with NodeUID;
// NodeName is the name it had when linked (interim node identity until
// spec 031). Relinking on 15 March is {A, from 1 Mar, until 15 Mar} and
// {B, from 15 Mar}.
type NodeLink struct {
	NodeName string `json:"nodeName"`
	NodeUID  string `json:"nodeUID"`
	From     string `json:"from"`
	Until    string `json:"until,omitempty"`
}

// ExpenseStatus is the server's.
type ExpenseStatus struct {
	Status
}

type Expense = Resource[ExpenseSpec, ExpenseStatus]

// ValidateExpense checks an expense on its own: owned by nothing; a known
// type and category, and only equipment as an asset; each field the type
// uses, and none it doesn't; amounts never negative; dates in order; and
// its node links (ValidateNodeLinks with no earlier version). Overlapping
// bills and the currency lock need the store, so the API checks them.
func ValidateExpense(m Metadata, s ExpenseSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 0 {
		errs = append(errs, FieldError{"metadata.ownerRefs", "an expense is at /, owned by nothing"})
	}
	if !s.Type.Valid() {
		errs = append(errs, FieldError{"type", "asset, oneOff, recurring or bill"})
	}
	if !s.Category.Valid() {
		errs = append(errs, FieldError{"category", "computeHardware, networkEquipment, powerEquipment, internet, electricity, maintenance or other"})
	} else if s.Type == cost.KindAsset && !s.Category.Equipment() {
		errs = append(errs, FieldError{"type", "only computeHardware, networkEquipment and powerEquipment can be assets; enter a " + string(s.Category) + " expense as oneOff, recurring or bill"})
	}
	incidentText("description", s.Description, maxExpenseDescription, false, &errs)
	validAmountIn("amount", s.Amount, MaxAmount, &errs)
	validAmountIn("salvage", s.Salvage, MaxAmount, &errs)

	from, fromOK := day("from", s.From, true, &errs)
	until, untilOK := day("until", s.Until, s.Type == cost.KindBill, &errs)
	switch s.Type {
	case cost.KindAsset:
		if s.LifetimeMonths < 1 || s.LifetimeMonths > MaxExpenseLifetimeMonths {
			errs = append(errs, FieldError{"lifetimeMonths", fmt.Sprintf("1 to %d", MaxExpenseLifetimeMonths)})
		}
		if s.Salvage > s.Amount {
			errs = append(errs, FieldError{"salvage", "at most the purchase price (amount)"})
		}
		if fromOK && untilOK && until.Before(from) {
			errs = append(errs, FieldError{"until", "the disposal date can't be before the purchase date (from)"})
		}
	case cost.KindOneOff, cost.KindRecurring, cost.KindBill:
		if s.LifetimeMonths != 0 {
			errs = append(errs, FieldError{"lifetimeMonths", "only an asset has a lifetime"})
		}
		if s.Salvage != 0 {
			errs = append(errs, FieldError{"salvage", "only an asset has a salvage value"})
		}
		switch {
		case s.Type == cost.KindOneOff && s.Until != "":
			errs = append(errs, FieldError{"until", "a oneOff expense has one date, from"})
		case fromOK && untilOK && until.Before(from):
			errs = append(errs, FieldError{"until", "the last day can't be before from"})
		}
	}
	if err := ValidateNodeLinks(nil, s.NodeLinks, time.Time{}); err != nil {
		errs = append(errs, err.(FieldErrors)...)
	}
	return orNil(errs)
}

// ValidateExpenseUpdate checks an update's node links against the stored
// version at now (ValidateNodeLinks), after ValidateExpense.
func ValidateExpenseUpdate(old, s ExpenseSpec, now time.Time) error {
	return ValidateNodeLinks(old.NodeLinks, s.NodeLinks, now)
}

// ValidateNodeLinks checks an expense's effective-dated node links (plan
// decision 11a): each with a node name, a node UID and dates in order; no
// two overlapping; at most one open. On an update (old is the stored
// links, now the time of the update), a period whose from is before now
// is in effect: it must still be there with the same node name, UID and
// from. Its until may be set, moved or cleared only while it's open or
// ends after today (UTC), and only to today or later. A period the update
// adds starts today or later. So history priced to node A stays A's, and
// nothing is reassigned, by name or by a backdated link. Relinking ends
// the open period and adds one from a date not before that end. On
// create, now is zero and old is ignored.
func ValidateNodeLinks(old, links []NodeLink, now time.Time) error {
	var errs FieldErrors
	if len(links) > MaxExpenseNodeLinks {
		return FieldErrors{{"nodeLinks", fmt.Sprintf("at most %d", MaxExpenseNodeLinks)}}
	}
	type period struct {
		i           int
		from, until time.Time
	}
	periods := make([]period, 0, len(links))
	open := 0
	for i, l := range links {
		f := fmt.Sprintf("nodeLinks[%d]", i)
		if !validNodeName(l.NodeName) {
			errs = append(errs, FieldError{f + ".nodeName", "a Kubernetes node name"})
		}
		if !validNodeUID(l.NodeUID) {
			errs = append(errs, FieldError{f + ".nodeUID", "the node's UID"})
		}
		from, fromOK := day(f+".from", l.From, true, &errs)
		until, untilOK := day(f+".until", l.Until, false, &errs)
		if l.Until == "" {
			open++
		}
		if fromOK && untilOK && !until.After(from) {
			errs = append(errs, FieldError{f + ".until", "after from (until is exclusive)"})
			continue
		}
		if fromOK && (untilOK || l.Until == "") {
			periods = append(periods, period{i, from, until})
		}
	}
	if open > 1 {
		errs = append(errs, FieldError{"nodeLinks", "at most one open period (no until); end the current one to relink"})
	}
	// Sorted by from, a period overlaps its successor when it's open or
	// ends after the successor starts.
	slices.SortStableFunc(periods, func(a, b period) int { return a.from.Compare(b.from) })
	for k := 1; k < len(periods); k++ {
		p, q := periods[k-1], periods[k]
		if p.until.IsZero() || p.until.After(q.from) {
			errs = append(errs, FieldError{fmt.Sprintf("nodeLinks[%d]", q.i), fmt.Sprintf("overlaps nodeLinks[%d]; a node link's periods can't overlap", p.i)})
		}
	}

	if now.IsZero() {
		return orNil(errs) // a create: nothing is history yet
	}
	today := cost.Day(now)
	kept := make([]bool, len(links))
	for _, o := range old {
		from, err := ParseDay(o.From)
		if err != nil || !from.Before(now) {
			continue // not yet in effect: free to change or remove
		}
		f := fmt.Sprintf("nodeLinks (the period from %s on node %s)", o.From, o.NodeName)
		k := slices.IndexFunc(links, func(l NodeLink) bool { return l.From == o.From && l.NodeUID == o.NodeUID })
		if k < 0 {
			errs = append(errs, FieldError{f, "a period already in effect can't be removed or moved to another node; end it with until and add a new one"})
			continue
		}
		kept[k] = true
		l := links[k]
		oldUntil, _ := ParseDay(o.Until)
		newUntil, _ := ParseDay(l.Until)
		switch {
		case l.NodeName != o.NodeName:
			errs = append(errs, FieldError{f, "a period already in effect keeps its node name"})
		case l.Until == o.Until:
		case o.Until != "" && !oldUntil.After(today):
			errs = append(errs, FieldError{f, "a period that has ended keeps its until"})
		case l.Until != "" && newUntil.Before(today):
			errs = append(errs, FieldError{f, "until can't be before today (UTC): the hours before it are history"})
		}
	}
	// A period added on an update can't reach into history either, or it
	// would move past hours onto a node.
	for i, l := range links {
		if from, err := ParseDay(l.From); err == nil && !kept[i] && from.Before(today) {
			errs = append(errs, FieldError{fmt.Sprintf("nodeLinks[%d].from", i), "a period added now starts today (UTC) or later: the hours before it are history"})
		}
	}
	return orNil(errs)
}

// Pricing is the expense as core/cost prices it. It assumes a valid spec.
func (s ExpenseSpec) Pricing() cost.Expense {
	e := cost.Expense{
		Kind:           s.Type,
		Category:       s.Category,
		Amount:         ToMicro(s.Amount),
		Salvage:        ToMicro(s.Salvage),
		LifetimeMonths: s.LifetimeMonths,
	}
	e.From, _ = ParseDay(s.From)
	if s.Until != "" {
		e.Until, _ = ParseDay(s.Until)
	}
	for _, l := range s.NodeLinks {
		cl := cost.NodeLink{NodeName: l.NodeName, NodeUID: l.NodeUID}
		cl.From, _ = ParseDay(l.From)
		if l.Until != "" {
			cl.Until, _ = ParseDay(l.Until)
		}
		e.Links = append(e.Links, cl)
	}
	return e
}
