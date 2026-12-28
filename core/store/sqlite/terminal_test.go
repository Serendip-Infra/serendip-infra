package sqlite_test

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// A session leaves two entries, both its person's, and nothing once it ended
// (spec 035 criterion 16).
func TestTerminals(t *testing.T) {
	db := openMigrated(t)
	ts := sqlite.NewTerminals(db)
	ctx := audit.WithInterface(audit.WithSubject(audit.WithActor(t.Context(), "person:alex"), "sub-alex"), "console")
	ctx = audit.WithPolicyDecision(ctx, "allow: Owner (a) at /")
	in := store.TerminalSession{ID: "s1", Deployment: "d1", Environment: "e1", Instance: "web-1", Container: "main"}
	got, err := ts.StartTerminal(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Actor != "person:alex" || got.Subject != "sub-alex" || got.Interface != "console" || got.StartedAt.IsZero() {
		t.Errorf("kept %+v", got)
	}
	if _, err := ts.StartTerminal(ctx, store.TerminalSession{ID: "s2"}); err == nil {
		t.Error("a session without a place was kept")
	}
	open, err := ts.OpenTerminals(t.Context())
	if err != nil || len(open) != 1 || open[0].ID != "s1" || open[0].Environment != "e1" || open[0].Actor != "person:alex" {
		t.Fatalf("open = %+v, %v", open, err)
	}
	if err := ts.EndTerminal(t.Context(), "s1", store.TerminalEnd{}); err == nil {
		t.Error("an end without a reason was recorded")
	}
	// By the server, long after the request: still the person's.
	if err := ts.EndTerminal(t.Context(), "s1", store.TerminalEnd{Because: "idle", ProcessesMayRemain: true}); err != nil {
		t.Fatal(err)
	}
	if err := ts.EndTerminal(t.Context(), "s1", store.TerminalEnd{Because: "closed"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a second end: %v, want ErrNotFound", err)
	}
	if open, err := ts.OpenTerminals(t.Context()); err != nil || len(open) != 0 {
		t.Errorf("open after the end = %+v, %v", open, err)
	}

	page, err := sqlite.NewActivity(db).Page(t.Context(), audit.ActivityQuery{Scopes: []resource.Scope{{Kind: resource.KindDeployment, ID: "d1"}}, Limit: 10, Allow: func(audit.Entry) (bool, error) { return true, nil }})
	if err != nil || len(page.Entries) != 2 {
		t.Fatalf("activity = %+v, %v; want a start and an end", page.Entries, err)
	}
	for i, e := range page.Entries {
		if e.Actor != "person:alex" || e.Interface != "console" || e.Verb != audit.VerbSession || e.Result != audit.ResultDone || e.StatusOnly {
			t.Errorf("entry %d = %+v", i, e.Record)
		}
	}
	var theirs int
	if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE verb = 'session' AND actor_subject = 'sub-alex'`).Scan(&theirs); err != nil || theirs != 2 {
		t.Errorf("%d entries have the person's subject, %v; want 2", theirs, err)
	}
	shown := func(e audit.Entry) (out []string) {
		for _, c := range audit.Changes(e.Kind, e.Before, e.After) {
			if c.Hidden {
				t.Errorf("%s is hidden", c.Field)
			}
			if c.Field != "terminal.seconds" {
				out = append(out, c.Field+"="+string(c.To))
			}
		}
		slices.Sort(out)
		return out
	}
	if got, want := shown(page.Entries[1]), []string{`terminal.container="main"`, `terminal.instance="web-1"`, `terminal.session="s1"`}; !slices.Equal(got, want) {
		t.Errorf("the start shows %q, want %q", got, want)
	}
	if got, want := shown(page.Entries[0]), []string{`terminal.endedBecause="idle"`, `terminal.processesMayRemain=true`}; !slices.Equal(got, want) {
		t.Errorf("the end shows %q, want %q", got, want)
	}
	if page.Entries[1].PolicyDecision == nil {
		t.Error("the start doesn't say who allowed it")
	}
	var note map[string]map[string]any
	if json.Unmarshal(page.Entries[0].After, &note) != nil || note["terminal"]["seconds"] == nil {
		t.Errorf("the end's note = %s", page.Entries[0].After)
	}
	if rows, err := sqlite.AuditRowsFor(t.Context(), db, "Deployment", "d1", got.StartedAt, got.StartedAt.AddDate(1, 0, 0), 10); err != nil || len(rows) != 0 {
		t.Errorf("an incident's timeline has %d of them, %v", len(rows), err)
	}
}
