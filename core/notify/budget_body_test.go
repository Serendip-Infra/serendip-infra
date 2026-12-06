package notify_test

import (
	"encoding/json"
	netmail "net/mail"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
)

// A Budget's notification (spec 030 T022): serendip.budget.v1 to a
// webhook, a BUDGET card in a chat, and a [BUDGET] email, never "firing".
func TestBudgetBodies(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	forecast := 744.0
	info := notify.BudgetInfo{Name: "platform", Amount: 10, Currency: "EUR", Month: "2026-12", Percent: 200, Type: "forecast",
		Value: 744, Spend: 24, Forecast: &forecast, Quality: "partial"}
	summary, detail := notify.BudgetLines(info)
	if summary != "Budget platform is forecast to reach 200% of 10.00 EUR in 2026-12: 744.00 EUR forecast" {
		t.Errorf("summary = %q", summary)
	}
	if !strings.Contains(detail, "at least") || !strings.Contains(detail, "straight-line") {
		t.Errorf("detail = %q", detail)
	}
	m := notify.Message{Event: notify.EventBudgetThreshold, AlertID: "bud-1", Rule: "Budget platform", Severity: "warning",
		Project: "shop", StartedAt: at, Summary: summary, Detail: detail, ConsoleURL: "http://c/costs", Budget: &info}

	raw, err := notify.WebhookBodyOf(m)
	if err != nil {
		t.Fatal(err)
	}
	var got notify.BudgetWebhookBody
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	b := got.Budget
	if got.Version != notify.BudgetWebhookVersion || got.Event != "thresholdCrossed" || b.ID != "bud-1" || b.Name != "platform" ||
		b.Project != "shop" || b.Month != "2026-12" || b.Amount != 10 || b.Currency != "EUR" ||
		b.Threshold != (notify.WebhookThreshold{Percent: 200, Type: "forecast"}) || b.Value != 744 || b.Spend != 24 ||
		b.Forecast == nil || *b.Forecast != 744 || b.Quality != "partial" || !b.CrossedAt.Equal(at) || b.Summary != summary {
		t.Errorf("webhook = %s", raw)
	}

	tg, err := notify.TelegramBody("1", m)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(tg); !strings.Contains(s, "BUDGET · 200% forecast") || strings.Contains(s, "FIRING") || !strings.Contains(s, "744.00 EUR") {
		t.Errorf("telegram = %s", s)
	}
	mail, _ := notify.EmailMessage(&netmail.Address{Address: "a@example.com"}, []string{"b@example.com"}, m, at)
	if s := string(mail); !strings.Contains(s, "[BUDGET]") || strings.Contains(s, "firing") || !strings.Contains(s, "Data: ") {
		t.Errorf("email = %s", s)
	}

	// Below a cent, three significant digits as the console's
	// toPrecision(3): trailing zeros kept, exponent only below 1e-6.
	for _, c := range []struct {
		v    float64
		want string
	}{{0.004, "0.00400"}, {0.00005, "0.0000500"}, {0.009996, "0.0100"}, {-0.0012345, "-0.00123"}, {5e-7, "5.00e-7"}, {1.5e-9, "1.50e-9"}} {
		if s, _ := notify.BudgetLines(notify.BudgetInfo{Name: "p", Amount: c.v, Month: "2026-12", Percent: 80, Type: "actual"}); !strings.Contains(s, "of "+c.want+" in") {
			t.Errorf("amount %v: summary = %q, want %s", c.v, s, c.want)
		}
	}
	// Half a cent rounds up, as the console shows it.
	if s, _ := notify.BudgetLines(notify.BudgetInfo{Name: "p", Amount: 158.125, Month: "2026-12", Percent: 80, Type: "actual", Value: 127}); !strings.Contains(s, "158.13") {
		t.Errorf("summary = %q, want 158.13", s)
	}
	// An actual threshold reads as spent, and a tiny amount isn't 0.00.
	s, _ := notify.BudgetLines(notify.BudgetInfo{Name: "p", Amount: 0.005, Month: "2026-12", Percent: 80, Type: "actual", Value: 0.004})
	if s != "Budget p reached 80% of 0.00500 in 2026-12: 0.00400 spent" {
		t.Errorf("actual summary = %q", s)
	}
}
