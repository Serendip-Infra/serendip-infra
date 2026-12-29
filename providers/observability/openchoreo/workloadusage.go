package openchoreo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// The Deployments' measured use for the cost analysis (specs/030 plan
// decision 9): one grouped query for CPU and one for memory, straight to
// the metrics store, rather than the adapter's per-Component reads.
//
// Pods are grouped by their openchoreo.dev/component and
// openchoreo.dev/environment labels (on kube_pod_labels through
// kube-state-metrics' label allowlist, prometheus-values.yaml). Their
// values are the object names derived from Serendip IDs
// (componentObjectName, environmentObjectName; spec 030 T009), so no
// platform UIDs are looked up, and a Deployment deleted since still
// matches.
//
//   - CPU: the increase of each container's usage counter over the
//     window, in core-seconds. A pod that ran part of the window counts
//     only that part.
//   - Memory: the working set, integrated over the window at
//     usageMemoryStep. A gone container's series is marked stale at the
//     next scrape, so it stops counting then.

const (
	// usagePodLabels is each pod's two labels over the window; max by
	// keeps it one series per pod, so the join is many-to-one. A pod
	// whose labels changed within the window would be two, and the query
	// fails (RP-154).
	usagePodLabels = `max by (namespace, pod, label_openchoreo_dev_component, label_openchoreo_dev_environment) ` +
		`(max_over_time(kube_pod_labels{label_openchoreo_dev_component!="",label_openchoreo_dev_environment!=""}[%[1]ds]))`
	// usagePodLabelsNow is the same at one instant, for each step of the
	// memory subquery: scanning the window's labels at every step would
	// read them 60 times.
	usagePodLabelsNow = `max by (namespace, pod, label_openchoreo_dev_component, label_openchoreo_dev_environment) ` +
		`(kube_pod_labels{label_openchoreo_dev_component!="",label_openchoreo_dev_environment!=""})`
	usageJoin = ` * on (namespace, pod) group_left (label_openchoreo_dev_component, label_openchoreo_dev_environment) `
	usageBy   = `sum by (label_openchoreo_dev_component, label_openchoreo_dev_environment) `

	// usageCPUQuery is core-seconds over the %[1]d-second window.
	// increase() extrapolates at a pod's first and last scrape, so a pod
	// that started or stopped within the window is counted to within a
	// scrape interval: good enough for use shown beside requests, never
	// charged.
	usageCPUQuery = usageBy + `(increase(container_cpu_usage_seconds_total{container!="",container!="POD"}[%[1]ds])` +
		usageJoin + usagePodLabels + `)`
	// usageMemoryQuery is the sum of working-set bytes at each
	// usageMemoryStep over the window; times the step, byte-seconds.
	usageMemoryQuery = `sum_over_time((` + usageBy + `(container_memory_working_set_bytes{container!="",container!="POD"}` +
		usageJoin + usagePodLabelsNow + `))[%[1]ds:%[2]ds])`

	usageMemoryStep = time.Minute
)

var _ reconcile.UsageReader = (*Provider)(nil)

// UsageByWorkload reads keys' measured use over [from, to). See
// reconcile.UsageReader.
func (p *Provider) UsageByWorkload(ctx context.Context, keys []reconcile.WorkloadKey, from, to time.Time) (map[reconcile.WorkloadKey]cost.Quantities, error) {
	window := to.Sub(from)
	if window < usageMemoryStep || window%time.Second != 0 {
		return nil, fmt.Errorf("openchoreo observability: usage window %s: must be whole seconds, at least %s", window, usageMemoryStep)
	}
	if len(keys) == 0 {
		return map[reconcile.WorkloadKey]cost.Quantities{}, nil
	}
	byLabels := make(map[[2]string]reconcile.WorkloadKey, len(keys))
	for _, k := range keys {
		byLabels[[2]string{p.scopes.componentName(k.ComponentID), p.scopes.environmentName(k.EnvironmentID)}] = k
	}
	secs := int64(window / time.Second)
	cpu, err := p.prometheus.vector(ctx, fmt.Sprintf(usageCPUQuery, secs), to)
	if err != nil {
		return nil, fmt.Errorf("openchoreo observability: cpu use: %w", err)
	}
	mem, err := p.prometheus.vector(ctx, fmt.Sprintf(usageMemoryQuery, secs, int64(usageMemoryStep/time.Second)), to)
	if err != nil {
		return nil, fmt.Errorf("openchoreo observability: memory use: %w", err)
	}
	cpuUse, err := usageValues(cpu, byLabels, 1000)
	if err != nil {
		return nil, fmt.Errorf("openchoreo observability: cpu use: %w", err)
	}
	memUse, err := usageValues(mem, byLabels, usageMemoryStep.Seconds())
	if err != nil {
		return nil, fmt.Errorf("openchoreo observability: memory use: %w", err)
	}
	// A workload counts only with both readings: one missing is "not
	// measured", never a use of 0.
	out := make(map[reconcile.WorkloadKey]cost.Quantities, len(cpuUse))
	for k, c := range cpuUse {
		if m, ok := memUse[k]; ok {
			out[k] = cost.Quantities{CPUMilli: c, MemoryBytes: m}
		}
	}
	return out, nil
}

// usageValues maps samples to keys by their labels, each times scale,
// rounded. Unknown label pairs and non-finite values are skipped; a
// negative value is an error.
func usageValues(ss []sample, byLabels map[[2]string]reconcile.WorkloadKey, scale float64) (map[reconcile.WorkloadKey]int64, error) {
	out := make(map[reconcile.WorkloadKey]int64, len(ss))
	for _, s := range ss {
		k, ok := byLabels[[2]string{s.labels["label_openchoreo_dev_component"], s.labels["label_openchoreo_dev_environment"]}]
		if !ok || math.IsNaN(s.value) || math.IsInf(s.value, 0) {
			continue
		}
		if s.value < 0 {
			return nil, errors.New("the metrics store answered a negative use")
		}
		out[k] = int64(math.Round(s.value * scale))
	}
	return out, nil
}
