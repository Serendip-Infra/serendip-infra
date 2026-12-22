package api

import (
	"sort"
	"strings"
)

// WritePatterns are every /v1 route that isn't a GET, for the paused
// test in package api_test.
func WritePatterns() []string {
	var out []string
	for p := range routeTable() {
		if m, _, ok := strings.Cut(p, " "); ok && m != "GET" && m != "HEAD" {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// PausedReads are the write routes let through while paused.
func PausedReads() map[string]bool { return pausedReads }
