package sqlite_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// activityOf is every audit row's activity columns and scopes, by row ID.
func activityOf(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	out := map[string]string{}
	rows, err := db.Query(`SELECT a.id, coalesce(a.verb, ''), coalesce(a.result, ''), coalesce(a.actor_type, ''), a.status_only, coalesce(a.owner_path, ''),
		coalesce((SELECT group_concat(line, ' ') FROM (SELECT s.scope || ':' || s.own || ':' || (s.at = a.at) AS line
			FROM audit_scopes s WHERE s.audit_id = a.id ORDER BY s.scope)), '')
		FROM audit_log a`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, verb, result, actor, path, scopes string
		var statusOnly int
		if err := rows.Scan(&id, &verb, &result, &actor, &statusOnly, &path, &scopes); err != nil {
			t.Fatal(err)
		}
		out[id] = fmt.Sprintf("%s %s %s %d %s | %s", verb, result, actor, statusOnly, path, scopes)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// asBefore0024 makes every audit row look like one from before.
func asBefore0024(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, q := range []string{
		`UPDATE audit_log SET verb = NULL, result = NULL, actor_type = NULL, status_only = 0, owner_path = NULL`,
		`DELETE FROM audit_scopes`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func openCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE verb IS NULL`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type want struct {
	kind, id, verb string
	result         audit.Result
	actor          audit.ActorType
	statusOnly     bool
	path           []string // nearest first
	also           []string // scopes beyond "/", the resource and path
	noScopes       bool
	shown          bool // though Serendip did it
}

// Every writer of the audit log (spec 035 T019), each row with what the
// activity log is read by, and the background step giving old rows the same.
func TestActivity_EveryWriter_AndTheFillAgrees(t *testing.T) {
	db := openMigrated(t)
	person := audit.WithInterface(audit.WithActor(context.Background(), "person:ada"), "console")
	agent := audit.WithSponsor(audit.WithActor(context.Background(), "agent:ci/bot"), "ada")
	system := audit.WithInterface(audit.WithActor(context.Background(), "system:reconciler"), "reconcile")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mk := func(kind resource.Kind, name string, spec, status map[string]any, owner ...string) string {
		t.Helper()
		m := resource.Metadata{Name: name}
		for _, o := range owner {
			k, id, _ := strings.Cut(o, "/")
			m.OwnerRefs = append(m.OwnerRefs, resource.OwnerRef{Kind: resource.Kind(k), ID: id})
		}
		r, err := sqlite.NewStore[map[string]any, map[string]any](db, kind).Create(person,
			resource.Resource[map[string]any, map[string]any]{Metadata: m, Spec: spec, Status: status})
		must(err)
		return string(kind) + "/" + r.Metadata.ID
	}
	idOf := func(ref string) string { _, id, _ := strings.Cut(ref, "/"); return id }
	change := func(ctx context.Context, ref string, edit func(*resource.Resource[map[string]any, map[string]any])) {
		t.Helper()
		kind, id, _ := strings.Cut(ref, "/")
		s := sqlite.NewStore[map[string]any, map[string]any](db, resource.Kind(kind))
		r, err := s.Get(ctx, id)
		must(err)
		edit(&r)
		_, err = s.Update(ctx, r)
		must(err)
	}

	// last checks the newest row about ref.
	last := func(what string, w want) {
		t.Helper()
		var id, verb, result, actor string
		var statusOnly bool
		var path sql.NullString
		if err := db.QueryRow(`SELECT id, verb, result, actor_type, status_only, owner_path FROM audit_log
			WHERE kind = ? AND resource_id = ? ORDER BY rowid DESC LIMIT 1`, w.kind, w.id).Scan(&id, &verb, &result, &actor, &statusOnly, &path); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if w.result == "" {
			w.result = audit.ResultDone
		}
		if verb != w.verb || result != string(w.result) || actor != string(w.actor) || statusOnly != w.statusOnly {
			t.Errorf("%s: %s, %s, %s, status only %v; want %s, %s, %s, %v", what, verb, result, actor, statusOnly, w.verb, w.result, w.actor, w.statusOnly)
		}
		var gotPath []string
		if path.Valid {
			must(json.Unmarshal([]byte(path.String), &gotPath))
		}
		if !slices.Equal(gotPath, w.path) {
			t.Errorf("%s: owners %v, want %v", what, gotPath, w.path)
		}
		wantScopes := map[string]bool{}
		switch {
		case w.noScopes:
		case w.statusOnly && w.actor == audit.ActorSerendip && !w.shown:
			// Its resource's page has it without a link.
		default:
			wantScopes["/"] = true
			if w.kind != "" && w.id != "" {
				wantScopes[w.kind+"/"+w.id] = true
			}
			for _, s := range append(slices.Clone(w.path), w.also...) {
				wantScopes[s] = true
			}
		}
		got := map[string]bool{}
		rows, err := db.Query(`SELECT scope, own FROM audit_scopes WHERE audit_id = ?`, id)
		must(err)
		defer rows.Close()
		for rows.Next() {
			var s string
			var own bool
			must(rows.Scan(&s, &own))
			got[s] = true
			if own != (w.actor == audit.ActorSerendip && !w.shown) {
				t.Errorf("%s: scope %s has own %v", what, s, own)
			}
		}
		if !maps.Equal(got, wantScopes) {
			t.Errorf("%s: scopes %v, want %v", what, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(wantScopes)))
		}
	}

	// Creates, updates, and the tree they stand in.
	project := mk("Project", "shop", nil, nil)
	env := mk("Environment", "production", nil, nil, project)
	app := mk("Application", "store", nil, nil, project)
	comp := mk("Component", "web", nil, nil, app)
	dep := mk("Deployment", "web", map[string]any{"component": idOf(comp)}, nil, env)
	last("create", want{kind: "Component", id: idOf(comp), verb: "create", actor: audit.ActorPerson, path: []string{app, project}})
	last("a deployment is in its component's activity too", want{kind: "Deployment", id: idOf(dep), verb: "create", actor: audit.ActorPerson,
		path: []string{env, project}, also: []string{comp, app}})
	change(agent, comp, func(r *resource.Resource[map[string]any, map[string]any]) { r.Spec = map[string]any{"image": "b"} })
	last("an agent's update", want{kind: "Component", id: idOf(comp), verb: "update", actor: audit.ActorAgent, path: []string{app, project}})
	change(system, dep, func(r *resource.Resource[map[string]any, map[string]any]) {
		r.Status = map[string]any{"phase": "Running"}
	})
	last("Serendip's status write", want{kind: "Deployment", id: idOf(dep), verb: "update", actor: audit.ActorSerendip, statusOnly: true,
		path: []string{env, project}})
	change(person, dep, func(r *resource.Resource[map[string]any, map[string]any]) {
		r.Status = map[string]any{"phase": "Stopped"}
	})
	last("a person's status write", want{kind: "Deployment", id: idOf(dep), verb: "update", actor: audit.ActorPerson, statusOnly: true,
		path: []string{env, project}, also: []string{comp, app}})

	// Moved: in both places' activity, decided where it is now.
	project2 := mk("Project", "other", nil, nil)
	moved := mk("Application", "moved", nil, nil, project)
	change(person, moved, func(r *resource.Resource[map[string]any, map[string]any]) {
		r.Metadata.OwnerRefs = []resource.OwnerRef{{Kind: "Project", ID: idOf(project2)}}
	})
	last("a move", want{kind: "Application", id: idOf(moved), verb: "update", actor: audit.ActorPerson, path: []string{project2}, also: []string{project}})

	// An AI conversation is no part of the activity log.
	inc := mk("Incident", "INC-9", map[string]any{"status": "new"}, nil, project)
	conv := mk("IncidentConversation", "c", nil, nil, inc)
	msg := mk("IncidentMessage", "m", nil, nil, conv)
	last("a message", want{kind: "IncidentMessage", id: idOf(msg), verb: "create", actor: audit.ActorPerson, path: []string{conv, inc, project}, noScopes: true})

	// Refusals.
	must(sqlite.RecordDenied(agent, db, "Component", idOf(comp), "needsApproval: serendip/components/delete at "+comp+", allowed by Owner (x) at /: an agent's delete needs an approval"))
	last("an agent's delete", want{kind: "Component", id: idOf(comp), verb: "delete", result: audit.ResultNeedsApproval, actor: audit.ActorAgent, path: []string{app, project}})
	must(sqlite.RecordDenied(person, db, "Component", "", "deny: missing serendip/components/write at "+app))
	last("a refused create", want{kind: "Component", id: "", verb: "create", result: audit.ResultRefused, actor: audit.ActorPerson, path: []string{app, project}})
	must(sqlite.RecordDenied(person, db, "", "", "deny: missing serendip/ai/settings/write at /"))
	last("a refused setting", want{verb: "create", result: audit.ResultRefused, actor: audit.ActorPerson})
	must(sqlite.RecordDenied(person, db, "Component", "never-was", "deny: missing serendip/components/write at Component/never-was"))
	last("a refusal about nothing known", want{kind: "Component", id: "never-was", verb: "update", result: audit.ResultRefused, actor: audit.ActorPerson})

	paused := audit.WithRequestVerb(person, audit.VerbDelete)
	must(sqlite.RecordDenied(paused, db, "Component", idOf(comp), "deny: paused after a restore, until a person resumes"))
	last("a delete refused in other words", want{kind: "Component", id: idOf(comp), verb: "delete", result: audit.ResultRefused, actor: audit.ActorPerson, path: []string{app, project}})
	// Only the request knew that verb: an old row can't say it.
	if _, err := db.Exec(`DELETE FROM audit_scopes WHERE audit_id = (SELECT id FROM audit_log ORDER BY rowid DESC LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM audit_log WHERE rowid = (SELECT MAX(rowid) FROM audit_log)`); err != nil {
		t.Fatal(err)
	}
	must(sqlite.RecordDenied(audit.WithActor(person, "node:w-9"), db, "Component", idOf(comp), "deny: a node's agent may call only its own Node's routes"))
	last("a node's refusal shows", want{kind: "Component", id: idOf(comp), verb: "action", result: audit.ResultRefused, actor: audit.ActorSerendip, shown: true, path: []string{app, project}})

	// What a person approved shows, though Serendip carries it out.
	gone := mk("Secret", "gone", nil, nil, project)
	carried := audit.WithPolicyDecision(system, "approved: a1 by person:bo; requested by person:ada")
	must(sqlite.NewStore[map[string]any, map[string]any](db, "Secret").Delete(storetest.Approved(carried, "Secret", idOf(gone), false), idOf(gone), false))
	last("an approved delete", want{kind: "Secret", id: idOf(gone), verb: "delete", actor: audit.ActorSerendip, shown: true, path: []string{project}})

	// Changes made outside the store.
	must(sqlite.RecordExternalChange(system, db, string(resource.KindEnvironment), idOf(env), json.RawMessage(`{"requestVisibility":"on"}`)))
	last("an external change", want{kind: "Environment", id: idOf(env), verb: "action", actor: audit.ActorSerendip, path: []string{project}})

	// Settings of the platform's own.
	h := sqlite.NewHTTPS(db)
	_, err := h.SetHTTPSStatus(system, resource.HTTPSStatus{Status: resource.Status{Conditions: []resource.Condition{{Type: resource.HTTPSReady, Status: resource.ConditionTrue, Reason: "Off", LastTransitionTime: t0}}}})
	must(err)
	last("HTTPS status", want{kind: string(resource.KindHTTPS), id: "https", verb: "update", actor: audit.ActorSerendip, statusOnly: true})
	_, err = h.PutHTTPS(person, ownACME(), 0, nil)
	must(err)
	last("HTTPS", want{kind: string(resource.KindHTTPS), id: "https", verb: "update", actor: audit.ActorPerson})
	_, err = sqlite.SaveSetup(person, db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: "abc"})
	must(err)
	last("setup", want{kind: string(resource.KindSetup), id: "setup", verb: "action", actor: audit.ActorPerson})
	restore, err := sqlite.SavePlatformRestore(person, db, resource.PlatformRestore{RecoveryPoint: "rp-1", FromInstall: "old"})
	must(err)
	restore.ResumedAt, restore.ResumedBy = &t0, "person:ada"
	_, err = sqlite.ResumePlatformRestore(person, db, restore, nil)
	must(err)
	last("a restore's resume", want{kind: string(resource.KindPlatformRecoveryPoint), id: "rp-1", verb: "update", actor: audit.ActorPerson})

	// A node's credential is about its Node; and the agent channel.
	node := newNode(t, sqlite.NewNodeStores(db, nil), "worker-1")
	_, err = sqlite.IssueNodeCredential(person, db, node)
	must(err)
	last("a credential", want{kind: "NodeCredential", id: node, verb: "action", actor: audit.ActorPerson, path: []string{"Node/" + node}})
	_, err = sqlite.RevokeNodeCredential(person, db, node)
	must(err)
	_, _, err = sqlite.ClosePlainAgentChannel(system, db, t0)
	must(err)
	last("the agent channel", want{kind: "AgentChannel", id: "plainHTTP", verb: "action", actor: audit.ActorSerendip})

	// Retention writes a delete without what it deleted.
	rule := mk("AlertRule", "errors", nil, nil, comp)
	closed := t0.Add(-400 * 24 * time.Hour).Format(time.RFC3339Nano)
	alert := mk("Alert", "errors", map[string]any{"ruleId": idOf(rule)}, map[string]any{"state": resource.AlertResolved, "resolvedAt": closed}, rule)
	oldInc := mk("Incident", "INC-1", map[string]any{"title": "x", "severity": "low", "status": "closed"}, map[string]any{"closedAt": closed}, project)
	comment := mk("IncidentComment", "comment", map[string]any{"text": "x"}, nil, oldInc)
	n, err := sqlite.PurgeClosedIncidents(system, db, nil, t0, 500)
	if must(err); n != 1 {
		t.Fatalf("purged %d incidents, want 1", n)
	}
	last("a purged comment", want{kind: "IncidentComment", id: idOf(comment), verb: "delete", actor: audit.ActorSerendip, path: []string{oldInc, project}})
	last("a purged incident", want{kind: "Incident", id: idOf(oldInc), verb: "delete", actor: audit.ActorSerendip, path: []string{project}})
	n, err = sqlite.PurgeResolvedAlerts(system, db, nil, t0, 500)
	if must(err); n != 1 {
		t.Fatalf("purged %d alerts, want 1", n)
	}
	last("a purged alert", want{kind: "Alert", id: idOf(alert), verb: "delete", actor: audit.ActorSerendip, path: []string{rule, comp, app, project}})

	// A delete with all that's under it: the Component's own entries, its
	// Deployment's, the role assignment at it and the Approval.
	role, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).Create(person, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "ada-reader"},
		Spec:     resource.RoleAssignmentSpec{Scope: resource.Scope{Kind: "Component", ID: idOf(comp)}, Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "s"}, RoleDefinitionID: "r"}})
	must(err)
	last("a role assignment", want{kind: "RoleAssignment", id: role.Metadata.ID, verb: "create", actor: audit.ActorPerson, path: []string{comp, app, project}})
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)
	pending, err := approvals.Create(agent, resource.Approval{Metadata: resource.Metadata{Name: "delete web"},
		Spec:   resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: "Deployment", ID: idOf(dep)}}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalPending}})
	must(err)
	last("sent for approval", want{kind: "Approval", id: pending.Metadata.ID, verb: "create", result: audit.ResultNeedsApproval, actor: audit.ActorAgent,
		path: []string{dep, env, project}, also: []string{comp, app}})
	must(sqlite.NewStore[map[string]any, map[string]any](db, "Project").Delete(storetest.Approved(person, "Project", idOf(project), true), idOf(project), true))
	last("a deleted environment", want{kind: "Environment", id: idOf(env), verb: "delete", actor: audit.ActorPerson, path: []string{project}})
	for range 30 { // more than are looked back through
		must(sqlite.RecordExternalChange(system, db, "Environment", idOf(env), json.RawMessage(`{"requestVisibility":"off"}`)))
	}
	must(sqlite.RecordExternalChange(system, db, "Environment", idOf(env), json.RawMessage(`{"requestVisibility":"gone"}`)))
	last("a note about something deleted", want{kind: "Environment", id: idOf(env), verb: "action", actor: audit.ActorSerendip, path: []string{project}})
	last("a cascaded delete", want{kind: "Component", id: idOf(comp), verb: "delete", actor: audit.ActorPerson, path: []string{app, project}})
	last("a cascaded deployment", want{kind: "Deployment", id: idOf(dep), verb: "delete", actor: audit.ActorPerson, path: []string{env, project}, also: []string{comp, app}})
	last("its role assignment", want{kind: "RoleAssignment", id: role.Metadata.ID, verb: "delete", actor: audit.ActorPerson, path: []string{comp, app, project}})
	all, err := approvals.List(person, store.ListOptions{})
	must(err)
	for _, a := range all {
		if a.Spec.Action.Target.ID == idOf(project) {
			last("the delete's approval", want{kind: "Approval", id: a.Metadata.ID, verb: "create", actor: audit.ActorPerson, path: []string{project}})
		}
	}

	// The same rows as if from before: filled in, two at a time, stopped and
	// started again on the way, they come out the same.
	written := activityOf(t, db)
	asBefore0024(t, db)
	total := openCount(t, db)
	for left := total; left > 0; {
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			// Rests so long that the stop always lands in the first rest.
			_, _ = sqlite.FillActivityIn(ctx, db, 2+total/4, time.Hour)
		}()
		// Stopped once a batch is in, however slow the machine is.
		now := openCount(t, db)
		for end := time.Now().Add(30 * time.Second); now >= left && time.Now().Before(end); now = openCount(t, db) {
			time.Sleep(time.Millisecond)
		}
		stop()
		<-done
		if now >= left {
			t.Fatalf("a round filled nothing: %d left of %d", now, total)
		}
		left = now
	}
	filled := activityOf(t, db)
	for id, w := range written {
		if filled[id] != w {
			t.Errorf("row %s filled as\n  %s\nwritten as\n  %s", id, filled[id], w)
		}
	}
	if n, err := sqlite.FillActivity(context.Background(), db); n != 0 || err != nil {
		t.Errorf("a second fill = %d, %v; want nothing to do", n, err)
	}
}

// A row nothing can be read from is still filled in, once, for "/" alone.
func TestFillActivity_UnreadableRow(t *testing.T) {
	db := openMigrated(t)
	if _, err := db.Exec(`INSERT INTO audit_log (id, actor, interface, kind, resource_id, before, after, at)
		VALUES ('a', 'someone', 'http', 'Component', 'c1', '{', 'not json', 'yesterday')`); err != nil {
		t.Fatal(err)
	}
	if n, err := sqlite.FillActivity(context.Background(), db); n != 1 || err != nil {
		t.Fatalf("fill = %d, %v; want 1", n, err)
	}
	if got, want := activityOf(t, db)["a"], "update done other 0  | /:0:1 Component/c1:0:1"; got != want {
		t.Errorf("filled as %q, want %q", got, want)
	}
}

// TestFillActivity_StoreCopy migrates and fills a copy of a real store, named
// by SERENDIP_ACTIVITY_STORE, stopping on the way. It changes the copy.
func TestFillActivity_StoreCopy(t *testing.T) {
	path := os.Getenv("SERENDIP_ACTIVITY_STORE")
	if path == "" {
		t.Skip("SERENDIP_ACTIVITY_STORE names no copy of a store")
	}
	ctx := context.Background()
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// What was there before, in one line per kind.
	content := func() string {
		rows, err := db.Query(`SELECT kind, COUNT(*), COUNT(DISTINCT resource_id), SUM(length(coalesce(before, '')) + length(coalesce(after, ''))),
			COUNT(policy_decision), MIN(at), MAX(at) FROM audit_log GROUP BY kind ORDER BY kind`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var kind, first, last string
			var n, ids, size, decisions int
			if err := rows.Scan(&kind, &n, &ids, &size, &decisions, &first, &last); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, kind, n, ids, size, decisions, first, last)
		}
		return b.String()
	}
	before := content()
	start := time.Now()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	t.Logf("migrated in %v, %d rows to fill", time.Since(start), openCount(t, db))
	total := openCount(t, db)
	halfway, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	n, err := sqlite.FillActivity(halfway, db)
	t.Logf("stopped after %d of %d rows: %v", n, total, err)
	if left := openCount(t, db); left != total-n {
		t.Fatalf("%d left after filling %d of %d", left, n, total)
	}
	var longest time.Duration
	for {
		start := time.Now()
		n, err := sqlite.FillActivityOnce(ctx, db, 500)
		if err != nil {
			t.Fatal(err)
		}
		longest = max(longest, time.Since(start))
		if n < 500 {
			break
		}
	}
	t.Logf("the longest batch of 500 held the store for %v", longest)
	if after := content(); after != before {
		t.Errorf("the log changed:\n%s\nfrom\n%s", after, before)
	}
	for what, q := range map[string]string{
		"rows without a verb": `SELECT COUNT(*) FROM audit_log WHERE verb IS NULL OR result IS NULL OR actor_type IS NULL`,
		"listed rows not at /": `SELECT COUNT(*) FROM audit_log a WHERE kind NOT IN ('IncidentConversation', 'IncidentMessage')
			AND NOT EXISTS (SELECT 1 FROM audit_scopes s WHERE s.scope = '/' AND s.own IN (0, 1) AND s.at = a.at AND s.audit_id = a.id)`,
		"conversation rows with a scope": `SELECT COUNT(*) FROM audit_scopes s JOIN audit_log a ON a.id = s.audit_id WHERE a.kind IN ('IncidentConversation', 'IncidentMessage')`,
	} {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d, %v; want 0", what, n, err)
		}
	}
}
