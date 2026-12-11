package resource

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Incidents (spec 028, ADR 0026): a problem people work, made from Alerts
// by the alert evaluator or by hand, after Microsoft Sentinel's incident.
// The spec is what people set; the status is the server's.
const (
	KindIncident        Kind = "Incident"
	KindIncidentComment Kind = "IncidentComment"
)

// IncidentSeverity is Sentinel's scale.
type IncidentSeverity string

const (
	IncidentHigh          IncidentSeverity = "high"
	IncidentMedium        IncidentSeverity = "medium"
	IncidentLow           IncidentSeverity = "low"
	IncidentInformational IncidentSeverity = "informational"
)

// Rank orders severities; 0 is not a severity.
func (s IncidentSeverity) Rank() int {
	switch s {
	case IncidentInformational:
		return 1
	case IncidentLow:
		return 2
	case IncidentMedium:
		return 3
	case IncidentHigh:
		return 4
	}
	return 0
}

// IncidentSeverityOf maps an Alert's severity (plan decision 2):
// critical is high, warning medium, info low.
func IncidentSeverityOf(s Severity) IncidentSeverity {
	switch s {
	case SeverityCritical:
		return IncidentHigh
	case SeverityWarning:
		return IncidentMedium
	}
	return IncidentLow
}

// AlertSeverity is the Alert severity a channel's minSeverity compares
// with (plan decision 5): high counts as critical, medium as warning,
// low and informational as info.
func (s IncidentSeverity) AlertSeverity() Severity {
	switch s {
	case IncidentHigh:
		return SeverityCritical
	case IncidentMedium:
		return SeverityWarning
	}
	return SeverityInfo
}

// IncidentState is the lifecycle (plan decision 2): Sentinel's New,
// Active and Closed, with Resolved between (operations.md's
// Verification step).
type IncidentState string

const (
	IncidentNew      IncidentState = "new"
	IncidentActive   IncidentState = "active"
	IncidentResolved IncidentState = "resolved"
	IncidentClosed   IncidentState = "closed"
)

// Open is new or active: what Alerts can join.
func (s IncidentState) Open() bool { return s == IncidentNew || s == IncidentActive }

// Classifications on close, as Sentinel's.
const (
	ClassTruePositive   = "truePositive"
	ClassBenignPositive = "benignPositive"
	ClassFalsePositive  = "falsePositive"
	ClassUndetermined   = "undetermined"
)

// Limits (plan decisions 1, 3 and 7; Sentinel's for comments and Alerts).
const (
	MaxIncidentAlerts      = 150
	MaxIncidentComments    = 100
	MaxIncidentCommentLen  = 30000
	MaxIncidentTitleLen    = 200
	MaxIncidentTextLen     = 8000
	MaxIncidentAffected    = 50
	MaxPostmortemActions   = 20
	MaxPostmortemActionLen = 1000
	maxIncidentOwnerLen    = 256
)

// IncidentResolution is what resolving says: what stopped the impact,
// and, when an Alert still fires, why it's resolved anyway.
type IncidentResolution struct {
	Summary        string `json:"summary,omitempty"`
	OverrideReason string `json:"overrideReason,omitempty"`
}

// Postmortem is written from resolved on (plan decision 7).
type Postmortem struct {
	Summary   string             `json:"summary,omitempty"`
	Impact    string             `json:"impact,omitempty"`
	RootCause string             `json:"rootCause,omitempty"`
	Actions   []PostmortemAction `json:"actions,omitempty"`
}

// PostmortemAction is one follow-up.
type PostmortemAction struct {
	Text  string `json:"text"`
	Owner string `json:"owner,omitempty"`
	Done  bool   `json:"done,omitempty"`
}

// IncidentSpec is what people set. Status changes go through the status
// route (plan decision 10), checked by ValidateIncidentTransition.
type IncidentSpec struct {
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Severity    IncidentSeverity `json:"severity"`
	Status      IncidentState    `json:"status"`
	// Owner is the principal working it, as an actor ("person:ana").
	Owner                 string              `json:"owner,omitempty"`
	Classification        string              `json:"classification,omitempty"`
	ClassificationComment string              `json:"classificationComment,omitempty"`
	Resolution            *IncidentResolution `json:"resolution,omitempty"`
	// Affected are resources added by hand (plan decision 8).
	Affected   []Scope     `json:"affected,omitempty"`
	Postmortem *Postmortem `json:"postmortem,omitempty"`
}

