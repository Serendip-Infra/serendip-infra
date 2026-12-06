package openchoreo

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// usageVector is a vector answer with one sample per (component,
// environment) label pair.
func usageVector(values map[[2]string]string) string {
	var parts []string
	for k, v := range values {
		parts = append(parts, fmt.Sprintf(`{"metric":{"label_openchoreo_dev_component":%q,"label_openchoreo_dev_environment":%q},"value":[1796000000,%q]}`, k[0], k[1], v))
	}
	return `{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(parts, ",") + `]}}`
}

func TestUsageByWorkload(t *testing.T) {
	a := reconcile.WorkloadKey{ComponentID: "comp-a", EnvironmentID: "env-dev"}
	b := reconcile.WorkloadKey{ComponentID: "comp-b", EnvironmentID: "env-dev"}
	gone := reconcile.WorkloadKey{ComponentID: "comp-gone", EnvironmentID: "env-dev"}
	cpuOnly := reconcile.WorkloadKey{ComponentID: "comp-c", EnvironmentID: "env-dev"}
	nan := reconcile.WorkloadKey{ComponentID: "comp-n", EnvironmentID: "env-dev"}
	label := func(k reconcile.WorkloadKey) [2]string {
		return [2]string{componentObjectName(k.ComponentID), environmentObjectName(k.EnvironmentID)}
	}
	f := &fakeObserver{promAnswer: func(_ string, q url.Values) string {
		if strings.HasPrefix(q.Get("query"), "sum_over_time(") {
			// Memory: the working set summed at each minute.
			return usageVector(map[[2]string]string{label(a): "6442450944", label(b): "60", label(nan): "NaN", {"cmp-other", "env-other"}: "1"})
		}
		// CPU: core-seconds; b used nothing.
		return usageVector(map[[2]string]string{label(a): "360.0004", label(b): "0", label(cpuOnly): "5", label(nan): "1", {"cmp-other", "env-other"}: "9"})
	}}
	p := newTestProvider(t, f)
	from := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	got, err := p.UsageByWorkload(context.Background(), []reconcile.WorkloadKey{a, b, gone, cpuOnly, nan}, from, from.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := map[reconcile.WorkloadKey]cost.Quantities{
		a: {CPUMilli: 360000, MemoryBytes: 6442450944 * 60},
		b: {CPUMilli: 0, MemoryBytes: 3600},
	}
	if len(got) != len(want) || got[a] != want[a] || got[b] != want[b] {
		t.Errorf("use = %+v, want %+v (gone, half-read and other workloads absent)", got, want)
	}

	// Two queries, at the window's end, over exactly the window.
	if len(f.promQueries) != 2 {
		t.Fatalf("%d queries, want 2 (one grouped read each)", len(f.promQueries))
	}
	for _, q := range f.promQueries {
		if q.Get("time") != fmt.Sprintf("%d.000", from.Add(time.Hour).Unix()) {
			t.Errorf("time = %q, want the window's end", q.Get("time"))
		}
	}
	cpu, mem := f.promQueries[0].Get("query"), f.promQueries[1].Get("query")
	for _, s := range []string{
		`sum by (label_openchoreo_dev_component, label_openchoreo_dev_environment) (increase(container_cpu_usage_seconds_total{container!="",container!="POD"}[3600s])`,
		`kube_pod_labels{label_openchoreo_dev_component!="",label_openchoreo_dev_environment!=""}[3600s]`,
	} {
		if !strings.Contains(cpu, s) {
			t.Errorf("cpu query lacks %s:\n%s", s, cpu)
		}
	}
	// The memory subquery joins the labels at each step, not over the
	// window (60 scans of an hour).
	if !strings.HasPrefix(mem, "sum_over_time((") || !strings.HasSuffix(mem, "[3600s:60s])") || !strings.Contains(mem, "container_memory_working_set_bytes") ||
		strings.Contains(mem, "max_over_time(kube_pod_labels") || !strings.Contains(mem, `(kube_pod_labels{label_openchoreo_dev_component!="",label_openchoreo_dev_environment!=""})`) {
		t.Errorf("memory query = %s", mem)
	}
}

func TestUsageByWorkload_Refusals(t *testing.T) {
	f := &fakeObserver{promAnswer: func(string, url.Values) string {
		return `{"status":"success","data":{"resultType":"vector","result":[]}}`
	}}
	p := newTestProvider(t, f)
	from := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	k := []reconcile.WorkloadKey{{ComponentID: "c", EnvironmentID: "e"}}
	for _, to := range []time.Time{from, from.Add(30 * time.Second), from.Add(time.Hour + time.Millisecond)} {
		if _, err := p.UsageByWorkload(context.Background(), k, from, to); err == nil {
			t.Errorf("window %s: want an error", to.Sub(from))
		}
	}
	if got, err := p.UsageByWorkload(context.Background(), nil, from, from.Add(time.Hour)); err != nil || len(got) != 0 || len(f.promQueries) != 0 {
		t.Errorf("no keys = %v, %v, %d queries; want nothing read", got, err, len(f.promQueries))
	}
	// A negative reading is refused, not stored.
	f.promAnswer = func(string, url.Values) string {
		return usageVector(map[[2]string]string{{componentObjectName("c"), environmentObjectName("e")}: "-1"})
	}
	if _, err := p.UsageByWorkload(context.Background(), k, from, from.Add(time.Hour)); err == nil {
		t.Error("negative use: want an error")
	}
}
