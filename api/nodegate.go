package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// agentRoutePrefix is where a node's agent calls (specs/031 plan decision
// 6): its own Node's routes, and nothing else.
const agentRoutePrefix = "/v1/agent/nodes/{id}/"

// nodeAgentAction is one of the agent's actions on its own Node, under
// policy.ActionNodeAgent, which only Node Agent (and "*") holds.
func nodeAgentAction(name string) policy.Action {
	return policy.Action{Name: strings.TrimSuffix(policy.ActionNodeAgent, "*") + name}
}

// agentRouteRules are the agent channel's /v1 routes (plan decision 6),
// each decided at the Node named by {id}. nodeGate lets only that Node's
// own agent through.
func agentRouteRules() map[string]rule {
	r := func(name string) rule {
		return rule{action: nodeAgentAction(name), target: targetResource, kind: resource.KindNode}
	}
	return map[string]rule{
		"POST " + agentRoutePrefix + "heartbeat":                  r("heartbeat/action"),
		"POST " + agentRoutePrefix + "report":                     r("report/action"),
		"GET " + agentRoutePrefix + "operations":                  r("operations/read"),
		"POST " + agentRoutePrefix + "operations/{opId}/claim":    r("operations/claim/action"),
		"POST " + agentRoutePrefix + "operations/{opId}/progress": r("operations/progress/action"),
		"POST " + agentRoutePrefix + "operations/{opId}/result":   r("operations/result/action"),
	}
}

// isAgentRoute reports whether pattern is one of the agent's routes.
func isAgentRoute(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return strings.HasPrefix(path, agentRoutePrefix)
}

// nodeGate is the API's layer of a node's restriction (plan decision 3),
// around a route's authorized handler, as runGate is a run's: a node
// caller reaches only the agent routes of its own Node, and the agent
// routes take no one else. Everything else is 403. The policy refuses
// too (a node holds only Node Agent, at its own Node), so neither is the
// only guard. A refused mutation is audited, as the authorizer's are.
func (a *authorizer) nodeGate(pattern string, ru rule, next http.HandlerFunc) http.HandlerFunc {
	agent := isAgentRoute(pattern)
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := callerFrom(r.Context())
		isNode := ok && caller.Type == resource.PrincipalNode
		var detail string
		switch {
		case isNode && !agent:
			detail = fmt.Sprintf("a node's agent may call only its own Node's %s routes; %s isn't one", agentRoutePrefix, pattern)
		case isNode && r.PathValue("id") != caller.ID:
			detail = "a node's agent may call only its own Node's routes"
		case !isNode && agent:
			detail = "only a node's agent calls " + agentRoutePrefix + " routes, with its node credential"
		default:
			next(w, r)
			return
		}
		reqID := audit.RequestIDFrom(r.Context())
		if r.Method != http.MethodGet && r.Method != http.MethodHead && a.db != nil {
			kind := ru.kind
			if kind == "" {
				kind = resource.KindNode
			}
			if err := a.db(r.Context(), kind, r.PathValue("id"), "deny: "+detail); err != nil {
				log.Printf("api: audit a refused %s %s (request %s): %v", r.Method, r.URL.Path, reqID, err)
			}
		}
		WriteProblem(w, http.StatusForbidden, "forbidden", detail, reqID)
	}
}

// nodeIdentity is a resolved node credential: its Node's ID and name.
type nodeIdentity struct {
	id, name string
}

// nodeResolver resolves a node token. errNodeTokenInvalid means no live
// credential (401); any other error means it couldn't be checked (503).
type nodeResolver func(ctx context.Context, token string) (nodeIdentity, error)

var errNodeTokenInvalid = errors.New("api: invalid node token")

// nodeCredentialsIn resolves node tokens against db on every request (no
// cache: a revoked token is refused on its next request, criterion 23).
func nodeCredentialsIn(db *sql.DB) nodeResolver {
	nodes := sqlite.NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode)
	return func(ctx context.Context, token string) (nodeIdentity, error) {
		id, err := sqlite.ResolveNodeCredential(ctx, db, token)
		if errors.Is(err, sqlite.ErrNoNodeCredential) {
			return nodeIdentity{}, errNodeTokenInvalid
		}
		if err != nil {
			return nodeIdentity{}, err
		}
		n, err := nodes.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nodeIdentity{}, errNodeTokenInvalid
		}
		if err != nil {
			return nodeIdentity{}, err
		}
		return nodeIdentity{id: id, name: n.Metadata.Name}, nil
	}
}

// identity puts the node's caller and audit identity on ctx: actor
// node:<name>, subject its Node's ID.
func (n nodeIdentity) identity(ctx context.Context) context.Context {
	ctx = withCaller(ctx, policy.Principal{Type: resource.PrincipalNode, ID: n.id})
	return audit.WithSubject(audit.WithActor(ctx, "node:"+n.name), n.id)
}

// nodeAgentAssignment is the Node Agent assignment a node's credential
// comes with: the node, at its own Node (plan decision 3).
func nodeAgentAssignment(nodeID, nodeName string) resource.RoleAssignment {
	return resource.RoleAssignment{
		Metadata: resource.Metadata{Name: "node-" + nodeName + "-agent"},
		Spec: resource.RoleAssignmentSpec{
			Principal:        resource.PrincipalRef{Type: resource.PrincipalNode, ID: nodeID},
			RoleDefinitionID: policy.NodeAgentRoleID,
			Scope:            resource.Scope{Kind: resource.KindNode, ID: nodeID},
			Description:      "the node's own agent (spec 031); written with its credential",
		},
	}
}

// issueNodeAgent writes the Node Agent assignment and issues the node's
// credential inside tx, so a redeemed invitation's Node, assignment and
// credential commit together (T010). The Node must have been created in
// tx: it's called once per Node, so there's no assignment to find first.
// The token is returned once and kept nowhere (plan decision 7).
func issueNodeAgent(ctx context.Context, tx store.Tx, db *sql.DB, assignments store.TxCreator[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus], node resource.Node) (string, error) {
	if _, err := assignments.CreateIn(ctx, tx, nodeAgentAssignment(node.Metadata.ID, node.Metadata.Name)); err != nil {
		return "", fmt.Errorf("api: assign Node Agent: %w", err)
	}
	return sqlite.IssueNodeCredentialIn(ctx, tx, db, node.Metadata.ID)
}

// agentChannelPending answers an agent route until the agent channel's
// handlers are written (T010).
func agentChannelPending(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, http.StatusNotImplemented, "not implemented", "the agent channel isn't served yet", audit.RequestIDFrom(r.Context()))
}
