package reconcile

import "testing"

// The no-runner message counts minutes in words.
func TestPluralMinutes(t *testing.T) {
	for n, want := range map[int]string{1: "1 minute", 2: "2 minutes", 30: "30 minutes"} {
		if got := pluralMinutes(n); got != want {
			t.Errorf("pluralMinutes(%d) = %q, want %q", n, got, want)
		}
	}
}
