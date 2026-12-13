package openbao

import "github.com/serendip-infra/serendip-infra/core/provider"

// FilesRequirements is the secret-files package's cost, per node: its
// two DaemonSets run one pod each on every node (four containers: the
// driver, its node registrar and liveness probe, and OpenBao's provider).
//
// First cut (spec 036 T008), from kind: the four containers' working set
// and CPU as crictl reads them on the node, in 5 and 10 s samples.
//   - Idle (2 m interval, nothing mounted): 20.6 to 24.1 MiB, 1.6
//     millicores on average (4.6 at most).
//   - In use (1 m interval, two pods' files refreshing): up to 31 MiB,
//     2.5 millicores on average (4.0 at most).
//   - Starting: about 30 millicores over its first 15 s.
//
// It's the pods' own use only; what they add to the API server and the
// container runtime isn't in it, so it's a lower bound (RP-215). T014
// measures the node's use on the L480 and replaces these numbers.
var FilesRequirements = &provider.Requirements{
	IdleMemoryMiB:     25,
	IdleCPUMillicores: 2,
	PeakMemoryMiB:     32,
	PeakCPUMillicores: 30,
	MeasuredOn:        "kind serendip-t018 (K8s 1.34, desktop), 2026-12-13: the package's pods only, a first cut until the L480 run (spec 036 T014)",
	Results:           "specs/036-workload-identity/testdata/t008-live.txt",
	Note: "Each node runs two small pods for secret files, about 25 MiB together and next to no CPU while idle; " +
		"the peak CPU is their start. Each refresh reads every mounted pod's values from OpenBao once, so its cost grows " +
		"with the number of pods with secret files (two refreshing every minute added under 3 millicores). " +
		"The driver's pod requests 70 millicores and 140 MiB (its chart's defaults), which the scheduler sets aside on each node.",
}
