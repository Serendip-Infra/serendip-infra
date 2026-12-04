package resource_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// reportFixture is a run's read log with kept bodies, for ValidateReport.
type reportFixture struct {
	path   []resource.InvestigationRead
	bodies map[int]string
}

func (f reportFixture) checks() resource.ReportChecks {
	return resource.ReportChecks{
		Purpose: resource.PurposeDiagnosis,
		Path:    f.path,
		Body: func(n int) (string, bool) {
			b, ok := f.bodies[n]
			return b, ok
		},
		SecretValues: []string{"s3cr3t-db-pass", "short"},
		Action: func(op string, args json.RawMessage) error {
			if op != "deployments_promote" {
				return fmt.Errorf("%s isn't a prepared action", op)
			}
			var a struct{ DeploymentID, Release string }
			if err := json.Unmarshal(args, &a); err != nil || a.DeploymentID == "" {
				return errors.New("deploymentId is required")
			}
			return nil
		},
	}
}

var runFixture = reportFixture{
	path: []resource.InvestigationRead{
		{N: 1, Operation: "deployments_runtime", Status: 200},
		{N: 2, Operation: "deployments_events", Status: 200},
		{N: 3, Operation: "deployments_logs", Status: 200},
	},
	bodies: map[int]string{
		1: `{"pods": [{"name": "api-7c9f", "state": "Waiting", "reason": "ImagePullBackOff"}]}`,
		2: `{"events": [{"message": "Failed to pull image \"ghcr.io/acme/api:1.4.3\": not found"}]}`,
		// 3's body was dropped (over the session's budget).
	},
}

func goodReport() resource.InvestigationReport {
	return resource.InvestigationReport{
		Summary: "api 1.4.3's image doesn't exist",
		Result:  resource.ResultRootCauseIdentified,
		RootCauses: []resource.RootCause{{
			ID: "c1", Statement: "image missing", Confidence: resource.ConfidenceHigh,
			Findings: []resource.Finding{
				{Read: 1, Excerpt: `"reason": "ImagePullBackOff"`},
				{Read: 2, Excerpt: `Failed to pull image "ghcr.io/acme/api:1.4.3": not found`},
			},
		}},
		ExcludedCauses: []resource.ExcludedCause{{Statement: "database", Reason: "postgres is ready"}},
		Recommendations: []resource.Recommendation{{
			ID: "r1", Title: "promote 1.4.2 back", Addresses: []string{"c1"},
			Target: &resource.Scope{Kind: resource.KindDeployment, ID: "dep-api"},
			Action: &resource.PreparedAction{Operation: "deployments_promote", Args: json.RawMessage(`{"deploymentId":"dep-api","release":"1.4.2"}`)},
		}},
	}
}

