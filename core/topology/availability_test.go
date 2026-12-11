package topology

import (
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func cp(id string, primary, healthy bool) NodeView {
	return NodeView{ID: id, Role: resource.NodeRoleControlPlane, Primary: primary, Healthy: healthy}
}

func worker(id string, healthy bool) NodeView {
	return NodeView{ID: id, Role: resource.NodeRoleWorker, Healthy: healthy}
}

func layer(t *testing.T, r AvailabilityReport, code string) LayerAvailability {
	t.Helper()
	i := slices.IndexFunc(r.Layers, func(l LayerAvailability) bool { return l.Layer == code })
	if i < 0 {
		t.Fatalf("no layer %s in %+v", code, r.Layers)
	}
	return r.Layers[i]
}

func TestAvailabilityStages(t *testing.T) {
	onPrimary := []ServiceView{{Package: "secrets", Nodes: []string{"a"}}, {Package: "identity", Nodes: []string{"a"}}}
	type want struct {
		summary string
		tol     int
		level   resource.AvailabilityLevel
	}
	single := resource.AvailabilitySingleInstance
	cases := []struct {
		name  string
		in    AvailabilityInput
		layer map[string]want
	}{
		{
			name: "one node",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true)}, Services: onPrimary, StorageCopies: 1},
			layer: map[string]want{
				LayerClusterControlPlane:  {"single member on a, tolerates 0 failures", 0, single},
				LayerSerendipControlPlane: {"single instance on a", 0, single},
				LayerPlatformServices:     {"2 of 2 workloads single instance", 0, single},
				LayerWorkloads:            {"can run on 1 node", 0, single},
				LayerStorage:              {"local, tied to one node", 0, single},
			},
		},
		{
			name: "two control-plane members",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), cp("b", false, true)}, Services: onPrimary, LocalVolumeComponents: 1},
			layer: map[string]want{
				LayerClusterControlPlane:  {"2 members, tolerates 0 failures", 0, single},
				LayerSerendipControlPlane: {"single instance on a", 0, single},
				LayerWorkloads:            {"can run on 2 nodes; 1 Component tied to one node by its volumes", 0, single},
			},
		},
		{
			name: "one member and a worker",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), worker("w", true)}, Services: onPrimary},
			layer: map[string]want{
				LayerClusterControlPlane: {"single member on a, tolerates 0 failures", 0, single},
				LayerWorkloads:           {"can run on 2 nodes", 1, resource.AvailabilityHA},
			},
		},
		{
			name: "single-replica Components",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), worker("w", true)}, SingleReplicaComponents: 3},
			layer: map[string]want{
				LayerWorkloads: {"can run on 2 nodes; 3 Components run one replica", 0, single},
			},
		},
		{
			name: "three members",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), cp("b", false, true), cp("c", false, true)}, Services: onPrimary, LocalVolumeComponents: 2},
			layer: map[string]want{
				LayerClusterControlPlane:  {"3 members, tolerates 1 failure", 1, resource.AvailabilityHA},
				LayerSerendipControlPlane: {"single instance on a", 0, single},
				LayerPlatformServices:     {"2 of 2 workloads single instance", 0, single},
				LayerWorkloads:            {"can run on 3 nodes; 2 Components tied to one node by their volumes", 0, single},
				LayerStorage:              {"local, tied to one node", 0, single},
			},
		},
		{
			name: "three members, one down",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), cp("b", false, true), cp("c", false, false)}, Services: onPrimary},
			layer: map[string]want{
				LayerClusterControlPlane:  {"3 members, 1 down, tolerates 0 more failures", 0, single},
				LayerSerendipControlPlane: {"single instance on a", 0, single},
				LayerWorkloads:            {"can run on 2 nodes", 1, resource.AvailabilityHA},
			},
		},
		{
			name: "three members, two down",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, false), cp("b", false, true), cp("c", false, false)}},
			layer: map[string]want{
				LayerClusterControlPlane:  {"3 members, 2 down: under a majority, the cluster's API is down", 0, single},
				LayerSerendipControlPlane: {"single instance on a (down)", 0, single},
				LayerPlatformServices:     {"no platform services reported", 0, single},
				LayerWorkloads:            {"can run on 1 node", 0, single},
			},
		},
		{
			name: "cordoned worker",
			in:   AvailabilityInput{Nodes: []NodeView{cp("a", true, true), {ID: "w", Role: resource.NodeRoleWorker, Healthy: true, Cordoned: true}}},
			layer: map[string]want{
				LayerWorkloads: {"can run on 1 node", 0, single},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Availability(c.in)
			if len(r.Layers) != 5 {
				t.Fatalf("layers = %d, want 5", len(r.Layers))
			}
			for code, w := range c.layer {
				l := layer(t, r, code)
				if l.Summary != w.summary || l.FaultTolerance != w.tol || l.Level != w.level {
					t.Errorf("%s = %q tol %d %s, want %q tol %d %s", code, l.Summary, l.FaultTolerance, l.Level, w.summary, w.tol, w.level)
				}
			}
			if r.Environment != single || r.Reason == "" {
				t.Errorf("environment = %s (%q), want single-instance with a reason", r.Environment, r.Reason)
			}
		})
	}
}

