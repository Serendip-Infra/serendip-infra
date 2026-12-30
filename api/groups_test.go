package api_test

import (
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 040 T006: a person's groups are the directory's, by ID, on every
// request; the names in their token bring nothing.
func TestGroupsByID(t *testing.T) {
	dir := &fakeDirectory{
		member: map[string][]identity.DirectoryEntry{"sub-member": {{ID: "g-1", Name: "platform"}}},
		group:  map[string]identity.Group{"g-1": {ID: "g-1", Name: "platform"}, "g-2": {ID: "g-2", Name: "ops"}},
	}
	members := identity.NewMemberships(dir.GroupsOf)
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		grant(t, w.db, resource.PrincipalGroup, "platform", policy.OwnerRoleID, resource.RootScope) // by name: from before
	}, api.WithDirectory(dir), api.WithMemberships(members))
	web := "/v1/components/" + w.id["web"]

	w.assign("tok-owner", resource.PrincipalGroup, "g-1", policy.ReaderRoleID, "app", http.StatusServiceUnavailable)
	members.ByID()
	w.expect("tok-member", http.MethodGet, web, nil, http.StatusForbidden)
	// A role is given to a group's ID; its name, or an unknown one, is refused.
	w.assign("tok-owner", resource.PrincipalGroup, "platform", policy.ReaderRoleID, "app", http.StatusBadRequest)
	w.assign("tok-owner", resource.PrincipalGroup, "g-1", policy.ReaderRoleID, "app", http.StatusCreated)
	w.expect("tok-member", http.MethodGet, web, nil, http.StatusOK)

	// Taken out through Serendip: the next request is refused.
	dir.member["sub-member"] = nil
	members.Forget("sub-member")
	w.expect("tok-member", http.MethodGet, web, nil, http.StatusForbidden)

	// The directory can't say, and nothing was read before: no group counts.
	dir.err = leaky
	members.Forget("sub-member")
	w.expect("tok-member", http.MethodGet, web, nil, http.StatusForbidden)
	// A group that can't be checked can still be given a role.
	w.assign("tok-owner", resource.PrincipalGroup, "g-2", policy.ReaderRoleID, "app", http.StatusCreated)
}
