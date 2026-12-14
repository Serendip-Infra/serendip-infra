package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// obsOnly is an observability provider with neither flows nor traffic.
type obsOnly struct{}

func (obsOnly) SearchLogs(context.Context, []reconcile.LogTarget, reconcile.LogQuery) (reconcile.LogPage, error) {
	return reconcile.LogPage{}, nil
}
func (obsOnly) BuildLogs(context.Context, resource.Build, reconcile.LogQuery) (reconcile.LogPage, error) {
	return reconcile.LogPage{}, nil
}
func (obsOnly) Metrics(context.Context, reconcile.LogTarget, reconcile.MetricsQuery) (reconcile.Metrics, error) {
	return reconcile.Metrics{}, nil
}
func (obsOnly) EvaluateCondition(context.Context, reconcile.LogTarget, resource.AlertCondition, time.Duration) (reconcile.ConditionValue, error) {
	return reconcile.ConditionValue{}, nil
}

// obsFlows keeps flows and traffic.
type obsFlows struct{ obsOnly }

func (obsFlows) Flows(context.Context, []reconcile.LogTarget, reconcile.FlowQuery) (reconcile.FlowPage, error) {
	return reconcile.FlowPage{Flows: []reconcile.Flow{{Count: 1}}}, nil
}
func (obsFlows) Traffic(context.Context, []reconcile.LogTarget, time.Time, time.Time) ([]reconcile.TrafficEdge, error) {
	return []reconcile.TrafficEdge{{From: "a", To: "b"}}, nil
}

// The lazy handle forwards flows and traffic (spec 025 T009): not ready
// before it's set, not collected by a provider without them.
func TestLazyObservability_FlowsAndTraffic(t *testing.T) {
	ctx := context.Background()
	var l lazyObservability
	if _, err := l.Flows(ctx, nil, reconcile.FlowQuery{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("unset flows: %v", err)
	}
	l.set(obsOnly{})
	if _, err := l.Flows(ctx, nil, reconcile.FlowQuery{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("flows without a reader: %v", err)
	}
	if _, err := l.Traffic(ctx, nil, time.Time{}, time.Time{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("traffic without a reader: %v", err)
	}
	l.set(obsFlows{})
	if p, err := l.Flows(ctx, nil, reconcile.FlowQuery{}); err != nil || len(p.Flows) != 1 {
		t.Errorf("flows: %v %v", p, err)
	}
	if e, err := l.Traffic(ctx, nil, time.Time{}, time.Time{}); err != nil || len(e) != 1 {
		t.Errorf("traffic: %v %v", e, err)
	}
}

// obsUsage stores the pods' use.
type obsUsage struct{ obsOnly }

func (obsUsage) UsageByWorkload(context.Context, []reconcile.WorkloadKey, time.Time, time.Time) (map[reconcile.WorkloadKey]cost.Quantities, error) {
	return map[reconcile.WorkloadKey]cost.Quantities{{ComponentID: "c"}: {CPUMilli: 1}}, nil
}

// The lazy handle forwards the use read (spec 030 T011) like flows.
func TestLazyObservability_Usage(t *testing.T) {
	ctx := context.Background()
	var l lazyObservability
	if _, err := l.UsageByWorkload(ctx, nil, time.Time{}, time.Time{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("unset: %v", err)
	}
	l.set(obsOnly{})
	if _, err := l.UsageByWorkload(ctx, nil, time.Time{}, time.Time{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("without a reader: %v", err)
	}
	l.set(obsUsage{})
	if u, err := l.UsageByWorkload(ctx, nil, time.Time{}, time.Time{}); err != nil || len(u) != 1 {
		t.Errorf("use: %v %v", u, err)
	}
}

// obsPlatform reads the platform's own logs.
type obsPlatform struct{ obsOnly }

func (obsPlatform) SearchPlatformLogs(_ context.Context, src reconcile.PlatformLogSource, _ reconcile.LogQuery) (reconcile.LogPage, error) {
	return reconcile.LogPage{Lines: []reconcile.StoredLogLine{{Instance: src.Instance}}}, nil
}

// The lazy handle forwards the platform's own logs (spec 036 T011): not
// ready before it's set, not collected by a provider without them.
func TestLazyObservability_PlatformLogs(t *testing.T) {
	ctx := context.Background()
	src := reconcile.PlatformLogSource{Instance: "pod-0"}
	var l lazyObservability
	if _, err := l.SearchPlatformLogs(ctx, src, reconcile.LogQuery{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("unset: %v", err)
	}
	l.set(obsOnly{})
	if _, err := l.SearchPlatformLogs(ctx, src, reconcile.LogQuery{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("without a searcher: %v", err)
	}
	l.set(obsPlatform{})
	if p, err := l.SearchPlatformLogs(ctx, src, reconcile.LogQuery{}); err != nil || len(p.Lines) != 1 || p.Lines[0].Instance != "pod-0" {
		t.Errorf("forwarded: %+v %v", p, err)
	}
}
