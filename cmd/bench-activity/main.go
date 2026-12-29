package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

type options struct {
	path    string
	raw     bool
	rows, n int
	seed    uint64
}

// modes has upgrade and pages too where pages.go is built in.
var modes = map[string]func(context.Context, options) error{"fill": runFill, "write": runWrite}

func main() {
	if len(os.Args) < 2 || modes[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: bench-activity fill|upgrade|write|pages -db PATH [flags]")
		os.Exit(2)
	}
	var o options
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fs.StringVar(&o.path, "db", "", "the store (never a live serendipd's)")
	fs.IntVar(&o.rows, "rows", 1_000_000, "fill: audit rows to write")
	fs.IntVar(&o.n, "n", 0, "write: writes (3000); pages: requests for each filter (40)")
	fs.BoolVar(&o.raw, "raw", false, "write: print each time in ms, to pool many short runs")
	fs.Uint64Var(&o.seed, "seed", 35, "fill: the random seed")
	_ = fs.Parse(os.Args[2:])
	if o.path == "" {
		fmt.Fprintln(os.Stderr, "bench-activity: -db is required")
		os.Exit(2)
	}
	if err := modes[os.Args[1]](context.Background(), o); err != nil {
		fmt.Fprintln(os.Stderr, "bench-activity:", err)
		os.Exit(1)
	}
}

// times is a set of measurements.
type times []time.Duration

func (t times) at(p float64) float64 {
	if len(t) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(t))
	return ms(s[min(len(s)-1, int(p*float64(len(s))))])
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (t times) String() string {
	return fmt.Sprintf("n=%d p50=%.2f p95=%.2f p99=%.2f max=%.2f ms", len(t), t.at(.5), t.at(.95), t.at(.99), t.at(1))
}

// writer makes the status writes Serendip's own loops make most.
type writer struct {
	deps  *sqlite.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	comps *sqlite.Store[resource.ComponentSpec, resource.ComponentStatus]
	d, c  []string
	n     int
}

func idsOf(ctx context.Context, db *sql.DB, kind resource.Kind) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM resources WHERE kind = ? ORDER BY id`, string(kind))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func newWriter(ctx context.Context, db *sql.DB) (*writer, error) {
	w := &writer{
		deps:  sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		comps: sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
	}
	var err error
	if w.d, err = idsOf(ctx, db, resource.KindDeployment); err != nil {
		return nil, err
	}
	if w.c, err = idsOf(ctx, db, resource.KindComponent); err != nil {
		return nil, err
	}
	if len(w.d) == 0 || len(w.c) == 0 {
		return nil, fmt.Errorf("an empty store: run fill first")
	}
	return w, nil
}

// write changes one resource's status, and says how long the write took
// without the read before it. Three in four are a Deployment's, which has the
// most scopes over it.
func (w *writer) write(ctx context.Context) (time.Duration, error) {
	ctx = audit.WithInterface(audit.WithActor(ctx, "system:reconciler"), "reconcile")
	w.n++
	now := resource.Status{Conditions: []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Bench",
		Message: fmt.Sprintf("%-200s", fmt.Sprint("write ", w.n)), LastTransitionTime: time.Now().UTC()}}}
	if w.n%4 == 0 {
		r, err := w.comps.Get(ctx, w.c[w.n%len(w.c)])
		if err != nil {
			return 0, err
		}
		r.Status.Status = now
		start := time.Now()
		_, err = w.comps.Update(ctx, r)
		return time.Since(start), err
	}
	r, err := w.deps.Get(ctx, w.d[w.n%len(w.d)])
	if err != nil {
		return 0, err
	}
	r.Status.Status = now
	start := time.Now()
	_, err = w.deps.Update(ctx, r)
	return time.Since(start), err
}

func runWrite(ctx context.Context, o options) error {
	if o.n == 0 {
		o.n = 3000
	}
	db, err := sqlite.Open(ctx, o.path)
	if err != nil {
		return err
	}
	defer db.Close()
	w, err := newWriter(ctx, db)
	if err != nil {
		return err
	}
	var took times
	for i := range o.n + 200 {
		d, err := w.write(ctx)
		if err != nil {
			return err
		}
		if i >= 200 { // the first ones fill the cache
			took = append(took, d)
		}
	}
	if o.raw {
		for _, d := range took {
			fmt.Printf("%.3f\n", ms(d))
		}
		return nil
	}
	fmt.Println("write", took)
	return nil
}