// IncidentAlert is the Incident's copy of one Alert (plan decision 3),
// so its timeline outlives the Alert's retention.
type IncidentAlert struct {
	AlertID       string     `json:"alertId"`
	RuleID        string     `json:"ruleId"`
	ComponentID   string     `json:"componentId,omitempty"`
	ApplicationID string     `json:"applicationId,omitempty"`
	EnvironmentID string     `json:"environmentId,omitempty"`
	NodeID        string     `json:"nodeId,omitempty"`
	Severity      Severity   `json:"severity"`
	Summary       string     `json:"summary"`
	State         string     `json:"state"`
	StartedAt     time.Time  `json:"startedAt"`
	ResolvedAt    *time.Time `json:"resolvedAt,omitempty"`
	JoinedAt      time.Time  `json:"joinedAt"`
	// ByHand marks one a person added (POST …/alerts).
	ByHand bool `json:"byHand,omitempty"`
}

// IncidentStatus is the server's.
type IncidentStatus struct {
	Status
	// Number is the install-wide sequence number, shown INC-<n> (plan
	// decision 6).
	Number int64           `json:"number"`
	Alerts []IncidentAlert `json:"alerts,omitempty"`
	// Affected is computed from the Alerts and spec.affected.
	Affected []Scope `json:"affected,omitempty"`
	// SeverityPinned: a person set the severity, so joining Alerts no
	// longer raise it.
	SeverityPinned bool       `json:"severityPinned,omitempty"`
	OpenedAt       time.Time  `json:"openedAt"`
	ResolvedAt     *time.Time `json:"resolvedAt,omitempty"`
	ClosedAt       *time.Time `json:"closedAt,omitempty"`
	// OpenedBy is "rule:<id>" for one an Alert opened, else the actor.
	OpenedBy   string          `json:"openedBy,omitempty"`
	Deliveries []AlertDelivery `json:"deliveries,omitempty"`
}

type Incident = Resource[IncidentSpec, IncidentStatus]

// Incident delivery events (plan decision 5); a resolution uses
// DeliveryEventResolved, as an Alert's does.
const (
	DeliveryEventOpened         = "opened"
	DeliveryEventSeverityRaised = "severityRaised"
	// DeliveryEventReopened: a resolved Incident's Alert fired again.
	DeliveryEventReopened = "reopened"
	// DeliveryEventInvestigated: an automatic Investigation succeeded
	// (spec 029 plan decision 9); the delivery's Ref is its ID.
	DeliveryEventInvestigated = "investigated"
)

// AddDelivery appends d with the cap and order an Alert's deliveries have.
func (s *IncidentStatus) AddDelivery(d AlertDelivery) {
	st := AlertStatus{Deliveries: s.Deliveries}
	st.AddDelivery(d)
	s.Deliveries = st.Deliveries
}

// Channels are the channels the Incident notifies: those its deliveries
// name, in order, each once (an Incident opened by hand has none).
func (s IncidentStatus) Channels() []string {
	var out []string
	for _, d := range s.Deliveries {
		if !slices.Contains(out, d.ChannelID) {
			out = append(out, d.ChannelID)
		}
	}
	return out
}

// Notify queues event to each of the Incident's channels; it reports
// whether any was queued.
func (s *IncidentStatus) Notify(event string, at time.Time) bool {
	chs := s.Channels()
	for _, ch := range chs {
		s.AddDelivery(AlertDelivery{ChannelID: ch, Event: event, State: DeliveryPending, At: at})
	}
	return len(chs) > 0
}

// Pending says whether any delivery waits to be sent.
func (s IncidentStatus) Pending() bool {
	return slices.ContainsFunc(s.Deliveries, func(d AlertDelivery) bool { return d.State == DeliveryPending })
}

// IncidentName is an Incident's display name: INC-<n>.
func IncidentName(n int64) string { return fmt.Sprintf("INC-%d", n) }

// IncidentSequence is the store sequence Incident numbers come from.
const IncidentSequence = "incident"

// IncidentNumberKey is the Incident store's unique key: its number.
func IncidentNumberKey(r Incident) string {
	if r.Status.Number <= 0 {
		return ""
	}
	return fmt.Sprint(r.Status.Number)
}

// Firing lists the Incident's Alerts that are firing.
func (s IncidentStatus) Firing() []IncidentAlert {
	var out []IncidentAlert
	for _, a := range s.Alerts {
		if a.State == AlertFiring {
			out = append(out, a)
		}
	}
	return out
}