func TestValidateReportRefuses(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(r *resource.InvestigationReport)
		field string
	}{
		{"no summary", func(r *resource.InvestigationReport) { r.Summary = "" }, "summary"},
		{"unknown result", func(r *resource.InvestigationReport) { r.Result = "maybe" }, "result"},
		{"text over the limit", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Analysis = strings.Repeat("x", resource.MaxReportTextLen+1)
		}, "rootCauses[0].analysis"},
		{"too many causes", func(r *resource.InvestigationReport) {
			for range resource.MaxReportRootCauses {
				c := r.RootCauses[0]
				c.ID = ""
				r.RootCauses = append(r.RootCauses, c)
			}
		}, "rootCauses"},
		{"too many findings", func(r *resource.InvestigationReport) {
			for range resource.MaxReportFindings {
				r.RootCauses[0].Findings = append(r.RootCauses[0].Findings, resource.Finding{Read: 1})
			}
		}, "rootCauses[0].findings"},
		{"unknown confidence", func(r *resource.InvestigationReport) { r.RootCauses[0].Confidence = "certain" }, "rootCauses[0].confidence"},
		{"duplicate cause id", func(r *resource.InvestigationReport) {
			r.RootCauses = append(r.RootCauses, r.RootCauses[0])
		}, "rootCauses[1].id"},
		{"no root cause with causes", func(r *resource.InvestigationReport) {
			r.Result, r.Outcome = resource.ResultNoRootCauseIdentified, resource.OutcomeTransient
		}, "rootCauses"},
		{"no root cause without an outcome", func(r *resource.InvestigationReport) {
			r.Result, r.RootCauses = resource.ResultNoRootCauseIdentified, nil
		}, "outcome"},
		{"root cause identified with none", func(r *resource.InvestigationReport) { r.RootCauses = nil }, "rootCauses"},
		{"root cause identified with an empty list", func(r *resource.InvestigationReport) {
			r.RootCauses = []resource.RootCause{}
		}, "rootCauses"},
		{"quotes a Secret's value", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Analysis = "DB_PASSWORD=s3cr3t-db-pass in the logs"
		}, "rootCauses[0].analysis"},
		{"quotes a Secret's value in action args", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Action.Args = json.RawMessage(`{"deploymentId":"dep-api","value":"s3cr3t-db-pass"}`)
		}, "recommendations[0].action.args"},
		{"a postmortem with no draft", nil, "draft"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := goodReport()
			c := runFixture.checks()
			if tt.edit != nil {
				tt.edit(&r)
			} else {
				c.Purpose = resource.PurposePostmortem
			}
			_, probs, err := resource.ValidateReport(r, c)
			if !errors.Is(err, resource.ErrValidation) {
				t.Fatalf("err = %v, want a validation error", err)
			}
			if !strings.Contains(err.Error(), tt.field+":") {
				t.Fatalf("err = %v, want it to name %s", err, tt.field)
			}
			if probs != nil {
				t.Fatalf("problems = %v on a refusal", probs)
			}
		})
	}
}

func TestDecodeReportRefusesNumericConfidence(t *testing.T) {
	for _, conf := range []string{`0.9`, `90`, `"0.85"`, `"90%"`} {
		raw := `{"summary":"s","result":"rootCauseIdentified","rootCauses":[{"statement":"x","confidence":` + conf + `}]}`
		_, err := resource.DecodeInvestigationReport([]byte(raw))
		if !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), "never a number") {
			t.Errorf("confidence %s: err = %v, want a never-a-number refusal", conf, err)
		}
	}
	if _, err := resource.DecodeInvestigationReport([]byte(`{"summary":"s","result":"rootCauseIdentified","rootCauses":[{"statement":"x","confidence":"medium"}],"extra":1}`)); err != nil {
		t.Errorf("a category with an unknown field: %v", err)
	}
	if _, err := resource.DecodeInvestigationReport([]byte(`{"summary":3}`)); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("a schema break decoded: %v", err)
	}
}

