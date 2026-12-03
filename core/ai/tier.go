package ai

// Tier says whether a local model is worth offering on the cluster's
// hardware (spec 029, plan decision 14, the user's choice after T001).
type Tier string

const (
	// TierFitsUseful: a GPU with at least MinUsefulGPUMemory free. The
	// local-model package is offered.
	TierFitsUseful Tier = "fitsUseful"
	// TierTooSmall: everything else, CPU-only nodes included (T001
	// measured the best small model at 24–28 minutes per investigation
	// on T470-class CPUs). The package isn't offered; a person uses the
	// Claude Code plugin, a LAN endpoint, or connects one by hand.
	TierTooSmall Tier = "tooSmall"
)

// MinUsefulGPUMemory is the free GPU memory a useful local model needs:
// a 4B-class model at Q4_K_M (about 5–5.4 GB) plus a 16k context.
const MinUsefulGPUMemory int64 = 6 << 30

// Hardware is the best node's free resources, as the platform reads
// them. A field that can't be read is zero.
type Hardware struct {
	// MemoryBytes is free (allocatable) memory.
	MemoryBytes int64 `json:"memoryBytes"`
	// CPUMillis is allocatable CPU, in millicores.
	CPUMillis int64 `json:"cpuMillis"`
	// GPUs is the node's GPU count.
	GPUs int `json:"gpus"`
	// GPUMemoryBytes is the largest single GPU's free memory; zero when
	// unknown.
	GPUMemoryBytes int64 `json:"gpuMemoryBytes"`
}

// TierFor is the tier for the given hardware. Only GPU memory decides it
// today; memory and cores are read so the readiness entry can show them,
// and so a CPU tier can come back if a future model makes one useful.
func TierFor(h Hardware) Tier {
	if h.GPUs > 0 && h.GPUMemoryBytes >= MinUsefulGPUMemory {
		return TierFitsUseful
	}
	return TierTooSmall
}
