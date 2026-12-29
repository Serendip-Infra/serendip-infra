package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Where an audit row belongs (spec 035 plan decision 7): written with the
// row, because what it's about may be deleted later, and its owners too.

// places is where one audit row belongs.
type places struct {
	// path is the resource's owners, nearest first, without itself or "/":
	// who may read the entry is decided there once the resource is gone.
	path []resource.Scope
	// scopes are the activity pages it's on: "/", the resource, path, and
	// for a Deployment its Component's own owners too. A status write of
	// Serendip's own has none: it's on the resource's page alone.
	scopes []resource.Scope
}

// pathJSON is path as the row stores it, or nil without owners.
func (p places) pathJSON() (any, error) {
	if len(p.path) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(p.path))
	for _, s := range p.path {
		keys = append(keys, s.String())
	}
	b, err := json.Marshal(keys)
	return string(b), err
}

// linkScopes writes rec's audit_scopes rows. A repeat changes nothing.
func linkScopes(ctx context.Context, tx *sql.Tx, rec audit.Record, at string, scopes []resource.Scope) error {
	if len(scopes) == 0 {
		return nil
	}
	own := rec.Own()
	args := make([]any, 0, 4*len(scopes))
	for _, s := range scopes {
		args = append(args, s.String(), own, at, rec.ID)
	}
	q := `INSERT OR IGNORE INTO audit_scopes (scope, own, at, audit_id) VALUES ` +
		strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?),", len(scopes)), ",")
	if _, err := tx.ExecContext(ctx, q, args...); err != nil {
		return fmt.Errorf("sqlite: write an audit record's scopes: %w", err)
	}
	return nil
}

// above is what is directly over a resource.
type above struct {
	// owners decide who may read it, nearest first.
	owners []resource.Scope
	// also are other resources whose activity it's part of.
	also []resource.Scope
}

// scopeResolver finds what is over a resource, whether it still exists or
// not. One is used for one transaction; cache is set for many rows in one.
type scopeResolver struct {
	q     graph.Queryer
	cache map[resource.Scope]above
}

func newScopeResolver(q graph.Queryer) *scopeResolver { return &scopeResolver{q: q} }

// placesOf is where rec, classified, belongs. A kind that isn't part of the activity log
// has no scopes, so no page can show it.
func (r *scopeResolver) placesOf(ctx context.Context, rec audit.Record) (places, error) {
	self := resource.Scope{Kind: resource.Kind(rec.Kind), ID: rec.ResourceID}
	named := self.Kind != "" && self.ID != ""
	var up above
	switch {
	case named && self.Kind == audit.KindNodeCredential:
		// Its row is about the Node it belongs to, by ID.
		up.owners = []resource.Scope{{Kind: resource.KindNode, ID: self.ID}}
	case audit.IsSnapshot(rec.Before) || audit.IsSnapshot(rec.After):
		// After first: that's whose it is now. A resource that moved is in
		// both places' activity.
		up = aboveIn(self.Kind, rec.After)
		was := aboveIn(self.Kind, rec.Before)
		if rec.After == nil {
			up = was
		} else {
			up.also = append(up.also, was.owners...)
			up.also = append(up.also, was.also...)
		}
	case named:
		var err error
		if up, err = r.above(ctx, self); err != nil {
			return places{}, err
		}
	case rec.PolicyDecision != nil:
		// A refused create has no ID, but it was refused somewhere.
		if at, ok := audit.RefusedAt(*rec.PolicyDecision); ok {
			up.owners = []resource.Scope{at}
		}
	}

	var p places
	var err error
	if p.path, err = r.walk(ctx, self, up.owners, false); err != nil {
		return places{}, err
	}
	if !audit.Listed(rec.Kind) {
		return p, nil
	}
	if named && rec.Own() && rec.StatusOnly {
		// Most of the log, and what every write pays for: on its own
		// resource's page alone, which reads it from audit_log (positions;
		// spec 035 T021, RP-351).
		return p, nil
	}
	p.scopes = []resource.Scope{resource.RootScope}
	if named {
		p.scopes = append(p.scopes, self)
	}
	all, err := r.walk(ctx, self, append(append([]resource.Scope{}, up.owners...), up.also...), true)
	if err != nil {
		return places{}, err
	}
	p.scopes = append(p.scopes, all...)
	return p, nil
}

// walk lists from and everything over it, nearest first, without self or
// "/". withAlso follows the other links too, not the owners alone.
func (r *scopeResolver) walk(ctx context.Context, self resource.Scope, from []resource.Scope, withAlso bool) ([]resource.Scope, error) {
	seen := map[resource.Scope]bool{self: true}
	var out []resource.Scope
	for next := from; len(next) > 0; {
		var further []resource.Scope
		for _, s := range next {
			if s.Kind == "" || s.ID == "" || seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
			up, err := r.above(ctx, s)
			if err != nil {
				return nil, err
			}
			further = append(further, up.owners...)
			if withAlso {
				further = append(further, up.also...)
			}
		}
		next = further
	}
	return out, nil
}

