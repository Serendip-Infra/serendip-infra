package resource_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func incidentSpec(status resource.IncidentState) resource.IncidentSpec {
	return resource.IncidentSpec{Title: "web is failing", Severity: resource.IncidentMedium, Status: status}
}

func TestValidateIncident(t *testing.T) {
	proj := []resource.OwnerRef{{Kind: resource.KindProject, ID: "0190d1c0-0000-7000-8000-00000000aaaa"}}
	long := strings.Repeat("x", resource.MaxIncidentTextLen+1)
	tests := []struct {
		name   string
		owners []resource.OwnerRef
		mutate func(*resource.IncidentSpec)
		field  string // "" means valid
	}{
		{"in a Project", proj, func(*resource.IncidentSpec) {}, ""},
		{"platform", nil, func(*resource.IncidentSpec) {}, ""},
		{"owned by an Application", []resource.OwnerRef{{Kind: resource.KindApplication, ID: "a"}}, func(*resource.IncidentSpec) {}, "metadata.ownerRefs"},
		{"no title", proj, func(s *resource.IncidentSpec) { s.Title = "  " }, "title"},
		{"title too long", proj, func(s *resource.IncidentSpec) { s.Title = strings.Repeat("t", 201) }, "title"},
		{"control character", proj, func(s *resource.IncidentSpec) { s.Title = "a\x07b" }, "title"},
		{"description too long", proj, func(s *resource.IncidentSpec) { s.Description = long }, "description"},
		{"alert severity", proj, func(s *resource.IncidentSpec) { s.Severity = "critical" }, "severity"},
		{"unknown status", proj, func(s *resource.IncidentSpec) { s.Status = "open" }, "status"},
		{"unknown classification", proj, func(s *resource.IncidentSpec) { s.Classification = "fine" }, "classification"},
		{"affected Secret", proj, func(s *resource.IncidentSpec) {
			s.Affected = []resource.Scope{{Kind: resource.KindSecret, ID: "0190d1c0-0000-7000-8000-00000000bbbb"}}
		}, "affected[0]"},
		{"affected Component", proj, func(s *resource.IncidentSpec) {
			s.Affected = []resource.Scope{{Kind: resource.KindComponent, ID: "0190d1c0-0000-7000-8000-00000000bbbb"}}
		}, ""},
		{"too many actions", proj, func(s *resource.IncidentSpec) {
			s.Postmortem = &resource.Postmortem{Actions: make([]resource.PostmortemAction, resource.MaxPostmortemActions+1)}
			for i := range s.Postmortem.Actions {
				s.Postmortem.Actions[i].Text = "do it"
			}
		}, "postmortem.actions"},
		{"empty action", proj, func(s *resource.IncidentSpec) {
			s.Postmortem = &resource.Postmortem{Actions: []resource.PostmortemAction{{}}}
		}, "postmortem.actions[0].text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := incidentSpec(resource.IncidentNew)
			tt.mutate(&s)
			err := resource.ValidateIncident(resource.Metadata{OwnerRefs: tt.owners}, s)
			if tt.field == "" {
				if err != nil {
					t.Fatalf("ValidateIncident() = %v, want nil", err)
				}
				return
			}
			var fe resource.FieldErrors
			if !errors.As(err, &fe) || !errors.Is(err, resource.ErrValidation) {
				t.Fatalf("ValidateIncident() = %v, want field errors", err)
			}
			for _, f := range fe {
				if f.Field == tt.field {
					return
				}
			}
			t.Errorf("errors = %v, want one for %s", fe, tt.field)
		})
	}
}

