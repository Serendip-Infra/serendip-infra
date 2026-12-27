package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	// maxActivityPage bounds one page's entries.
	maxActivityPage = 200
	// activityScan bounds how many entries one page looks at, when a filter
	// matches few of them. The page then ends early, with a next one.
	activityScan = 50_000
	// activityTime ends a page early the same way: on a small machine
	// 50,000 entries that aren't in memory take seconds to read (T021).
	// It's looked at between looks, so a page takes one look longer at most.
	activityTime = 250 * time.Millisecond
	// activityLook is how many it looks at at a time: few at first, for a
	// page that fills at once, then more.
	activityLook, maxActivityLook = 200, 2000
	// activityScopes bounds the scopes read in one statement: SQLite takes
	// 500 parts, and a scope has two, or three for the page's own.
	activityScopes = 150
)

// Activity reads the activity log (audit_log by its audit_scopes).
type Activity struct{ db *sql.DB }

// NewActivity reads through db, best a connection of its own (OpenReader).
func NewActivity(db *sql.DB) *Activity { return &Activity{db: db} }

var _ store.ActivityReader = (*Activity)(nil)

// Page is one page of entries, newest first.
func (s *Activity) Page(ctx context.Context, q audit.ActivityQuery) (audit.ActivityPage, error) {
	return s.page(ctx, q, activityScan, activityTime)
}

func (s *Activity) page(ctx context.Context, q audit.ActivityQuery, scan int, most time.Duration) (audit.ActivityPage, error) {
	var page audit.ActivityPage
	if len(q.Scopes) == 0 {
		return page, nil
	}
	if q.Limit <= 0 || q.Limit > maxActivityPage {
		q.Limit = maxActivityPage
	}
	start := time.Now()
	pl := newPlacer(s.db)
	at := q.After
	for look := activityLook; ; look = min(2*look, maxActivityLook) {
		look = min(look, scan)
		found, err := s.positions(ctx, q, at, look)
		if err != nil {
			return page, err
		}
		entries, err := s.entries(ctx, q, found)
		if err != nil {
			return page, err
		}
		for _, e := range entries {
			if err := pl.place(ctx, &e); err != nil {
				return page, err
			}
			ok, err := q.Allow(e.Entry)
			if err != nil {
				return page, err
			}
			if !ok {
				continue
			}
			if len(page.Entries) == q.Limit {
				// One more there is: the next page starts after the last
				// one shown.
				page.Next = at
				return page, s.bodies(ctx, page.Entries)
			}
			page.Entries = append(page.Entries, e.Entry)
			at = e.pos
		}
		if len(found) < look {
			return page, s.bodies(ctx, page.Entries)
		}
		if at = found[len(found)-1]; len(page.Entries) == q.Limit {
			// The page is full exactly here. Whether there's more is the
			// next page's to say.
			page.Next = at
			return page, s.bodies(ctx, page.Entries)
		}
		if scan -= len(found); scan <= 0 || time.Since(start) >= most {
			page.Next = at
			return page, s.bodies(ctx, page.Entries)
		}
	}
}

// Entry is one entry, or store.ErrNotFound. One that isn't part of the
// activity log isn't found.
func (s *Activity) Entry(ctx context.Context, id string) (audit.Entry, error) {
	got, err := s.read(ctx, `a.id = ? AND a.verb IS NOT NULL`, id)
	if err != nil {
		return audit.Entry{}, err
	}
	if len(got) == 0 || !audit.Listed(got[0].Kind) {
		return audit.Entry{}, fmt.Errorf("sqlite: activity entry %s: %w", id, store.ErrNotFound)
	}
	if err := newPlacer(s.db).place(ctx, &got[0]); err != nil {
		return audit.Entry{}, err
	}
	out := []audit.Entry{got[0].Entry}
	err = s.bodies(ctx, out)
	return out[0], err
}

// PlaceOf is where a scope's page is decided: the scope while it exists, or
// the nearest of its last recorded owners that does, or "/".
func (s *Activity) PlaceOf(ctx context.Context, at resource.Scope) (resource.Scope, error) {
	if at.IsRoot() {
		return at, nil
	}
	pl := newPlacer(s.db)
	born, err := pl.born(ctx, at)
	if err != nil || born != "" {
		return at, err
	}
	var path sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT owner_path FROM audit_log WHERE kind = ? AND resource_id = ? AND verb IS NOT NULL
		ORDER BY at DESC LIMIT 1`, string(at.Kind), at.ID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.RootScope, nil
	}
	if err != nil {
		return at, fmt.Errorf("sqlite: the owners of %s: %w", at, err)
	}
	// Later than any row, so an owner counts if it's there at all.
	return pl.nearest(ctx, scopesOf(path), "9")
}

// Pending says whether older entries are still being prepared (FillActivity):
// until then no page has them.
func (s *Activity) Pending(ctx context.Context) (bool, error) {
	var pending bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_log WHERE verb IS NULL)`).Scan(&pending); err != nil {
		return false, fmt.Errorf("sqlite: older activity: %w", err)
	}
	return pending, nil
}

