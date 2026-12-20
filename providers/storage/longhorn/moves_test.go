package longhorn

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// machine is a cluster node the package has a record of.
func (f *fakeCluster) machine(name string, allow, evicting bool) {
	f.node(name, `{}`, "True", "8000000")
	f.put(apiPath+"/nodes/"+name, fmt.Sprintf(`{"allowScheduling":%t,"evictionRequested":%t}`, allow, evicting),
		`{"conditions":[{"type":"Ready","status":"True"},{"type":"Schedulable","status":"True"}]}`, nil)
}

func (f *fakeCluster) volume(name string) {
	f.put(apiPath+"/volumes/"+name, `{}`, `{"kubernetesStatus":{"pvName":"`+name+`","namespace":"shop","pvcName":"c-`+name+`"}}`, nil)
}

const whole, failed, building = `"healthyAt":"t"`, `"lastHealthyAt":"t","failedAt":"t"`, `"healthyAt":""`

func (f *fakeCluster) copy(volume, machine, state string) {
	f.put(apiPath+"/replicas/"+volume+"-"+machine, `{"volumeName":"`+volume+`","nodeID":"`+machine+`",`+state+`}`, `{}`, map[string]string{volumeLabel: volume})
}

func three(f *fakeCluster) {
	for _, n := range []string{"n1", "n2", "n3"} {
		f.machine(n, true, false)
	}
}

func TestMoveCopies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*fakeCluster)
		want   string // volume, then L for last, N for no place
		moving bool
		last   string
	}{
		{name: "whole on two, a third free", setup: func(f *fakeCluster) { f.copy("v", "n1", whole); f.copy("v", "n2", whole) }, want: "v"},
		{name: "being made on the third", setup: func(f *fakeCluster) {
			f.copy("v", "n1", whole)
			f.copy("v", "n2", whole)
			f.copy("v", "n3", building)
		}, want: "v", moving: true},
		{name: "moved", setup: func(f *fakeCluster) { f.copy("v", "n2", whole); f.copy("v", "n3", whole) }},
		{name: "the other copy failed", setup: func(f *fakeCluster) { f.copy("v", "n1", whole); f.copy("v", "n2", failed) }, want: "v L", last: "v"},
		{name: "only a failed copy is left", setup: func(f *fakeCluster) { f.copy("v", "n1", failed) }, want: "v L", last: "v"},
		{name: "a failed copy, whole elsewhere", setup: func(f *fakeCluster) {
			f.copy("v", "n1", failed)
			f.copy("v", "n2", whole)
		}},
		{name: "the other machine is down", setup: func(f *fakeCluster) {
			f.copy("v", "n1", whole)
			f.copy("v", "n2", whole)
			f.node("n2", `{}`, "False", "1")
			f.node("n3", `{"unschedulable":true}`, "True", "1")
		}, want: "v LN", last: "v"},
		{name: "the other machine is giving its copies up too", setup: func(f *fakeCluster) {
			f.copy("v", "n1", whole)
			f.copy("v", "n2", whole)
			f.machine("n2", false, true)
		}, want: "v L", last: "v"},
		{name: "two machines left", setup: func(f *fakeCluster) {
			f.copy("v", "n1", whole)
			f.copy("v", "n2", whole)
			delete(f.objects, apiPath+"/nodes/n3")
			delete(f.objects, "/api/v1/nodes/n3")
		}, want: "v N"},
		{name: "never used", setup: func(f *fakeCluster) { f.copy("v", "n1", building); f.copy("v", "n2", building) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			three(f)
			f.volume("v")
			tc.setup(f)
			p := NewClaims(c)
			last, err := p.LastCopies(t.Context(), "n1")
			if err != nil || len(f.calls) != 0 {
				t.Fatalf("LastCopies: %v, writes %v", err, f.calls)
			}
			var names []string
			for _, v := range last {
				if !v.Replicated || v.Claim != "c-v" || v.ClaimNamespace != "shop" {
					t.Errorf("last %+v", v)
				}
				names = append(names, v.Volume)
			}
			if strings.Join(names, " ") != tc.last {
				t.Errorf("last copies %v, want %q", names, tc.last)
			}
			got, err := p.MoveCopies(t.Context(), "n1")
			if err != nil {
				t.Fatal(err)
			}
			text := ""
			for _, v := range got.Left {
				text += v.Volume + " "
				if v.Last {
					text += "L"
				}
				if v.NoPlace {
					text += "N"
				}
			}
			if strings.TrimSpace(text) != tc.want || got.Moving != tc.moving {
				t.Errorf("left %q moving %t, want %q %t", text, got.Moving, tc.want, tc.moving)
			}
		})
	}
}

