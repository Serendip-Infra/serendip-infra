package cost_test

import (
	"math"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// Split (spec 030 T011, the use split over node rows and shared holders):
// exact in 128-bit arithmetic, so large byte-seconds over many rows still
// add up, with no part negative.
func TestSplit_ExactAtLargeValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		total   int64
		weights []int64
	}{
		{"byte-seconds past 2^53", 1<<62 + 12345, []int64{3, 7, 11, 13, 17, 19, 23}},
		{"weights past 2^53", math.MaxInt64 / 3, []int64{1 << 60, 1<<60 + 1, 1}},
		{"many rows", 1_000_000_007, make([]int64, 101)},
		{"one row", 42, []int64{9}},
		{"a negative weight counts as 0", 100, []int64{-5, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parts := cost.Split(tc.total, tc.weights)
			var sum int64
			for i, p := range parts {
				if p < 0 {
					t.Fatalf("part %d = %d, negative", i, p)
				}
				sum += p
			}
			if sum != tc.total {
				t.Errorf("parts add up to %d, want %d", sum, tc.total)
			}
		})
	}
	// 2.5 and 7.5: equal remainders, so the unit left goes to the first.
	if got := cost.Split(10, []int64{1, 3}); got[0] != 3 || got[1] != 7 {
		t.Errorf("Split(10, 1:3) = %v, want [3 7]", got)
	}
}
