package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// installedSetup stores a setup that was confirmed and is installed, as
// serendipd leaves it, and gives it to the server.
func (w *setupWorld) installedSetup() resource.Setup {
	w.t.Helper()
	ctx := context.Background()
	s, err := sqlite.SaveSetup(ctx, w.db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: api.SetupCodeHash(testSetupCode)})
	if err != nil {
		w.t.Fatal(err)
	}
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	s.State, s.ConfirmedAt, s.ConfirmedBy = resource.SetupInstalling, &at, "setup"
	s.Choices = &resource.SetupChoices{Profile: "edge-1", Providers: map[string]string{"secrets": "vault-b"}, Packages: []string{"obs"}, AdminUsername: "ops-lead"}
	if s, err = sqlite.SaveSetup(ctx, w.db, s); err != nil {
		w.t.Fatal(err)
	}
	done := at.Add(5 * time.Minute)
	s.State, s.CodeHash, s.InstalledAt = resource.SetupInstalled, "", &done
	if s, err = sqlite.SaveSetup(ctx, w.db, s); err != nil {
		w.t.Fatal(err)
	}
	w.setup.Store(&s)
	w.state.Store(s.State)
	w.hash.Store("")
	return s
}

func (w *setupWorld) stateAs(token string) api.SetupStateView {
	w.t.Helper()
	var rec interface {
		Result() *http.Response
	}
	if token == "" {
		rec = w.withCode("", http.MethodGet, "/v1/setup")
	} else {
		rec = w.do(token, http.MethodGet, "/v1/setup", nil)
	}
	res := rec.Result()
	if res.StatusCode != http.StatusOK {
		w.t.Fatalf("GET /v1/setup as %q: %d", token, res.StatusCode)
	}
	var v api.SetupStateView
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		w.t.Fatal(err)
	}
	return v
}

// Spec 033 T011: an Owner at "/" finishes setup; nobody else can, and only
// once. What setup chose stays readable for Readers at "/" (criterion 17).
func TestSpec033_Finish(t *testing.T) {
	w := newSetupWorld(t)
	w.gate.Open()
	// Before it's installed there's nothing to finish.
	w.expect("tok-owner", http.MethodPost, "/v1/setup/finish", nil, http.StatusConflict)

	w.installedSetup()
	// The record: a Reader at "/" sees it; anyone else gets the public answer.
	if v := w.stateAs("tok-reader"); v.State != resource.SetupInstalled || v.Record == nil || v.Record.Choices == nil ||
		v.Record.Choices.AdminUsername != "ops-lead" || v.Record.ConfirmedBy != "setup" || v.Record.InstalledAt == nil {
		t.Errorf("a Reader's view: %+v", v)
	}
	for _, who := range []string{"", "tok-nobody"} {
		if v := w.stateAs(who); v.State != resource.SetupInstalled || v.Record != nil {
			t.Errorf("%q's view: %+v", who, v)
		}
	}
	// The setup code reads the public answer, never the record.
	if rec := w.withCode(testSetupCode, http.MethodGet, "/v1/setup"); rec.Code != http.StatusOK || bodyHas(rec.Body.String(), "record") {
		t.Errorf("the code's view: %d %s", rec.Code, rec.Body.String())
	}
	// A dead code can't finish.
	if rec := w.withCode(testSetupCode, http.MethodPost, "/v1/setup/finish"); rec.Code != http.StatusUnauthorized {
		t.Errorf("the code finishing: %d", rec.Code)
	}

	w.expect("tok-reader", http.MethodPost, "/v1/setup/finish", nil, http.StatusForbidden)
	w.expect("tok-contrib", http.MethodPost, "/v1/setup/finish", nil, http.StatusForbidden)
	w.expect("tok-nobody", http.MethodPost, "/v1/setup/finish", nil, http.StatusForbidden)
	if got := w.storedSetup(); got.State != resource.SetupInstalled {
		t.Fatalf("a refused finish moved setup to %s", got.State)
	}

	rec := w.do("tok-owner", http.MethodPost, "/v1/setup/finish", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("an Owner's finish: %d %s", rec.Code, rec.Body.String())
	}
	got := w.storedSetup()
	if got.State != resource.SetupDone || got.FinishedAt == nil || got.FinishedBy != "person:owner" {
		t.Errorf("after finish: %+v", got)
	}
	if v := w.stateAs("tok-reader"); v.State != resource.SetupDone || v.Record == nil || v.Record.FinishedBy != "person:owner" || v.Record.Choices.Packages[0] != "obs" {
		t.Errorf("a Reader's view after: %+v", v)
	}
	if v := w.stateAs(""); v.State != resource.SetupDone || v.Record != nil {
		t.Errorf("the public view after: %+v", v)
	}
	// Once.
	w.expect("tok-owner", http.MethodPost, "/v1/setup/finish", nil, http.StatusConflict)

	// Audited: the move to done names the Owner and the interface; the
	// refusals are recorded too. The audit never holds the code's hash.
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Setup' AND actor = 'person:owner' AND after LIKE '%"done"%'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("finish audited %d times (%v), want 1", n, err)
	}
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Setup' AND policy_decision LIKE 'deny%' AND actor IN ('person:reader', 'person:contrib', 'person:nobody')`).Scan(&n); err != nil || n != 3 {
		t.Errorf("refused finishes audited %d (%v), want 3", n, err)
	}
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE after LIKE ?`, "%"+api.SetupCodeHash(testSetupCode)+"%").Scan(&n); err != nil || n != 0 {
		t.Errorf("the code's hash is in %d audit rows (%v)", n, err)
	}
}

// An install adopted from before setup was recorded shows why, to Readers.
func TestSpec033_RecordAdopted(t *testing.T) {
	w := newSetupWorld(t)
	w.gate.Open()
	s, err := sqlite.SaveSetup(context.Background(), w.db, resource.Setup{State: resource.SetupDone, Adopted: "the store holds 2 Projects"})
	if err != nil {
		t.Fatal(err)
	}
	w.setup.Store(&s)
	w.state.Store(s.State)
	w.hash.Store("")
	if v := w.stateAs("tok-reader"); v.Record == nil || v.Record.Adopted != "the store holds 2 Projects" || v.Record.Choices != nil {
		t.Errorf("a Reader's view: %+v", v)
	}
	w.expect("tok-owner", http.MethodPost, "/v1/setup/finish", nil, http.StatusConflict)
}

func bodyHas(body, field string) bool {
	var m map[string]any
	_ = json.Unmarshal([]byte(body), &m)
	_, ok := m[field]
	return ok
}
