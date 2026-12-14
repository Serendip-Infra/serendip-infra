package openbao

import "github.com/serendip-infra/serendip-infra/core/provider"

// FilesRequirements is the secret-files package's cost, per node: its
// two DaemonSets run one pod each on every node (four containers: the
// driver, its node registrar and liveness probe, and OpenBao's provider).
//
// Measured on the L480 (spec 036 T014, K3s 1.36 with Cilium), node-level:
// metrics-server's working set and CPU for the four containers, every
// 15 s for 10 minutes, and what the container runtime adds for their two
// pods.
//   - Idle (2 m interval, nothing mounted): 21 to 24 MiB, 4 to 7
//     millicores (metrics-server counts each container in whole
//     millicores; kind's crictl read 1.6 on average).
//   - In use (1 m interval, two pods' files refreshing): 28 to 30 MiB, 4
//     to 10 millicores.
//   - Each pod's containerd shim: about 5 MiB of its own (RssAnon; the
//     rest of its RSS is the shim binary, shared by every shim), so 10
//     MiB for the two.
//   - Starting, on its first install: about a third of a core for some
//     15 s while its 123 MiB of images unpack and its pods start.
//
// The peak is the in-use figure: Requirements' peak is "while working",
// as the other packages' are (under load, not their install), and the
// console and CLI show it as "in use". The one-time start is in the Note
// (spec 036 T014, contract-guardian).
//
// The node's whole working set drifted ±100 MiB over the hour, more than
// the package, so the API server's share couldn't be separated: two
// before/after pairs read +83 MiB on install and no drop on removal
// (RP-215). Results: profiles/edge-1/bench/results/2026-12-13-l480-secretfiles.
var FilesRequirements = &provider.Requirements{
	IdleMemoryMiB:     35,
	IdleCPUMillicores: 5,
	PeakMemoryMiB:     40,
	PeakCPUMillicores: 10,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s 1.36 with Cilium), 2026-12-13",
	Results:           "profiles/edge-1/bench/results/2026-12-13-l480-secretfiles",
	Note: "Each node runs two small pods for secret files, about 35 MiB with what the container runtime keeps for them " +
		"and about 5 millicores while idle; with two pods' files refreshing every minute, about 40 MiB and up to 10 millicores. " +
		"Each refresh reads every mounted pod's values from OpenBao once, so its cost grows with the number of pods with secret files. " +
		"Installing it pulls about 123 MiB of images, and starting takes about a third of a core for some 15 seconds. " +
		"The driver's pod requests 70 millicores and 140 MiB (its chart's defaults), which the scheduler sets aside on each node.",
}
