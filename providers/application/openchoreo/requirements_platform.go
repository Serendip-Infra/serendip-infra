package openchoreo

import "github.com/serendip-infra/serendip-infra/core/provider"

// PlatformRequirements is this always-on provider's measured cost (spec 033 T005, RP-037):
// what setup adds up to show how much memory a machine has left for
// packages and apps. "Peak" is the highest sample while idle; nothing
// measured it under load.
var PlatformRequirements = &provider.Requirements{
	IdleMemoryMiB:     136,
	IdleCPUMillicores: 13,
	PeakMemoryMiB:     145,
	PeakCPUMillicores: 19,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s 1.36 with Cilium), 2026-11-29, idle",
	Results:           "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note:              "OpenChoreo's control and data planes (63 MiB) and the cert-manager they need (73 MiB).",
}