func TestAvailabilityServiceDetails(t *testing.T) {
	up := []NodeView{cp("a", true, true), worker("b", true)}
	r := Availability(AvailabilityInput{Nodes: up, Services: []ServiceView{
		{Package: "secrets", Nodes: []string{"a"}},
		{Package: "identity", Nodes: []string{"b", "a"}},
		{Package: "observability"},
	}})
	l := layer(t, r, LayerPlatformServices)
	want := []string{"identity: 2 instances on a, b", "observability: not running", "secrets: single instance on a"}
	if !slices.Equal(l.Details, want) {
		t.Errorf("details = %q, want %q", l.Details, want)
	}
	if l.Summary != "1 of 3 workloads not running; 1 of 3 workloads single instance" || l.Level != resource.AvailabilitySingleInstance {
		t.Errorf("summary = %q %s", l.Summary, l.Level)
	}
	// Two replicas on one machine is still one machine.
	r = Availability(AvailabilityInput{Nodes: up, Services: []ServiceView{{Package: "identity", Nodes: []string{"a", "a"}}}})
	if l := layer(t, r, LayerPlatformServices); l.Level != resource.AvailabilitySingleInstance || l.Details[0] != "identity: 2 instances, all on a" {
		t.Errorf("same-machine replicas: %+v", l)
	}
	// On two healthy machines a package tolerates one failure.
	r = Availability(AvailabilityInput{Nodes: up, Services: []ServiceView{{Package: "identity", Nodes: []string{"a", "b"}}}})
	if l := layer(t, r, LayerPlatformServices); l.Level != resource.AvailabilityHA || l.FaultTolerance != 1 {
		t.Errorf("two healthy machines: %+v", l)
	}
	// A replica on a machine that's down, or one Serendip doesn't know,
	// counts for nothing.
	for name, ns := range map[string][]NodeView{
		"b down":    {cp("a", true, true), worker("b", false)},
		"b unknown": {cp("a", true, true)},
	} {
		r = Availability(AvailabilityInput{Nodes: ns, Services: []ServiceView{{Package: "identity", Nodes: []string{"a", "b"}}}})
		l := layer(t, r, LayerPlatformServices)
		if l.Level != resource.AvailabilitySingleInstance || l.FaultTolerance != 0 || l.Details[0] != "identity: 2 instances on a, b (1 of those machines down)" {
			t.Errorf("%s: %+v", name, l)
		}
	}
}

