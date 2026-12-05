package notify_test

import (
	"encoding/json"
	netmail "net/mail"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
)

// An Incident's webhook is serendip.incident.v1 (spec 028), and an
// Alert's stays serendip.alert.v1.
func TestWebhookBody_Incident(t *testing.T) {
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	raw, err := notify.WebhookBodyOf(notify.Message{
		Event: notify.EventFiring, AlertID: "inc-id", Severity: "critical", StartedAt: at,
		Project: "shop", Application: "store", Environment: "prod", ConsoleURL: "http://c/incidents/inc-id",
		Incident: &notify.IncidentInfo{Number: 7, Title: "web failing", Severity: "high", Status: "new", Event: "opened", Alerts: 3, Firing: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got notify.IncidentWebhookBody
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := notify.IncidentWebhookBody{Version: "serendip.incident.v1", Event: "opened", Incident: notify.WebhookIncident{
		ID: "inc-id", Number: 7, Title: "web failing", Severity: "high", Status: "new", Alerts: 3, Firing: 2,
		Project: "shop", Application: "store", Environment: "prod", OpenedAt: at, ConsoleURL: "http://c/incidents/inc-id",
	}}
	if got != want {
		t.Errorf("body = %+v\nwant  %+v", got, want)
	}
	plain, _ := notify.WebhookBodyOf(notify.Message{Event: notify.EventFiring, AlertID: "a1"})
	var alert notify.WebhookBody
	if err := json.Unmarshal(plain, &alert); err != nil || alert.Version != notify.WebhookVersion {
		t.Errorf("an Alert's body = %s, want serendip.alert.v1", plain)
	}
}

// An investigated event (spec 029) carries the run in the webhook, and
// reads as investigated, not firing, in a chat or an email.
func TestInvestigatedBodies(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	m := notify.Message{
		Event: notify.EventInvestigated, AlertID: "inc-id", Severity: "critical", StartedAt: at,
		Summary: "INC-7 investigated: web failing", Detail: "web's release 42 fails its health check",
		Incident: &notify.IncidentInfo{Number: 7, Title: "web failing", Severity: "high", Status: "new", Event: "investigated",
			Investigation: &notify.InvestigationInfo{ID: "inv-1", Result: "rootCauseIdentified", Summary: "web's release 42 fails its health check"}},
	}
	raw, err := notify.WebhookBodyOf(m)
	if err != nil {
		t.Fatal(err)
	}
	var got notify.IncidentWebhookBody
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := notify.WebhookInvestigation{ID: "inv-1", Result: "rootCauseIdentified", Summary: "web's release 42 fails its health check"}
	if got.Event != "investigated" || got.Investigation == nil || *got.Investigation != want {
		t.Errorf("webhook = %s", raw)
	}
	tg, err := notify.TelegramBody("1", m)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(tg); !strings.Contains(s, "INVESTIGATED") || strings.Contains(s, "FIRING") || !strings.Contains(s, "release 42") {
		t.Errorf("telegram = %s", s)
	}
	mail, _ := notify.EmailMessage(&netmail.Address{Address: "a@example.com"}, []string{"b@example.com"}, m, at)
	if s := string(mail); !strings.Contains(s, "[INVESTIGATED]") || strings.Contains(s, "firing") || !strings.Contains(s, "Finding: ") {
		t.Errorf("email = %s", s)
	}
}
