package notify_test

import (
	"encoding/json"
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
