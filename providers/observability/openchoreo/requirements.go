package openchoreo

import "github.com/serendip-infra/serendip-infra/core/provider"

// Requirements is this package's measured cost, which the package
// catalogue points at. As for builds (RP-046), the memory and CPU figures
// are the node's use beyond the same run's platform without the package,
// not only the package's own pods, so they include what it makes
// kube-apiserver and the container runtime hold.
//
// Memory and CPU are the L480's (one run, 2026-11-29; RP-089), rounded
// up: idle +951 MiB / +119 mcores. The peak is the largest sample of the
// hour-long disk phase under the log load, +1960 MiB / +665 mcores: the
// package grows as its stores fill (the 10-minute load phase before it
// peaked at +1184 MiB). That phase ran with tracing installed, so the
// peak is an upper bound for this package alone. They're above the simulated T470's
// (608 MiB, 967 at peak; specs/023-observability T012) though the
// package's own pods match (~270 MiB): on K3s, kube-apiserver and
// containerd run outside pods, and their share of the package counted
// there.
//
// Disk is still the simulated run's, the three volumes' growth over the
// 2-hour disk phase under the load, extrapolated to a day. The L480's
// three volumes grew 955 MiB a day over its hour, with traces in the
// logs store: under this plus tracing's 730 (1226).
// Both stores keep logRetentionDays (3) of data, so the stores level off
// near three days of growth. The budget is the two stores' volumes, as
// usage reports them (capacityMiB); the Observer's 128 MiB alerts volume
// didn't grow. The growth is a slope under a synthetic load, not a
// steady state (RP-063).
var Requirements = &provider.Requirements{
	IdleMemoryMiB:     960,
	IdleCPUMillicores: 120,
	PeakMemoryMiB:     1960,
	PeakCPUMillicores: 670,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s with Cilium), 2026-11-29; disk on the edge-1 simulated T470, 2026-11-14",
	Results:           "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note: "Idle, the observability package adds about 950 MiB to the node: ~270 MiB for its own pods " +
		"(OpenObserve and Prometheus the largest) and the rest in the API server and the container runtime. " +
		"Under an hour of steady logging and queries it peaks near 2 GiB (with tracing on), its pods taking up to ~0.3 of a core. " +
		"Its stores grow about 500 MiB a day and keep 3 days, so expect ~1.5 GiB of disk in use.",
	Disk: &provider.DiskRequirements{
		GrowthMiBPerDay: 496,
		RetentionDays:   logRetentionDays,
		BudgetMiB:       capacityMiB,
	},
}

// TracingRequirements is the tracing package's measured cost: the node's
// use with traced traffic minus the same traffic untraced, in the same
// run.
//
// Memory is the L480's (2026-11-29; RP-089), rounded up: +415 MiB mean,
// +477 at the largest sample. The collector is ~50 MiB, the rest the
// store holding traces, the container runtime and the API server, which
// on K3s run outside pods; the simulated T470 (specs/025-networking
// T013) read +180 and +366. CPU keeps the larger of the two: the L480's
// +22 mcores mean, and the simulated kindnet run's +195 at peak (the
// L480's was +132). The L480's three volumes grew 955 MiB a day with logs
// and traces together, under 496 + 730.
//
// The traffic was one caller calling a server ten times a second, both
// sending spans (three a call). Disk is the simulated run's logs store
// growth over the hour's disk phase with traces (1226 MiB a day) less
// spec 023's log-only growth under the same log load (496 MiB a day, the
// 2-hour phase): a slope from two runs at one request rate, not a steady
// state (RP-088). Traces are kept logRetentionDays in
// the logs store, so they share its 5 GiB with the logs: BudgetMiB names
// the same volume the observability package's own budget already counts.
var TracingRequirements = &provider.Requirements{
	IdleMemoryMiB:     420,
	IdleCPUMillicores: 25,
	PeakMemoryMiB:     480,
	PeakCPUMillicores: 200,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s with Cilium), 2026-11-29; peak CPU and disk on the edge-1 simulated T470, 2026-11-23",
	Results:           "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note: "Tracing adds about 420 MiB to the node: ~50 MiB for its collector and the rest in the store keeping traces and the API server. " +
		"It uses little CPU at 10 traced requests a second (~25 mcores, peaks near 0.2 of a core). " +
		"Traces go in the observability package's logs store: at that rate about 730 MiB a day, kept 3 days, " +
		"so ~2.2 GiB of the logs store's 5 GiB; more traffic means more.",
	Disk: &provider.DiskRequirements{
		GrowthMiBPerDay: 730,
		RetentionDays:   logRetentionDays,
		BudgetMiB:       logsCapacityMiB,
	},
}
