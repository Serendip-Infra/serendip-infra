package longhorn

import "github.com/serendip-infra/serendip-infra/core/provider"

// Requirements is the package's cost per node: the highest of the three
// nodes in its trial (spec 032 T002), which missed the marks set for it
// (400 MiB and 3% of 4 threads); the user kept the package (RP-241). The
// peak is that plus what its pods took beyond their own idle on the worst
// node while 8 GiB were written to a volume and one of its copies was made
// again (T015): 72 MiB and 1222 millicores.
var Requirements = &provider.Requirements{
	IdleMemoryMiB:     506,
	IdleCPUMillicores: 180, // 4.5% of 4 threads
	PeakMemoryMiB:     578,
	PeakCPUMillicores: 1402,
	MeasuredOn:        "three Google Cloud VMs (e2-standard-2: 2 vCPUs, 8 GB), 2026-12-19 and 2026-12-20",
	Results:           "profiles/small-3/bench/longhorn",
	Note: "Every node pays this, whether or not an app uses replicated storage: up to 506 MiB of memory and 4.5% of a 4-thread CPU while idle, " +
		"more than Serendip's own marks for it (400 MiB and 3%). It needs 3 ready nodes, and a topology plan you apply after installing it sets each one up. " +
		"Every write goes over the network to a second node, so it's slower than local storage. It isn't a backup.",
}
