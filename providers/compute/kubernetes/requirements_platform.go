package kubernetes

import "github.com/serendip-infra/serendip-infra/core/provider"

// ClusterRequirements is this always-on provider's measured cost (spec 033 T005, RP-037):
// what setup adds up to show how much memory a machine has left for
// packages and apps. "Peak" is the highest sample while idle; nothing
// measured it under load.
var ClusterRequirements = &provider.Requirements{
	IdleMemoryMiB:     1483,
	IdleCPUMillicores: 360,
	PeakMemoryMiB:     1507,
	PeakCPUMillicores: 466,
	MeasuredOn:        "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s 1.36 with Cilium), 2026-11-29, idle",
	Results:           "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note:              "Kubernetes itself: K3s's system pods (CoreDNS, metrics-server, local-path storage) and the node's own use outside pods (kubelet, container runtime, system), without Traefik, which Serendip turns off (spec 037).",
}
