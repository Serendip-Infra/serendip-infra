package api

import (
	"context"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// mayRead fails closed: without the route's read filter, nothing is
// readable (criterion 29).
func TestMayRead_FailsClosedWithoutFilter(t *testing.T) {
	if ok, err := mayRead(context.Background(), resource.KindIncident, "inc-1"); ok || err != nil {
		t.Errorf("mayRead without a filter = %v, %v; want false", ok, err)
	}
	allow := readFilter(func(context.Context, resource.Kind, string) (bool, error) { return true, nil })
	ctx := context.WithValue(context.Background(), readFilterKey{}, allow)
	if ok, _ := mayRead(ctx, resource.KindIncident, ""); ok {
		t.Error("mayRead allowed an empty ID")
	}
	if ok, _ := mayRead(ctx, resource.KindIncident, "inc-1"); !ok {
		t.Error("mayRead refused what the filter allows")
	}
}