// above reads what is over s: from its row, or once it's deleted from the
// last audit row that holds it.
func (r *scopeResolver) above(ctx context.Context, s resource.Scope) (above, error) {
	if a, ok := r.cache[s]; ok {
		return a, nil
	}
	a, err := r.read(ctx, s)
	if err == nil && r.cache != nil {
		r.cache[s] = a
	}
	return a, err
}

func (r *scopeResolver) read(ctx context.Context, s resource.Scope) (above, error) {
	fail := func(err error) (above, error) {
		return above{}, fmt.Errorf("the owners of %s: %w", s, err)
	}
	var owners string
	var spec, status sql.NullString
	// The spec and status only for the kinds aboveIn reads them of.
	err := r.q.QueryRowContext(ctx, `SELECT owner_refs, CASE WHEN ?1 THEN spec END, CASE WHEN ?1 THEN status END
		FROM resources WHERE id = ?2 AND kind = ?3`, linkedBySpec(s.Kind), s.ID, string(s.Kind)).Scan(&owners, &spec, &status)
	if err == nil {
		return aboveFrom(s.Kind, []byte(owners), []byte(spec.String), []byte(status.String)), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fail(err)
	}
	var doc string
	// Not every row about it holds it: some are notes (RecordExternalChange)
	// or refusals, and a setting's all are. So only its last and first rows
	// are looked at, however many there are: a resource's first is its create.
	err = r.q.QueryRowContext(ctx, `SELECT doc FROM (
			SELECT * FROM (SELECT at, coalesce(after, before) AS doc FROM audit_log WHERE kind = ?1 AND resource_id = ?2 ORDER BY at DESC LIMIT 20)
			UNION ALL
			SELECT * FROM (SELECT at, coalesce(after, before) AS doc FROM audit_log WHERE kind = ?1 AND resource_id = ?2 ORDER BY at LIMIT 20))
		WHERE CASE WHEN json_valid(doc) THEN json_type(doc, '$.metadata') END = 'object'
		ORDER BY at DESC LIMIT 1`, string(s.Kind), s.ID).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return above{}, nil // never seen: nobody knows whose it was
	}
	if err != nil {
		return fail(err)
	}
	return aboveIn(s.Kind, []byte(doc)), nil
}

// linkedBySpec says whether something other than ownerRefs says what is
// over a resource of kind.
func linkedBySpec(kind resource.Kind) bool {
	switch kind {
	case resource.KindDeployment, resource.KindRoleAssignment, resource.KindApproval:
		return true
	}
	return false
}

// aboveIn is what is over the resource doc is a snapshot of. A snapshot that
// can't be read has nothing over it: only "/" sees its entry.
func aboveIn(kind resource.Kind, doc json.RawMessage) above {
	var d struct {
		Metadata struct {
			OwnerRefs json.RawMessage `json:"ownerRefs"`
		} `json:"metadata"`
		Spec   json.RawMessage `json:"spec"`
		Status json.RawMessage `json:"status"`
	}
	if doc == nil || json.Unmarshal(doc, &d) != nil {
		return above{}
	}
	return aboveFrom(kind, d.Metadata.OwnerRefs, d.Spec, d.Status)
}

func aboveFrom(kind resource.Kind, ownerRefs, spec, status []byte) above {
	var a above
	var refs []resource.OwnerRef
	if json.Unmarshal(ownerRefs, &refs) == nil {
		for _, o := range refs {
			a.owners = append(a.owners, resource.Scope{Kind: o.Kind, ID: o.ID})
		}
	}
	switch kind {
	case resource.KindDeployment:
		// Owned by its Environment, and part of its Component's activity.
		var s struct {
			Component string `json:"component"`
		}
		if json.Unmarshal(spec, &s) == nil && s.Component != "" {
			a.also = append(a.also, resource.Scope{Kind: resource.KindComponent, ID: s.Component})
		}
	case resource.KindRoleAssignment:
		// Reading one is decided at its scope, which doesn't own it.
		var s struct {
			Scope resource.Scope `json:"scope"`
		}
		if json.Unmarshal(spec, &s) == nil {
			a.owners = append(a.owners, s.Scope)
		}
	case resource.KindApproval:
		// Read at its target, or once that's gone at the owners it had
		// when the request was made.
		var s struct {
			Action struct {
				Target resource.Scope `json:"target"`
			} `json:"action"`
		}
		var st struct {
			OwnerChain []resource.Scope `json:"ownerChain"`
		}
		if json.Unmarshal(spec, &s) == nil {
			a.owners = append(a.owners, s.Action.Target)
		}
		if json.Unmarshal(status, &st) == nil {
			a.owners = append(a.owners, st.OwnerChain...)
		}
	}
	return a
}
