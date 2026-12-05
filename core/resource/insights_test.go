package resource_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidateInsightsSettings(t *testing.T) {
	ok := resource.InsightsSettingsSpec{
		Currency: "LKR", KWhPrice: 0.20,
		NodeWatts:        map[string]float64{"6f1c2a8e-1b7d-4f7e-9a51-0c2d3e4f5a6b": 15},
		CPUWeightPercent: 60, CompleteCoveragePercent: 90, MinForecastHours: 48, DeployReadyMinutes: 20,
	}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		edit  func(s *resource.InsightsSettingsSpec)
		field string
	}{
		{"valid", nil, func(*resource.InsightsSettingsSpec) {}, ""},
		{"empty: every default", nil, func(s *resource.InsightsSettingsSpec) { *s = resource.InsightsSettingsSpec{} }, ""},
		{"the defaults spelled out", nil, func(s *resource.InsightsSettingsSpec) { *s = resource.DefaultInsightsSettingsSpec() }, ""},
		{"owned", []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}, func(*resource.InsightsSettingsSpec) {}, "metadata.ownerRefs"},
		{"lower-case currency", nil, func(s *resource.InsightsSettingsSpec) { s.Currency = "eur" }, "currency"},
		{"a symbol, not a code", nil, func(s *resource.InsightsSettingsSpec) { s.Currency = "$" }, "currency"},
		{"four letters", nil, func(s *resource.InsightsSettingsSpec) { s.Currency = "EURO" }, "currency"},
		{"negative kWh price", nil, func(s *resource.InsightsSettingsSpec) { s.KWhPrice = -0.1 }, "kWhPrice"},
		{"NaN kWh price", nil, func(s *resource.InsightsSettingsSpec) { s.KWhPrice = math.NaN() }, "kWhPrice"},
		{"under a milliwatt", nil, func(s *resource.InsightsSettingsSpec) { s.NodeWatts = map[string]float64{"uid-1": 0.0004} }, "nodeWatts[uid-1]"},
		{"zero watts", nil, func(s *resource.InsightsSettingsSpec) { s.NodeWatts = map[string]float64{"uid-1": 0} }, "nodeWatts[uid-1]"},
		{"too many watts", nil, func(s *resource.InsightsSettingsSpec) { s.NodeWatts = map[string]float64{"uid-1": 1e6} }, "nodeWatts[uid-1]"},
		{"not a UID key", nil, func(s *resource.InsightsSettingsSpec) { s.NodeWatts = map[string]float64{"a/b": 15} }, "nodeWatts[a/b]"},
		{"weight 100: memory free", nil, func(s *resource.InsightsSettingsSpec) { s.CPUWeightPercent = 100 }, "cpuWeightPercent"},
		{"negative weight", nil, func(s *resource.InsightsSettingsSpec) { s.CPUWeightPercent = -1 }, "cpuWeightPercent"},
		{"coverage over 100", nil, func(s *resource.InsightsSettingsSpec) { s.CompleteCoveragePercent = 101 }, "completeCoveragePercent"},
		{"forecast minimum past the lookback", nil, func(s *resource.InsightsSettingsSpec) { s.MinForecastHours = 28*24 + 1 }, "minForecastHours"},
		{"deadline over a day", nil, func(s *resource.InsightsSettingsSpec) { s.DeployReadyMinutes = 24*60 + 1 }, "deployReadyMinutes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			tt.edit(&s)
			err := resource.ValidateInsightsSettings(resource.Metadata{OwnerRefs: tt.owner}, s)
			checkField(t, err, tt.field)
			if err != nil && !errors.Is(err, resource.ErrValidation) {
				t.Errorf("err = %v, want an ErrValidation", err)
			}
		})
	}
}

// TestInsightsSettingsDefaults pins the spec's defaults (50/50, 95%, 24 h,
// 15 min), and that a zero field means its default.
func TestInsightsSettingsDefaults(t *testing.T) {
	d := resource.DefaultInsightsSettingsSpec()
	if d.CPUWeightPercent != 50 || d.CompleteCoveragePercent != 95 || d.MinForecastHours != 24 || d.DeployReadyMinutes != 15 {
		t.Errorf("defaults = %+v", d)
	}
	var zero resource.InsightsSettingsSpec
	for name, s := range map[string]resource.InsightsSettingsSpec{"spelled out": d, "zero": zero} {
		if got := s.Pricing(); got != (cost.Settings{CPUWeightPercent: 50}) {
			t.Errorf("%s: pricing = %+v", name, got)
		}
		if got := s.Quality(); got != cost.DefaultQualitySettings {
			t.Errorf("%s: quality = %+v", name, got)
		}
		if got := s.DeployReadyDeadline(); got != 15*time.Minute {
			t.Errorf("%s: deadline = %v", name, got)
		}
	}
	s := resource.InsightsSettingsSpec{KWhPrice: 0.2, NodeWatts: map[string]float64{"u": 15.5}, CPUWeightPercent: 70}
	if got := s.Pricing(); got != (cost.Settings{CPUWeightPercent: 70, KWhPrice: 200_000}) {
		t.Errorf("pricing = %+v", got)
	}
	if s.MilliWatts("u") != 15_500 || s.MilliWatts("other") != 0 {
		t.Errorf("milliwatts = %d, %d", s.MilliWatts("u"), s.MilliWatts("other"))
	}
}

func TestToMicro(t *testing.T) {
	for in, want := range map[float64]cost.Micro{0: 0, 41.20: 41_200_000, 37.85: 37_850_000, 0.1234565: 123_457, 1e9: 1e15} {
		if got := resource.ToMicro(in); got != want {
			t.Errorf("ToMicro(%v) = %d, want %d", in, got, want)
		}
	}
}
