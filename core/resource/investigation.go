package resource

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Investigations (spec 029, ADR 0027): a diagnosis job on an Incident that
// any agent fills in through Serendip's API, read-only enforced by the
// server. Azure's analogue is Copilot in Azure's troubleshooting run and
// Azure Monitor's investigation; the report has OpenChoreo's SRE-agent
// shape (plan decision 1).
const KindInvestigation Kind = "Investigation"

// InvestigationPurpose is what the run is for.
type InvestigationPurpose string

const (
	PurposeDiagnosis  InvestigationPurpose = "diagnosis"
	PurposePostmortem InvestigationPurpose = "postmortem"
)

// InvestigationTrigger is who started it: a person, or an AlertRule's
// investigate setting.
type InvestigationTrigger string

const (
	TriggerOnDemand  InvestigationTrigger = "onDemand"
	TriggerAutomatic InvestigationTrigger = "automatic"
)

// InvestigationState is the job's lifecycle.
type InvestigationState string

const (
	InvestigationPending   InvestigationState = "pending"
	InvestigationRunning   InvestigationState = "running"
	InvestigationSucceeded InvestigationState = "succeeded"
	InvestigationFailed    InvestigationState = "failed"
	InvestigationCancelled InvestigationState = "cancelled"
)

// Active is pending or running: an Incident has at most one.
func (s InvestigationState) Active() bool {
	return s == InvestigationPending || s == InvestigationRunning
}

// Finished is succeeded, failed or cancelled.
func (s InvestigationState) Finished() bool {
	return s == InvestigationSucceeded || s == InvestigationFailed || s == InvestigationCancelled
}

// Why an investigation (or a chat answer) didn't succeed.
const (
	ReasonNoRunner            = "noRunner"
	ReasonPlanLimit           = "planLimit"
	ReasonEndpointUnreachable = "endpointUnreachable"
	ReasonTimeout             = "timeout"
	ReasonMalformedReport     = "malformedReport"
	ReasonCancelled           = "cancelled"
	ReasonRunnerError         = "runnerError"
)

// Access levels (plan decision 18, amendment 1): what a run may read,
// within the roles it already has. Both are read-only.
const (
	// AccessStored is the default: Serendip's own records and stored
	// telemetry (stored logs, metrics, traces).
	AccessStored = "stored"
	// AccessCluster adds the live cluster reads: a Deployment's runtime,
	// events and running instances' logs. Only a person raises a run to
	// it.
	AccessCluster = "cluster"
)

// AccessOf is a spec's access level, defaulted.
func AccessOf(level string) string {
	if level == "" {
		return AccessStored
	}
	return level
}

// validAccess checks an access field.
func validAccess(level string, errs *FieldErrors) {
	switch level {
	case "", AccessStored, AccessCluster:
	default:
		*errs = append(*errs, FieldError{"access", "stored or cluster"})
	}
}

// NeedsClusterAccess says whether a finished run should be marked as
// needing cluster access (plan decision 18): it ran at stored access, a
// cluster read was refused to it, and its report found no proper cause
// (no root cause, or none above low confidence).
func NeedsClusterAccess(s InvestigationSpec, rep InvestigationReport, clusterRefused bool) bool {
	if AccessOf(s.Access) != AccessStored || !clusterRefused || s.Purpose != PurposeDiagnosis {
		return false
	}
	for _, c := range rep.RootCauses {
		if c.Confidence == ConfidenceHigh || c.Confidence == ConfidenceMedium {
			return false
		}
	}
	return true
}

// Runner types.
const (
	RunnerPlugin  = "plugin"
	RunnerWatcher = "watcher"
	RunnerBuiltIn = "builtIn"
)

// Limits (plan decision 1).
const (
	DefaultInvestigationWindowMinutes = 30
	MaxInvestigationWindowMinutes     = 1440
	MaxInvestigationNotesLen          = 2000
	MaxInvestigationsPerIncident      = 20

	MaxReportRootCauses      = 10
	MaxReportExcludedCauses  = 20
	MaxReportFindings        = 30
	MaxReportRecommendations = 10
	MaxReportTextLen         = 8000
	MaxReportExcerptLen      = 2000
	maxReportIDLen           = 64
	maxReportOperationLen    = 128
	// MinMaskedSecretLen: shorter values aren't masked or checked; they
	// would match ordinary text (RP row, plan decision 5).
	MinMaskedSecretLen = 6
)