// Every lifecycle rule (plan decision 2), allowed and refused.
func TestValidateIncidentTransition(t *testing.T) {
	resolution := &resource.IncidentResolution{Summary: "rolled back"}
	override := &resource.IncidentResolution{Summary: "rolled back", OverrideReason: "the rule lags"}
	pm := &resource.Postmortem{Summary: "a bad release", RootCause: "pool too small"}
	spec := func(st resource.IncidentState, f func(*resource.IncidentSpec)) resource.IncidentSpec {
		s := incidentSpec(st)
		if f != nil {
			f(&s)
		}
		return s
	}
	tests := []struct {
		name   string
		before *resource.IncidentSpec
		after  resource.IncidentSpec
		firing bool
		field  string // "" means allowed
	}{
		{"create new", nil, spec(resource.IncidentNew, nil), false, ""},
		{"create active", nil, spec(resource.IncidentActive, nil), false, ""},
		{"create resolved", nil, spec(resource.IncidentResolved, nil), false, "status"},
		{"take it", ptr(spec(resource.IncidentNew, nil)), spec(resource.IncidentActive, nil), true, ""},
		{"back to new", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentNew, nil), false, "status"},
		{"resolve without a summary", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentResolved, nil), false, "resolution.summary"},
		{"resolve", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentResolved, func(s *resource.IncidentSpec) { s.Resolution = resolution }), false, ""},
		{"resolve while firing", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentResolved, func(s *resource.IncidentSpec) { s.Resolution = resolution }), true, "resolution.overrideReason"},
		{"resolve while firing, with a reason", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentResolved, func(s *resource.IncidentSpec) { s.Resolution = override }), true, ""},
		{"close without a classification", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentClosed, nil), false, "classification"},
		{"close", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Classification = resource.ClassUndetermined }), false, ""},
		{"close a high true positive without a postmortem", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) {
			s.Severity, s.Classification = resource.IncidentHigh, resource.ClassTruePositive
			s.Postmortem = &resource.Postmortem{Summary: "only a summary"}
		}), false, "postmortem"},
		{"close a high true positive with one", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) {
			s.Severity, s.Classification, s.Postmortem = resource.IncidentHigh, resource.ClassTruePositive, pm
		}), false, ""},
		{"a medium true positive needs none", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Classification = resource.ClassTruePositive }), false, ""},
		{"close a false positive straight from active", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Classification = resource.ClassFalsePositive }), true, ""},
		{"close a true positive straight from new", ptr(spec(resource.IncidentNew, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Classification = resource.ClassTruePositive }), false, "status"},
		{"reopen", ptr(spec(resource.IncidentClosed, nil)), spec(resource.IncidentActive, nil), false, ""},
		{"resolve a closed one", ptr(spec(resource.IncidentClosed, nil)), spec(resource.IncidentResolved, func(s *resource.IncidentSpec) { s.Resolution = resolution }), false, "status"},
		{"edit a closed one's postmortem", ptr(spec(resource.IncidentClosed, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Postmortem = pm }), false, ""},
		{"edit a closed one's title", ptr(spec(resource.IncidentClosed, nil)), spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Title = "renamed" }), false, "status"},
		{"edit an active one", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentActive, func(s *resource.IncidentSpec) { s.Title = "renamed" }), false, ""},
		{"a postmortem while active", ptr(spec(resource.IncidentActive, nil)), spec(resource.IncidentActive, func(s *resource.IncidentSpec) { s.Postmortem = pm }), false, "postmortem"},
		{"a postmortem on create", nil, spec(resource.IncidentNew, func(s *resource.IncidentSpec) { s.Postmortem = pm }), false, "postmortem"},
		{"a postmortem once resolved", ptr(spec(resource.IncidentResolved, nil)), spec(resource.IncidentResolved, func(s *resource.IncidentSpec) { s.Postmortem = pm }), false, ""},
		{"reopening keeps the postmortem", ptr(spec(resource.IncidentClosed, func(s *resource.IncidentSpec) { s.Postmortem = pm })), spec(resource.IncidentActive, func(s *resource.IncidentSpec) { s.Postmortem = pm }), false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := resource.ValidateIncidentTransition(tt.before, tt.after, tt.firing)
			if tt.field == "" {
				if err != nil {
					t.Fatalf("ValidateIncidentTransition() = %v, want nil", err)
				}
				return
			}
			var fe resource.FieldErrors
			if !errors.As(err, &fe) {
				t.Fatalf("ValidateIncidentTransition() = %v, want a field error for %s", err, tt.field)
			}
			for _, f := range fe {
				if f.Field == tt.field {
					return
				}
			}
			t.Errorf("errors = %v, want one for %s", fe, tt.field)
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestIncidentSeverity(t *testing.T) {
	for alert, want := range map[resource.Severity]resource.IncidentSeverity{
		resource.SeverityCritical: resource.IncidentHigh,
		resource.SeverityWarning:  resource.IncidentMedium,
		resource.SeverityInfo:     resource.IncidentLow,
	} {
		if got := resource.IncidentSeverityOf(alert); got != want {
			t.Errorf("IncidentSeverityOf(%s) = %s, want %s", alert, got, want)
		}
	}
	for sev, want := range map[resource.IncidentSeverity]resource.Severity{
		resource.IncidentHigh: resource.SeverityCritical, resource.IncidentMedium: resource.SeverityWarning,
		resource.IncidentLow: resource.SeverityInfo, resource.IncidentInformational: resource.SeverityInfo,
	} {
		if got := sev.AlertSeverity(); got != want {
			t.Errorf("%s.AlertSeverity() = %s, want %s", sev, got, want)
		}
	}
	now := time.Now()
	st := resource.IncidentStatus{Alerts: []resource.IncidentAlert{
		{Severity: resource.SeverityWarning, State: resource.AlertResolved, StartedAt: now},
		{Severity: resource.SeverityCritical, State: resource.AlertFiring, StartedAt: now},
	}}
	if got := st.HighestAlertSeverity(); got != resource.IncidentHigh {
		t.Errorf("HighestAlertSeverity() = %s, want high", got)
	}
	if f := st.Firing(); len(f) != 1 || f[0].Severity != resource.SeverityCritical {
		t.Errorf("Firing() = %+v, want the critical one", f)
	}
	if (resource.IncidentStatus{}).HighestAlertSeverity() != "" {
		t.Error("no Alerts should have no severity")
	}
	if resource.IncidentName(42) != "INC-42" || resource.IncidentNumberKey(resource.Incident{}) != "" {
		t.Error("IncidentName or IncidentNumberKey")
	}
}

// A rule's incident settings default as Sentinel's (plan decision 3).
func TestAlertRuleIncidents(t *testing.T) {
	no := false
	critical := resource.AlertRuleSpec{Severity: resource.SeverityCritical}
	warning := resource.AlertRuleSpec{Severity: resource.SeverityWarning}
	if !critical.CreatesIncidents() || warning.CreatesIncidents() {
		t.Error("by default a critical rule makes Incidents and a warning one doesn't")
	}
	critical.Incidents = &resource.AlertRuleIncidents{Create: &no}
	if critical.CreatesIncidents() {
		t.Error("create: false is kept")
	}
	if warning.IncidentGrouping() != resource.GroupingNone || warning.IncidentWindow() != 5*time.Hour {
		t.Errorf("defaults = %s, %s; want none and 5h", warning.IncidentGrouping(), warning.IncidentWindow())
	}
	for _, tt := range []struct {
		in *resource.AlertRuleIncidents
		ok bool
	}{
		{&resource.AlertRuleIncidents{Grouping: resource.GroupingApplicationEnvironment, WindowMinutes: 60}, true},
		{&resource.AlertRuleIncidents{Grouping: resource.GroupingRule, WindowMinutes: resource.MaxGroupingWindowMinutes}, true},
		{&resource.AlertRuleIncidents{Grouping: "entities"}, false},
		{&resource.AlertRuleIncidents{WindowMinutes: 4}, false},
		{&resource.AlertRuleIncidents{WindowMinutes: resource.MaxGroupingWindowMinutes + 1}, false},
	} {
		r := validRule()
		r.Spec.Incidents = tt.in
		if err := resource.ValidateAlertRule(r.Metadata, r.Spec); (err == nil) != tt.ok {
			t.Errorf("incidents %+v: ValidateAlertRule() = %v, want ok=%v", *tt.in, err, tt.ok)
		}
	}
}

func TestValidateIncidentComment(t *testing.T) {
	owned := resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: "0190d1c0-0000-7000-8000-00000000cccc"}}}
	if err := resource.ValidateIncidentComment(owned, resource.IncidentCommentSpec{Text: "rolled back web"}); err != nil {
		t.Errorf("a comment: %v", err)
	}
	if err := resource.ValidateIncidentComment(owned, resource.IncidentCommentSpec{Text: strings.Repeat("c", resource.MaxIncidentCommentLen+1)}); err == nil {
		t.Error("a comment over 30 000 characters")
	}
	if err := resource.ValidateIncidentComment(resource.Metadata{}, resource.IncidentCommentSpec{Text: "x"}); err == nil {
		t.Error("a comment without an Incident")
	}
}

// validRule is a valid Component rule (as TestValidateAlertRule's good).
func validRule() resource.AlertRule {
	return resource.AlertRule{
		Metadata: resource.Metadata{Name: "r", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: "c1"}}},
		Spec: resource.AlertRuleSpec{EnvironmentID: "e1", Condition: metric("cpu", "value", 1, 5), Severity: resource.SeverityWarning,
			Summary: "CPU high", ChannelIDs: []string{"ch1"}},
	}
}
