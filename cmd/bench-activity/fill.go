package main

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const (
	fillYear  = 365 * 24 * time.Hour
	timestamp = "2006-01-02T15:04:05.000000000Z07:00"
)

// share is a kind's part of the log, as counted on the dev store.
type share struct {
	kind   resource.Kind
	weight int // of the rows
	size   int // of a snapshot, in bytes
	// each is how many rows one resource gets before the next is made; 0 is
	// a fixed set (the world).
	each int
	// under is what owns it: one of the world's.
	under resource.Kind
}

var shares = []share{
	{"AlertRule", 482, 741, 0, resource.KindProject},
	{resource.KindDeployment, 222, 811, 0, resource.KindEnvironment},
	{resource.KindComponent, 85, 783, 0, resource.KindApplication},
	{resource.KindApproval, 38, 6400, 4, resource.KindComponent},
	{resource.KindApplication, 34, 504, 0, resource.KindProject},
	{resource.KindProject, 32, 449, 0, ""},
	{resource.KindEnvironment, 15, 463, 0, resource.KindProject},
	{resource.KindInvestigation, 13, 1017, 9, resource.KindProject},
	{resource.KindSecret, 11, 514, 5, resource.KindApplication},
	{"Volume", 11, 1272, 12, resource.KindEnvironment},
	{"Build", 9, 683, 8, resource.KindComponent},
	{"ProviderInstance", 9, 557, 22, ""},
	{"Alert", 8, 796, 6, resource.KindProject},
	{"RecoveryPoint", 7, 1319, 5, resource.KindProject},
	{resource.KindIncident, 5, 1142, 3, resource.KindProject},
	{"BackupVault", 5, 996, 5, resource.KindProject},
	{"Budget", 1, 770, 5, resource.KindProject},
}

// thing is a resource the log is about.
type thing struct {
	kind resource.Kind
	id   string
	name string
	own  *thing
	rows int
}

type filler struct {
	rng  *rand.Rand
	made map[resource.Kind][]*thing
	now  map[resource.Kind]*thing
	// spec is what a kind's spec says beyond its size.
	spec map[string]map[string]any
}

