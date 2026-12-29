package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func init() {
	modes["upgrade"] = runUpgrade
	modes["pages"] = runPages
}

func runUpgrade(ctx context.Context, o options) error {
	db, err := sqlite.Open(ctx, o.path)
	if err != nil {
		return err
	}
	defer db.Close()
	start := time.Now()
	if err := sqlite.Migrate(ctx, db); err != nil {
		return err
	}
	fmt.Printf("migrate in %s\n", time.Since(start).Round(time.Millisecond))
	w, err := newWriter(ctx, db)
	if err != nil {
		return err
	}
	// Writes beside it wait for a batch at most.
	stop, waited := beside(ctx, w, 250*time.Millisecond)
	start = time.Now()
	n, err := sqlite.FillActivity(ctx, db)
	if err := errors.Join(err, stop()); err != nil {
		return err
	}
	fmt.Printf("filled rows=%d in %s\nwrites meanwhile %s\n", n, time.Since(start).Round(time.Second), waited)
	var links, bytes int64
	if err := db.QueryRowContext(ctx, `SELECT count(*), sum(length(scope) + length(at) + length(audit_id) + 6) FROM audit_scopes`).Scan(&links, &bytes); err != nil {
		return err
	}
	fmt.Printf("links=%d about %d MiB\n", links, bytes>>20)
	return nil
}

// beside writes every so often until stop, which gives the first error. The
// times are complete once stop returned.
func beside(ctx context.Context, w *writer, every time.Duration) (stop func() error, took *times) {
	ctx, cancel := context.WithCancel(ctx)
	took = &times{}
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				done <- nil
				return
			case <-time.After(every):
			}
			// Not cancelled halfway.
			d, err := w.write(context.WithoutCancel(ctx))
			if err != nil {
				done <- err
				return
			}
			*took = append(*took, d)
		}
	}()
	return func() error { cancel(); return <-done }, took
}

// page is one filter's first page, asked for as one of the callers.
type page struct {
	name, key string
	q         url.Values
}

