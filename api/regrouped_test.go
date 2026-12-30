package api

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// A run's token keeps its claimant, never the groups they had when claiming.
func TestRunSessionCallerIsRegrouped(t *testing.T) {
	groups, err := []identity.DirectoryEntry{{ID: "g-1"}}, error(nil)
	members := identity.NewMemberships(func(context.Context, string) ([]identity.DirectoryEntry, error) { return groups, err })
	run := &policy.Run{Investigation: "i1"}
	s := &runSession{caller: policy.Principal{Type: resource.PrincipalPerson, ID: "ann", Groups: []string{"eng"}, Run: run}}
	caller := func() policy.Principal {
		p, _ := callerFrom(s.identity(t.Context(), members))
		if p.Run != run || p.ID != "ann" {
			t.Fatalf("caller = %+v; the run restriction must stay", p)
		}
		return p
	}
	if p := caller(); !reflect.DeepEqual(p.Groups, []string{"eng"}) {
		t.Errorf("before groups go by ID: %v", p.Groups)
	}
	members.ByID()
	if p := caller(); !reflect.DeepEqual(p.Groups, []string{"g-1"}) {
		t.Errorf("by ID: %v", p.Groups)
	}
	groups = nil
	members.Forget("ann")
	if p := caller(); len(p.Groups) != 0 || p.GroupsUnknown {
		t.Errorf("taken out: %+v", p)
	}
	asked := Requester{p: s.caller}
	if p, _ := callerFrom(asked.context(t.Context(), members)); len(p.Groups) != 0 {
		t.Errorf("a queued job claims with the groups of when it was asked: %v", p.Groups)
	}
	err = errors.New("down")
	members.Forget("ann")
	if p := caller(); len(p.Groups) != 0 || !p.GroupsUnknown {
		t.Errorf("unknown: %+v", p)
	}
}