// TestAvailabilityNeverHA: no input gives an Environment ha while any
// layer is single, and v1's Serendip control plane always is
// (criterion 16).
func TestAvailabilityNeverHA(t *testing.T) {
	nodeSets := [][]NodeView{
		nil,
		{cp("a", true, true)},
		{cp("a", true, true), cp("b", false, true)},
		{cp("a", true, true), cp("b", false, true), cp("c", false, true)},
		{cp("a", true, true), cp("b", false, true), cp("c", false, false)},
		{cp("a", true, true), cp("b", false, true), cp("c", false, true), cp("d", false, true), cp("e", false, true), worker("w", true)},
	}
	svcSets := [][]ServiceView{nil, {{Package: "s", Nodes: []string{"a"}}}, {{Package: "s", Nodes: []string{"a", "b", "c"}}}}
	for _, ns := range nodeSets {
		for _, ss := range svcSets {
			for _, tied := range []int{0, 1} {
				for _, one := range []int{0, 2} {
					for _, copies := range []int{0, 1, 3} {
						r := Availability(AvailabilityInput{Nodes: ns, Services: ss, LocalVolumeComponents: tied, SingleReplicaComponents: one, StorageCopies: copies})
						if r.Environment == resource.AvailabilityHA {
							t.Fatalf("environment ha for %d nodes, services %v, tied %d, copies %d", len(ns), ss, tied, copies)
						}
						if l := layer(t, r, LayerSerendipControlPlane); l.Level != resource.AvailabilitySingleInstance {
							t.Fatalf("serendip control plane %s", l.Level)
						}
						for _, l := range r.Layers {
							if (l.Level == resource.AvailabilityHA) != (l.FaultTolerance > 0) {
								t.Fatalf("%s: level %s with tolerance %d", l.Layer, l.Level, l.FaultTolerance)
							}
						}
					}
				}
			}
		}
	}
}

func TestEnvironmentAvailability(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes []NodeView
		want  string
	}{
		{"no node", nil, "Serendip's control plane runs as a single instance; "},
		{"one", []NodeView{{ID: "a", Role: resource.NodeRoleControlPlane, Primary: true, Healthy: true}}, "single instance on a; "},
		// Three healthy members change nothing, and the primary's health
		// isn't in the message.
		{"three", []NodeView{
			{ID: "a", Role: resource.NodeRoleControlPlane, Primary: true},
			{ID: "b", Role: resource.NodeRoleControlPlane, Healthy: true},
			{ID: "c", Role: resource.NodeRoleControlPlane, Healthy: true},
		}, "single instance on a; "},
	} {
		level, reason, msg := EnvironmentAvailability(tc.nodes)
		if level != resource.AvailabilitySingleInstance || reason != EnvironmentReasonSingleInstance || !strings.Contains(msg, tc.want) {
			t.Errorf("%s: EnvironmentAvailability = %s, %s, %q", tc.name, level, reason, msg)
		}
	}
}

// One ServiceView per workload: a package whose two single-replica
// workloads are on two machines survives nothing (RP-183).
func TestPlatformServices_PerWorkload(t *testing.T) {
	up := []NodeView{cp("a", true, true), cp("b", false, true), cp("c", false, true)}
	r := Availability(AvailabilityInput{Nodes: up, Services: []ServiceView{
		{Package: "identity", Workload: "identity/web", Nodes: []string{"b"}},
		{Package: "identity", Workload: "identity/db", Nodes: []string{"a"}},
	}})
	l := r.Layers[2]
	want := []string{"identity (identity/db): single instance on a", "identity (identity/web): single instance on b"}
	if l.Level != resource.AvailabilitySingleInstance || l.Summary != "2 of 2 workloads single instance" || !slices.Equal(l.Details, want) {
		t.Errorf("platform services = %+v", l)
	}
}

// Counts that couldn't be read never make the workloads layer ha.
func TestWorkloads_UnknownNeverHA(t *testing.T) {
	up := []NodeView{cp("a", true, true), cp("b", false, true), cp("c", false, true)}
	l := Availability(AvailabilityInput{Nodes: up, ComponentsUnknown: true}).Layers[3]
	if l.Level != resource.AvailabilitySingleInstance || l.FaultTolerance != 0 || !strings.Contains(l.Summary, "unknown") {
		t.Errorf("workloads = %+v", l)
	}
	if l := Availability(AvailabilityInput{Nodes: up}).Layers[3]; l.Level != resource.AvailabilityHA || l.FaultTolerance != 2 {
		t.Errorf("workloads, counts read = %+v", l)
	}
}
