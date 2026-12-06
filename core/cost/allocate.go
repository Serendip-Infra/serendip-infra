package cost

import "time"

// NodeHourCost is one node's cost in one hour (spec layer 3).
type NodeHourCost struct {
	// Priced is false for a node with no compute hardware in effect at
	// that hour: it's unpriced, not free. Hardware is in effect when an
	// asset linked to the node is amortizing or fully depreciated (owned,
	// paid off), not before its purchase month or from its disposal day,
	// or when another compute-hardware expense adds something that hour.
	Priced bool
	// Hardware is the amortization of assets linked to the node.
	Hardware Micro
	// Other is the node's linked OPEX that isn't electricity (a repair,
	// a support contract tied to the machine).
	Other       Micro
	Electricity NodeElectricity
	// Total is Hardware + Other + Electricity.Amount.
	Total Micro
}

// NodeCost returns the node's cost in the UTC hour containing hour: every
// expense linked to it at that hour (by LinkAt, so a relinked expense
// prices each period to its own node), plus its electricity as Electricity
// priced it. Electricity expenses are left to Electricity, so they're
// never counted twice.
func NodeCost(nodeUID string, hour time.Time, expenses []Expense, elec NodeElectricity) NodeHourCost {
	h := Hour(hour)
	c := NodeHourCost{Electricity: elec}
	for _, e := range expenses {
		if e.Category == CategoryElectricity {
			continue
		}
		l, ok := LinkAt(e.Links, h)
		if !ok || l.NodeUID != nodeUID {
			continue
		}
		if e.Category == CategoryComputeHardware && hardwareInEffect(e, h) {
			c.Priced = true
		}
		if e.Kind == KindAsset {
			c.Hardware += HourAmount(e, h)
		} else {
			c.Other += HourAmount(e, h)
		}
	}
	c.Total = c.Hardware + c.Other + elec.Amount
	return c
}

func hardwareInEffect(e Expense, h time.Time) bool {
	if e.Kind != KindAsset {
		return HourAmount(e, h) > 0
	}
	if !e.Until.IsZero() && !h.Before(Day(e.Until)) {
		return false
	}
	st := Amortize(e, h).State
	return st == AmortActive || st == AmortFullyDepreciated
}

// LineUnits is one line's reconciled share of a node over an hour, in
// millicore-seconds and byte-seconds: a Deployment, or one of the
// reserved holders (platform, unattributed, idle, non-allocatable).
type LineUnits struct {
	Holder string
	CPU    int64
	Memory int64
}

// LineAmount is the money one line is allocated.
type LineAmount struct {
	Holder string
	Amount Micro
}

// Allocate splits a node's cost for an hour over its lines (spec layer 3,
// criteria 5 and 10):
//
//   - the cost splits into a CPU part (cpuWeightPercent, clamped to
//     0–100) and a memory part (the rest), an allocation policy;
//   - each part is divided over the lines in proportion to their
//     reconciled shares of that resource, rounded down to a millionth;
//   - non-allocatable goes to the platform line;
//   - every rounding remainder goes to idle, so the amounts add up to
//     nodeCost exactly, whatever the weight. A resource with no units at
//     all gives its whole part to idle.
//
// nodeCost is never negative, since no expense is; a negative one is
// treated as 0. The result keeps the lines' order, with non-allocatable
// merged into platform and an idle line added at the end if there was
// none.
//
// nodeCost is never negative (Expense validation refuses negative
// amounts); a negative one is treated as 0.
func Allocate(nodeCost Micro, cpuWeightPercent int, lines []LineUnits) []LineAmount {
	nodeCost = max(nodeCost, 0)
	w := int64(min(max(cpuWeightPercent, 0), 100))
	cpuPart := Micro(mulDiv(int64(nodeCost), w, 100))
	memPart := nodeCost - cpuPart

	var cpuSum, memSum int64
	for _, l := range lines {
		cpuSum += max(l.CPU, 0)
		memSum += max(l.Memory, 0)
	}

	out := make([]LineAmount, 0, len(lines)+1)
	index := map[string]int{}
	add := func(holder string, amt Micro) {
		if holder == HolderNonAllocatable {
			holder = HolderPlatform
		}
		if i, ok := index[holder]; ok {
			out[i].Amount += amt
			return
		}
		index[holder] = len(out)
		out = append(out, LineAmount{Holder: holder, Amount: amt})
	}
	var given Micro
	for _, l := range lines {
		var amt Micro
		if cpuSum > 0 {
			amt += Micro(mulDiv(int64(cpuPart), max(l.CPU, 0), cpuSum))
		}
		if memSum > 0 {
			amt += Micro(mulDiv(int64(memPart), max(l.Memory, 0), memSum))
		}
		given += amt
		add(l.Holder, amt)
	}
	add(HolderIdle, nodeCost-given)
	return out
}

// Prorate is amount × part ÷ whole, rounded down to a millionth: the share
// of amount that part of whole carries. It's 0 when any of them is 0 or
// less, and saturates rather than overflow.
func Prorate(amount Micro, part, whole int64) Micro {
	return Micro(mulDiv(int64(amount), part, whole))
}
