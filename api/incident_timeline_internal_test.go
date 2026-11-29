package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Spec 028 T008 review: the timeline fails closed without the route's
// read filter, and reads at most 50 resources' changes.

type fakeTimelineGraph struct{ uses []graph.ResourceRef }

func (fakeTimelineGraph) Children(context.Context, graph.ResourceRef) ([]graph.ResourceRef, error) {
	return nil, nil
}

func (fakeTimelineGraph) Dependents(context.Context, graph.ResourceRef) ([]graph.ResourceRef, error) {
	return nil, nil
}

func (f fakeTimelineGraph) Dependencies(context.Context, graph.ResourceRef) ([]graph.ResourceRef, error) {
	return f.uses, nil
}

type noComments struct {
	store.Store[resource.IncidentCommentSpec, resource.IncidentCommentStatus]
}

func (noComments) List(context.Context, store.ListOptions) ([]resource.IncidentComment, error) {
	return nil, nil
}

func TestTimeline_FailsClosedAndCaps(t *testing.T) {
	opened := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	var uses []graph.ResourceRef
	for i := range 60 {
		uses = append(uses, graph.ResourceRef{Kind: resource.KindComponent, ID: fmt.Sprintf("dep-%02d", i)})
	}
	read := map[string]int{}
	h := &incidentsHandler{
		comments: noComments{},
		tree:     fakeTimelineGraph{uses: uses},
		now:      func() time.Time { return opened.Add(time.Hour) },
		auditRows: func(_ context.Context, kind, id string, _, _ time.Time, _ int) ([]audit.Record, error) {
			read[id]++
			if kind == string(resource.KindIncident) {
				return nil, nil
			}
			doc, _ := json.Marshal(map[string]any{"metadata": map[string]any{"name": "n-" + id}, "spec": map[string]any{}})
			return []audit.Record{{Actor: "person:ana", Kind: kind, ResourceID: id, After: doc, At: opened}}, nil
		},
	}
	inc := resource.Incident{Metadata: resource.Metadata{ID: "inc"}, Status: resource.IncidentStatus{OpenedAt: opened,
		Affected: []resource.Scope{{Kind: resource.KindComponent, ID: "web"}}}}

	// No read filter on the context: every change is hidden.
	v, err := h.buildTimeline(context.Background(), inc)
	if err != nil {
		t.Fatal(err)
	}
	if v.OmittedResources != 61-maxTimelineResources {
		t.Fatalf("omittedResources = %d, want %d", v.OmittedResources, 61-maxTimelineResources)
	}
	if len(read) != maxTimelineResources+1 { // the Incident and 50 resources
		t.Fatalf("read %d resources' rows, want %d", len(read), maxTimelineResources+1)
	}
	if len(v.Entries) != maxTimelineResources || v.Related != nil {
		t.Fatalf("entries %d, related %v", len(v.Entries), v.Related)
	}
	for _, e := range v.Entries {
		if !e.Hidden || e.Resource.ID != "" || e.Name != "" || e.Actor != "" || e.Relation != "" {
			t.Fatalf("not hidden without the read filter: %+v", e)
		}
	}

	// With a filter that allows everything, the details show.
	ctx := context.WithValue(context.Background(), readFilterKey{}, readFilter(func(context.Context, resource.Kind, string) (bool, error) { return true, nil }))
	v, err = h.buildTimeline(ctx, inc)
	if err != nil {
		t.Fatal(err)
	}
	if e := v.Entries[0]; e.Hidden || e.Resource.ID != "web" || e.Name != "n-web" || e.Relation != relAffected || len(v.Related) != maxTimelineResources-1 {
		t.Fatalf("first entry %+v, related %d", e, len(v.Related))
	}
}

// TestIncidentEntries_AlertResolvedThenFiredAgain: an Alert that resolves
// and fires again keeps its resolve on the timeline, though firing again
// cleared its copy's resolvedAt (spec 028 T012 finding F1).
func TestIncidentEntries_AlertResolvedThenFiredAgain(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 11, 18, 39, 0, time.UTC)
	resolved := t0.Add(8 * time.Minute)
	doc := func(state resource.IncidentState, res *time.Time) json.RawMessage {
		a := resource.IncidentAlert{AlertID: "a1", RuleID: "r1", State: resource.AlertFiring, StartedAt: t0, JoinedAt: t0}
		if res != nil {
			a.State, a.ResolvedAt = resource.AlertResolved, res
		}
		b, _ := json.Marshal(incidentDoc{Spec: resource.IncidentSpec{Status: state}, Status: resource.IncidentStatus{Alerts: []resource.IncidentAlert{a}}})
		return b
	}
	rows := []audit.Record{
		{At: t0, Actor: "system:alerts", After: doc(resource.IncidentNew, nil)},
		{At: resolved, Actor: "system:alerts", Before: doc(resource.IncidentNew, nil), After: doc(resource.IncidentNew, &resolved)},
		{At: resolved.Add(2 * time.Minute), Actor: "system:alerts", Before: doc(resource.IncidentNew, &resolved), After: doc(resource.IncidentNew, nil)},
	}
	var got []string
	for _, e := range incidentEntries(rows) {
		got = append(got, fmt.Sprintf("%s %s %s", e.At.Format("15:04"), e.Type, e.AlertID))
	}
	want := []string{"11:18 opened ", "11:26 alertResolved a1", "11:28 alertFiredAgain a1"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("entries %q, want %q", got, want)
	}
}
