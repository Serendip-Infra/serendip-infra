package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/policy"
)

// actionView is one action a role can grant. Data marks a data action: it
// goes in a role's dataActions.
type actionView struct {
	Name string `json:"name"`
	Data bool   `json:"data,omitempty"`
}

// handlerActions are the actions no route names, because a handler checks
// them itself. TestActionsListed fails when one is missing.
var handlerActions = []string{
	policy.ActionAllowPrivateDestination,
	policy.ActionEnvironmentAllowTerminals,
	policy.ActionNodeJoin, policy.ActionNodeDrain, policy.ActionNodeRemove, policy.ActionTopologyPlanApply,
	policy.ActionVolumesRestore,
	policy.ActionSetupRead,
	policy.ActionPeopleRead, policy.ActionPeopleWrite, policy.ActionPeopleDelete, policy.ActionPeoplePasswordLink,
	policy.ActionPeopleBlock, policy.ActionPeopleUnblock, policy.ActionPeopleSignOut,
	policy.ActionGroupsRead, policy.ActionGroupsWrite, policy.ActionGroupsDelete, policy.ActionGroupMembersWrite, policy.ActionGroupMembersDelete,
}

// knownActions is every action a custom role can sensibly grant, sorted:
// the routes' own and the handlers'. What a machine's agent does
// (policy.ActionNodeAgent) is left out: only Node Agent grants it.
func knownActions() []actionView {
	seen := map[actionView]bool{}
	for _, r := range routeTable() {
		if r.action.Name != "" {
			seen[actionView{r.action.Name, r.action.Data}] = true
		}
	}
	for _, a := range handlerActions {
		seen[actionView{Name: a}] = true
	}
	agent := strings.TrimSuffix(policy.ActionNodeAgent, "*")
	out := make([]actionView, 0, len(seen))
	for a := range seen {
		if !strings.Contains(a.Name, "*") && !strings.HasPrefix(a.Name, agent) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b actionView) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// listActions answers the actions a role can grant (Azure: Provider
// Operations Metadata, az provider operation list). Like the built-in
// roles, they're no secret.
func (h *AuthorizationHandler) listActions(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, knownActions())
}