func TestValidateReportMarksAndDrops(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(r *resource.InvestigationReport)
		check   func(t *testing.T, r resource.InvestigationReport)
		problem string // a path the problems must name
	}{
		{"excerpt not in its read", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Findings[0].Excerpt = "OOMKilled"
		}, func(t *testing.T, r resource.InvestigationReport) {
			f := r.RootCauses[0].Findings[0]
			if f.Excerpt != "" || !f.Unverified || f.Read != 1 {
				t.Errorf("finding = %+v, want unverified with no excerpt", f)
			}
		}, "rootCauses[0].findings[0].excerpt"},
		{"excerpt over the limit is dropped, not refused", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Findings[0].Excerpt = strings.Repeat("y", resource.MaxReportExcerptLen+1)
		}, func(t *testing.T, r resource.InvestigationReport) {
			if !r.RootCauses[0].Findings[0].Unverified {
				t.Error("not unverified")
			}
		}, "rootCauses[0].findings[0].excerpt"},
		{"excerpt of a dropped body", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Findings = append(r.RootCauses[0].Findings, resource.Finding{Read: 3, Excerpt: "anything"})
		}, func(t *testing.T, r resource.InvestigationReport) {
			f := r.RootCauses[0].Findings[2]
			if f.Read != 3 || f.Excerpt != "" || f.Unverified {
				t.Errorf("finding = %+v, want read 3 kept with no excerpt", f)
			}
		}, "rootCauses[0].findings[2].excerpt"},
		{"finding with no read", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Findings = append([]resource.Finding{{Note: "trust me"}}, r.RootCauses[0].Findings...)
		}, func(t *testing.T, r resource.InvestigationReport) {
			if n := len(r.RootCauses[0].Findings); n != 2 {
				t.Errorf("findings = %d, want the readless one dropped", n)
			}
		}, "rootCauses[0].findings[0]"},
		{"finding with an unknown read", func(r *resource.InvestigationReport) {
			r.ExcludedCauses[0].Findings = []resource.Finding{{Read: 9}}
		}, func(t *testing.T, r resource.InvestigationReport) {
			if len(r.ExcludedCauses[0].Findings) != 0 {
				t.Error("unknown read kept")
			}
		}, "excludedCauses[0].findings[0]"},
		{"cause left with no findings", func(r *resource.InvestigationReport) {
			r.RootCauses[0].Findings = []resource.Finding{{Read: 42}}
		}, func(t *testing.T, r resource.InvestigationReport) {
			if c := r.RootCauses[0]; c.Confidence != resource.ConfidenceLow || len(c.Findings) != 0 {
				t.Errorf("cause = %+v, want kept at low", c)
			}
		}, "rootCauses[0].confidence"},
		{"recommendation addressing an unknown cause", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Addresses = []string{"c1", "c9"}
		}, func(t *testing.T, r resource.InvestigationReport) {
			if a := r.Recommendations[0].Addresses; len(a) != 1 || a[0] != "c1" {
				t.Errorf("addresses = %v, want [c1]", a)
			}
		}, "recommendations[0].addresses"},
		{"action off the allowlist", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Action = &resource.PreparedAction{Operation: "components_delete", Args: json.RawMessage(`{"componentId":"api"}`)}
		}, func(t *testing.T, r resource.InvestigationReport) {
			rec := r.Recommendations[0]
			if rec.Action != nil || rec.Title == "" {
				t.Errorf("recommendation = %+v, want the action dropped and the text kept", rec)
			}
		}, "recommendations[0].action"},
		{"action whose args the operation refuses", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Action.Args = json.RawMessage(`{"release":"1.4.2"}`)
		}, func(t *testing.T, r resource.InvestigationReport) {
			if r.Recommendations[0].Action != nil {
				t.Error("action kept")
			}
		}, "recommendations[0].action"},
		{"action args not an object", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Action.Args = json.RawMessage(`["dep-api"]`)
		}, func(t *testing.T, r resource.InvestigationReport) {
			if r.Recommendations[0].Action != nil {
				t.Error("action kept")
			}
		}, "recommendations[0].action"},
		{"outcome on a root cause result", func(r *resource.InvestigationReport) {
			r.Outcome = resource.OutcomeExternalDependency
		}, func(t *testing.T, r resource.InvestigationReport) {
			if r.Outcome != "" {
				t.Error("outcome kept")
			}
		}, "outcome"},
		{"draft on a diagnosis", func(r *resource.InvestigationReport) {
			r.Draft = &resource.Postmortem{Summary: "x"}
		}, func(t *testing.T, r resource.InvestigationReport) {
			if r.Draft != nil {
				t.Error("draft kept")
			}
		}, "draft"},
		{"bad target", func(r *resource.InvestigationReport) {
			r.Recommendations[0].Target = &resource.Scope{Kind: resource.KindDeployment, ID: "../x"}
		}, func(t *testing.T, r resource.InvestigationReport) {
			if r.Recommendations[0].Target != nil {
				t.Error("target kept")
			}
		}, "recommendations[0].target"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := goodReport()
			tt.edit(&in)
			before, _ := json.Marshal(in)
			out, probs, err := resource.ValidateReport(in, runFixture.checks())
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if after, _ := json.Marshal(in); string(after) != string(before) {
				t.Error("ValidateReport changed its input")
			}
			tt.check(t, out)
			found := false
			for _, p := range probs {
				found = found || p.Path == tt.problem
			}
			if !found {
				t.Errorf("problems = %+v, want one at %s", probs, tt.problem)
			}
		})
	}
}

