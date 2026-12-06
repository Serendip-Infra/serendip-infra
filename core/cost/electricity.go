package cost

import (
	"math"
	"math/bits"
	"time"
)

// Settings are the pricing parts of the platform's insights settings.
type Settings struct {
	// CPUWeightPercent is the share of a node's cost allocated to CPU;
	// memory gets the rest. It's an allocation policy, not a claim about
	// what either cost to buy (spec layer 3). Default 50.
	CPUWeightPercent int
	// KWhPrice is the price of one kWh; 0 means not set, so estimates
	// are unavailable.
	KWhPrice Micro
}

// NodeInfo is what pricing needs to know about one node: its identity,
// its entered average draw, and the window it was seen in
// (cost_node_progress first_seen and last_seen, plan decision 11a).
type NodeInfo struct {
	UID  string
	Name string
	// MilliWatts is the entered average draw; 0 means none entered.
	MilliWatts int64
	FirstSeen  time.Time
	LastSeen   time.Time
}

// Sighted reports whether hour is inside the node's sighting window: from
// the hour of its first sighting through the hour of its last. Gaps in
// between (serendipd down, the node seen before and after) are inside.
func (n NodeInfo) Sighted(hour time.Time) bool {
	if n.FirstSeen.IsZero() || n.LastSeen.IsZero() {
		return false
	}
	h := Hour(hour)
	return !h.Before(Hour(n.FirstSeen)) && !h.After(Hour(n.LastSeen))
}

// ElectricitySource says where a node's electricity in an hour came from,
// by the precedence of spec layer 2.
type ElectricitySource string

const (
	// ElecOwnBill is an electricity expense linked to the node (entered).
	ElecOwnBill ElectricitySource = "ownBill"
	// ElecSharedBill is the node's share of unlinked electricity expenses
	// (entered, split by watts).
	ElecSharedBill ElectricitySource = "sharedBill"
	// ElecEstimate is watts × hours × the kWh price (estimated).
	ElecEstimate ElectricitySource = "estimate"
	// ElecUnavailable means none of the above applies; never zero.
	ElecUnavailable ElectricitySource = "unavailable"
)

// NodeElectricity is one node's electricity in one hour.
type NodeElectricity struct {
	Source ElectricitySource
	// Amount is what counts toward the node's cost: 0 when unavailable.
	Amount Micro
	// Estimate is the estimate for the hour, for comparison when a bill
	// applied (never added), or the amount itself when Source is
	// ElecEstimate. EstimateOK is false when there's no estimate (no
	// watts, no kWh price, or outside the sighting window).
	Estimate   Micro
	EstimateOK bool
}

// ElectricityHour is every node's electricity in one hour.
type ElectricityHour struct {
	Nodes map[string]NodeElectricity
	// Unassigned is unlinked electricity no node took a share of, because
	// no sighted node was without its own bill. It belongs on the shared
	// line, so no cost disappears.
	Unassigned Micro
}

// Electricity prices every node's electricity in the UTC hour containing
// hour, never counting two sources for one node and month (spec layer 2,
// criteria 3 and 36). For each node, in order:
//
//  1. its own bill: electricity expenses linked to it at that hour whose
//     time overlaps the hour's month. If one exists, the node takes no
//     share and no estimate for the whole month; its amount is what
//     those expenses add in the hour (Owner-entered, so it applies after
//     the node's last sighting too);
//  2. otherwise, if sighted at that hour and any unlinked electricity
//     expense overlaps the hour's month, a share of the hour's unlinked
//     electricity (0 in hours no such expense covers), split over the
//     sighted nodes without their own bill in proportion to their watts,
//     or equally if none has watts. No estimate is added in that month;
//  3. otherwise, if sighted, the estimate: watts × the kWh price;
//  4. otherwise, unavailable.
//
// nodes lists every node known to pricing, gone ones included, each UID
// once. Electricity linked to a node not in nodes (or to an empty UID) is
// added to Unassigned, so no cost disappears.
func Electricity(hour time.Time, nodes []NodeInfo, s Settings, expenses []Expense) ElectricityHour {
	h := Hour(hour)
	out := ElectricityHour{Nodes: make(map[string]NodeElectricity, len(nodes))}

	own := map[string]Micro{}
	hasOwn := map[string]bool{}
	var unlinked Micro
	sharedMonth := false // any unlinked electricity in the hour's month
	for _, e := range expenses {
		if e.Category != CategoryElectricity {
			continue
		}
		if l, ok := LinkAt(e.Links, h); ok {
			if overlapsMonth(e, h) {
				hasOwn[l.NodeUID] = true
				own[l.NodeUID] += HourAmount(e, h)
			}
			continue
		}
		if overlapsMonth(e, h) {
			sharedMonth = true
		}
		unlinked += HourAmount(e, h)
	}

	var sharers []NodeInfo
	for _, n := range nodes {
		r := NodeElectricity{Source: ElecUnavailable}
		if n.Sighted(h) && n.MilliWatts > 0 && s.KWhPrice > 0 {
			r.Estimate, r.EstimateOK = estimate(n.MilliWatts, s.KWhPrice), true
		}
		switch {
		case hasOwn[n.UID]:
			r.Source, r.Amount = ElecOwnBill, own[n.UID]
		case n.Sighted(h) && sharedMonth:
			sharers = append(sharers, n)
			r.Source = ElecSharedBill
		case r.EstimateOK:
			r.Source, r.Amount = ElecEstimate, r.Estimate
		}
		out.Nodes[n.UID] = r
	}

	for uid, amt := range own {
		if _, ok := out.Nodes[uid]; !ok {
			out.Unassigned += amt
		}
	}
	if len(sharers) == 0 {
		out.Unassigned += unlinked
		return out
	}
	weights := make([]int64, len(sharers))
	anyWatts := false
	for _, n := range sharers {
		anyWatts = anyWatts || n.MilliWatts > 0
	}
	for i, n := range sharers {
		weights[i] = 1
		if anyWatts {
			weights[i] = n.MilliWatts
		}
	}
	for i, amt := range splitExact(int64(unlinked), weights, int(h.Unix()/3600)) {
		r := out.Nodes[sharers[i].UID]
		r.Amount = Micro(amt)
		out.Nodes[sharers[i].UID] = r
	}
	return out
}

