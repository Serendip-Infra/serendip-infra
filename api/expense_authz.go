package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Spec 030's Expense and Budget checks beyond their routes' rules (plan
// decisions 11a and 18). An expense is written only by an Owner at "/"
// (Contributor's NotActions, routes decided at "/"); a budget by whoever
// may write at its owner, naming only channels they may read.

func prepareExpense(r *resource.Expense) error {
	return resource.ValidateExpense(r.Metadata, r.Spec)
}

func prepareBudget(r *resource.Budget) error {
	if err := resource.ValidateBudget(r.Metadata, r.Spec); err != nil {
		return err
	}
	r.Metadata.Relationships = resource.BudgetRelationships(r.Spec)
	return nil
}

// budget checks the channels a budget names, as a rule's are
// checked: naming one needs reading it, except a platform default.
func (c channelUse) budget(ctx context.Context, r resource.Budget, current *resource.Budget) (context.Context, error) {
	var had []string
	if current != nil && sameOwners(r.Metadata, current.Metadata) {
		had = current.Spec.ChannelIDs
	}
	return c.named(ctx, "a budget", r.Spec.ChannelIDs, had)
}

// expenseWrites is the check an Expense write makes under insightsWrites
// (lockedStore): on update, the node links against the stored version
// (resource.ValidateExpenseUpdate: history keeps its node); then a bill
// that overlaps another bill of the same category on the same node, or
// both unlinked, is 409 (criterion 2).
type expenseWrites struct {
	expenses store.Store[resource.ExpenseSpec, resource.ExpenseStatus]
	now      func() time.Time
}

func (e expenseWrites) check(ctx context.Context, r resource.Expense, current *resource.Expense) error {
	if current != nil {
		if r.Metadata.ResourceVersion != current.Metadata.ResourceVersion {
			// The update itself answers 409; don't judge links against a
			// version the caller hasn't seen.
			return store.ErrConflict
		}
		if err := resource.ValidateExpenseUpdate(current.Spec, r.Spec, e.now().UTC()); err != nil {
			return err
		}
	}
	if r.Spec.Type != cost.KindBill {
		return nil
	}
	all, err := e.expenses.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	mine := billSegments(r.Spec)
	for _, other := range all {
		if other.Metadata.ID == r.Metadata.ID || other.Spec.Type != cost.KindBill || other.Spec.Category != r.Spec.Category {
			continue
		}
		if seg, day, ok := overlap(mine, billSegments(other.Spec)); ok {
			node := "shared (no node)"
			if seg.node != "" {
				node = "node " + seg.node
			}
			return deployRefuse(http.StatusConflict, "overlapping bill",
				"a %s bill for %s already covers %s: expense %q (%s), %s to %s; a bill's period can't overlap another bill of the same category and node, or the cost would count twice. Change its period, or end the other first",
				r.Spec.Category, node, day.Format(resource.DateLayout), other.Metadata.Name, other.Metadata.ID, other.Spec.From, other.Spec.Until)
		}
	}
	return nil
}

// billSeg is part of a bill's period [from, until) priced to one node (an
// empty node: unlinked, shared).
type billSeg struct {
	node        string
	from, until time.Time
}

// billSegments splits a bill's days (From through Until, inclusive) at its
// links' edges, each part with the node cost.LinkAt prices it to, so an
// overlap compares what pricing would count twice.
func billSegments(s resource.ExpenseSpec) []billSeg {
	p := s.Pricing()
	start, end := p.From, p.Until.AddDate(0, 0, 1)
	if !start.Before(end) {
		return nil
	}
	cuts := []time.Time{start, end}
	for _, l := range p.Links {
		for _, t := range []time.Time{l.From, l.Until} {
			if t.After(start) && t.Before(end) {
				cuts = append(cuts, t)
			}
		}
	}
	slices.SortFunc(cuts, time.Time.Compare)
	cuts = slices.CompactFunc(cuts, time.Time.Equal)
	out := make([]billSeg, 0, len(cuts)-1)
	for i := 0; i+1 < len(cuts); i++ {
		seg := billSeg{from: cuts[i], until: cuts[i+1]}
		if l, ok := cost.LinkAt(p.Links, cuts[i]); ok {
			seg.node = l.NodeUID
		}
		out = append(out, seg)
	}
	return out
}

// overlap finds a part of a and one of b on the same node sharing a day,
// and the first such day.
func overlap(a, b []billSeg) (billSeg, time.Time, bool) {
	for _, x := range a {
		for _, y := range b {
			if x.node != y.node || !x.from.Before(y.until) || !y.from.Before(x.until) {
				continue
			}
			day := x.from
			if y.from.After(day) {
				day = y.from
			}
			return x, day, true
		}
	}
	return billSeg{}, time.Time{}, false
}
