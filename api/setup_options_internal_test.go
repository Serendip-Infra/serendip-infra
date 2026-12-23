package api

import (
	"strings"
	"testing"
)

// Spec 033 T017: the machine page says when too few machines run the
// control plane for the profile's summary to hold.
func TestControlPlaneNote(t *testing.T) {
	small3 := SetupProfile{Name: "small-3", MinNodes: 3, MinControlPlanes: 3}
	nodes := func(cps ...bool) []SetupNode {
		out := make([]SetupNode, len(cps))
		for i, cp := range cps {
			out[i].ControlPlane = cp
		}
		return out
	}
	for _, c := range []struct {
		name  string
		p     SetupProfile
		nodes []SetupNode
		want  string // a part of the note; empty: no note
	}{
		{"one of three", small3, nodes(true, false, false), "Only 1 of these machines runs the Kubernetes control plane, so it doesn't survive a machine's loss yet: small-3 needs 3."},
		{"two of three", small3, nodes(true, true, false), "Only 2 of these machines run"},
		{"none known", small3, nodes(false, false, false), "Only 0 of these machines run"},
		{"three of three", small3, nodes(true, true, true), ""},
		{"three of five", SetupProfile{Name: "standard-5", MinNodes: 5, MinControlPlanes: 3}, nodes(true, true, true, false, false), ""},
		{"no minimum", SetupProfile{Name: "edge-1", MinNodes: 1}, nodes(false), ""},
	} {
		got := controlPlaneNote(c.p, c.nodes)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: note = %q, want %q", c.name, got, c.want)
		}
	}
}
