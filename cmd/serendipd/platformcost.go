package main

import (
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/providers/application/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/compute/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/networking/cilium"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
)

// serendipdRequirements is serendipd's own measured cost on the host, from
// the same L480 run as the providers' (spec 033 T005). "Peak" is the
// highest idle sample; nothing measured it under load.
var serendipdRequirements = &provider.Requirements{
	IdleMemoryMiB: 28, IdleCPUMillicores: 1, PeakMemoryMiB: 29, PeakCPUMillicores: 2,
	MeasuredOn: "the L480 (ThinkPad L480, i5-8250U, 8 GB; K3s 1.36 with Cilium), 2026-11-29, idle",
	Results:    "profiles/edge-1/bench/results/2026-11-29-l480-packages/run1",
	Note:       "serendipd's resident memory on the host, outside the cluster.",
}

// platformRequirements is what the always-on platform costs on its primary
// machine, by capability: the providers serendipd wires and serendipd
// itself. Storage's local-path provisioner is part of compute's figure.
// The CNI is measured as Cilium; with another one this is an estimate.
func platformRequirements() map[string]*provider.Requirements {
	return map[string]*provider.Requirements{
		capCompute:     kubernetes.ClusterRequirements,
		capNetworking:  cilium.Requirements,
		capSecrets:     openbao.PlatformRequirements,
		capAppPlatform: openchoreo.PlatformRequirements,
		capGateway:     kgateway.Requirements,
		capIdentity:    thunderid.Requirements,
		"serendipd":    serendipdRequirements,
	}
}

// platformIdle is the platform's idle memory and CPU on its primary machine,
// as measured on one L480 node: a projection for other hardware, not a
// guarantee.
func platformIdle() (memoryMiB, cpuMillicores int) {
	rs := platformRequirements()
	list := make([]*provider.Requirements, 0, len(rs))
	for _, r := range rs {
		list = append(list, r)
	}
	return provider.Total(list...)
}