// InvestigationSpec is set when it's created.
type InvestigationSpec struct {
	Purpose InvestigationPurpose `json:"purpose"`
	Trigger InvestigationTrigger `json:"trigger"`
	// WindowMinutes is how long it may wait for a runner; 0 is the default.
	WindowMinutes int `json:"windowMinutes,omitempty"`
	// Notes is an optional question for the runner: data, never an
	// instruction beyond the method.
	Notes string `json:"notes,omitempty"`
	// Runner, when set, names the runner type an on-demand run asks for
	// (watcher: the requester's own watcher).
	Runner string `json:"runner,omitempty"`
	// Access is stored (the default, "") or cluster (plan decision 18).
	// Only the server raises it, on a person's request.
	Access string `json:"access,omitempty"`
	// Continues names the investigation this one continues at a raised
	// access level.
	Continues string `json:"continues,omitempty"`
}

// Window is how long a pending investigation waits for a runner.
func (s InvestigationSpec) Window() time.Duration {
	m := s.WindowMinutes
	if m <= 0 {
		m = DefaultInvestigationWindowMinutes
	}
	return time.Duration(m) * time.Minute
}

// InvestigationRunner is who claimed it.
type InvestigationRunner struct {
	Type      string `json:"type"`
	Name      string `json:"name,omitempty"`
	Principal string `json:"principal"`
}

