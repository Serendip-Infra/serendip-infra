package llamacpp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Vendor is a GPU's maker, which picks the image's build.
type Vendor string

const (
	VendorNone   Vendor = ""
	VendorNVIDIA Vendor = "nvidia"
	VendorAMD    Vendor = "amd"
)

// Node resources and labels (VERSIONS.md): the device plugins' resource
// names, NVIDIA GPU Feature Discovery's memory label (MiB, per GPU), and
// AMD's node labeller's VRAM label ("16G"), current and legacy forms.
const (
	nvidiaResource  = "nvidia.com/gpu"
	amdResource     = "amd.com/gpu"
	nvidiaMemLabel  = "nvidia.com/gpu.memory"
	amdVRAMLabel    = "amd.com/gpu.vram"
	amdLegacyPrefix = "beta.amd.com/gpu.vram."
	nodesPath       = "/api/v1/nodes"
)

// Node is one node's hardware, as the tier reads it.
type Node struct {
	ai.Hardware
	Vendor Vendor
}

// ReadNodes reads every node's allocatable memory, CPU and GPUs.
func ReadNodes(ctx context.Context, c *kubernetes.Client) ([]Node, error) {
	objs, err := c.List(ctx, nodesPath)
	if err != nil {
		return nil, fmt.Errorf("llamacpp: list nodes: %w", err)
	}
	out := make([]Node, 0, len(objs))
	for _, o := range objs {
		out = append(out, nodeHardware(o))
	}
	return out, nil
}

// Best is the node a model would run on: the most GPU memory, then the
// most GPUs, then the most memory. The zero Node when there are none.
func Best(nodes []Node) Node {
	var best Node
	for i, n := range nodes {
		if i == 0 || better(n, best) {
			best = n
		}
	}
	return best
}

func better(a, b Node) bool {
	switch {
	case a.GPUMemoryBytes != b.GPUMemoryBytes:
		return a.GPUMemoryBytes > b.GPUMemoryBytes
	case a.GPUs != b.GPUs:
		return a.GPUs > b.GPUs
	}
	return a.MemoryBytes > b.MemoryBytes
}

// nodeHardware reads one node. A field it can't read stays zero, so an
// unknown GPU memory leaves the node tooSmall.
func nodeHardware(o kubernetes.Object) Node {
	var st struct {
		Allocatable map[string]string `json:"allocatable"`
	}
	_ = json.Unmarshal(o.Status, &st)
	var n Node
	n.MemoryBytes = bytesQuantity(st.Allocatable["memory"])
	n.CPUMillis = cpuMillis(st.Allocatable["cpu"])
	labels := o.Metadata.Labels
	switch {
	case count(st.Allocatable[nvidiaResource]) > 0:
		n.Vendor, n.GPUs = VendorNVIDIA, count(st.Allocatable[nvidiaResource])
		if mib, err := strconv.ParseInt(labels[nvidiaMemLabel], 10, 64); err == nil && mib > 0 {
			n.GPUMemoryBytes = mib << 20
		}
	case count(st.Allocatable[amdResource]) > 0:
		n.Vendor, n.GPUs = VendorAMD, count(st.Allocatable[amdResource])
		n.GPUMemoryBytes = amdVRAM(labels)
	}
	return n
}

// amdVRAM reads "amd.com/gpu.vram=16G", or the legacy
// "beta.amd.com/gpu.vram.16G" key; zero when neither parses.
func amdVRAM(labels map[string]string) int64 {
	if v := vramSize(labels[amdVRAMLabel]); v > 0 {
		return v
	}
	var best int64
	for k := range labels {
		if size, ok := strings.CutPrefix(k, amdLegacyPrefix); ok {
			best = max(best, vramSize(size))
		}
	}
	return best
}

// vramSize reads the AMD labeller's size, where "16G" means 16 GiB (a
// card's memory), not a Kubernetes decimal 16G.
func vramSize(s string) int64 {
	if g, ok := strings.CutSuffix(strings.TrimSpace(s), "G"); ok {
		s = g + "Gi"
	}
	return bytesQuantity(s)
}

func count(q string) int {
	n, err := strconv.Atoi(strings.TrimSpace(q))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// bytesQuantity parses a Kubernetes memory quantity ("16301340Ki",
// "8Gi", "512M", "1e9"). Zero when it can't.
func bytesQuantity(q string) int64 {
	q = strings.TrimSpace(q)
	if q == "" {
		return 0
	}
	units := []struct {
		suffix string
		mult   float64
	}{
		{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
		{"k", 1e3}, {"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
	}
	mult := 1.0
	for _, u := range units {
		if num, ok := strings.CutSuffix(q, u.suffix); ok {
			q, mult = num, u.mult
			break
		}
	}
	v, err := strconv.ParseFloat(q, 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(v * mult)
}

// cpuMillis parses "4", "3500m" or "0.5".
func cpuMillis(q string) int64 {
	q = strings.TrimSpace(q)
	if m, ok := strings.CutSuffix(q, "m"); ok {
		n, err := strconv.ParseInt(m, 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		return n
	}
	v, err := strconv.ParseFloat(q, 64)
	if err != nil || v < 0 {
		return 0
	}
	return int64(v * 1000)
}