func TestValidateReportClean(t *testing.T) {
	out, probs, err := resource.ValidateReport(goodReport(), runFixture.checks())
	if err != nil || len(probs) != 0 {
		t.Fatalf("err = %v, problems = %v", err, probs)
	}
	if f := out.RootCauses[0].Findings; f[0].Unverified || f[1].Unverified || f[1].Excerpt == "" {
		t.Errorf("findings = %+v: the JSON-escaped excerpt should verify", f)
	}
	if out.Recommendations[0].Action == nil {
		t.Error("allowlisted action dropped")
	}
}

// Criterion 5: nothing wrong is a valid answer.
func TestValidateReportNoRootCause(t *testing.T) {
	r := resource.InvestigationReport{
		Summary: "api is healthy; the alert was a probe blip", Result: resource.ResultNoRootCauseIdentified,
		Outcome: resource.OutcomeTransient, Explanation: "one failed probe, recovered in 20 s",
		ExcludedCauses: []resource.ExcludedCause{{Statement: "image", Findings: []resource.Finding{{Read: 1}}}},
	}
	out, probs, err := resource.ValidateReport(r, runFixture.checks())
	if err != nil || len(probs) != 0 || out.Outcome != resource.OutcomeTransient {
		t.Fatalf("out = %+v, problems = %v, err = %v", out, probs, err)
	}
}

func TestValidateReportPostmortemDraft(t *testing.T) {
	r := goodReport()
	r.Draft = &resource.Postmortem{Summary: "bad image", RootCause: "1.4.3 never pushed", Actions: []resource.PostmortemAction{{Text: "check images before promote"}}}
	c := runFixture.checks()
	c.Purpose = resource.PurposePostmortem
	out, _, err := resource.ValidateReport(r, c)
	if err != nil || out.Draft == nil || out.Draft.RootCause == "" {
		t.Fatalf("draft = %+v, err = %v", out.Draft, err)
	}
}

func TestValidateReportSecretInDraftOwner(t *testing.T) {
	r := goodReport()
	r.Draft = &resource.Postmortem{Summary: "s", Actions: []resource.PostmortemAction{{Text: "rotate", Owner: "s3cr3t-db-pass"}}}
	c := runFixture.checks()
	c.Purpose = resource.PurposePostmortem
	if _, _, err := resource.ValidateReport(r, c); err == nil || !strings.Contains(err.Error(), "draft.actions[0].owner:") {
		t.Fatalf("err = %v, want the owner refused", err)
	}
	// An off-allowlist operation quoting a value is dropped, so never stored.
	r = goodReport()
	r.Recommendations[0].Action.Operation = "s3cr3t-db-pass"
	out, _, err := resource.ValidateReport(r, runFixture.checks())
	if err != nil || out.Recommendations[0].Action != nil {
		t.Fatalf("action = %+v, err = %v; want it dropped", out.Recommendations[0].Action, err)
	}
}

func TestValidateReportAssignsIDs(t *testing.T) {
	r := goodReport()
	extra := r.RootCauses[0]
	extra.ID = ""
	r.RootCauses = []resource.RootCause{extra, {ID: "cause-1", Statement: "other", Confidence: resource.ConfidenceLow}}
	r.Recommendations[0].ID = ""
	r.Recommendations[0].Addresses = nil
	out, _, err := resource.ValidateReport(r, runFixture.checks())
	if err != nil {
		t.Fatal(err)
	}
	if out.RootCauses[0].ID != "cause-2" || out.Recommendations[0].ID != "rec-1" {
		t.Errorf("ids = %s, %s; want cause-2 (cause-1 is taken) and rec-1", out.RootCauses[0].ID, out.Recommendations[0].ID)
	}
}