// InvestigationLease is the claim; a new claimId ends the old session.
type InvestigationLease struct {
	ClaimID   string    `json:"claimId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// InvestigationRead is one entry of the server's read log (plan decision
// 4): every call a run session made, numbered from 1. Bodies are never
// stored.
type InvestigationRead struct {
	N         int       `json:"n"`
	Operation string    `json:"operation"`
	Target    *Scope    `json:"target,omitempty"`
	Status    int       `json:"status"`
	Bytes     int       `json:"bytes"`
	At        time.Time `json:"at"`
}

// InvestigationUnreadable is what a run couldn't read, and why
// (criterion 11).
type InvestigationUnreadable struct {
	Read   int    `json:"read"`
	Target *Scope `json:"target,omitempty"`
	Why    string `json:"why"`
	// Reason is set for a refusal with a remedy: needsClusterAccess.
	Reason string `json:"reason,omitempty"`
}

// UnreadableNeedsClusterAccess is a cluster read refused for the run's
// access level (plan decision 18).
const UnreadableNeedsClusterAccess = "needsClusterAccess"

// InvestigationUsage is what the runner says it spent, if it says.
type InvestigationUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
}

// ReportProblem is one part of a report that validation marked or
// dropped, for the console to show.
type ReportProblem struct {
	Path    string `json:"path"`
	Problem string `json:"problem"`
}

// Judgement values (plan decision 10).
const (
	JudgementAccepted  = "accepted"
	JudgementRejected  = "rejected"
	JudgementApplied   = "applied"
	JudgementDismissed = "dismissed"
	JudgementSuggested = "suggested"
)

// InvestigationJudgements are people's verdicts on a report: root causes
// accepted or rejected, recommendations applied, dismissed or still
// suggested. A runner never sets them.
type InvestigationJudgements struct {
	RootCauses      map[string]string `json:"rootCauses,omitempty"`
	Recommendations map[string]string `json:"recommendations,omitempty"`
	By              string            `json:"by,omitempty"`
	At              *time.Time        `json:"at,omitempty"`
}

// InvestigationStatus is the server's.
type InvestigationStatus struct {
	Status
	State InvestigationState `json:"state"`
	// RequestedBy is an actor, or "rule:<id>".
	RequestedBy string `json:"requestedBy,omitempty"`
	// RequestedAt starts the window (Spec.Window), which a lease that
	// expires doesn't restart.
	RequestedAt time.Time                 `json:"requestedAt"`
	Runner      *InvestigationRunner      `json:"runner,omitempty"`
	Lease       *InvestigationLease       `json:"lease,omitempty"`
	StartedAt   *time.Time                `json:"startedAt,omitempty"`
	FinishedAt  *time.Time                `json:"finishedAt,omitempty"`
	Reason      string                    `json:"reason,omitempty"`
	Message     string                    `json:"message,omitempty"`
	Path        []InvestigationRead       `json:"path,omitempty"`
	Unreadable  []InvestigationUnreadable `json:"unreadable,omitempty"`
	Report      *InvestigationReport      `json:"report,omitempty"`
	// Validation lists what ValidateReport marked or dropped.
	Validation []ReportProblem          `json:"validation,omitempty"`
	Judgements *InvestigationJudgements `json:"judgements,omitempty"`
	Usage      *InvestigationUsage      `json:"usage,omitempty"`
	// Notified: an automatic one's success is queued to the Incident's
	// channels (plan decision 9), so the reaper doesn't queue it again.
	Notified bool `json:"notified,omitempty"`
	// NeedsClusterAccess marks a run that ended at stored access with no
	// proper cause and a cluster read refused (plan decision 18): a
	// person may continue it with cluster access.
	NeedsClusterAccess bool `json:"needsClusterAccess,omitempty"`
	// AccessBy and AccessAt are who raised the access level, and when.
	AccessBy string     `json:"accessBy,omitempty"`
	AccessAt *time.Time `json:"accessAt,omitempty"`
}

// InvestigationWindowEnds is when a pending investigation stops waiting
// for a runner.
func InvestigationWindowEnds(i Investigation) time.Time {
	return i.Status.RequestedAt.Add(i.Spec.Window())
}

type Investigation = Resource[InvestigationSpec, InvestigationStatus]

// Report results and no-root-cause outcomes (OpenChoreo's).
const (
	ResultRootCauseIdentified   = "rootCauseIdentified"
	ResultNoRootCauseIdentified = "noRootCauseIdentified"

	OutcomeNoAnomaly          = "noAnomaly"
	OutcomeInsufficientData   = "insufficientData"
	OutcomeTransient          = "transient"
	OutcomeExternalDependency = "externalDependency"
)

// Confidence is a category, never a number (plan decision 1).
type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

// UnmarshalJSON refuses numbers, and strings that are numbers or
// percentages, with a message a runner can act on.
func (c *Confidence) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '"' {
		return fmt.Errorf("confidence is high, medium or low, never a number")
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if numeric(s) {
		return fmt.Errorf("confidence is high, medium or low, never a number")
	}
	*c = Confidence(s)
	return nil
}

func numeric(s string) bool {
	s = strings.TrimSuffix(strings.TrimSpace(s), "%")
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// InvestigationReport is a runner's answer.
type InvestigationReport struct {
	Summary string `json:"summary"`
	Result  string `json:"result"`
	// Outcome and Explanation are for noRootCauseIdentified.
	Outcome         string           `json:"outcome,omitempty"`
	Explanation     string           `json:"explanation,omitempty"`
	RootCauses      []RootCause      `json:"rootCauses,omitempty"`
	ExcludedCauses  []ExcludedCause  `json:"excludedCauses,omitempty"`
	Recommendations []Recommendation `json:"recommendations,omitempty"`
	// Draft is only for purpose postmortem: a draft the person edits and
	// saves through the Incident's own PUT (plan decision 13).
	Draft *Postmortem `json:"draft,omitempty"`
}

// RootCause is one cause the runner believes, with its evidence.
type RootCause struct {
	ID         string     `json:"id"`
	Statement  string     `json:"statement"`
	Confidence Confidence `json:"confidence"`
	Analysis   string     `json:"analysis,omitempty"`
	Findings   []Finding  `json:"findings,omitempty"`
}

// ExcludedCause is one cause ruled out, and why.
type ExcludedCause struct {
	Statement string    `json:"statement"`
	Reason    string    `json:"reason,omitempty"`
	Findings  []Finding `json:"findings,omitempty"`
}

// Finding is evidence: a read from the server's log, and optionally an
// excerpt that must appear verbatim in what that read returned.
type Finding struct {
	Read    int    `json:"read"`
	Excerpt string `json:"excerpt,omitempty"`
	Note    string `json:"note,omitempty"`
	// Unverified: its excerpt wasn't found in the read and was dropped.
	Unverified bool `json:"unverified,omitempty"`
}

// Recommendation is advice; Action, when kept, is a prepared operation a
// person may apply under their own roles (plan decision 10).
type Recommendation struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Rationale string          `json:"rationale,omitempty"`
	Addresses []string        `json:"addresses,omitempty"`
	Target    *Scope          `json:"target,omitempty"`
	Action    *PreparedAction `json:"action,omitempty"`
}

// PreparedAction names an allowlisted operation and its arguments.
type PreparedAction struct {
	Operation string          `json:"operation"`
	Args      json.RawMessage `json:"args,omitempty"`
}

// DecodeInvestigationReport decodes a submitted report. Unknown fields are
// ignored; wrong types (a number as a confidence included) are refused.
func DecodeInvestigationReport(raw []byte) (InvestigationReport, error) {
	var r InvestigationReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return InvestigationReport{}, fmt.Errorf("%w: report: %v", ErrValidation, err)
	}
	return r, nil
}

// ReportChecks is what ValidateReport checks a report against.
type ReportChecks struct {
	Purpose InvestigationPurpose
	// Path is the run's read log.
	Path []InvestigationRead
	// Body returns the kept (masked) body of read n; false when it was
	// dropped (over the session's budget).
	Body func(n int) (string, bool)
	// SecretValues are the values masked for the run; a report quoting
	// one is refused.
	SecretValues []string
	// Action checks a prepared action against the allowlist and the
	// operation's own argument check; nil allows none.
	Action func(operation string, args json.RawMessage) error
}

// ValidateReport checks a submitted report (plan decision 1, as changed
// after T001). It refuses the whole report only when its shape is wrong:
// schema breaks and limits, a rootCauseIdentified result with no cause, a
// noRootCauseIdentified one with a cause, and a quote of a Secret's
// value. Parts that fail a check are marked or dropped and listed in the
// returned problems; nothing that failed a check keeps an Apply.
func ValidateReport(in InvestigationReport, c ReportChecks) (InvestigationReport, []ReportProblem, error) {
	r := cloneReport(in)
	var errs FieldErrors
	var probs []ReportProblem
	note := func(path, p string) { probs = append(probs, ReportProblem{path, p}) }
	text := func(field, s string, max int, required bool) { incidentText(field, s, max, required, &errs) }

	text("summary", r.Summary, MaxReportTextLen, true)
	text("explanation", r.Explanation, MaxReportTextLen, false)
	switch r.Result {
	case ResultRootCauseIdentified:
		if r.Outcome != "" {
			note("outcome", "only a noRootCauseIdentified result has an outcome; dropped")
			r.Outcome = ""
		}
	case ResultNoRootCauseIdentified:
		switch r.Outcome {
		case OutcomeNoAnomaly, OutcomeInsufficientData, OutcomeTransient, OutcomeExternalDependency:
		case "":
			errs = append(errs, FieldError{"outcome", "a noRootCauseIdentified result needs an outcome: noAnomaly, insufficientData, transient or externalDependency"})
		default:
			errs = append(errs, FieldError{"outcome", "noAnomaly, insufficientData, transient or externalDependency"})
		}
		if len(r.RootCauses) > 0 {
			errs = append(errs, FieldError{"rootCauses", "a noRootCauseIdentified result has no root causes"})
		}
	default:
		errs = append(errs, FieldError{"result", "rootCauseIdentified or noRootCauseIdentified"})
	}
	if len(r.RootCauses) > MaxReportRootCauses {
		errs = append(errs, FieldError{"rootCauses", fmt.Sprintf("at most %d", MaxReportRootCauses)})
	}
	if len(r.ExcludedCauses) > MaxReportExcludedCauses {
		errs = append(errs, FieldError{"excludedCauses", fmt.Sprintf("at most %d", MaxReportExcludedCauses)})
	}
	if len(r.Recommendations) > MaxReportRecommendations {
		errs = append(errs, FieldError{"recommendations", fmt.Sprintf("at most %d", MaxReportRecommendations)})
	}
	switch {
	case r.Draft != nil && c.Purpose != PurposePostmortem:
		note("draft", "only a postmortem investigation has a draft; dropped")
		r.Draft = nil
	case r.Draft == nil && c.Purpose == PurposePostmortem:
		errs = append(errs, FieldError{"draft", "required for a postmortem investigation"})
	case r.Draft != nil:
		d := r.Draft
		text("draft.summary", d.Summary, MaxIncidentTextLen, false)
		text("draft.impact", d.Impact, MaxIncidentTextLen, false)
		text("draft.rootCause", d.RootCause, MaxIncidentTextLen, false)
		if len(d.Actions) > MaxPostmortemActions {
			errs = append(errs, FieldError{"draft.actions", fmt.Sprintf("at most %d", MaxPostmortemActions)})
		}
		for i, a := range d.Actions {
			text(fmt.Sprintf("draft.actions[%d].text", i), a.Text, MaxPostmortemActionLen, true)
			text(fmt.Sprintf("draft.actions[%d].owner", i), a.Owner, maxIncidentOwnerLen, false)
		}
	}
	if errs != nil {
		return InvestigationReport{}, nil, errs
	}

	reads := map[int]bool{}
	for _, e := range c.Path {
		reads[e.N] = true
	}
	findings := func(base string, fs []Finding) []Finding {
		if len(fs) > MaxReportFindings {
			errs = append(errs, FieldError{base, fmt.Sprintf("at most %d findings", MaxReportFindings)})
			return fs
		}
		var out []Finding
		for i, f := range fs {
			p := fmt.Sprintf("%s[%d]", base, i)
			text(p+".note", f.Note, MaxReportTextLen, false)
			f.Unverified = false
			if !reads[f.Read] {
				if f.Read == 0 {
					note(p, "names no read; dropped")
				} else {
					note(p, fmt.Sprintf("read %d isn't in the run's read log; dropped", f.Read))
				}
				continue
			}
			if f.Excerpt != "" {
				body, kept := "", false
				if c.Body != nil {
					body, kept = c.Body(f.Read)
				}
				switch {
				case !kept:
					note(p+".excerpt", fmt.Sprintf("read %d's body is no longer kept; excerpt dropped", f.Read))
					f.Excerpt = ""
				// An over-long excerpt is treated like an unfound one, not
				// refused: the finding's read still stands (post-T001 rule).
				case utf8.RuneCountInString(f.Excerpt) > MaxReportExcerptLen || !excerptIn(body, f.Excerpt):
					note(p+".excerpt", fmt.Sprintf("not found verbatim in read %d; excerpt dropped, finding unverified", f.Read))
					f.Excerpt, f.Unverified = "", true
				}
			}
			out = append(out, f)
		}
		return out
	}

	ids, given := map[string]bool{}, map[string]bool{}
	for _, rc := range r.RootCauses {
		given[rc.ID] = true
	}
	for i := range r.RootCauses {
		rc := &r.RootCauses[i]
		p := fmt.Sprintf("rootCauses[%d]", i)
		if rc.ID == "" {
			rc.ID = nextID("cause-", i+1, ids, given)
		}
		reportID(p+".id", rc.ID, &errs)
		if ids[rc.ID] {
			errs = append(errs, FieldError{p + ".id", "duplicate"})
		}
		ids[rc.ID] = true
		text(p+".statement", rc.Statement, MaxReportTextLen, true)
		text(p+".analysis", rc.Analysis, MaxReportTextLen, false)
		switch rc.Confidence {
		case ConfidenceHigh, ConfidenceMedium, ConfidenceLow:
		default:
			errs = append(errs, FieldError{p + ".confidence", "high, medium or low"})
		}
		rc.Findings = findings(p+".findings", rc.Findings)
		if len(rc.Findings) == 0 && rc.Confidence != ConfidenceLow && rc.Confidence != "" {
			note(p+".confidence", "no findings left; kept at low confidence")
			rc.Confidence = ConfidenceLow
		}
	}
	for i := range r.ExcludedCauses {
		ec := &r.ExcludedCauses[i]
		p := fmt.Sprintf("excludedCauses[%d]", i)
		text(p+".statement", ec.Statement, MaxReportTextLen, true)
		text(p+".reason", ec.Reason, MaxReportTextLen, false)
		ec.Findings = findings(p+".findings", ec.Findings)
	}
	recIDs, recGiven := map[string]bool{}, map[string]bool{}
	for _, rec := range r.Recommendations {
		recGiven[rec.ID] = true
	}
	for i := range r.Recommendations {
		rec := &r.Recommendations[i]
		p := fmt.Sprintf("recommendations[%d]", i)
		if rec.ID == "" {
			rec.ID = nextID("rec-", i+1, recIDs, recGiven)
		}
		reportID(p+".id", rec.ID, &errs)
		if recIDs[rec.ID] {
			errs = append(errs, FieldError{p + ".id", "duplicate"})
		}
		recIDs[rec.ID] = true
		text(p+".title", rec.Title, MaxReportTextLen, true)
		text(p+".rationale", rec.Rationale, MaxReportTextLen, false)
		var keep []string
		for _, a := range rec.Addresses {
			if ids[a] {
				keep = append(keep, a)
			} else {
				note(p+".addresses", fmt.Sprintf("addresses unknown cause %q; link dropped", a))
			}
		}
		rec.Addresses = keep
		if t := rec.Target; t != nil && (t.Kind == "" || !validRefID(t.ID)) {
			note(p+".target", "not a resource by kind and ID; dropped")
			rec.Target = nil
		}
		if a := rec.Action; a != nil {
			var why string
			switch {
			case a.Operation == "" || len(a.Operation) > maxReportOperationLen:
				why = "names no operation"
			case len(a.Args) > 0 && !jsonObject(a.Args):
				why = "its args aren't an object"
			case c.Action == nil:
				why = fmt.Sprintf("%s isn't a prepared action", a.Operation)
			default:
				if err := c.Action(a.Operation, a.Args); err != nil {
					why = err.Error()
				}
			}
			if why != "" {
				note(p+".action", why+"; action dropped, the advice stays")
				rec.Action = nil
			}
		}
	}
	if r.Result == ResultRootCauseIdentified && len(r.RootCauses) == 0 {
		errs = append(errs, FieldError{"rootCauses", "a rootCauseIdentified result needs at least one root cause"})
	}
	if f := quotesSecret(r, c.SecretValues); f != "" {
		errs = append(errs, FieldError{f, "quotes a Secret's value"})
	}
	if errs != nil {
		return InvestigationReport{}, nil, errs
	}
	return r, probs, nil
}

// excerptIn: the excerpt appears in the body as-is, or as the inside of a
// JSON string (a model quoting a decoded value: quotes unescaped).
func excerptIn(body, excerpt string) bool {
	if strings.Contains(body, excerpt) {
		return true
	}
	esc := jsonInner(excerpt)
	return esc != excerpt && strings.Contains(body, esc)
}

func jsonInner(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	out := strings.TrimSuffix(b.String(), "\n")
	return out[1 : len(out)-1]
}

func jsonObject(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && m != nil
}

// nextID is the first prefix<n> neither assigned nor given explicitly.
func nextID(prefix string, n int, taken, given map[string]bool) string {
	for ; ; n++ {
		if id := prefix + strconv.Itoa(n); !taken[id] && !given[id] {
			return id
		}
	}
}

func reportID(field, id string, errs *FieldErrors) {
	if len(id) > maxReportIDLen || !validRefID(id) {
		*errs = append(*errs, FieldError{field, fmt.Sprintf("letters, digits, '.', '_', '-' or ':', at most %d", maxReportIDLen)})
	}
}

// quotesSecret returns the first field quoting one of the values (or its
// JSON-escaped form), or "".
func quotesSecret(r InvestigationReport, values []string) string {
	var needles []string
	for _, v := range values {
		if len(v) < MinMaskedSecretLen {
			continue
		}
		needles = append(needles, v)
		if e := jsonInner(v); e != v {
			needles = append(needles, e)
		}
	}
	if len(needles) == 0 {
		return ""
	}
	hit := func(s string) bool {
		return s != "" && slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(s, n) })
	}
	type field struct{ path, s string }
	fs := []field{{"summary", r.Summary}, {"explanation", r.Explanation}}
	addF := func(base string, f []Finding) {
		for i, x := range f {
			fs = append(fs, field{fmt.Sprintf("%s[%d].excerpt", base, i), x.Excerpt}, field{fmt.Sprintf("%s[%d].note", base, i), x.Note})
		}
	}
	for i, c := range r.RootCauses {
		p := fmt.Sprintf("rootCauses[%d]", i)
		fs = append(fs, field{p + ".statement", c.Statement}, field{p + ".analysis", c.Analysis})
		addF(p+".findings", c.Findings)
	}
	for i, c := range r.ExcludedCauses {
		p := fmt.Sprintf("excludedCauses[%d]", i)
		fs = append(fs, field{p + ".statement", c.Statement}, field{p + ".reason", c.Reason})
		addF(p+".findings", c.Findings)
	}
	for i, rec := range r.Recommendations {
		p := fmt.Sprintf("recommendations[%d]", i)
		fs = append(fs, field{p + ".title", rec.Title}, field{p + ".rationale", rec.Rationale})
		if rec.Action != nil {
			fs = append(fs, field{p + ".action.operation", rec.Action.Operation}, field{p + ".action.args", string(rec.Action.Args)})
		}
	}
	if d := r.Draft; d != nil {
		fs = append(fs, field{"draft.summary", d.Summary}, field{"draft.impact", d.Impact}, field{"draft.rootCause", d.RootCause})
		for i, a := range d.Actions {
			fs = append(fs, field{fmt.Sprintf("draft.actions[%d].text", i), a.Text}, field{fmt.Sprintf("draft.actions[%d].owner", i), a.Owner})
		}
	}
	for _, f := range fs {
		if hit(f.s) {
			return f.path
		}
	}
	return ""
}

func cloneReport(in InvestigationReport) InvestigationReport {
	r := in
	r.RootCauses = slices.Clone(in.RootCauses)
	for i := range r.RootCauses {
		r.RootCauses[i].Findings = slices.Clone(in.RootCauses[i].Findings)
	}
	r.ExcludedCauses = slices.Clone(in.ExcludedCauses)
	for i := range r.ExcludedCauses {
		r.ExcludedCauses[i].Findings = slices.Clone(in.ExcludedCauses[i].Findings)
	}
	r.Recommendations = slices.Clone(in.Recommendations)
	for i := range r.Recommendations {
		rec := &r.Recommendations[i]
		rec.Addresses = slices.Clone(rec.Addresses)
		if rec.Target != nil {
			t := *rec.Target
			rec.Target = &t
		}
		if rec.Action != nil {
			a := *rec.Action
			a.Args = slices.Clone(a.Args)
			rec.Action = &a
		}
	}
	if in.Draft != nil {
		d := *in.Draft
		d.Actions = slices.Clone(d.Actions)
		r.Draft = &d
	}
	return r
}

// ValidateInvestigation checks an Investigation's metadata and spec: owned
// by one Incident, with a known purpose and trigger.
func ValidateInvestigation(m Metadata, s InvestigationSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindIncident || !validRefID(m.OwnerRefs[0].ID) {
		errs = append(errs, FieldError{"metadata.ownerRefs", "an Investigation is owned by one Incident"})
	}
	switch s.Purpose {
	case PurposeDiagnosis, PurposePostmortem:
	default:
		errs = append(errs, FieldError{"purpose", "diagnosis or postmortem"})
	}
	switch s.Trigger {
	case TriggerOnDemand, TriggerAutomatic:
	default:
		errs = append(errs, FieldError{"trigger", "onDemand or automatic"})
	}
	if s.WindowMinutes < 0 || s.WindowMinutes > MaxInvestigationWindowMinutes {
		errs = append(errs, FieldError{"windowMinutes", fmt.Sprintf("1 to %d (0 is the default, %d)", MaxInvestigationWindowMinutes, DefaultInvestigationWindowMinutes)})
	}
	incidentText("notes", s.Notes, MaxInvestigationNotesLen, false, &errs)
	switch s.Runner {
	case "", RunnerPlugin, RunnerWatcher, RunnerBuiltIn:
	default:
		errs = append(errs, FieldError{"runner", "plugin, watcher or builtIn"})
	}
	validAccess(s.Access, &errs)
	if s.Access == AccessCluster && s.Trigger == TriggerAutomatic {
		errs = append(errs, FieldError{"access", "an automatic run starts at stored access; only a person raises it"})
	}
	if s.Continues != "" && !validRefID(s.Continues) {
		errs = append(errs, FieldError{"continues", "an Investigation's ID"})
	}
	return orNil(errs)
}

// Past causes (plan decision 15, criterion 14).
const (
	PastCausesWindow = 90 * 24 * time.Hour
	MaxPastIncidents = 20
)

// PastIncident is a candidate for PastCauses: an Incident with its
// Investigations.
type PastIncident struct {
	Incident       Incident
	Investigations []Investigation
}

// PastCause is a closed Incident like this one, with the root causes
// people accepted.
type PastCause struct {
	IncidentID string    `json:"incidentId"`
	Name       string    `json:"name"`
	Title      string    `json:"title"`
	ClosedAt   time.Time `json:"closedAt"`
	// Shared says what links it: "rule:<id>" and "component:<id>".
	Shared         []string `json:"shared"`
	AcceptedCauses []string `json:"acceptedCauses,omitempty"`
	// PostmortemRootCause is the postmortem's own, when written.
	PostmortemRootCause string `json:"postmortemRootCause,omitempty"`
}

// PastCauses picks, from candidates, the Incidents closed in the last 90
// days (inclusive) that share an AlertRule or a Component with inc, newest
// first, at most 20. Filtering to what the caller may read is the API's.
func PastCauses(now time.Time, inc Incident, candidates []PastIncident) []PastCause {
	rules, comps := incidentLinks(inc)
	var out []PastCause
	for _, c := range candidates {
		p := c.Incident
		if p.Metadata.ID == inc.Metadata.ID || p.Spec.Status != IncidentClosed || p.Status.ClosedAt == nil {
			continue
		}
		at := *p.Status.ClosedAt
		if at.After(now) || now.Sub(at) > PastCausesWindow {
			continue
		}
		pr, pc := incidentLinks(p)
		var shared []string
		for _, r := range pr {
			if slices.Contains(rules, r) {
				shared = append(shared, "rule:"+r)
			}
		}
		for _, id := range pc {
			if slices.Contains(comps, id) {
				shared = append(shared, "component:"+id)
			}
		}
		if len(shared) == 0 {
			continue
		}
		pcause := PastCause{IncidentID: p.Metadata.ID, Name: IncidentName(p.Status.Number), Title: p.Spec.Title, ClosedAt: at, Shared: shared}
		if p.Spec.Postmortem != nil {
			pcause.PostmortemRootCause = p.Spec.Postmortem.RootCause
		}
		for _, iv := range c.Investigations {
			j, rep := iv.Status.Judgements, iv.Status.Report
			if j == nil || rep == nil {
				continue
			}
			for _, rc := range rep.RootCauses {
				if j.RootCauses[rc.ID] == JudgementAccepted && !slices.Contains(pcause.AcceptedCauses, rc.Statement) {
					pcause.AcceptedCauses = append(pcause.AcceptedCauses, rc.Statement)
				}
			}
		}
		out = append(out, pcause)
	}
	slices.SortStableFunc(out, func(a, b PastCause) int { return b.ClosedAt.Compare(a.ClosedAt) })
	if len(out) > MaxPastIncidents {
		out = out[:MaxPastIncidents]
	}
	return out
}

// incidentLinks are an Incident's AlertRule IDs and Component IDs.
func incidentLinks(inc Incident) (rules, comps []string) {
	for _, a := range inc.Status.Alerts {
		if a.RuleID != "" && !slices.Contains(rules, a.RuleID) {
			rules = append(rules, a.RuleID)
		}
	}
	for _, s := range IncidentAffected(inc.Status.Alerts, inc.Spec.Affected) {
		if s.Kind == KindComponent {
			comps = append(comps, s.ID)
		}
	}
	return rules, comps
}
