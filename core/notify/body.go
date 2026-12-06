package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Events a notification can carry.
const (
	EventFiring   = resource.DeliveryEventFiring
	EventResolved = resource.DeliveryEventResolved
	EventTest     = "test"
	// EventInvestigated: an Incident's automatic Investigation succeeded
	// (spec 029); Detail is the report's summary.
	EventInvestigated = resource.DeliveryEventInvestigated
	// EventBudgetThreshold: a Budget's threshold was crossed (spec 030);
	// Message.Budget says which.
	EventBudgetThreshold = resource.DeliveryEventBudgetThreshold
)

// maxDetailLen caps the caller's condition line, so a card stays well
// under Telegram's 4,096 characters (T001: 4,097 gave 400).
const maxDetailLen = 300

// Message is one notification, in the sender's terms. The caller (the
// evaluator) composes Detail, the condition line, so this package knows
// nothing about conditions: "CPU above 90% of limit for 5 min (now
// 97%)", or for a resolution "CPU back under 90% (now 41%) after 7 min".
type Message struct {
	Event       string
	AlertID     string
	Rule        string
	Severity    resource.Severity
	State       string
	Summary     string
	Project     string
	Application string
	Component   string
	Environment string
	Detail      string
	// Source names the install in the footer.
	Source     string
	StartedAt  time.Time
	ResolvedAt *time.Time
	Value      float64
	Threshold  float64
	ConsoleURL string
	// ThreadRef is the firing's reference (Telegram message_id, email
	// Message-ID) that a resolution replies to.
	ThreadRef string
	// Incident is set when the notification is an Incident's (spec 028):
	// a webhook then gets serendip.incident.v1.
	Incident *IncidentInfo
	// Budget is set when the notification is a Budget's (spec 030): a
	// webhook then gets serendip.budget.v1.
	Budget *BudgetInfo
}

// BudgetInfo is a budget notification's own fields. Amounts are in
// Currency, for display.
type BudgetInfo struct {
	Name string
	// Amount is the month's budget.
	Amount   float64
	Currency string
	// Month is the UTC month crossed in, YYYY-MM.
	Month string
	// Percent and Type are the threshold: actual or forecast.
	Percent float64
	Type    string
	// Value is what crossed it: the actual or the forecast, then.
	Value float64
	// Spend is the month's actual now, and Forecast its month-end
	// forecast (nil without one).
	Spend    float64
	Forecast *float64
	// Quality is the month's data quality: complete, partial or
	// insufficient.
	Quality string
}

// BudgetLines are a budget notification's summary and detail lines.
func BudgetLines(b BudgetInfo) (summary, detail string) {
	cur := ""
	if b.Currency != "" {
		cur = " " + b.Currency
	}
	pct := strconv.FormatFloat(b.Percent, 'f', -1, 64) + "%"
	if b.Type == resource.ThresholdForecast {
		summary = fmt.Sprintf("Budget %s is forecast to reach %s of %s%s in %s: %s%s forecast",
			b.Name, pct, money(b.Amount), cur, b.Month, money(b.Value), cur)
	} else {
		summary = fmt.Sprintf("Budget %s reached %s of %s%s in %s: %s%s spent",
			b.Name, pct, money(b.Amount), cur, b.Month, money(b.Value), cur)
	}
	switch b.Quality {
	case "partial":
		detail = "Data partial: some hours weren't observed, so the actual is at least this."
	case "complete":
		detail = "Data complete."
	case "insufficient":
		detail = "Data insufficient for a forecast."
	}
	if b.Type == resource.ThresholdForecast {
		detail = strings.TrimSpace(detail + " A straight-line estimate over the last 28 days.")
	}
	return summary, detail
}

// money renders an amount for a person: two decimals, or three
// significant digits below one cent so a tiny amount isn't shown as 0.
// Both match the console's money() (toFixed(2), toPrecision(3)).
func money(v float64) string {
	if v != 0 && v < 0.01 && v > -0.01 {
		return precision3(v)
	}
	// Half away from zero, as the console rounds: 158.125 is 158.13.
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', 2, 64)
}