// runFill writes the world through the resource stores, so that everything
// the API reads of it is there, and the log's rows straight into the table.
func runFill(ctx context.Context, o options) error {
	db, err := sqlite.Open(ctx, o.path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		return err
	}
	f := &filler{rng: rand.New(rand.NewPCG(o.seed, o.seed)), made: map[resource.Kind][]*thing{}, now: map[resource.Kind]*thing{}, spec: map[string]map[string]any{}}
	if err := f.world(ctx, db); err != nil {
		return err
	}
	end := time.Now().UTC()
	begin := end.Add(-fillYear)
	// The world is as old as the log: an entry from before its resource was
	// made is about another one with its ID.
	for _, q := range []string{
		`UPDATE resources SET created_at = '` + begin.Add(-time.Hour).Format(timestamp) + `'`,
		`DELETE FROM audit_log`,
		`PRAGMA synchronous = OFF`, // a bench store: lost if the machine stops
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	start := time.Now()
	const batch = 20_000
	for from := 0; from < o.rows; from += batch {
		if err := f.batch(ctx, db, from, min(from+batch, o.rows), begin, fillYear/time.Duration(o.rows)); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return err
	}
	fmt.Printf("fill rows=%d in %s\n", o.rows, time.Since(start).Round(time.Second))
	return nil
}

func (f *filler) world(ctx context.Context, db *sql.DB) error {
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	apps := sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	add := func(m resource.Metadata, kind resource.Kind, own *thing) *thing {
		t := &thing{kind: kind, id: m.ID, name: m.Name, own: own}
		f.made[kind] = append(f.made[kind], t)
		return t
	}
	meta := func(name string, own *thing) resource.Metadata {
		m := resource.Metadata{Name: name}
		if own != nil {
			m.OwnerRefs = []resource.OwnerRef{{Kind: own.kind, ID: own.id}}
		}
		return m
	}
	for p := range 10 {
		pr, err := projects.Create(ctx, resource.Project{Metadata: meta(fmt.Sprintf("project-%d", p), nil)})
		if err != nil {
			return err
		}
		project := add(pr.Metadata, resource.KindProject, nil)
		var stages []*thing
		for _, name := range []string{"development", "staging", "production"} {
			e, err := envs.Create(ctx, resource.Environment{Metadata: meta(name, project)})
			if err != nil {
				return err
			}
			stages = append(stages, add(e.Metadata, resource.KindEnvironment, project))
		}
		for a := range 5 {
			ap, err := apps.Create(ctx, resource.Application{Metadata: meta(fmt.Sprintf("group-%d", a), project)})
			if err != nil {
				return err
			}
			app := add(ap.Metadata, resource.KindApplication, project)
			for c := range 2 {
				co, err := comps.Create(ctx, resource.Component{Metadata: meta(fmt.Sprintf("app-%d-%d", a, c), app), Spec: resource.ComponentSpec{Image: "registry.local/bench:1"}})
				if err != nil {
					return err
				}
				comp := add(co.Metadata, resource.KindComponent, app)
				for i, stage := range stages {
					d, err := deps.Create(ctx, resource.Deployment{Metadata: meta(fmt.Sprintf("app-%d-%d-%d", a, c, i), stage), Spec: resource.DeploymentSpec{Component: comp.id}})
					if err != nil {
						return err
					}
					f.spec[add(d.Metadata, resource.KindDeployment, stage).id] = map[string]any{"component": comp.id}
				}
			}
		}
	}
	return nil
}

func (f *filler) batch(ctx context.Context, db *sql.DB, from, to int, begin time.Time, step time.Duration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	ins, err := tx.PrepareContext(ctx, `INSERT INTO audit_log (id, actor, interface, kind, resource_id, before, after, at, policy_decision)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for i := from; i < to; i++ {
		at := begin.Add(time.Duration(i) * step)
		sh := f.pick()
		t, first, err := f.thing(ctx, tx, sh, at)
		if err != nil {
			return err
		}
		actor, through := f.actor()
		var before, after, decision any
		if f.rng.IntN(2200) == 0 { // refused, 450 in a million
			actor, through = "person:"+uuid.NewSHA1(uuid.NameSpaceOID, []byte("reader")).String(), "http"
			decision = fmt.Sprintf("deny: missing serendip/projects/write at %s/%s", t.kind, t.id)
		} else {
			t.rows++
			after = f.doc(t, sh, at, t.rows+1)
			if !first {
				before = f.doc(t, sh, at, t.rows)
			}
		}
		if _, err := ins.ExecContext(ctx, idAt(at, f.rng), actor, through, string(t.kind), t.id, before, after, at.Format(timestamp), decision); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (f *filler) pick() share {
	total := 0
	for _, s := range shares {
		total += s.weight
	}
	n := f.rng.IntN(total)
	for _, s := range shares {
		if n -= s.weight; n < 0 {
			return s
		}
	}
	panic("unreachable")
}

// thing is what the next row of a kind is about: one of the world's, or a
// new one now and then. Half of those are still there, the others were
// deleted.
func (f *filler) thing(ctx context.Context, tx *sql.Tx, sh share, at time.Time) (*thing, bool, error) {
	all := f.made[sh.kind]
	switch {
	case sh.each == 0 && sh.kind != "AlertRule":
		return all[f.rng.IntN(len(all))], false, nil
	case sh.each == 0 && len(all) == 30:
		return all[f.rng.IntN(len(all))], false, nil
	case sh.each != 0 && f.now[sh.kind] != nil && f.rng.IntN(sh.each) != 0:
		return f.now[sh.kind], false, nil
	}
	t := &thing{kind: sh.kind, id: idAt(at, f.rng), name: fmt.Sprintf("%s-%d", strings.ToLower(string(sh.kind)), at.Unix())}
	if sh.under != "" {
		t.own = f.made[sh.under][f.rng.IntN(len(f.made[sh.under]))]
	}
	switch {
	case sh.kind == resource.KindApproval:
		f.spec[t.id] = map[string]any{"action": map[string]any{"target": map[string]any{"kind": t.own.kind, "id": t.own.id}}}
		t.own = nil // it's about it, not owned by it
	case sh.each == 0:
		f.made[sh.kind] = append(all, t)
	}
	f.now[sh.kind] = t
	if f.rng.IntN(2) == 0 {
		return t, true, nil
	}
	spec, _ := json.Marshal(f.spec[t.id])
	refs := []byte("[]")
	if t.own != nil {
		refs, _ = json.Marshal([]resource.OwnerRef{{Kind: t.own.kind, ID: t.own.id}})
		if _, err := tx.ExecContext(ctx, `INSERT INTO edges (from_kind, from_id, to_kind, to_id, edge_type, created_at) VALUES (?, ?, ?, ?, 'owns', ?)`,
			string(t.own.kind), t.own.id, string(t.kind), t.id, at.Format(timestamp)); err != nil {
			return nil, false, err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO resources (id, kind, name, owner_refs, spec, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.id, string(t.kind), t.name, string(refs), string(spec), at.Format(timestamp), at.Format(timestamp))
	return t, true, err
}

// actor is who made a row: Serendip nine times in ten.
func (f *filler) actor() (actor, through string) {
	switch n := f.rng.IntN(1000); {
	case n < 912:
		return "system:reconciler", "reconcile"
	case n < 984:
		who := uuid.NewSHA1(uuid.NameSpaceOID, []byte{byte(n % 5)}).String()
		return "person:" + who, []string{"console", "cli (declared)"}[n%2]
	case n < 987:
		return "agent:bench/helper", "mcp (declared)"
	}
	return "ci", "http"
}

// doc is a snapshot of t of about its kind's size.
func (f *filler) doc(t *thing, sh share, at time.Time, version int) string {
	m := map[string]any{"id": t.id, "kind": t.kind, "name": t.name, "resourceVersion": version, "createdAt": at.Format(timestamp), "updatedAt": at.Format(timestamp)}
	if t.own != nil {
		m["ownerRefs"] = []resource.OwnerRef{{Kind: t.own.kind, ID: t.own.id}}
	}
	spec := f.spec[t.id]
	if spec == nil {
		spec = map[string]any{}
	}
	pad := max(sh.size-480, 20)
	b, _ := json.Marshal(map[string]any{"metadata": m, "spec": spec, "status": map[string]any{"conditions": []map[string]any{{
		"type": "Ready", "status": "True", "reason": "Bench", "lastTransitionTime": at.Format(timestamp),
		"message": fmt.Sprint("version ", version, " ", strings.Repeat("steady ", pad/7))}}}})
	return string(b)
}

// idAt is a UUIDv7 of a time, as core/id makes them now.
func idAt(at time.Time, rng *rand.Rand) string {
	var u uuid.UUID
	binary.BigEndian.PutUint64(u[8:], rng.Uint64())
	binary.BigEndian.PutUint64(u[:8], uint64(at.UnixMilli())<<16|uint64(rng.Uint32()&0xffff))
	u[6] = u[6]&0x0f | 0x70
	u[8] = u[8]&0x3f | 0x80
	return u.String()
}