// T001's real reports (spec 029, verification.md): each would have been
// refused by an all-or-nothing check; each is kept, with its marks.
func TestValidateReportT001Fixtures(t *testing.T) {
	type want struct {
		unverified []string // finding paths marked unverified
		problems   []string // paths with problems
		actionKept bool
	}
	wants := map[string]want{
		"t001-l480-gemma-4-e4b.json":    {problems: []string{"outcome"}},
		"t001-desktop-gemma-4-e4b.json": {problems: []string{"outcome"}},
		"t001-l480-qwen3.5-4b.json": {
			unverified: []string{"rootCauses[0].findings[1]"},
			problems:   []string{"rootCauses[0].findings[1].excerpt", "recommendations[0].action", "recommendations[1].action"},
		},
		"t001-desktop-qwen3.5-4b.json": {
			unverified: []string{"rootCauses[0].findings[1]"},
			problems:   []string{"outcome", "rootCauses[0].findings[1].excerpt"},
			actionKept: true,
		},
	}
	files, _ := filepath.Glob("testdata/investigation/t001-*.json")
	if len(files) != len(wants) {
		t.Fatalf("fixtures = %v, want %d", files, len(wants))
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			w := wants[filepath.Base(file)]
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var fx struct {
				Reads []struct {
					N         int    `json:"n"`
					Operation string `json:"operation"`
					Body      string `json:"body"`
				} `json:"reads"`
				Report json.RawMessage `json:"report"`
			}
			if err := json.Unmarshal(raw, &fx); err != nil {
				t.Fatal(err)
			}
			f := reportFixture{bodies: map[int]string{}}
			for _, r := range fx.Reads {
				f.path = append(f.path, resource.InvestigationRead{N: r.N, Operation: r.Operation, Status: 200, Bytes: len(r.Body)})
				f.bodies[r.N] = r.Body
			}
			rep, err := resource.DecodeInvestigationReport(fx.Report)
			if err != nil {
				t.Fatal(err)
			}
			out, probs, err := resource.ValidateReport(rep, f.checks())
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			got := map[string]bool{}
			for _, p := range probs {
				got[p.Path] = true
			}
			for _, p := range w.problems {
				if !got[p] {
					t.Errorf("no problem at %s; got %+v", p, probs)
				}
			}
			if len(got) != len(w.problems) {
				t.Errorf("problems = %+v, want exactly %v", probs, w.problems)
			}
			var unverified []string
			for i, c := range out.RootCauses {
				if c.Confidence != resource.ConfidenceHigh {
					t.Errorf("cause %d confidence = %s, want high kept", i, c.Confidence)
				}
				for j, fd := range c.Findings {
					if fd.Unverified {
						unverified = append(unverified, fmt.Sprintf("rootCauses[%d].findings[%d]", i, j))
					}
				}
			}
			if fmt.Sprint(unverified) != fmt.Sprint(w.unverified) {
				t.Errorf("unverified = %v, want %v", unverified, w.unverified)
			}
			kept := false
			for _, r := range out.Recommendations {
				kept = kept || r.Action != nil
			}
			if kept != w.actionKept {
				t.Errorf("an action kept = %v, want %v", kept, w.actionKept)
			}
		})
	}
}

func TestValidateInvestigation(t *testing.T) {
	inc := []resource.OwnerRef{{Kind: resource.KindIncident, ID: "inc-1"}}
	ok := resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis, Trigger: resource.TriggerOnDemand}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		edit  func(s *resource.InvestigationSpec)
		field string
	}{
		{"valid", inc, func(*resource.InvestigationSpec) {}, ""},
		{"no owner", nil, func(*resource.InvestigationSpec) {}, "metadata.ownerRefs"},
		{"owned by a Project", []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}, func(*resource.InvestigationSpec) {}, "metadata.ownerRefs"},
		{"bad purpose", inc, func(s *resource.InvestigationSpec) { s.Purpose = "fix" }, "purpose"},
		{"cluster access on demand", inc, func(s *resource.InvestigationSpec) { s.Access = resource.AccessCluster }, ""},
		{"stored access", inc, func(s *resource.InvestigationSpec) { s.Access = resource.AccessStored }, ""},
		{"bad access", inc, func(s *resource.InvestigationSpec) { s.Access = "everything" }, "access"},
		{"automatic at cluster access", inc, func(s *resource.InvestigationSpec) {
			s.Trigger, s.Access = resource.TriggerAutomatic, resource.AccessCluster
		}, "access"},
		{"continues a bad ID", inc, func(s *resource.InvestigationSpec) { s.Continues = "../x" }, "continues"},
		{"bad trigger", inc, func(s *resource.InvestigationSpec) { s.Trigger = "cron" }, "trigger"},
		{"window at the max", inc, func(s *resource.InvestigationSpec) { s.WindowMinutes = resource.MaxInvestigationWindowMinutes }, ""},
		{"window over", inc, func(s *resource.InvestigationSpec) { s.WindowMinutes = resource.MaxInvestigationWindowMinutes + 1 }, "windowMinutes"},
		{"notes over", inc, func(s *resource.InvestigationSpec) {
			s.Notes = strings.Repeat("n", resource.MaxInvestigationNotesLen+1)
		}, "notes"},
		{"bad runner", inc, func(s *resource.InvestigationSpec) { s.Runner = "cron" }, "runner"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			tt.edit(&s)
			err := resource.ValidateInvestigation(resource.Metadata{OwnerRefs: tt.owner}, s)
			if tt.field == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.field+":") {
				t.Fatalf("err = %v, want %s", err, tt.field)
			}
		})
	}
	if w := (resource.InvestigationSpec{}).Window(); w != 30*time.Minute {
		t.Errorf("default window = %v", w)
	}
}

