package resource_test

import (
	"math"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidateBudget(t *testing.T) {
	ok := resource.BudgetSpec{
		Amount:     100,
		Thresholds: []resource.BudgetThreshold{{Percent: 80, Type: resource.ThresholdActual}, {Percent: 100, Type: resource.ThresholdForecast}},
		ChannelIDs: []string{"ch-1"},
	}
	project := []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}
	th := func(p float64, typ string) resource.BudgetThreshold {
		return resource.BudgetThreshold{Percent: p, Type: typ}
	}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		edit  func(s *resource.BudgetSpec)
		field string
	}{
		{"platform budget", nil, func(*resource.BudgetSpec) {}, ""},
		{"project budget", project, func(*resource.BudgetSpec) {}, ""},
		{"no channels", nil, func(s *resource.BudgetSpec) { s.ChannelIDs = nil }, ""},
		{"the bounds", nil, func(s *resource.BudgetSpec) {
			s.Thresholds = []resource.BudgetThreshold{th(0.01, "actual"), th(1000, "actual"), th(0.01, "forecast"), th(1000, "forecast"), th(50, "actual")}
		}, ""},
		{"owned by an Application", []resource.OwnerRef{{Kind: resource.KindApplication, ID: "a"}}, func(*resource.BudgetSpec) {}, "metadata.ownerRefs"},
		{"two owners", append(project, resource.OwnerRef{Kind: resource.KindProject, ID: "q"}), func(*resource.BudgetSpec) {}, "metadata.ownerRefs"},
		{"zero amount", nil, func(s *resource.BudgetSpec) { s.Amount = 0 }, "amount"},
		{"negative amount", nil, func(s *resource.BudgetSpec) { s.Amount = -5 }, "amount"},
		{"an amount that rounds to 0", nil, func(s *resource.BudgetSpec) { s.Amount = 1e-9 }, "amount"},
		{"one millionth", nil, func(s *resource.BudgetSpec) { s.Amount = 0.000001 }, ""},
		{"NaN amount", nil, func(s *resource.BudgetSpec) { s.Amount = math.NaN() }, "amount"},
		// Criterion 19: one to five thresholds of 0.01–1000%.
		{"no thresholds", nil, func(s *resource.BudgetSpec) { s.Thresholds = nil }, "thresholds"},
		{"a sixth threshold", nil, func(s *resource.BudgetSpec) {
			s.Thresholds = []resource.BudgetThreshold{th(10, "actual"), th(20, "actual"), th(30, "actual"), th(40, "actual"), th(50, "actual"), th(60, "actual")}
		}, "thresholds"},
		{"below 0.01%", nil, func(s *resource.BudgetSpec) { s.Thresholds[0].Percent = 0.009 }, "thresholds[0].percent"},
		{"above 1000%", nil, func(s *resource.BudgetSpec) { s.Thresholds[1].Percent = 1000.5 }, "thresholds[1].percent"},
		{"an unknown type", nil, func(s *resource.BudgetSpec) { s.Thresholds[0].Type = "projected" }, "thresholds[0].type"},
		{"a duplicate threshold", nil, func(s *resource.BudgetSpec) { s.Thresholds[1] = s.Thresholds[0] }, "thresholds[1]"},
		{"a bad channel ID", nil, func(s *resource.BudgetSpec) { s.ChannelIDs = []string{"a/b"} }, "channelIds[0]"},
		{"a channel twice", nil, func(s *resource.BudgetSpec) { s.ChannelIDs = []string{"ch-1", "ch-1"} }, "channelIds[1]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			s.Thresholds = append([]resource.BudgetThreshold(nil), ok.Thresholds...)
			tt.edit(&s)
			checkField(t, resource.ValidateBudget(resource.Metadata{OwnerRefs: tt.owner}, s), tt.field)
		})
	}
	rels := resource.BudgetRelationships(ok)
	if len(rels) != 1 || rels[0].Type != resource.EdgeDependsOn || rels[0].TargetKind != resource.KindNotificationChannel || rels[0].TargetID != "ch-1" {
		t.Errorf("relationships = %+v", rels)
	}
}
