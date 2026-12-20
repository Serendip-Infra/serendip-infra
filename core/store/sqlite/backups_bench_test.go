package sqlite_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// BenchmarkRecoveryPoints is one read of every backup, which each policy
// and each app volume does every resync (RP-251).
func BenchmarkRecoveryPoints(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ctx := context.Background()
			db, err := sqlite.Open(ctx, filepath.Join(b.TempDir(), "bench.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer db.Close()
			if err := sqlite.Migrate(ctx, db); err != nil {
				b.Fatal(err)
			}
			points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint)
			vol := resource.Volume{Metadata: resource.Metadata{ID: "vol", Name: "data"}}
			for range n {
				if _, err := points.Create(ctx, resource.NewRecoveryPoint(vol, "proj", "vault", resource.BackupLive, time.Now())); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for b.Loop() {
				got, err := points.List(ctx, store.ListOptions{})
				if err != nil || len(got) != n {
					b.Fatal(len(got), err)
				}
			}
		})
	}
}