func runPages(ctx context.Context, o options) error {
	if o.n == 0 {
		o.n = 40
	}
	db, err := sqlite.Open(ctx, o.path)
	if err != nil {
		return err
	}
	defer db.Close()
	reader, err := sqlite.OpenReader(ctx, o.path)
	if err != nil {
		return err
	}
	defer reader.Close()
	cases, err := pageCases(ctx, db)
	if err != nil {
		return err
	}
	srv := api.NewServer(db, event.NewInProcessBus(), map[string]string{"owner": "bench-owner", "narrow": "bench-narrow", "few": "bench-few"}, nil, nil,
		provider.NewRegistry(), nil, api.WithActivity(sqlite.NewActivity(reader)))
	defer srv.Shutdown(ctx) //nolint:errcheck // nothing is served on a port
	w, err := newWriter(ctx, db)
	if err != nil {
		return err
	}
	stop, quiet := beside(ctx, w, 20*time.Millisecond)
	time.Sleep(20 * time.Second)
	if err := stop(); err != nil {
		return err
	}
	stop, busy := beside(ctx, w, 20*time.Millisecond)
	took := make([]times, len(cases))
	last := make([]string, len(cases))
	for range o.n {
		for i, c := range cases {
			r := httptest.NewRequest(http.MethodGet, "/v1/activity?"+c.q.Encode(), nil)
			r.Header.Set("Authorization", "Bearer "+c.key)
			rec := httptest.NewRecorder()
			start := time.Now()
			srv.Handler.ServeHTTP(rec, r)
			took[i] = append(took[i], time.Since(start))
			var got struct {
				Entries []json.RawMessage `json:"entries"`
				Next    string            `json:"next"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
				return fmt.Errorf("%s: %d %s", c.name, rec.Code, rec.Body)
			}
			last[i] = fmt.Sprintf("%d entries, next=%t", len(got.Entries), got.Next != "")
		}
	}
	if err := stop(); err != nil {
		return err
	}
	slow := 0
	for i, c := range cases {
		mark := "ok  "
		if took[i].at(.95) >= 500 {
			mark, slow = "SLOW", slow+1
		}
		fmt.Printf("%s %-46s first=%.1f p50=%.1f p95=%.1f max=%.1f ms  %s\n", mark, c.name, ms(took[i][0]), took[i].at(.5), took[i].at(.95), took[i].at(1), last[i])
	}
	fmt.Println("writes alone          ", quiet)
	fmt.Println("writes while reading  ", busy)
	fmt.Fprintf(os.Stderr, "%d of %d over 500 ms\n", slow, len(cases))
	return nil
}

// pageCases are every filter, matching much and matching little, with
// Serendip's own entries and without, at "/" and lower down, for someone who
// may read everything, one Project, and almost nothing of what they look at.
func pageCases(ctx context.Context, db *sql.DB) ([]page, error) {
	var project, comp, rare, person string
	for _, q := range []struct {
		into *string
		sql  string
	}{
		{&project, `SELECT id FROM resources WHERE kind = 'Project' ORDER BY id LIMIT 1`},
		{&comp, `SELECT id FROM resources WHERE kind = 'Component' ORDER BY id LIMIT 1`},
		// Old and long gone quiet: nothing recent matches it.
		{&rare, `SELECT id FROM resources WHERE kind = 'Secret' ORDER BY created_at LIMIT 1`},
		{&person, `SELECT actor FROM audit_log WHERE actor LIKE 'person:%' ORDER BY at DESC LIMIT 1`},
	} {
		if err := db.QueryRowContext(ctx, q.sql).Scan(q.into); err != nil {
			return nil, fmt.Errorf("%s: %w", q.sql, err)
		}
	}
	if err := grant(ctx, db, "bench-narrow", policy.ReaderRoleID, resource.Scope{Kind: resource.KindProject, ID: project}); err != nil {
		return nil, err
	}
	if err := grant(ctx, db, "bench-few", policy.SecretsOfficerRoleID, resource.RootScope); err != nil {
		return nil, err
	}
	day := func(back int) string { return time.Now().UTC().AddDate(0, 0, -back).Format(time.DateOnly) }
	var out []page
	add := func(name, key string, kv ...string) {
		for _, own := range []string{"false", "true"} {
			q := url.Values{"includeSerendip": {own}}
			for i := 0; i < len(kv); i += 2 {
				q.Set(kv[i], kv[i+1])
			}
			label := name
			if own == "true" {
				label += " +Serendip's"
			}
			out = append(out, page{label, key, q})
		}
	}
	add("no filter", "owner")
	add("scope: a Project", "owner", "scope", "Project/"+project)
	add("scope: a Component", "owner", "scope", "Component/"+comp)
	add("actor: a person", "owner", "actor", person)
	add("actor: nobody", "owner", "actor", "person:nobody")
	add("actorType: agent", "owner", "actorType", "agent")
	add("actorType: serendip", "owner", "actorType", "serendip")
	add("kind: Deployment", "owner", "kind", "Deployment")
	add("kind: Budget", "owner", "kind", "Budget")
	add("kind: Node (none)", "owner", "kind", "Node")
	add("resource: a Component", "owner", "resource", comp)
	add("resource: an old Secret", "owner", "resource", rare)
	add("interface: console", "owner", "interface", "console")
	add("interface: mcp", "owner", "interface", "mcp")
	add("result: refused", "owner", "result", "refused")
	add("result: needsApproval (none)", "owner", "result", "needsApproval")
	add("from: a week ago", "owner", "from", day(7))
	add("to: half a year ago", "owner", "to", day(180))
	add("one day, half a year ago", "owner", "from", day(180), "to", day(180))
	add("kind + person + result", "owner", "kind", "Budget", "actor", person, "result", "refused")
	add("200 entries", "owner", "limit", "200")
	add("reader of one Project", "narrow")
	add("reader of one Project, kind Budget", "narrow", "kind", "Budget")
	add("may read Secrets only", "few")
	return out, nil
}

func grant(ctx context.Context, db *sql.DB, key, role string, at resource.Scope) error {
	_, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).Create(ctx, resource.RoleAssignment{
		Metadata: resource.Metadata{Name: fmt.Sprint(key, "-", time.Now().Unix())},
		Spec:     resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: key}, RoleDefinitionID: role, Scope: at}})
	return err
}
