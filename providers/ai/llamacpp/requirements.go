package llamacpp

import "github.com/serendip-infra/serendip-infra/core/provider"

// Requirements is the package's measured cost, which the package
// catalogue points at (plan decision 14). As for the other packages
// (RP-046), the figures are the node's use beyond the same node without
// the package.
//
// Measured on the desktop's kind with the CPU build, the only build that
// runs without a GPU (2026-12-03; RP-142): loaded and idle +2.86 GiB, at
// a 10k-token prompt's peak +2.88 GiB and 2.8 cores, and after the idle
// unload +1.04 GiB (the model file's pages the kernel keeps count at the
// node). A GPU build keeps the weights in GPU memory, so its host figures
// should be lower; they're measured when a GPU node exists.
var Requirements = &provider.Requirements{
	IdleMemoryMiB:     1070,
	IdleCPUMillicores: 10,
	PeakMemoryMiB:     2960,
	PeakCPUMillicores: 2850,
	MeasuredOn:        "the desktop's kind (serendip-t018, Docker VM 7.76 GiB, Ryzen 7 7840HS), CPU build, 2026-12-03",
	Results:           "profiles/edge-1/bench/results/2026-12-03-spec029-llamacpp-kind",
	Note: "Needs a GPU with 6 GiB free; offered nowhere else. With the model unloaded (after 10 idle minutes) it adds about 1 GiB to the node; " +
		"while it works, about 2.9 GiB and up to ~3 cores on CPU (less host memory on a GPU, where the weights live). " +
		"It keeps a 10 GiB volume for the 5.4 GB model, downloaded on first start, and wakes in about 12 seconds.",
}