// The eviction is asked for once, with scheduling off in the same change,
// and undone only where Serendip asked.
func TestMoveCopies_AsksOnceAndUndoes(t *testing.T) {
	f, c := newFake(t)
	three(f)
	p := NewClaims(c)
	if _, err := p.MoveCopies(t.Context(), "n1"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || !strings.Contains(f.calls[0], `"allowScheduling":false,"evictionRequested":true`) || !strings.Contains(f.calls[0], movedAnnotation) {
		t.Fatalf("calls %v", f.calls)
	}
	f.machine("n1", false, true)
	f.calls = nil
	if _, err := p.MoveCopies(t.Context(), "n1"); err != nil || len(f.calls) != 0 {
		t.Errorf("asked again: %v %v", err, f.calls)
	}
	if err := p.KeepCopies(t.Context(), "n1"); err != nil || len(f.calls) != 0 {
		t.Errorf("a person's setting was undone: %v %v", err, f.calls)
	}
	mark(f, "n1")
	if err := p.KeepCopies(t.Context(), "n1"); err != nil || len(f.calls) != 1 || !strings.Contains(f.calls[0], `"allowScheduling":true,"evictionRequested":false`) {
		t.Errorf("undo: %v %v", err, f.calls)
	}
}

func mark(f *fakeCluster, name string) {
	o := f.objects[apiPath+"/nodes/"+name]
	o.Metadata.Annotations = map[string]string{movedAnnotation: wasOn}
	f.objects[apiPath+"/nodes/"+name] = o
}

// Without the package, a drain and a removal find nothing.
func TestMoves_NotInstalled(t *testing.T) {
	f, c := newFake(t)
	f.node("n1", `{}`, "True", "1")
	p := NewClaims(c)
	if got, err := p.MoveCopies(t.Context(), "n1"); err != nil || len(got.Left) != 0 {
		t.Errorf("MoveCopies: %+v %v", got, err)
	}
	if left, done, err := p.ForgetMachine(t.Context(), "n1", nil); err != nil || !done || left != "" {
		t.Errorf("ForgetMachine: %q %t %v", left, done, err)
	}
	if err := p.KeepCopies(t.Context(), "n1"); err != nil || len(f.calls) != 0 {
		t.Errorf("KeepCopies: %v, writes %v", err, f.calls)
	}
}

// Its copies' records go before its own, and never while the cluster still
// has the machine.
func TestForgetMachine(t *testing.T) {
	f, c := newFake(t)
	three(f)
	f.volume("v")
	f.copy("v", "n1", failed)
	f.copy("v", "n2", whole)
	p := NewClaims(c)
	if _, done, err := p.ForgetMachine(t.Context(), "n1", nil); done || err != nil || len(f.calls) != 0 {
		t.Fatalf("a machine still in the cluster: %t %v %v", done, err, f.calls)
	}
	delete(f.objects, "/api/v1/nodes/n1")
	if _, done, err := p.ForgetMachine(t.Context(), "n1", nil); done || err != nil {
		t.Fatalf("first pass: %t %v", done, err)
	}
	if len(f.calls) != 2 || !strings.Contains(f.calls[0], `{"spec":{"allowScheduling":false}}`) || f.calls[1] != "DELETE "+apiPath+"/replicas/v-n1" {
		t.Fatalf("calls %v", f.calls)
	}
	left, done, err := p.ForgetMachine(t.Context(), "n1", nil)
	if !done || err != nil || !strings.Contains(left, "/var/lib/longhorn") {
		t.Fatalf("second pass: %q %t %v", left, done, err)
	}
	if _, ok := f.objects[apiPath+"/nodes/n1"]; ok {
		t.Error("the record is still there")
	}
}

// A last copy found only at the end keeps its records, until acknowledged.
func TestForgetMachine_LastCopy(t *testing.T) {
	f, c := newFake(t)
	three(f)
	f.volume("v")
	f.copy("v", "n1", whole)
	f.copy("v", "n2", failed)
	delete(f.objects, "/api/v1/nodes/n1")
	p := NewClaims(c)
	left, done, err := p.ForgetMachine(t.Context(), "n1", nil)
	if err != nil || !done || len(f.calls) != 0 || !strings.Contains(left, "only usable copy of v") {
		t.Fatalf("%q %t %v, writes %v", left, done, err, f.calls)
	}
	if _, _, err := p.ForgetMachine(t.Context(), "n1", []string{"v"}); err != nil || len(f.calls) != 2 {
		t.Errorf("acknowledged: %v, writes %v", err, f.calls)
	}
}

// What the package's regular check finishes, and what it leaves alone.
func TestSettle(t *testing.T) {
	f, c := newFake(t)
	f.volume("v")
	f.machine("back", false, true) // uncordoned again
	mark(f, "back")
	f.machine("hand", false, true) // a person's
	f.machine("cordoned", false, true)
	mark(f, "cordoned")
	f.node("cordoned", `{"unschedulable":true}`, "True", "1")
	f.machine("gone", false, true)
	mark(f, "gone")
	f.machine("goneOff", false, false) // a person turned it off
	f.machine("rejoining", true, false)
	f.machine("goneLast", false, true)
	mark(f, "goneLast")
	f.copy("v", "goneLast", whole)
	f.machine("goneJustNow", false, true)
	mark(f, "goneJustNow")
	for n, at := range map[string]string{"gone": "08:00", "goneOff": "08:00", "goneLast": "08:00", "goneJustNow": "09:30"} {
		o := f.objects[apiPath+"/nodes/"+n]
		o.Status = json.RawMessage(`{"conditions":[{"type":"Ready","status":"False","lastTransitionTime":"2026-12-20T` + at + `:00Z"}]}`)
		f.objects[apiPath+"/nodes/"+n] = o
	}
	for _, n := range []string{"gone", "goneOff", "rejoining", "goneLast", "goneJustNow"} {
		delete(f.objects, "/api/v1/nodes/"+n)
	}
	i := f.installer(c)
	i.now = func() time.Time { return time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC) }
	if err := i.settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || !strings.HasPrefix(f.calls[0], "PATCH "+apiPath+"/nodes/back ") || f.calls[1] != "DELETE "+apiPath+"/nodes/gone" {
		t.Errorf("calls %v", slices.Clone(f.calls))
	}
}

// Only the one-of-a-kind helpers on that machine, never a pod with data.
func TestMoveHelpers(t *testing.T) {
	f, c := newFake(t)
	pod := func(name, node, app string) {
		f.put(podsPath+"/"+name, `{"nodeName":"`+node+`"}`, `{}`, map[string]string{"app": app})
	}
	pod("att", "n1", "csi-attacher")
	pod("prov", "n2", "csi-provisioner")
	pod("instance-manager-1", "n1", "instance-manager")
	if err := NewClaims(c).MoveHelpers(t.Context(), "n1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.calls, []string{"DELETE " + podsPath + "/att"}) {
		t.Errorf("calls %v", f.calls)
	}
}

func TestOwns(t *testing.T) {
	p := &Claims{}
	if !p.Owns(reconcile.PodRef{Namespace: Namespace}) || p.Owns(reconcile.PodRef{Namespace: "shop"}) {
		t.Error("Owns goes by the package's namespace")
	}
}
