package reconcile

import (
	"reflect"
	"testing"
)

func TestSnapshotMissing(t *testing.T) {
	before := Snapshot{Objects: []ObjectRef{
		{Kind: "Service", Namespace: "a", Name: "s", UID: "1"},
		{Kind: "Deployment", Namespace: "b", Name: "d", UID: "2"},
		{Kind: "Deployment", Namespace: "a", Name: "d", UID: "3"},
		{Kind: "Namespace", Name: "a", UID: "4"},
	}}
	after := Snapshot{Objects: []ObjectRef{
		{Kind: "Deployment", Namespace: "a", Name: "d", UID: "3-new"}, // re-created
		{Kind: "Namespace", Name: "a", UID: "4"},
		{Kind: "Service", Namespace: "a", Name: "extra", UID: "5"}, // new: not missing
	}}
	want := []ObjectRef{
		{Kind: "Deployment", Namespace: "a", Name: "d", UID: "3"},
		{Kind: "Deployment", Namespace: "b", Name: "d", UID: "2"},
		{Kind: "Service", Namespace: "a", Name: "s", UID: "1"},
	}
	if got := before.Missing(after); !reflect.DeepEqual(got, want) {
		t.Errorf("Missing = %+v\nwant %+v", got, want)
	}
	// Objects without a UID (a fixture) are told apart by name.
	noUID := Snapshot{Objects: []ObjectRef{{Kind: "Service", Name: "a"}, {Kind: "Service", Name: "b"}}}
	if got := noUID.Missing(Snapshot{Objects: noUID.Objects[:1]}); len(got) != 1 || got[0].Name != "b" {
		t.Errorf("Missing without UIDs = %+v, want b", got)
	}
	if got := before.Missing(before); got != nil {
		t.Errorf("Missing(self) = %+v", got)
	}
	if c := before.Counts(); !reflect.DeepEqual(c, map[string]int{"Service": 1, "Deployment": 2, "Namespace": 1}) {
		t.Errorf("Counts = %v", c)
	}
}
