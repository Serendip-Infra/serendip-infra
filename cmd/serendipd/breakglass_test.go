package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

func openStore(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "serendip.db")
	db, err := sqlite.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func assignmentsOf(t *testing.T, db *sql.DB, subject string) []resource.RoleAssignment {
	t.Helper()
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	all, err := s.List(t.Context(), store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []resource.RoleAssignment
	for _, a := range all {
		if a.Spec.Principal.ID == subject {
			out = append(out, a)
		}
	}
	return out
}

func TestBootstrapAdmin(t *testing.T) {
	db, _ := openStore(t)
	const admin = "01900000-0000-7000-8000-000000000030"
	if err := bootstrapAdmin(t.Context(), db, event.NewInProcessBus(), admin); err != nil {
		t.Fatal(err)
	}
	got := assignmentsOf(t, db, admin)
	if len(got) != 2 {
		t.Fatalf("bootstrap administrator has %d assignments, want Owner and Secrets Officer", len(got))
	}
	for _, a := range got {
		if !a.Spec.Scope.IsRoot() || (a.Spec.RoleDefinitionID != policy.OwnerRoleID && a.Spec.RoleDefinitionID != policy.SecretsOfficerRoleID) {
			t.Errorf("unexpected bootstrap assignment %+v", a.Spec)
		}
	}
	// A second start changes nothing.
	if err := bootstrapAdmin(t.Context(), db, event.NewInProcessBus(), admin); err != nil || len(assignmentsOf(t, db, admin)) != 2 {
		t.Errorf("second start: err %v, %d assignments", err, len(assignmentsOf(t, db, admin)))
	}
	// An operator who removes the administrator's roles isn't overruled.
	// (A start that granted only Owner is finished: covered below.)
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	for _, a := range got {
		if err := s.Delete(storetest.Approved(t.Context(), resource.KindRoleAssignment, a.Metadata.ID, false), a.Metadata.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := bootstrapAdmin(t.Context(), db, event.NewInProcessBus(), admin); err != nil || len(assignmentsOf(t, db, admin)) != 0 {
		t.Errorf("after removal: err %v, %d assignments, want none re-created", err, len(assignmentsOf(t, db, admin)))
	}
}

func TestBreakGlass_GrantsOwnerAudited(t *testing.T) {
	db, path := openStore(t)
	var out, errOut bytes.Buffer
	if err := runBreakGlass(t.Context(), []string{"grant-owner", "--subject", "sub-rescued", "--db", path}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	got := assignmentsOf(t, db, "sub-rescued")
	if len(got) != 1 || got[0].Spec.RoleDefinitionID != policy.OwnerRoleID || !got[0].Spec.Scope.IsRoot() {
		t.Fatalf("assignments = %+v, want one Owner at /", got)
	}
	if !strings.Contains(errOut.String(), "WARNING") {
		t.Errorf("no warning printed: %q", errOut.String())
	}
	var iface, actor string
	if err := db.QueryRow(`SELECT interface, actor FROM audit_log WHERE kind = 'RoleAssignment' AND resource_id = ?`, got[0].Metadata.ID).Scan(&iface, &actor); err != nil {
		t.Fatal(err)
	}
	if iface != "break-glass" || !strings.HasPrefix(actor, "break-glass") {
		t.Errorf("audit interface %q, actor %q; want break-glass", iface, actor)
	}
	// Running it again changes nothing.
	out.Reset()
	if err := runBreakGlass(t.Context(), []string{"grant-owner", "--subject", "sub-rescued", "--db", path}, &out, &errOut); err != nil || len(assignmentsOf(t, db, "sub-rescued")) != 1 {
		t.Errorf("second run: err %v, %d assignments", err, len(assignmentsOf(t, db, "sub-rescued")))
	}
	if !strings.Contains(out.String(), "already Owner") {
		t.Errorf("second run said %q", out.String())
	}
}

func TestBreakGlass_RefusesBadInput(t *testing.T) {
	db, path := openStore(t)
	reg := sqlite.NewPrincipalRegistry(db)
	for _, p := range []sqlite.KnownPrincipal{
		{Type: resource.PrincipalPerson, ID: "sub-1", DisplayName: "alex"},
		{Type: resource.PrincipalPerson, ID: "sub-2", DisplayName: "sam"},
		{Type: resource.PrincipalPerson, ID: "sub-3", DisplayName: "sam"},
	} {
		if err := reg.Seen(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) error {
		return runBreakGlass(t.Context(), args, &bytes.Buffer{}, &bytes.Buffer{})
	}
	if err := run("grant-owner", "--username", "alex", "--db", path); err != nil || len(assignmentsOf(t, db, "sub-1")) != 1 {
		t.Errorf("by username: %v", err)
	}
	for name, args := range map[string][]string{
		"no subcommand":      {},
		"unknown subcommand": {"grant-everything"},
		"neither flag":       {"grant-owner", "--db", path},
		"both flags":         {"grant-owner", "--subject", "x", "--username", "alex", "--db", path},
		"unknown username":   {"grant-owner", "--username", "nobody", "--db", path},
		"shared username":    {"grant-owner", "--username", "sam", "--db", path},
		"missing store":      {"grant-owner", "--subject", "x", "--db", filepath.Join(t.TempDir(), "typo.db")},
	} {
		if err := run(args...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if len(assignmentsOf(t, db, "sub-2"))+len(assignmentsOf(t, db, "sub-3"))+len(assignmentsOf(t, db, "x")) != 0 {
		t.Error("a refused run granted something")
	}
}

type tokenAuthn map[string]identity.Principal

func (a tokenAuthn) Authenticate(_ context.Context, token string) (identity.Principal, error) {
	if p, ok := a[token]; ok {
		return p, nil
	}
	return identity.Principal{}, fmt.Errorf("%w: unknown", identity.ErrInvalidCredential)
}

// A running server applies a break-glass grant written by another process
// (no event reaches it) on its next policy reload.
func TestBreakGlass_RunningServerPicksItUp(t *testing.T) {
	db, path := openStore(t)
	old := api.PolicyRebuildInterval
	api.PolicyRebuildInterval = time.Second
	t.Cleanup(func() { api.PolicyRebuildInterval = old })
	srv := api.NewServer(db, event.NewInProcessBus(), nil, tokenAuthn{"tok": {Subject: "sub-locked-out", Name: "locked"}}, nil, nil, nil)
	t.Cleanup(func() { srv.Shutdown(context.Background()) })

	status := func() int {
		req := httptest.NewRequest(http.MethodGet, "/v1/readiness", nil)
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := status(); got != http.StatusForbidden {
		t.Fatalf("before break-glass: %d, want 403", got)
	}
	if err := runBreakGlass(t.Context(), []string{"grant-owner", "--subject", "sub-locked-out", "--db", path}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if status() == http.StatusOK {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("the running server never applied the break-glass grant")
}

// A start interrupted between the two grants finishes the second next time.
func TestBootstrapAdmin_FinishesAPartialStart(t *testing.T) {
	db, _ := openStore(t)
	const admin = "sub-admin"
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	if _, err := s.Create(t.Context(), resource.RoleAssignment{Metadata: resource.Metadata{Name: "bootstrap-admin"}, Spec: resource.RoleAssignmentSpec{
		Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: admin}, RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := bootstrapAdmin(t.Context(), db, event.NewInProcessBus(), admin); err != nil {
		t.Fatal(err)
	}
	got := assignmentsOf(t, db, admin)
	if len(got) != 2 {
		t.Fatalf("%d assignments, want Owner plus the missing Secrets Officer", len(got))
	}
}

func TestIdentityCredential(t *testing.T) {
	db, path := openStore(t)
	args := []string{"--kubeconfig", "kube.yaml", "--db", path}
	var asked []string
	make := func(made bool, err error) func(context.Context, string, string, string, thunderid.CredentialRecorder) (bool, error) {
		return func(ctx context.Context, kubeconfig, username, password string, record thunderid.CredentialRecorder) (bool, error) {
			asked = append(asked, kubeconfig+" "+username+" "+password)
			if made {
				return true, errors.Join(record(ctx, false), record(ctx, true))
			}
			return made, err
		}
	}
	rows := func() []audit.Record {
		got, err := sqlite.AuditRowsFor(t.Context(), db, string(audit.KindIdentityCredential), "platform", time.Time{}, time.Time{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	run := func(made bool, err error) (string, error) {
		var out bytes.Buffer
		err = runIdentityCredential(t.Context(), args, &out, io.Discard, make(made, err))
		return out.String(), err
	}
	t.Setenv(identityPasswordEnv, "")
	if _, err := run(true, nil); err == nil || !strings.Contains(err.Error(), identityPasswordEnv) || len(asked) != 0 {
		t.Errorf("without a password: %v, asked %v", err, asked)
	}
	t.Setenv(identityPasswordEnv, "now-this")
	if _, err := run(false, thunderid.ErrAdminPassword); err == nil || !strings.Contains(err.Error(), "refused "+thunderid.AdminUsername) || strings.Contains(err.Error(), "now-this") || len(rows()) != 0 {
		t.Errorf("refused: %v, %d rows", err, len(rows()))
	}
	if out, err := run(false, nil); err != nil || !strings.Contains(out, "nothing changed") || len(rows()) != 0 {
		t.Errorf("already working: %q, %v, %d rows", out, err, len(rows()))
	}
	out, err := run(true, nil)
	got := rows()
	if err != nil || len(got) != 2 || got[0].Interface != breakGlassInterface || strings.Contains(out+string(got[1].After), "now-this") {
		t.Errorf("made: %q, %v, rows %+v", out, err, got)
	}
	if asked[0] != "kube.yaml "+thunderid.AdminUsername+" now-this" {
		t.Errorf("asked with %q", asked[0])
	}
}

// linkPeople is an identity provider with these people.
type linkPeople struct {
	identity.PeopleManager
	people []identity.Person
	err    error // PasswordLink's
	before func()
}

func (f *linkPeople) ListPeople(_ context.Context, query string, page identity.Page) (identity.Listed[identity.Person], error) {
	var found []identity.Person
	for _, p := range f.people {
		if strings.Contains(p.Username, query) {
			found = append(found, p)
		}
	}
	from := min(page.Offset, len(found))
	return identity.Listed[identity.Person]{Items: found[from:min(from+1, len(found))], Total: len(found)}, nil // pages of one
}

func (f *linkPeople) GetPerson(_ context.Context, id string) (identity.Person, error) {
	for _, p := range f.people {
		if p.ID == id {
			return p, nil
		}
	}
	return identity.Person{}, identity.ErrUnknownSubject
}

func (f *linkPeople) PasswordLink(_ context.Context, id string) (identity.PasswordLink, error) {
	f.before()
	return identity.PasswordLink{URL: "https://id.test/gate/invite?inviteToken=for-" + id, Expires: time.Now().Add(24 * time.Hour)}, f.err
}

func TestResetPassword(t *testing.T) {
	db, path := openStore(t)
	records := sqlite.NewDirectoryRecords(db, nil)
	rows := func(id string) []audit.Record {
		t.Helper()
		got, err := sqlite.AuditRowsFor(t.Context(), db, string(resource.KindPerson), id, time.Time{}, time.Time{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	f := &linkPeople{people: []identity.Person{{ID: "p-0", Username: "administrator"}, {ID: "p-1", Username: "admin", Name: "Ada"}, {ID: "p-2", Username: "blocked"}}}
	f.before = func() {
		// Both are written before the link exists.
		if links, err := records.PasswordLinks(t.Context(), time.Now()); err != nil || len(links) == 0 {
			t.Errorf("the link isn't noted yet: %v, %v", links, err)
		}
	}
	run := func(args ...string) (string, string, error) {
		var out, errOut bytes.Buffer
		err := runResetPassword(t.Context(), append(args, "--kubeconfig", "k", "--db", path), &out, &errOut, func(context.Context, identityAccess) (identity.PeopleManager, error) { return f, nil })
		return out.String(), errOut.String(), err
	}

	out, said, err := run("--username", "admin")
	if err != nil || out != "https://id.test/gate/invite?inviteToken=for-p-1\n" || !strings.Contains(said, "WARNING") || strings.Contains(said, "inviteToken") {
		t.Errorf("%q, %q, %v", out, said, err)
	}
	got := rows("p-1")
	if len(got) != 2 {
		t.Fatalf("Activity has %+v", got)
	}
	for _, r := range got {
		if r.Interface != breakGlassInterface || !strings.HasPrefix(r.Actor, "break-glass") || !strings.Contains(string(r.After), "passwordLink") || strings.Contains(string(r.After), "inviteToken") {
			t.Errorf("Activity has %+v", r)
		}
	}
	if links, err := records.PasswordLinks(t.Context(), time.Now()); err != nil || len(links) != 1 || links["p-1"].IsZero() {
		t.Errorf("links that a new role cancels: %v, %v", links, err)
	}

	if _, err := sqlite.NewStore[resource.PersonAccessSpec, resource.PersonAccessStatus](db, resource.KindPersonAccess).Create(t.Context(),
		resource.PersonAccess{Metadata: resource.Metadata{ID: "p-2", Name: "p-2"}, Spec: resource.PersonAccessSpec{Blocked: true}}); err != nil {
		t.Fatal(err)
	}
	if out, said, err := run("--subject", "p-2"); err != nil || out == "" || !strings.Contains(said, "is blocked") {
		t.Errorf("someone blocked: %q, %q, %v", out, said, err)
	}

	f.err = errors.New("no answer")
	if out, _, err := run("--subject", "p-0"); err == nil || out != "" {
		t.Errorf("a link that failed: %q, %v", out, err)
	}
	if got := rows("p-0"); len(got) != 2 || !strings.Contains(string(got[0].After)+string(got[1].After), `"failed"`) {
		t.Errorf("Activity has %+v", got)
	}
	for name, args := range map[string][]string{"nobody": {"--username", "adm"}, "no such ID": {"--subject", "p-9"}, "neither": {}, "both": {"--username", "admin", "--subject", "p-1"}} {
		if out, _, err := run(args...); err == nil || out != "" {
			t.Errorf("%s: %q, %v", name, out, err)
		}
	}
}
