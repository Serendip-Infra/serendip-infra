package provider_test

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/provider"
)

func TestRequirementsValidate(t *testing.T) {
	ok := provider.Requirements{IdleMemoryMiB: 46, IdleCPUMillicores: 10, PeakMemoryMiB: 300, PeakCPUMillicores: 1600,
		MeasuredOn: "edge-1, 2026-10-30", Results: "profiles/edge-1/bench/results/x"}
	for _, tc := range []struct {
		name  string
		edit  func(*provider.Requirements)
		valid bool
	}{
		{"measured", func(*provider.Requirements) {}, true},
		{"zero value", func(r *provider.Requirements) { *r = provider.Requirements{} }, false},
		{"negative", func(r *provider.Requirements) { r.IdleCPUMillicores = -1 }, false},
		{"peak below idle", func(r *provider.Requirements) { r.PeakMemoryMiB = 10 }, false},
		{"no place", func(r *provider.Requirements) { r.MeasuredOn = "" }, false},
		{"no results", func(r *provider.Requirements) { r.Results = "" }, false},
		{"disk stated", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 120, RetentionDays: 3, BudgetMiB: 8192}
		}, true},
		{"disk empty", func(r *provider.Requirements) { r.Disk = &provider.DiskRequirements{} }, false},
		{"disk without growth", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{RetentionDays: 3, BudgetMiB: 8192}
		}, false},
		{"disk without retention", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 120, BudgetMiB: 8192}
		}, false},
		{"disk without budget", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 120, RetentionDays: 3}
		}, false},
		{"disk negative growth", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: -1, RetentionDays: 3, BudgetMiB: 8192}
		}, false},
		{"disk negative retention", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 120, RetentionDays: -3, BudgetMiB: 8192}
		}, false},
		{"disk negative budget", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 120, RetentionDays: 3, BudgetMiB: -1}
		}, false},
		// A size limit can stop data before its retention ends, so a budget
		// below growth times retention is allowed (plan 023 decision 8).
		{"disk budget below growth times retention", func(r *provider.Requirements) {
			r.Disk = &provider.DiskRequirements{GrowthMiBPerDay: 1000, RetentionDays: 3, BudgetMiB: 2048}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ok
			tc.edit(&r)
			if err := r.Validate(); (err == nil) != tc.valid {
				t.Errorf("Validate() = %v, want valid %v", err, tc.valid)
			}
		})
	}
}

func TestTotal(t *testing.T) {
	a := &provider.Requirements{IdleMemoryMiB: 10, IdleCPUMillicores: 2}
	b := &provider.Requirements{IdleMemoryMiB: 5, IdleCPUMillicores: 1}
	if m, c := provider.Total(a, nil, b); m != 15 || c != 3 {
		t.Errorf("Total = %d, %d", m, c)
	}
	if m, c := provider.Total(); m != 0 || c != 0 {
		t.Errorf("Total() = %d, %d", m, c)
	}
}
