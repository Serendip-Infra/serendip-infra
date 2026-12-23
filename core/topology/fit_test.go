package topology

import (
	"reflect"
	"strings"
	"testing"
)

func TestMachinesPlatform(t *testing.T) {
	m := Machines{Nodes: 3, AllocatableMiB: 24000, PlatformMiB: 2000, PerNodeMiB: 500}
	if got := m.Platform(); got != 3000 {
		t.Errorf("Platform = %d, want 3000", got)
	}
	if got := m.FreeMiB(); got != 24000-3000-AppHeadroomMiB {
		t.Errorf("FreeMiB = %d", got)
	}
	if got := (Machines{Nodes: 1, PlatformMiB: 2000, PerNodeMiB: 500}).Platform(); got != 2000 {
		t.Errorf("one node's Platform = %d, want 2000", got)
	}
}

func TestPackageFits(t *testing.T) {
	// 8000 allocatable, 2000 platform, 1024 kept: 4976 free.
	m := Machines{Nodes: 1, AllocatableMiB: 8000, PlatformMiB: 2000}
	cs := []PackageCost{
		{Name: "observability", IdleMiB: 900, Measured: true, Recommended: true},
		{Name: "exactly", IdleMiB: 4976, Measured: true},
		{Name: "big", IdleMiB: 5000, Measured: true},
		{Name: "replicated", IdleMiB: 300, Measured: true, Refused: "replicated storage needs three machines; this cluster has 1"},
		{Name: "unmeasured"},
		{Name: "tracing", IdleMiB: 4500, Measured: true, Recommended: true},
	}
	got := PackageFits(m, cs)
	want := []struct {
		tickable, ticked bool
		short            int
		reason           string
	}{
		{true, true, 0, ""},
		{true, false, 0, ""}, // exactly the free memory: the headroom is kept
		{false, false, 24, "24 MiB more"},
		{false, false, 0, "three machines"},
		{false, false, 0, "isn't measured"},
		{true, false, 0, ""}, // fits alone, but not beside observability
	}
	for i, w := range want {
		g := got[i]
		if g.Name != cs[i].Name || g.Tickable != w.tickable || g.Ticked != w.ticked || g.ShortMiB != w.short || !strings.Contains(g.Reason, w.reason) || (w.reason == "" && g.Reason != "") {
			t.Errorf("%s: got %+v, want %+v", cs[i].Name, g, w)
		}
	}
}

func TestPackageFitsOneMachine(t *testing.T) {
	// Three machines of 4000: 12000 in all, 3000 platform, 7976 free, but
	// one machine leaves 2976 for a package after the headroom.
	m := Machines{Nodes: 3, AllocatableMiB: 12000, LargestMiB: 4000, PlatformMiB: 2000, PerNodeMiB: 500}
	got := PackageFits(m, []PackageCost{{Name: "big", IdleMiB: 3000, Measured: true}, {Name: "ok", IdleMiB: 2976, Measured: true}})
	if got[0].Tickable || got[0].ShortMiB != 24 || !strings.Contains(got[0].Reason, "largest machine") {
		t.Errorf("big = %+v", got[0])
	}
	if !got[1].Tickable {
		t.Errorf("ok = %+v", got[1])
	}
}

func TestPackageFitsUnreadMemory(t *testing.T) {
	got := PackageFits(Machines{Nodes: 1}, []PackageCost{{Name: "a", IdleMiB: 1, Measured: true}})
	if got[0].Tickable || !strings.Contains(got[0].Reason, "can't be read") {
		t.Errorf("got %+v", got[0])
	}
}

func TestCheck(t *testing.T) {
	m := Machines{Nodes: 1, AllocatableMiB: 8000, PlatformMiB: 2000}
	cs := []PackageCost{{Name: "a", IdleMiB: 900, Measured: true}, {Name: "b", IdleMiB: 4100, Measured: true}}
	for _, tc := range []struct {
		name   string
		chosen []string
		want   Fit
	}{
		{"none", nil, Fit{true, 8000, 2000, 0, 6000, 1024, true, 0}},
		{"a", []string{"a"}, Fit{true, 8000, 2000, 900, 5100, 1024, true, 0}},
		{"a and b", []string{"a", "b"}, Fit{true, 8000, 2000, 5000, 1000, 1024, false, 24}},
		{"unknown counts nothing", []string{"zzz"}, Fit{true, 8000, 2000, 0, 6000, 1024, true, 0}},
	} {
		if got := Check(m, cs, tc.chosen); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Check = %+v, want %+v", tc.name, got, tc.want)
		}
	}
	// The platform alone doesn't fit: short by the whole gap.
	small := Machines{Nodes: 1, AllocatableMiB: 2500, PlatformMiB: 2000}
	if got := Check(small, nil, nil); got.Fits || got.ShortMiB != 524 {
		t.Errorf("small: %+v", got)
	}
	if got := Check(Machines{Nodes: 1}, nil, nil); got.Fits {
		t.Errorf("unread memory fits: %+v", got)
	}
}