// positions are the next entries of q's scopes after a position, newest
// first, whatever its other filters.
func (s *Activity) positions(ctx context.Context, q audit.ActivityQuery, after audit.Cursor, limit int) ([]audit.Cursor, error) {
	var bounds []any
	// part reads one page's positions from a table, by its index.
	part := func(table, id, cond string) string {
		if !after.IsZero() {
			cond += ` AND (at, ` + id + `) < (?, ?)`
		}
		if !q.From.IsZero() {
			cond += ` AND at >= ?`
		}
		if !q.To.IsZero() {
			cond += ` AND at < ?`
		}
		return `SELECT * FROM (SELECT at, ` + id + ` AS audit_id FROM ` + table + ` WHERE ` + cond + ` ORDER BY at DESC, ` + id + ` DESC LIMIT ?)`
	}
	if !after.IsZero() {
		bounds = append(bounds, after.At, after.ID)
	}
	if !q.From.IsZero() {
		bounds = append(bounds, q.From.UTC().Format(timeLayout))
	}
	if !q.To.IsZero() {
		bounds = append(bounds, q.To.UTC().Format(timeLayout))
	}
	linked := part("audit_scopes", "audit_id", `scope = ? AND own = ?`)
	// Serendip's status writes have no link (placesOf): a resource's page
	// has them from the log itself. That finds its linked entries again, and
	// UNION keeps one of each.
	itself := part("audit_log", "id", `kind = ? AND resource_id = ? AND verb IS NOT NULL`)
	owns := []int{0}
	if q.IncludeSerendip {
		owns = append(owns, 1)
	}
	var out []audit.Cursor
	for scopes := range slices.Chunk(q.Scopes, activityScopes) {
		var parts []string
		var args []any
		for _, sc := range scopes {
			for _, own := range owns {
				parts = append(parts, linked)
				args = append(append(append(args, sc.String(), own), bounds...), limit)
			}
			if q.IncludeSerendip && sc == q.Page && !sc.IsRoot() && audit.Listed(string(sc.Kind)) {
				parts = append(parts, itself)
				args = append(append(append(args, string(sc.Kind), sc.ID), bounds...), limit)
			}
		}
		rows, err := s.db.QueryContext(ctx, strings.Join(parts, ` UNION `)+` ORDER BY at DESC, audit_id DESC LIMIT ?`, append(args, limit)...)
		if err != nil {
			return nil, fmt.Errorf("sqlite: read activity: %w", err)
		}
		for rows.Next() {
			var c audit.Cursor
			if err := rows.Scan(&c.At, &c.ID); err != nil {
				rows.Close()
				return nil, fmt.Errorf("sqlite: read activity: %w", err)
			}
			out = append(out, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, fmt.Errorf("sqlite: read activity: %w", err)
		}
	}
	if len(q.Scopes) > activityScopes {
		slices.SortFunc(out, newestFirst)
		out = slices.Compact(out)
	}
	return out[:min(len(out), limit)], nil
}

func newestFirst(a, b audit.Cursor) int {
	return cmp.Or(strings.Compare(b.At, a.At), strings.Compare(b.ID, a.ID))
}

// row is an entry without its before and after, which can be large and are
// read only for what's shown (bodies).
type row struct {
	audit.Entry
	pos  audit.Cursor
	path []resource.Scope
}

// entries are those at the positions that q's filters let through.
func (s *Activity) entries(ctx context.Context, q audit.ActivityQuery, at []audit.Cursor) ([]row, error) {
	if len(at) == 0 {
		return nil, nil
	}
	ids := make([]string, len(at))
	for i, c := range at {
		ids[i] = c.ID
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	cond, args := entriesWhere(q, string(list))
	return s.read(ctx, cond, args...)
}

// entriesWhere finds the entries of a JSON list of IDs that q lets through.
func entriesWhere(q audit.ActivityQuery, ids string) (string, []any) {
	// Each filter has a "+", which keeps SQLite from finding rows by it: by
	// kind it read all of that kind for every look (T021: 45 s).
	cond, args := `a.id IN (SELECT value FROM json_each(?))`, []any{ids}
	for _, f := range []struct{ column, value string }{
		{"actor", q.Actor}, {"actor_type", string(q.ActorType)}, {"kind", q.Kind}, {"resource_id", q.ResourceID}, {"result", string(q.Result)},
	} {
		if f.value != "" {
			cond += ` AND +a.` + f.column + ` = ?`
			args = append(args, f.value)
		}
	}
	if q.Interface != "" {
		cond += ` AND +a.interface IN (?, ?)`
		args = append(args, q.Interface, q.Interface+audit.DeclaredSuffix)
	}
	return cond, args
}

const entriesSelect = `SELECT a.id, a.actor, a.interface, a.kind, a.resource_id, a.at, a.policy_decision, a.request_id,
			a.actor_sponsor, a.cause, a.verb, a.result, a.actor_type, a.status_only, a.owner_path
		FROM audit_log a WHERE `

func (s *Activity) read(ctx context.Context, cond string, args ...any) ([]row, error) {
	rows, err := s.db.QueryContext(ctx, entriesSelect+cond, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read activity: %w", err)
	}
	defer rows.Close()
	var out []row
	for rows.Next() {
		var r row
		var decision, requestID, sponsor, cause, path sql.NullString
		if err := rows.Scan(&r.ID, &r.Actor, &r.Interface, &r.Kind, &r.ResourceID, &r.pos.At, &decision, &requestID,
			&sponsor, &cause, &r.Verb, &r.Result, &r.ActorType, &r.StatusOnly, &path); err != nil {
			return nil, fmt.Errorf("sqlite: read activity: %w", err)
		}
		if decision.Valid {
			r.PolicyDecision = &decision.String
		}
		r.RequestID, r.ActorSponsor, r.Cause = requestID.String, sponsor.String, cause.String
		r.pos.ID, r.path = r.ID, scopesOf(path)
		// Rows from before fixed-width times (RP-010) read the same way. One
		// without a readable time has none: it mustn't end the log here.
		r.At, _ = time.Parse(time.RFC3339Nano, r.pos.At)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: read activity: %w", err)
	}
	slices.SortFunc(out, func(a, b row) int { return newestFirst(a.pos, b.pos) })
	return out, nil
}

// bodies reads what the entries changed, and their names.
func (s *Activity) bodies(ctx context.Context, entries []audit.Entry) error {
	for i := range entries {
		e := &entries[i]
		var before, after, now sql.NullString
		err := s.db.QueryRowContext(ctx, `SELECT before, after, (SELECT name FROM resources r WHERE r.id = a.resource_id AND r.kind = a.kind)
			FROM audit_log a WHERE a.id = ?`, e.ID).Scan(&before, &after, &now)
		if err != nil {
			return fmt.Errorf("sqlite: activity entry %s: %w", e.ID, err)
		}
		if before.Valid {
			e.Before = []byte(before.String)
		}
		if after.Valid {
			e.After = []byte(after.String)
		}
		e.Name = cmp.Or(nameIn(e.After), nameIn(e.Before))
		// Its name now only if it's the one the entry is about, not
		// another made since with its ID (place).
		if e.Name == "" && e.Place == (resource.Scope{Kind: resource.Kind(e.Kind), ID: e.ResourceID}) {
			e.Name = now.String
		}
	}
	return nil
}

func nameIn(doc json.RawMessage) string {
	var d struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if doc == nil || json.Unmarshal(doc, &d) != nil {
		return ""
	}
	return d.Metadata.Name
}

// scopesOf reads an owner_path.
func scopesOf(path sql.NullString) []resource.Scope {
	var keys []string
	if !path.Valid || json.Unmarshal([]byte(path.String), &keys) != nil {
		return nil
	}
	out := make([]resource.Scope, 0, len(keys))
	for _, k := range keys {
		if kind, id, ok := strings.Cut(k, "/"); ok && kind != "" && id != "" {
			out = append(out, resource.Scope{Kind: resource.Kind(kind), ID: id})
		}
	}
	return out
}

// placer finds where entries are decided. One is used for one answer: many
// entries are about few resources.
type placer struct {
	db   *sql.DB
	seen map[resource.Scope]string
}

func newPlacer(db *sql.DB) *placer { return &placer{db: db, seen: map[resource.Scope]string{}} }

// place sets r's Place and ReadAs.
func (p *placer) place(ctx context.Context, r *row) error {
	self := resource.Scope{Kind: resource.Kind(r.Kind), ID: r.ResourceID}
	chain := r.path
	r.ReadAs = self.Kind
	switch self.Kind {
	case resource.KindApproval:
		// Read as what it asks for, there.
		if len(chain) > 0 {
			r.ReadAs = chain[0].Kind
		}
	case resource.KindRoleAssignment, audit.KindNodeCredential:
		// Decided at the scope it's at, and at its Node.
	default:
		if self.ID != "" {
			chain = append([]resource.Scope{self}, chain...)
		}
	}
	var err error
	r.Place, err = p.nearest(ctx, chain, r.pos.At)
	return err
}

// nearest is the first of chain that existed at a time and still does, or
// "/". A client can choose some kinds' IDs, so one made since then with the
// ID of a deleted one is another resource: whoever may read it mustn't read
// about the first.
func (p *placer) nearest(ctx context.Context, chain []resource.Scope, at string) (resource.Scope, error) {
	for _, s := range chain {
		born, err := p.born(ctx, s)
		if err != nil {
			return resource.RootScope, err
		}
		if born != "" && born <= at {
			return s, nil
		}
	}
	return resource.RootScope, nil
}

// born is when an existing resource was created, "" when there's none.
func (p *placer) born(ctx context.Context, s resource.Scope) (string, error) {
	if at, ok := p.seen[s]; ok {
		return at, nil
	}
	var at string
	err := p.db.QueryRowContext(ctx, `SELECT created_at FROM resources WHERE id = ? AND kind = ?`, s.ID, string(s.Kind)).Scan(&at)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("sqlite: whether %s exists: %w", s, err)
	}
	p.seen[s] = at
	return at, nil
}
