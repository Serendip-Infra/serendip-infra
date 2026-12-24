package cilium

import "github.com/serendip-infra/serendip-infra/core/provider"

// Requirements is this always-on provider's measured cost (spec 033 T005, RP-037):
// what setup adds up to show how much memory a machine has left for
// packages and apps. "Peak" is the highest sample while idle; nothing
// measured it under load.
var Requirements = &provider.Requirements{
	IdleMemoryMiB:     248,
	IdleCPUMillicores: 98,
	PeakMemoryMiB:     257,
	PeakCPUMillicores: 120,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s 1.36 with Cilium), 2026-11-29, idle",
	Results:           "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note:              "Cilium's agent and operator on one node. It's chosen at bootstrap, before Serendip starts.",
}