// HighestAlertSeverity is the highest of its Alerts', mapped; "" with
// no Alerts.
func (s IncidentStatus) HighestAlertSeverity() IncidentSeverity {
	var best IncidentSeverity
	for _, a := range s.Alerts {
		if m := IncidentSeverityOf(a.Severity); m.Rank() > best.Rank() {
			best = m
		}
	}
	return best
}

// IncidentAffected is an Incident's affected resources (plan decision 8):
// its Alerts' Components, Applications and Environments, then those added
// by hand, each once.
func IncidentAffected(alerts []IncidentAlert, byHand []Scope) []Scope {
	var out []Scope
	add := func(k Kind, id string) {
		if id == "" {
			return
		}
		s := Scope{Kind: k, ID: id}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, a := range alerts {
		add(KindComponent, a.ComponentID)
		add(KindApplication, a.ApplicationID)
		add(KindEnvironment, a.EnvironmentID)
	}
	for _, s := range byHand {
		add(s.Kind, s.ID)
	}
	return out
}

// IncidentCommentSpec is a comment's text: plain text, never rendered as
// HTML or Markdown, and data, never instructions, to an AI (spec 029).
type IncidentCommentSpec struct {
	Text string `json:"text"`
}

// IncidentCommentStatus is the server's: who wrote it and when it was
// last edited.
type IncidentCommentStatus struct {
	Status
	Author   string     `json:"author"`
	EditedAt *time.Time `json:"editedAt,omitempty"`
}

type IncidentComment = Resource[IncidentCommentSpec, IncidentCommentStatus]

// AlertRuleIncidents is an AlertRule's incident settings (plan decision
// 3; Sentinel: an analytics rule's incident settings).
type AlertRuleIncidents struct {
	// Create says whether its Alerts make Incidents; absent, a critical
	// rule does and others don't.
	Create *bool `json:"create,omitempty"`
	// Grouping is none (the default, as in Sentinel),
	// applicationEnvironment or rule.
	Grouping      string `json:"grouping,omitempty"`
	WindowMinutes int    `json:"windowMinutes,omitempty"`
	// Investigate starts an automatic Investigation when the rule opens
	// an Incident (spec 029, plan decision 9); off by default.
	Investigate bool `json:"investigate,omitempty"`
}

// Grouping modes.
const (
	GroupingNone                   = "none"
	GroupingApplicationEnvironment = "applicationEnvironment"
	GroupingRule                   = "rule"
)

// Grouping window bounds and default (Sentinel's: 5 minutes to 7 days,
// 5 hours).
const (
	MinGroupingWindowMinutes     = 5
	MaxGroupingWindowMinutes     = 7 * 24 * 60
	DefaultGroupingWindowMinutes = 5 * 60
)

// CreatesIncidents says whether a rule's Alerts make Incidents.
func (s AlertRuleSpec) CreatesIncidents() bool {
	if s.Incidents != nil && s.Incidents.Create != nil {
		return *s.Incidents.Create
	}
	return s.Severity == SeverityCritical
}

// IncidentGrouping is the rule's grouping, defaulted.
func (s AlertRuleSpec) IncidentGrouping() string {
	if s.Incidents == nil || s.Incidents.Grouping == "" {
		return GroupingNone
	}
	return s.Incidents.Grouping
}

// IncidentWindow is the rule's grouping window, defaulted.
func (s AlertRuleSpec) IncidentWindow() time.Duration {
	m := DefaultGroupingWindowMinutes
	if s.Incidents != nil && s.Incidents.WindowMinutes > 0 {
		m = s.Incidents.WindowMinutes
	}
	return time.Duration(m) * time.Minute
}

// Investigates says whether an Incident the rule opens gets an automatic
// Investigation (spec 029); only a rule that creates Incidents can.
func (s AlertRuleSpec) Investigates() bool {
	return s.CreatesIncidents() && s.Incidents != nil && s.Incidents.Investigate
}

func validateRuleIncidents(in *AlertRuleIncidents) FieldErrors {
	if in == nil {
		return nil
	}
	var errs FieldErrors
	switch in.Grouping {
	case "", GroupingNone, GroupingApplicationEnvironment, GroupingRule:
	default:
		errs = append(errs, FieldError{"incidents.grouping", "none, applicationEnvironment or rule"})
	}
	if in.WindowMinutes != 0 && (in.WindowMinutes < MinGroupingWindowMinutes || in.WindowMinutes > MaxGroupingWindowMinutes) {
		errs = append(errs, FieldError{"incidents.windowMinutes", fmt.Sprintf("%d to %d (5 minutes to 7 days)", MinGroupingWindowMinutes, MaxGroupingWindowMinutes)})
	}
	return errs
}

// incidentAffectedKinds are the kinds spec.affected may name.
var incidentAffectedKinds = map[Kind]bool{
	KindComponent: true, KindApplication: true, KindEnvironment: true, KindDeployment: true,
}

func incidentText(field, s string, max int, required bool, errs *FieldErrors) {
	switch {
	case required && strings.TrimSpace(s) == "":
		*errs = append(*errs, FieldError{field, "required"})
	case utf8.RuneCountInString(s) > max:
		*errs = append(*errs, FieldError{field, fmt.Sprintf("at most %d characters", max)})
	case strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\t' && r != '\r' }):
		*errs = append(*errs, FieldError{field, "control characters aren't allowed"})
	}
}

// ValidateIncident checks an Incident's metadata and spec on their own;
// ValidateIncidentTransition checks a change.
func ValidateIncident(m Metadata, s IncidentSpec) error {
	var errs FieldErrors
	switch {
	case len(m.OwnerRefs) == 0:
	case len(m.OwnerRefs) == 1 && m.OwnerRefs[0].Kind == KindProject && validRefID(m.OwnerRefs[0].ID):
	default:
		errs = append(errs, FieldError{"metadata.ownerRefs", "an Incident is owned by one Project, or by nothing (a platform Incident)"})
	}
	incidentText("title", s.Title, MaxIncidentTitleLen, true, &errs)
	incidentText("description", s.Description, MaxIncidentTextLen, false, &errs)
	if s.Severity.Rank() == 0 {
		errs = append(errs, FieldError{"severity", "high, medium, low or informational"})
	}
	switch s.Status {
	case IncidentNew, IncidentActive, IncidentResolved, IncidentClosed:
	default:
		errs = append(errs, FieldError{"status", "new, active, resolved or closed"})
	}
	incidentText("owner", s.Owner, maxIncidentOwnerLen, false, &errs)
	switch s.Classification {
	case "", ClassTruePositive, ClassBenignPositive, ClassFalsePositive, ClassUndetermined:
	default:
		errs = append(errs, FieldError{"classification", "truePositive, benignPositive, falsePositive or undetermined"})
	}
	incidentText("classificationComment", s.ClassificationComment, MaxIncidentTextLen, false, &errs)
	if r := s.Resolution; r != nil {
		incidentText("resolution.summary", r.Summary, MaxIncidentTextLen, false, &errs)
		incidentText("resolution.overrideReason", r.OverrideReason, MaxIncidentTextLen, false, &errs)
	}
	if len(s.Affected) > MaxIncidentAffected {
		errs = append(errs, FieldError{"affected", fmt.Sprintf("at most %d", MaxIncidentAffected)})
	}
	for i, a := range s.Affected {
		if !incidentAffectedKinds[a.Kind] || !validRefID(a.ID) {
			errs = append(errs, FieldError{fmt.Sprintf("affected[%d]", i), "a Component, Application, Environment or Deployment by ID"})
		}
	}
	if p := s.Postmortem; p != nil {
		incidentText("postmortem.summary", p.Summary, MaxIncidentTextLen, false, &errs)
		incidentText("postmortem.impact", p.Impact, MaxIncidentTextLen, false, &errs)
		incidentText("postmortem.rootCause", p.RootCause, MaxIncidentTextLen, false, &errs)
		if len(p.Actions) > MaxPostmortemActions {
			errs = append(errs, FieldError{"postmortem.actions", fmt.Sprintf("at most %d", MaxPostmortemActions)})
		}
		for i, a := range p.Actions {
			incidentText(fmt.Sprintf("postmortem.actions[%d].text", i), a.Text, MaxPostmortemActionLen, true, &errs)
			incidentText(fmt.Sprintf("postmortem.actions[%d].owner", i), a.Owner, maxIncidentOwnerLen, false, &errs)
		}
	}
	if errs != nil {
		return errs
	}
	return nil
}

// ValidateIncidentTransition checks a change from before (nil on create)
// to after, given whether any of its Alerts is firing (plan decision 2):
//   - a new Incident starts new or active;
//   - resolving needs resolution.summary, and resolution.overrideReason
//     while an Alert fires;
//   - closing needs a classification, and a high true positive a
//     postmortem with a summary and a root cause. Only a false or benign
//     positive closes straight from new or active (there's nothing to
//     fix); otherwise resolve first;
//   - a closed Incident only reopens (to active) or has its postmortem
//     changed;
//   - the postmortem is written from resolved on;
//   - nothing goes back to new.
func ValidateIncidentTransition(before *IncidentSpec, after IncidentSpec, firing bool) error {
	var errs FieldErrors
	if before == nil {
		if after.Status != IncidentNew && after.Status != IncidentActive {
			errs = append(errs, FieldError{"status", "a new Incident is new or active; resolve and close it afterwards"})
		}
		if after.Postmortem != nil {
			errs = append(errs, FieldError{"postmortem", "written once the Incident is resolved"})
		}
		return orNil(errs)
	}
	if after.Status.Open() && !postmortemEqual(before.Postmortem, after.Postmortem) {
		errs = append(errs, FieldError{"postmortem", "written once the Incident is resolved"})
		return orNil(errs)
	}
	from, to := before.Status, after.Status
	if from == IncidentClosed && to == IncidentClosed {
		b, a := *before, after
		b.Postmortem, a.Postmortem = nil, nil
		if !incidentSpecEqual(b, a) {
			errs = append(errs, FieldError{"status", "a closed Incident can only have its postmortem changed, or be reopened"})
		}
		return orNil(errs)
	}
	if from == to {
		return nil
	}
	switch {
	case to == IncidentNew:
		errs = append(errs, FieldError{"status", "an Incident can't go back to new"})
	case to == IncidentActive:
		// Taking it (from new) or reopening (from resolved or closed).
	case to == IncidentResolved:
		if from == IncidentClosed {
			errs = append(errs, FieldError{"status", "reopen a closed Incident first"})
			break
		}
		errs = append(errs, resolveChecks(after, firing)...)
	case to == IncidentClosed:
		if after.Classification == "" {
			errs = append(errs, FieldError{"classification", "required to close: truePositive, benignPositive, falsePositive or undetermined"})
			break
		}
		if from.Open() && after.Classification != ClassFalsePositive && after.Classification != ClassBenignPositive {
			errs = append(errs, FieldError{"status", "resolve it first: only a false or benign positive closes straight from " + string(from)})
			break
		}
		if after.Severity == IncidentHigh && after.Classification == ClassTruePositive {
			p := after.Postmortem
			if p == nil || strings.TrimSpace(p.Summary) == "" || strings.TrimSpace(p.RootCause) == "" {
				errs = append(errs, FieldError{"postmortem", "a high true positive needs a postmortem with a summary and a root cause to close"})
			}
		}
	}
	return orNil(errs)
}

func resolveChecks(s IncidentSpec, firing bool) FieldErrors {
	var errs FieldErrors
	if s.Resolution == nil || strings.TrimSpace(s.Resolution.Summary) == "" {
		errs = append(errs, FieldError{"resolution.summary", "required to resolve: what stopped the impact"})
	}
	if firing && (s.Resolution == nil || strings.TrimSpace(s.Resolution.OverrideReason) == "") {
		errs = append(errs, FieldError{"resolution.overrideReason", "an Alert is still firing: say why it's resolved anyway"})
	}
	return errs
}

func incidentSpecEqual(a, b IncidentSpec) bool {
	if a.Title != b.Title || a.Description != b.Description || a.Severity != b.Severity || a.Status != b.Status ||
		a.Owner != b.Owner || a.Classification != b.Classification || a.ClassificationComment != b.ClassificationComment {
		return false
	}
	if (a.Resolution == nil) != (b.Resolution == nil) || (a.Resolution != nil && *a.Resolution != *b.Resolution) {
		return false
	}
	if len(a.Affected) != len(b.Affected) {
		return false
	}
	for i := range a.Affected {
		if a.Affected[i] != b.Affected[i] {
			return false
		}
	}
	return true
}

func postmortemEqual(a, b *Postmortem) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Summary != b.Summary || a.Impact != b.Impact || a.RootCause != b.RootCause || len(a.Actions) != len(b.Actions) {
		return false
	}
	for i := range a.Actions {
		if a.Actions[i] != b.Actions[i] {
			return false
		}
	}
	return true
}

func orNil(errs FieldErrors) error {
	if errs != nil {
		return errs
	}
	return nil
}

// ValidateIncidentComment checks a comment: owned by one Incident, with
// text.
func ValidateIncidentComment(m Metadata, s IncidentCommentSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindIncident || !validRefID(m.OwnerRefs[0].ID) {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a comment is owned by one Incident"})
	}
	incidentText("text", s.Text, MaxIncidentCommentLen, true, &errs)
	return orNil(errs)
}
