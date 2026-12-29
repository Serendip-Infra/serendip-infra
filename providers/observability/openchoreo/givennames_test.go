package openchoreo

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Spec 035 item 51: logs, traces and use are found under the names given to
// resources, and under the derived one for what has none.
func TestGivenNames(t *testing.T) {
	ctx := context.Background()
	f := &fakeObserver{promAnswer: func(string, url.Values) string {
		return usageVector(map[[2]string]string{{"web-2222", "test-3333"}: "60", {componentObjectName("old"), "test-3333"}: "120"})
	}}
	target, old := f.target("c", "e"), f.target("old", "e")
	f.objects["components/web-2222"], f.objects["environments/test-3333"] = [2]string{"uid-web", "app-x"}, [2]string{"uid-test", ""}
	names := map[string]string{"c": "web-2222", "e": "test-3333"}
	p := newTestProvider(t, f).UseNames(func(id string) string { return names[id] })
	for want, tgt := range map[string]reconcile.LogTarget{"uid-web": target, "uid-old": old} {
		if s, err := p.scopes.component(ctx, tgt); err != nil || s.ComponentUID != want || s.EnvironmentUID != "uid-test" {
			t.Errorf("scope = %+v, %v; want %s in uid-test", s, err, want)
		}
	}
	from := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a, b := reconcile.WorkloadKey{ComponentID: "c", EnvironmentID: "e"}, reconcile.WorkloadKey{ComponentID: "old", EnvironmentID: "e"}
	got, err := p.UsageByWorkload(ctx, []reconcile.WorkloadKey{a, b}, from, from.Add(time.Hour))
	if err != nil || got[a].CPUMilli != 60000 || got[b].CPUMilli != 120000 {
		t.Errorf("use = %+v, %v", got, err)
	}
}