// precision3 is JavaScript's Number.prototype.toPrecision(3): three
// significant digits, fixed notation, and exponent notation ("5.00e-7")
// only below 1e-6, as the console renders a tiny amount.
func precision3(v float64) string {
	e := strconv.FormatFloat(v, 'e', 2, 64) // "-5.00e-05": rounded to 3 digits
	i := strings.IndexByte(e, 'e')
	exp, _ := strconv.Atoi(e[i+1:])
	if exp < -6 {
		return e[:i] + "e" + strconv.Itoa(exp)
	}
	return strconv.FormatFloat(v, 'f', 2-exp, 64)
}

// IncidentInfo is an Incident notification's own fields.
type IncidentInfo struct {
	Number   int64
	Title    string
	Severity string
	Status   string
	// Event is the Incident's: opened, severityRaised, reopened or
	// resolved.
	Event  string
	Alerts int
	Firing int
	// Investigation is set on an investigated notification (spec 029).
	Investigation *InvestigationInfo
}

// InvestigationInfo is what an investigated notification says of the run.
type InvestigationInfo struct {
	ID string
	// Result is rootCauseIdentified or noRootCauseIdentified.
	Result  string
	Summary string
	// NeedsClusterAccess: the run found no proper cause at stored access,
	// and a person may continue it with live cluster reads.
	NeedsClusterAccess bool
}

// NeedsClusterAccessLine is the investigated notification's line for
// such a run (specs/029-ai-diagnosis plan decision 18).
const NeedsClusterAccessLine = "No proper cause found in stored data; a person can continue the investigation with live cluster reads."

// oneLine keeps a value on one line, capped at max runes.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max-1]) + "…"
	}
	return s
}

// escapeHTML escapes what Telegram's HTML mode and an HTML email part
// parse: &, < and >, and " for attribute values. T001: a summary holding
// <b>, & and </a> escaped this way shows as text.
func escapeHTML(s string) string {
	return htmlEscaper.Replace(s)
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// attrEscaper also escapes quotes, for an href.
var attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

// WebhookVersion is the webhook body's version (operations.md).
const WebhookVersion = "serendip.alert.v1"

// WebhookBody is serendip.alert.v1.
type WebhookBody struct {
	Version string       `json:"version"`
	Event   string       `json:"event"`
	Alert   WebhookAlert `json:"alert"`
}

// WebhookAlert is the alert inside a serendip.alert.v1 body.
type WebhookAlert struct {
	ID          string     `json:"id"`
	Rule        string     `json:"rule"`
	Severity    string     `json:"severity"`
	Summary     string     `json:"summary"`
	State       string     `json:"state"`
	Project     string     `json:"project,omitempty"`
	Application string     `json:"application,omitempty"`
	Component   string     `json:"component,omitempty"`
	Environment string     `json:"environment,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
	Value       float64    `json:"value"`
	Threshold   float64    `json:"threshold"`
	ConsoleURL  string     `json:"consoleUrl,omitempty"`
}

// IncidentWebhookVersion is an Incident's webhook body's version.
const IncidentWebhookVersion = "serendip.incident.v1"

// IncidentWebhookBody is serendip.incident.v1.
type IncidentWebhookBody struct {
	Version  string          `json:"version"`
	Event    string          `json:"event"`
	Incident WebhookIncident `json:"incident"`
	// Investigation is set on an investigated event (spec 029).
	Investigation *WebhookInvestigation `json:"investigation,omitempty"`
}

// WebhookInvestigation is the run an investigated event reports.
type WebhookInvestigation struct {
	ID                 string `json:"id"`
	Result             string `json:"result"`
	Summary            string `json:"summary"`
	NeedsClusterAccess bool   `json:"needsClusterAccess,omitempty"`
}

// WebhookIncident is the incident inside a serendip.incident.v1 body.
type WebhookIncident struct {
	ID          string     `json:"id"`
	Number      int64      `json:"number"`
	Title       string     `json:"title"`
	Severity    string     `json:"severity"`
	Status      string     `json:"status"`
	Alerts      int        `json:"alerts"`
	Firing      int        `json:"firing"`
	Project     string     `json:"project,omitempty"`
	Application string     `json:"application,omitempty"`
	Environment string     `json:"environment,omitempty"`
	OpenedAt    time.Time  `json:"openedAt"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
	ConsoleURL  string     `json:"consoleUrl,omitempty"`
}

// BudgetWebhookVersion is a Budget's webhook body's version.
const BudgetWebhookVersion = "serendip.budget.v1"

// BudgetWebhookBody is serendip.budget.v1.
type BudgetWebhookBody struct {
	Version string        `json:"version"`
	Event   string        `json:"event"`
	Budget  WebhookBudget `json:"budget"`
}

// WebhookBudget is the budget inside a serendip.budget.v1 body.
type WebhookBudget struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Project    string           `json:"project,omitempty"`
	Month      string           `json:"month"`
	Amount     float64          `json:"amount"`
	Currency   string           `json:"currency,omitempty"`
	Threshold  WebhookThreshold `json:"threshold"`
	Value      float64          `json:"value"`
	Spend      float64          `json:"spend"`
	Forecast   *float64         `json:"forecast,omitempty"`
	Quality    string           `json:"quality,omitempty"`
	CrossedAt  time.Time        `json:"crossedAt"`
	Summary    string           `json:"summary"`
	ConsoleURL string           `json:"consoleUrl,omitempty"`
}

