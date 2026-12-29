package api

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestAskedFor(t *testing.T) {
	for _, tc := range []struct{ name, pinned, runs, rollingOut, want string }{
		{"follows the latest, which runs", "", "r1", "", ""},
		{"follows the latest, which is failing", "", "r1", "r2", "r2"},
		{"just asked for", "r2", "r1", "", "r2"},
		{"asked for again after another failed", "r3", "r1", "r2", "r3"},
		{"rolled back to what runs, not reconciled yet", "r1", "r1", "r2", ""},
		{"nothing yet", "", "", "", ""},
	} {
		d := resource.Deployment{Spec: resource.DeploymentSpec{Release: tc.pinned}, Status: resource.DeploymentStatus{Release: tc.runs, RollingOut: tc.rollingOut}}
		if got := askedFor(d); got != tc.want {
			t.Errorf("%s: askedFor = %q, want %q", tc.name, got, tc.want)
		}
	}
}