func TestInvestigationState(t *testing.T) {
	for s, active := range map[resource.InvestigationState]bool{
		resource.InvestigationPending: true, resource.InvestigationRunning: true,
		resource.InvestigationSucceeded: false, resource.InvestigationFailed: false, resource.InvestigationCancelled: false,
	} {
		if s.Active() != active || s.Finished() == active {
			t.Errorf("%s: active %v, finished %v", s, s.Active(), s.Finished())
		}
	}
}

// Criterion 14: closed in the last 90 days, sharing a rule or a Component.
func TestPastCauses(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	this := resource.Incident{}
	this.Metadata.ID = "inc-now"
	this.Status.Alerts = []resource.IncidentAlert{{RuleID: "rule-api", ComponentID: "comp-api"}}

	past := func(id string, n int64, ago time.Duration, alert resource.IncidentAlert) resource.PastIncident {
		p := resource.Incident{}
		p.Metadata.ID = id
		p.Spec.Status = resource.IncidentClosed
		p.Spec.Title = id
		p.Status.Number = n
		at := now.Add(-ago)
		p.Status.ClosedAt = &at
		p.Status.Alerts = []resource.IncidentAlert{alert}
		return resource.PastIncident{Incident: p}
	}
	byRule := resource.IncidentAlert{RuleID: "rule-api"}
	byComp := resource.IncidentAlert{RuleID: "rule-other", ComponentID: "comp-api"}
	unrelated := resource.IncidentAlert{RuleID: "rule-x", ComponentID: "comp-x"}

	d89 := past("d89", 1, 89*day, byRule)
	acc := resource.Investigation{}
	acc.Status.Report = &resource.InvestigationReport{RootCauses: []resource.RootCause{
		{ID: "c1", Statement: "bad image"}, {ID: "c2", Statement: "db down"},
	}}
	acc.Status.Judgements = &resource.InvestigationJudgements{RootCauses: map[string]string{"c1": resource.JudgementAccepted, "c2": resource.JudgementRejected}}
	d89.Investigations = []resource.Investigation{acc}
	d89.Incident.Spec.Postmortem = &resource.Postmortem{RootCause: "1.4.3 never pushed"}

	open := past("open", 9, day, byRule)
	open.Incident.Spec.Status = resource.IncidentResolved
	self := past("inc-now", 10, day, byRule)

	got := resource.PastCauses(now, this, []resource.PastIncident{
		past("d91", 3, 91*day, byRule),
		past("d90", 2, 90*day, byComp),
		d89,
		past("unrelated", 4, day, unrelated),
		open, self,
	})
	var names []string
	for _, p := range got {
		names = append(names, p.IncidentID)
	}
	if fmt.Sprint(names) != "[d89 d90]" {
		t.Fatalf("past = %v, want [d89 d90] (newest first; 91 days out)", names)
	}
	if c := got[0]; fmt.Sprint(c.AcceptedCauses) != "[bad image]" || c.PostmortemRootCause == "" || c.Name != "INC-1" || fmt.Sprint(c.Shared) != "[rule:rule-api]" {
		t.Errorf("d89 = %+v", c)
	}
	if fmt.Sprint(got[1].Shared) != "[component:comp-api]" {
		t.Errorf("d90 shared = %v", got[1].Shared)
	}

	var many []resource.PastIncident
	for i := range resource.MaxPastIncidents + 5 {
		many = append(many, past(fmt.Sprint("p", i), int64(i+1), time.Duration(i+1)*time.Hour, byRule))
	}
	if got := resource.PastCauses(now, this, many); len(got) != resource.MaxPastIncidents || got[0].IncidentID != "p0" {
		t.Errorf("capped = %d, first %s", len(got), got[0].IncidentID)
	}
}