// WebhookThreshold is a budget threshold.
type WebhookThreshold struct {
	Percent float64 `json:"percent"`
	Type    string  `json:"type"`
}

// webhookBody renders m as serendip.alert.v1, an Incident's as
// serendip.incident.v1, or a Budget's as serendip.budget.v1.
func webhookBody(m Message) ([]byte, error) {
	if b := m.Budget; b != nil {
		return json.Marshal(BudgetWebhookBody{Version: BudgetWebhookVersion, Event: m.Event, Budget: WebhookBudget{
			ID: m.AlertID, Name: b.Name, Project: m.Project, Month: b.Month, Amount: b.Amount, Currency: b.Currency,
			Threshold: WebhookThreshold{Percent: b.Percent, Type: b.Type}, Value: b.Value, Spend: b.Spend,
			Forecast: b.Forecast, Quality: b.Quality, CrossedAt: m.StartedAt.UTC(), Summary: m.Summary, ConsoleURL: m.ConsoleURL,
		}})
	}
	if in := m.Incident; in != nil {
		b := IncidentWebhookBody{Version: IncidentWebhookVersion, Event: in.Event, Incident: WebhookIncident{
			ID: m.AlertID, Number: in.Number, Title: in.Title, Severity: in.Severity, Status: in.Status,
			Alerts: in.Alerts, Firing: in.Firing, Project: m.Project, Application: m.Application, Environment: m.Environment,
			OpenedAt: m.StartedAt.UTC(), ResolvedAt: utcPtr(m.ResolvedAt), ConsoleURL: m.ConsoleURL,
		}}
		if x := in.Investigation; x != nil {
			b.Investigation = &WebhookInvestigation{ID: x.ID, Result: x.Result, Summary: x.Summary, NeedsClusterAccess: x.NeedsClusterAccess}
		}
		return json.Marshal(b)
	}
	return json.Marshal(WebhookBody{Version: WebhookVersion, Event: m.Event, Alert: WebhookAlert{
		ID: m.AlertID, Rule: m.Rule, Severity: string(m.Severity), Summary: m.Summary, State: m.State,
		Project: m.Project, Application: m.Application, Component: m.Component, Environment: m.Environment,
		StartedAt: m.StartedAt.UTC(), ResolvedAt: utcPtr(m.ResolvedAt), Value: m.Value, Threshold: m.Threshold,
		ConsoleURL: m.ConsoleURL,
	}})
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// SignatureHeader carries the webhook's signature.
const SignatureHeader = "X-Serendip-Signature"

// Sign is the signature header's value: t=<unix>,v1=<hex HMAC-SHA256 of
// t + "." + body>, so a receiver can refuse a replay by its age.
func Sign(secret []byte, at time.Time, body []byte) string {
	t := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(t))
	mac.Write([]byte("."))
	mac.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
