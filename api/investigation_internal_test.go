package api

import "testing"

// Scaling down stays a prepared action; only zero, anywhere in the body,
// is destructive (RP-137).
func TestScalesToZero(t *testing.T) {
	for _, c := range []struct {
		body string
		want bool
	}{
		{`{"spec":{"overrides":{"config":{"replicas":0}}}}`, true},
		{`{"spec":{"config":{"minReplicas":0,"maxReplicas":3}}}`, true},
		{`{"spec":{"traits":[{"autoscale":{"replicas":0}}]}}`, true},
		{`{"spec":{"overrides":{"config":{"replicas":1}}}}`, false},
		{`{"spec":{"overrides":{"config":{"replicas":"0"}}}}`, false},
		{`{"spec":{"overrides":{"env":{"REPLICAS":"0"}}}}`, false},
		{`{"to":"env-1"}`, false},
		{``, false},
	} {
		if got := scalesToZero([]byte(c.body)); got != c.want {
			t.Errorf("%s: %v, want %v", c.body, got, c.want)
		}
	}
}