func TestAlertRuleInvestigates(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		name string
		spec resource.AlertRuleSpec
		want bool
	}{
		{"off by default", resource.AlertRuleSpec{Severity: resource.SeverityCritical}, false},
		{"on", resource.AlertRuleSpec{Severity: resource.SeverityCritical, Incidents: &resource.AlertRuleIncidents{Investigate: true}}, true},
		{"on, but the rule makes no Incidents", resource.AlertRuleSpec{Severity: resource.SeverityCritical, Incidents: &resource.AlertRuleIncidents{Create: &no, Investigate: true}}, false},
		{"on, a warning rule that creates", resource.AlertRuleSpec{Severity: resource.SeverityWarning, Incidents: &resource.AlertRuleIncidents{Create: &yes, Investigate: true}}, true},
	}
	for _, tt := range tests {
		if got := tt.spec.Investigates(); got != tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}

// A run is marked as needing cluster access only at stored access, with a
// cluster read refused, and no cause above low (plan decision 18).
func TestNeedsClusterAccess(t *testing.T) {
	diag := resource.InvestigationSpec{Purpose: resource.PurposeDiagnosis}
	none := resource.InvestigationReport{Result: resource.ResultNoRootCauseIdentified}
	low := resource.InvestigationReport{Result: resource.ResultRootCauseIdentified, RootCauses: []resource.RootCause{{Confidence: resource.ConfidenceLow}}}
	medium := resource.InvestigationReport{Result: resource.ResultRootCauseIdentified, RootCauses: []resource.RootCause{{Confidence: resource.ConfidenceLow}, {Confidence: resource.ConfidenceMedium}}}
	cluster := diag
	cluster.Access = resource.AccessCluster
	pm := resource.InvestigationSpec{Purpose: resource.PurposePostmortem}
	for _, c := range []struct {
		name    string
		spec    resource.InvestigationSpec
		rep     resource.InvestigationReport
		refused bool
		want    bool
	}{
		{"no cause, refused", diag, none, true, true},
		{"only low, refused", diag, low, true, true},
		{"a medium cause", diag, medium, true, false},
		{"nothing refused", diag, none, false, false},
		{"already at cluster", cluster, none, true, false},
		{"a postmortem draft", pm, none, true, false},
	} {
		if got := resource.NeedsClusterAccess(c.spec, c.rep, c.refused); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// A noRootCauseIdentified report with no outcome says the outcome is
// missing, not only which values are allowed (T018: the built-in runner
// hands this text back to the model for its one correction).
func TestValidateReportNamesAMissingOutcome(t *testing.T) {
	r := goodReport()
	r.Result, r.RootCauses = resource.ResultNoRootCauseIdentified, nil
	_, _, err := resource.ValidateReport(r, runFixture.checks())
	if err == nil || !strings.Contains(err.Error(), "outcome: a noRootCauseIdentified result needs an outcome") {
		t.Fatalf("err = %v", err)
	}
	r.Outcome = "fine"
	if _, _, err = resource.ValidateReport(r, runFixture.checks()); err == nil || strings.Contains(err.Error(), "needs an outcome") {
		t.Fatalf("an unknown outcome: err = %v", err)
	}
}
