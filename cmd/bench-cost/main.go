package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bench-cost year|sample -db PATH [flags]")
		os.Exit(2)
	}
	mode := os.Args[1]
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	dbPath := fs.String("db", "", "the store to seed and write (a copy, never a live serendipd's)")
	seedN := fs.Uint64("seed", 30, "year: the random seed for deploy times and outcomes")
	kubeconfig := fs.String("kubeconfig", "", "sample: the cluster to sample")
	n := fs.Int("n", 12, "sample: ticks to time")
	_ = fs.Parse(os.Args[2:])
	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "bench-cost: -db is required")
		os.Exit(2)
	}
	if err := run(context.Background(), mode, *dbPath, *seedN, *kubeconfig, *n); err != nil {
		fmt.Fprintln(os.Stderr, "bench-cost:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, mode, path string, seedN uint64, kubeconfig string, n int) error {
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	w, err := seed(ctx, db)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")

	switch mode {
	case "year":
		end := time.Now()
		res, err := runYear(ctx, db, w, yearStart(end), end, seedN)
		if err != nil {
			return err
		}
		size, err := measure(ctx, db, path)
		if err != nil {
			return err
		}
		return out.Encode(map[string]any{
			"from": res.From, "to": res.To, "ticks": res.Ticks, "deploys": res.Deploys,
			"elapsedSeconds": res.Elapsed.Seconds(), "size": size,
			"projects": w.Projects, "applications": w.Applications,
		})
	case "sample":
		if kubeconfig == "" {
			return fmt.Errorf("sample: -kubeconfig is required")
		}
		ticks, err := runSample(ctx, db, w, kubeconfig, n)
		if err != nil {
			return err
		}
		var walls, cpus []time.Duration
		for _, t := range ticks {
			walls, cpus = append(walls, t.Wall), append(cpus, t.CPU)
		}
		ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
		maxOf := func(ds []time.Duration) time.Duration {
			var m time.Duration
			for _, d := range ds {
				m = max(m, d)
			}
			return m
		}
		return out.Encode(map[string]any{
			"ticks": ticks, "wallMedianMs": ms(median(walls)), "wallMaxMs": ms(maxOf(walls)),
			"cpuMedianMs": ms(median(cpus)), "cpuMaxMs": ms(maxOf(cpus)),
		})
	default:
		return fmt.Errorf("unknown mode %q: year or sample", mode)
	}
}
