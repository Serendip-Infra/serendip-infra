package cost

// The reserved holders of the reconciliation's lines (spec layer 1). Any
// other holder is a Deployment ID.
const (
	HolderPlatform       = "platform"
	HolderUnattributed   = "unattributed"
	HolderIdle           = "idle"
	HolderNonAllocatable = "nonallocatable"
)

// HolderRequest is one holder's summed effective requests on a node at one
// sample.
type HolderRequest struct {
	Holder   string
	Requests Quantities
}

// IntervalSample is one node's values at the sample that starts an
// interval: they hold until the next sample (plan decision 8).
type IntervalSample struct {
	Capacity    Quantities
	Allocatable Quantities
	Holders     []HolderRequest
}

// HolderShare is one holder's request and reconciled share for an
// interval. Shares equal requests unless the interval is overcommitted.
type HolderShare struct {
	Holder   string
	Requests Quantities
	Shares   Quantities
}

// Reconciled is one node's reconciliation for one interval, as
// instantaneous amounts (CPU millicores, memory bytes); the collector
// multiplies them by the interval's seconds. Storage isn't reconciled
// (spec layer 1), so only CPU and memory are set.
//
// For CPU and memory it adds up exactly:
//
//	capacity = non-allocatable + Σ shares + idle
type Reconciled struct {
	Holders        []HolderShare
	Requested      Quantities
	Idle           Quantities
	Overcommitment Quantities
	NonAllocatable Quantities
}

// ReconcileInterval reconciles one node's sample (plan decision 8), per
// resource:
//
//   - requested = Σ requests;
//   - the factor = min(1, allocatable ÷ requested), and each holder's
//     share = its request × the factor, split so the shares add up to
//     allocatable exactly when overcommitted (no millicore or byte lost
//     to rounding);
//   - idle = max(0, allocatable − requested);
//   - overcommitment = max(0, requested − allocatable), outside the
//     reconciliation;
//   - non-allocatable = max(0, capacity − allocatable).
//
// Negative inputs count as 0, and allocatable counts at most capacity, so
// the identity always holds. Exact ties in an overcommitted split favour
// the earlier holder by one millicore or byte at most.
func ReconcileInterval(s IntervalSample) Reconciled {
	r := Reconciled{Holders: make([]HolderShare, len(s.Holders))}
	cpuReq := make([]int64, len(s.Holders))
	memReq := make([]int64, len(s.Holders))
	for i, h := range s.Holders {
		cpuReq[i], memReq[i] = max(h.Requests.CPUMilli, 0), max(h.Requests.MemoryBytes, 0)
		r.Holders[i] = HolderShare{Holder: h.Holder, Requests: Quantities{CPUMilli: cpuReq[i], MemoryBytes: memReq[i]}}
		r.Requested.CPUMilli += cpuReq[i]
		r.Requested.MemoryBytes += memReq[i]
	}
	capCPU, capMem := max(s.Capacity.CPUMilli, 0), max(s.Capacity.MemoryBytes, 0)
	allocCPU := min(max(s.Allocatable.CPUMilli, 0), capCPU)
	allocMem := min(max(s.Allocatable.MemoryBytes, 0), capMem)
	cpuShares, cpuIdle, cpuOver := reconcileOne(allocCPU, r.Requested.CPUMilli, cpuReq)
	memShares, memIdle, memOver := reconcileOne(allocMem, r.Requested.MemoryBytes, memReq)
	for i := range r.Holders {
		r.Holders[i].Shares = Quantities{CPUMilli: cpuShares[i], MemoryBytes: memShares[i]}
	}
	r.Idle = Quantities{CPUMilli: cpuIdle, MemoryBytes: memIdle}
	r.Overcommitment = Quantities{CPUMilli: cpuOver, MemoryBytes: memOver}
	r.NonAllocatable = Quantities{CPUMilli: capCPU - allocCPU, MemoryBytes: capMem - allocMem}
	return r
}

func reconcileOne(alloc, requested int64, reqs []int64) (shares []int64, idle, over int64) {
	if requested <= alloc {
		return append([]int64(nil), reqs...), alloc - requested, 0
	}
	return splitExact(alloc, reqs, 0), 0, requested - alloc
}
