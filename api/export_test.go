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

// AllPatterns are every route in the route table.
func AllPatterns() []string {
	var out []string
	for p := range routeTable() {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// BeforeSetup says whether a route answers before setup (spec 033).
func BeforeSetup(pattern string) bool { return beforeSetup(pattern) }

// WithHTTPSLate is WithHTTPS with its parts made when the server is built,
// after a test's world has its database.
func WithHTTPSLate(f func() HTTPSOptions) ServerOption {
	return func(so *serverOptions) { so.https = f() }
}