// estimate is milliwatts × one hour × price per kWh: mW·h ÷ 10⁶ = kWh.
func estimate(milliWatts int64, kWhPrice Micro) Micro {
	return Micro(mulDiv(milliWatts, int64(kWhPrice), 1_000_000))
}

// overlapsMonth reports whether e adds anything in hour's UTC month: its
// time (one-off: its month; recurring and bill: From through Until's
// day; asset: never, as electricity can't be one) overlaps the month.
func overlapsMonth(e Expense, hour time.Time) bool {
	ms := MonthStart(hour)
	me := ms.AddDate(0, 1, 0)
	switch e.Kind {
	case KindOneOff:
		return MonthStart(e.From).Equal(ms)
	case KindRecurring:
		return Day(e.From).Before(me) && (e.Until.IsZero() || !Day(e.Until).Before(ms))
	case KindBill:
		return Day(e.From).Before(me) && !Day(e.Until).Before(ms)
	}
	return false
}

// Split splits total over weights in proportion to them, with parts that
// add up to total exactly, in 128-bit arithmetic (splitExact, ties to the
// first). A negative weight counts as 0; it splits equally when the
// weights are all 0.
func Split(total int64, weights []int64) []int64 {
	w := make([]int64, len(weights))
	for i, v := range weights {
		w[i] = max(v, 0)
	}
	return splitExact(total, w, 0)
}

// splitExact splits total over weights (all ≥ 0, not all 0) so the parts
// add up to total exactly: each part is floor(total·w ÷ Σw), and the
// remainder goes one unit at a time to the largest fractional parts. Ties
// go to the first index at or after tieStart (wrapping), so a caller
// splitting every hour can rotate tieStart and favour no part over time.
// With all weights 0 it splits equally. A negative total splits as its
// negation, negated, so the parts still add up to it.
func splitExact(total int64, weights []int64, tieStart int) []int64 {
	parts := make([]int64, len(weights))
	if len(weights) == 0 {
		return parts
	}
	if total < 0 && total != math.MinInt64 {
		for i, v := range splitExact(-total, weights, tieStart) {
			parts[i] = -v
		}
		return parts
	}
	var sum int64
	for _, w := range weights {
		sum += w
	}
	if sum == 0 {
		weights = make([]int64, len(weights))
		for i := range weights {
			weights[i] = 1
		}
		sum = int64(len(weights))
	}
	rems := make([]int64, len(weights))
	var given int64
	for i, w := range weights {
		q, r := mulDivRem(total, w, sum)
		parts[i], rems[i] = q, r
		given += q
	}
	n := len(weights)
	tieStart = ((tieStart % n) + n) % n
	if given > total { // a saturated quotient: never give more than total
		clear(parts)
		parts[0], given = total, total
	}
	for left := total - given; left > 0; left-- {
		best := tieStart
		for k := 1; k < n; k++ {
			if i := (tieStart + k) % n; rems[i] > rems[best] {
				best = i
			}
		}
		parts[best]++
		rems[best] = -1
	}
	return parts
}

// mulDiv returns floor(a·b ÷ c) for a, b ≥ 0 and c > 0, with a 128-bit
// product, so byte-seconds times millionths can't overflow. The quotient
// must fit in int64 (callers ensure a ≤ c or b ≤ c).
func mulDiv(a, b, c int64) int64 {
	q, _ := mulDivRem(a, b, c)
	return q
}

func mulDivRem(a, b, c int64) (int64, int64) {
	if a <= 0 || b <= 0 || c <= 0 {
		return 0, 0
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(c) {
		return math.MaxInt64, 0 // the quotient overflows; saturate, never panic
	}
	q, r := bits.Div64(hi, lo, uint64(c))
	if q > math.MaxInt64 {
		return math.MaxInt64, 0
	}
	return int64(q), int64(r)
}
