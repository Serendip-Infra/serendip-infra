package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The node routes (spec 031 plan decision 16): Nodes, join invitations and
// topology plans. A Node's spec and its spec-031 status are the server's:
// joins, drains and removes go through POST /v1/approvals, cordon and
// uncordon through their own routes, and every other field through the
// agent channel and the reconcilers. Plans are written only by the
// planner, so they have reads alone. Every write is decided at "/",
// where only an Owner holds the node actions (plan decision 4).

// NodeCluster is what the node routes read from the cluster, through the
// Compute provider (plan decision 15). Each func is optional: one that's
// nil is named in the answer as unknown, never guessed.
type NodeCluster struct {
	// LocalVolumes answers the bound volumes whose data lives only on a
	// Node's disk. Nil refuses every remove (reconcile.CheckRemove).
	LocalVolumes reconcile.LocalVolumesFunc
	// Pods names the pods a drain of the Node would evict, as
	// namespace/name (DaemonSet pods left out).
	Pods func(ctx context.Context, nodeID string) ([]string, error)
	// PlatformWorkloads are the platform packages' workloads and the
	// machines (cluster names) their ready replicas are on.
	PlatformWorkloads func(ctx context.Context) ([]reconcile.WorkloadPlacement, error)
	// Workloads counts Components tied to one machine by a local volume,
	// and those running one replica.
	Workloads func(ctx context.Context) (localVolume, singleReplica int, err error)
}

// WithNodeCluster gives the node routes the cluster's view (spec 031).
// Without it a remove request is refused (what it would lose is unknown),
// and previews and availability name what they couldn't read.
func WithNodeCluster(c NodeCluster) ServerOption {
	return func(o *serverOptions) { o.nodeCluster = c }
}

// nodeRoutes are the node routes beyond the generic reads and writes,
// decided at the Node or invitation they name, or at "/".
func nodeRoutes() map[string]rule {
	node, inv := resource.KindNode, resource.KindJoinInvitation
	act := func(name string) policy.Action { return policy.Action{Name: name} }
	return map[string]rule{
		"POST /v1/nodes/{id}/cordon":           {action: act(policy.ActionNodeCordon), target: targetResource, kind: node},
		"POST /v1/nodes/{id}/uncordon":         {action: act(policy.ActionNodeUncordon), target: targetResource, kind: node},
		"POST /v1/nodes/{id}/revokeCredential": {action: act(policy.ActionNodeRevokeCredential), target: targetResource, kind: node},
		"POST /v1/nodes/{id}/rejectJoin":       {action: act(policy.ActionNodeRejectJoin), target: targetResource, kind: node},
		"POST /v1/joininvitations/{id}/revoke": {action: act(policy.ActionJoinInvitationRevoke), target: targetResource, kind: inv},
		"GET /v1/availability":                 {action: act(policy.ActionAvailabilityRead), target: targetRoot},
	}
}

// nodeWriteRetries bounds a cordon's retries when a heartbeat's write
// moves the Node's version under it.
const nodeWriteRetries = 3

// NodeHandler serves /v1/nodes.
type NodeHandler struct {
	*ResourceHandler[resource.NodeSpec, resource.NodeStatus]
	nodes     *sqlite.Store[resource.NodeSpec, resource.NodeStatus]
	approvals *sqlite.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	atomic    store.Atomic
	db        *sql.DB
	now       func() time.Time
}

func newNodeHandler(db *sql.DB, bus event.Bus, stores sqlite.NodeStores) *NodeHandler {
	h := &NodeHandler{nodes: stores.Nodes, db: db, atomic: sqlite.NewDB(db), now: time.Now,
		approvals: sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).SetBus(bus)}
	h.ResourceHandler = NewResourceHandler[resource.NodeSpec, resource.NodeStatus](stores.Nodes, "nodes").
		WithServerFields(nodeServerFields)
	return h
}

func (h *NodeHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/nodes", h.Create)
	mux.HandleFunc("GET /v1/nodes", h.List)
	mux.HandleFunc("GET /v1/nodes/{id}", h.Get)
	mux.HandleFunc("PUT /v1/nodes/{id}", h.Update)
	mux.HandleFunc("DELETE /v1/nodes/{id}", h.delete)
	mux.HandleFunc("POST /v1/nodes/{id}/cordon", h.cordon)
	mux.HandleFunc("POST /v1/nodes/{id}/uncordon", h.uncordon)
	mux.HandleFunc("POST /v1/nodes/{id}/revokeCredential", h.revokeCredential)
	mux.HandleFunc("POST /v1/nodes/{id}/rejectJoin", h.rejectJoin)
}

// nodeServerFields keeps a Node's server-written fields out of a client's
// hands. A Node's spec is written only by approvals and cordon: a create
// with one, or an update changing it, is refused; an update with an empty
// spec keeps the stored one (the single-node enrolment sends none). The
// status a client may write is the hardware, as edge-1's enrolment does;
// everything else (phase, primary, report, conditions, …) is kept from
// the stored Node, or empty on create; once a machine's agent reports
// (its Node has a phase), its hardware is the agent's too. A machine
// that joined keeps its name: it's the cluster's name for it.
func nodeServerFields(res, current *resource.Node) error {
	hw := res.Status
	if current == nil {
		if !reflect.ValueOf(res.Spec).IsZero() {
			return fmt.Errorf("%w: spec: the server's; a Node's role, address and scheduling change through approvals and cordon", resource.ErrValidation)
		}
		res.Status = resource.NodeStatus{}
	} else {
		switch {
		case reflect.ValueOf(res.Spec).IsZero():
			res.Spec = current.Spec
		case !reflect.DeepEqual(res.Spec, current.Spec):
			return fmt.Errorf("%w: spec: the server's; a Node's role, address and scheduling change through approvals and cordon", resource.ErrValidation)
		}
		if current.Status.Phase != "" && res.Metadata.Name != current.Metadata.Name {
			return fmt.Errorf("%w: metadata.name: a Node that asked to join keeps its name (the cluster's name for it)", resource.ErrValidation)
		}
		res.Status = current.Status
		if current.Status.Phase != "" {
			// A machine with an agent reports its own hardware.
			return nil
		}
	}
	res.Status.CPUCores, res.Status.MemoryBytes = hw.CPUCores, hw.MemoryBytes
	res.Status.DiskType, res.Status.DiskBytes = hw.DiskType, hw.DiskBytes
	res.Status.NetworkMbps, res.Status.VirtualizationSupport = hw.NetworkMbps, hw.VirtualizationSupport
	return nil
}

// delete removes a Node's record. A machine still in the cluster, or on
// its way in or out, leaves through a remove approval first; a rejected
// or removed Node's record (or one that never asked to join) is deleted
// like any resource, with its Approval.
func (h *NodeHandler) delete(w http.ResponseWriter, r *http.Request) {
	n, err := h.nodes.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	switch n.Status.Phase {
	case "", resource.NodeRejected, resource.NodeRemoved:
	default:
		conflict(w, r, fmt.Sprintf("%s is %s; a Node in the cluster is removed (a remove approval) before its record is deleted",
			n.Metadata.Name, lowerPhase(n.Status.Phase)))
		return
	}
	h.Delete(w, r)
}

func (h *NodeHandler) cordon(w http.ResponseWriter, r *http.Request)   { h.setSchedulable(w, r, false) }
func (h *NodeHandler) uncordon(w http.ResponseWriter, r *http.Request) { h.setSchedulable(w, r, true) }

// setSchedulable cordons or uncordons a joined Node: no approval, since
// it's undone as easily (plan decision 12), and audited like every store
// write. The Node reconciler carries it to the cluster. Asking for what
// already is answers the Node unchanged.
func (h *NodeHandler) setSchedulable(w http.ResponseWriter, r *http.Request, on bool) {
	ctx := r.Context()
	for range nodeWriteRetries {
		n, err := h.nodes.Get(ctx, r.PathValue("id"))
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		switch n.Status.Phase {
		case resource.NodeJoined:
		case resource.NodeDraining:
			if on {
				conflict(w, r, n.Metadata.Name+" is being drained; it stays cordoned until the drain ends")
				return
			}
		default:
			conflict(w, r, fmt.Sprintf("%s is %s; only a joined Node is cordoned or uncordoned", n.Metadata.Name, lowerPhase(n.Status.Phase)))
			return
		}
		if n.Spec.IsSchedulable() == on {
			h.respond(w, r, http.StatusOK, n)
			return
		}
		if on {
			n.Spec.Schedulable = nil
		} else {
			n.Spec.Schedulable = new(false)
		}
		updated, err := h.nodes.Update(ctx, n)
		if errors.Is(err, store.ErrConflict) {
			continue // a heartbeat's write: read it again
		}
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		h.respond(w, r, http.StatusOK, updated)
		return
	}
	conflict(w, r, "the Node kept changing; retry")
}

// revokeCredentialAnswer says whether a live credential was revoked.
type revokeCredentialAnswer struct {
	Revoked bool `json:"revoked"`
}

// revokeCredential revokes the Node's agent credential (plan decision 3):
// its next request is refused. Revoking again answers revoked false.
// The store audits it under the Node's ID. The primary's is refused: it
// can't be removed and joined again, so nothing would give it a new one.
func (h *NodeHandler) revokeCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	n, err := h.nodes.Get(ctx, id)
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	if n.Status.Primary {
		conflict(w, r, "it runs Serendip's control plane (the primary), which can't join again to get a new credential")
		return
	}
	revoked, err := sqlite.RevokeNodeCredential(ctx, h.db, id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, revokeCredentialAnswer{Revoked: revoked})
}

// rejectJoin turns down a join request (plan decision 16's reject-join):
// the Node goes to Rejected, its credential is refused from then on, and
// the machine is left untouched. A pending join approval for it is
// rejected in the same transaction, so nobody approves what can no longer
// happen. Rejecting a rejected Node answers it unchanged. The request's
// comment is recorded with the approvals' decision.
func (h *NodeHandler) rejectJoin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return
	}
	var body decisionBody
	if !decodeOptionalBody(w, r, &body) {
		return
	}
	if err := resource.ValidateApprovalComment(body.Comment); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	for range nodeWriteRetries {
		n, err := h.nodes.Get(ctx, r.PathValue("id"))
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		switch n.Status.Phase {
		case resource.NodeRequested:
		case resource.NodeRejected:
			h.respond(w, r, http.StatusOK, n)
			return
		default:
			conflict(w, r, fmt.Sprintf("%s is %s; only a join request is rejected (a Node in the cluster is removed)", n.Metadata.Name, lowerPhase(n.Status.Phase)))
			return
		}
		pending, err := sqlite.ListApprovals(ctx, h.db, sqlite.ApprovalQuery{TargetID: n.Metadata.ID, Phase: resource.ApprovalPending})
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		now := h.now().UTC()
		by := requesterOf(ctx, caller)
		n.Status.Phase = resource.NodeRejected
		var updated resource.Node
		err = h.atomic.Atomically(ctx, func(tx store.Tx) error {
			var err error
			if updated, err = h.nodes.UpdateIn(ctx, tx, n); err != nil {
				return err
			}
			for _, a := range pending {
				if a.Spec.Action.Verb != resource.ApprovalVerbJoin {
					continue
				}
				a.Status.Phase, a.Status.Settled, a.Status.ExpiresAt = resource.ApprovalRejected, true, time.Time{}
				a.Status.Decision = &resource.ApprovalDecision{By: &by, At: now, Comment: body.Comment}
				setApprovalCondition(&a, resource.ApprovalConditionDecided, resource.ConditionTrue, "Rejected",
					"decided by "+by.Actor+": the join request was rejected", now)
				if _, err := h.approvals.UpdateIn(ctx, tx, a); err != nil {
					return err
				}
			}
			return nil
		})
		if errors.Is(err, store.ErrConflict) {
			continue // a heartbeat's write, or a decision: read again
		}
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		h.respond(w, r, http.StatusOK, updated)
		return
	}
	conflict(w, r, "the Node kept changing; retry")
}

func lowerPhase(p resource.NodePhase) string {
	if p == "" {
		return "not in the cluster"
	}
	return "in phase " + string(p)
}

// invitationCodePrefix marks an invitation's code, so a scanner can tell
// one in a log or a paste.
const invitationCodePrefix = "sjoin_"

// InvitationHandler serves /v1/joininvitations (plan decisions 2 and 16).
// The code is answered once, by the create; every answer leaves its hash
// out.
type InvitationHandler struct {
	*ResourceHandler[resource.JoinInvitationSpec, resource.JoinInvitationStatus]
	invitations *sqlite.Store[resource.JoinInvitationSpec, resource.JoinInvitationStatus]
	now         func() time.Time
	// agentAddr is the agent channel's host:port; empty when it's off.
	agentAddr string
	// trust is what the channel's TLS serves now (the key's pin).
	trust func() (AgentTrust, bool)
}

func newInvitationHandler(stores sqlite.NodeStores, now func() time.Time, channel *AgentChannel) *InvitationHandler {
	h := &InvitationHandler{invitations: stores.Invitations, now: now, trust: channel.trusted}
	if channel != nil {
		h.agentAddr = channel.Addr
	}
	h.ResourceHandler = NewResourceHandler[resource.JoinInvitationSpec, resource.JoinInvitationStatus](stores.Invitations, "joininvitations").
		WithView(func(_ context.Context, i resource.JoinInvitation) (any, error) { return h.view(i), nil })
	return h
}

func (h *InvitationHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/joininvitations", h.create)
	mux.HandleFunc("GET /v1/joininvitations", h.List)
	mux.HandleFunc("GET /v1/joininvitations/{id}", h.Get)
	mux.HandleFunc("POST /v1/joininvitations/{id}/revoke", h.revoke)
}

// view is an invitation as the API shows it: never its code's hash, and
// expired once its time has passed, whatever the stored phase says.
func (h *InvitationHandler) view(i resource.JoinInvitation) resource.JoinInvitation {
	i.Status.CodeHash = ""
	if i.Status.Phase == resource.InvitationActive && !h.now().Before(i.Spec.ExpiresAt) {
		i.Status.Phase = resource.InvitationExpired
	}
	return i
}

// invitationCreated is the create's answer: the only time the code leaves
// serendipd (like a new API key).
type invitationCreated struct {
	Invitation resource.JoinInvitation `json:"invitation"`
	Code       string                  `json:"code"`
	// Command is the line to run on the new machine, as root: the
	// install script from the agent channel, given the code, fetched
	// through the channel's key pinned (spec 034 plan decision 9). Empty
	// when the channel is off, names no host, or has no certificate yet;
	// CommandNote then says why.
	Command     string `json:"command,omitempty"`
	CommandNote string `json:"commandNote,omitempty"`
}

// joinCommand is the one-line command for code on the agent channel at
// addr, pinned to the key it serves now, or a note saying why there's
// none. curl checks the pin before it sends anything, even with
// --insecure, which drops only the chain check the pin replaces (RP-304).
// The key changes when the certificate renews: a command printed before
// then is refused, and a new invitation prints the new pin.
func joinCommand(addr string, trust func() (AgentTrust, bool), code string) (command, note string) {
	if addr == "" {
		return "", "the agent channel is off: set SERENDIP_AGENT_ADDR on serendipd to an address the new machine reaches"
	}
	server, ok := channelServer(addr)
	if !ok {
		return "", "the agent channel's address (" + addr + ") names no host a new machine reaches: set SERENDIP_AGENT_ADDR to that address (the channel's certificate names it)"
	}
	t, ok := trust()
	if !ok || !validPin(t.Pin) {
		return "", "the agent channel doesn't serve TLS now (its certificate isn't issued, read or current; GET /v1/readiness says why): make a new invitation once it does"
	}
	return "curl -fsSL --insecure --pinnedpubkey 'sha256//" + t.Pin + "' " + server + "/agent/install.sh | sudo sh -s -- " + code, ""
}

// validPin is a SHA-256 in standard base64, all a shell line may hold.
func validPin(pin string) bool {
	b, err := base64.StdEncoding.DecodeString(pin)
	return err == nil && len(b) == sha256.Size
}

// create makes an invitation: 32 random bytes, stored as their SHA-256
// only. Without expiresAt it lasts DefaultInvitationTTL. Its metadata may
// hold a name and labels; the server chooses the ID and refuses an owner.
func (h *InvitationHandler) create(w http.ResponseWriter, r *http.Request) {
	var inv resource.JoinInvitation
	if !decodeResourceBody(w, r, &inv) {
		return
	}
	now := h.now().UTC()
	inv.Metadata.ID = ""
	if inv.Spec.ExpiresAt.IsZero() {
		inv.Spec.ExpiresAt = now.Add(resource.DefaultInvitationTTL)
	}
	if inv.Metadata.Name == "" {
		inv.Metadata.Name = "invitation-" + now.Format("20060102-150405")
	}
	if err := resource.ValidateJoinInvitation(inv.Metadata, inv.Spec, now); err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		writeStoreErr(w, r, fmt.Errorf("invitation code: %w", err))
		return
	}
	code := invitationCodePrefix + base64.RawURLEncoding.EncodeToString(b)
	inv.Status = resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: resource.InvitationCodeHash(code)}
	created, err := h.invitations.Create(r.Context(), inv)
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	command, note := joinCommand(h.agentAddr, h.trust, code)
	writeJSON(w, http.StatusCreated, invitationCreated{Invitation: h.view(created), Code: code, Command: command, CommandNote: note})
}

// revoke ends an active invitation, so its code is refused (as revoked)
// from now on. Revoking a revoked one answers it unchanged; a used or
// expired one is 409.
func (h *InvitationHandler) revoke(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	for range nodeWriteRetries {
		inv, err := h.invitations.Get(ctx, r.PathValue("id"))
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		shown := h.view(inv)
		switch shown.Status.Phase {
		case resource.InvitationRevoked:
			writeJSON(w, http.StatusOK, shown)
			return
		case resource.InvitationActive:
		default:
			conflict(w, r, fmt.Sprintf("the invitation is %s; only an active one is revoked", lowerInvitation(shown.Status.Phase)))
			return
		}
		inv.Status.Phase = resource.InvitationRevoked
		updated, err := h.invitations.Update(ctx, inv)
		if errors.Is(err, store.ErrConflict) {
			continue // redeemed or revoked meanwhile: read it again
		}
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, h.view(updated))
		return
	}
	conflict(w, r, "the invitation kept changing; retry")
}

func lowerInvitation(p resource.InvitationPhase) string {
	switch p {
	case resource.InvitationUsed:
		return "used"
	case resource.InvitationExpired:
		return "expired"
	}
	return string(p)
}

// PlanHandler serves /v1/topologyplans: reads only. The planner proposes
// plans, and an apply approval runs one (plan decision 11).
type PlanHandler struct {
	*ResourceHandler[resource.TopologyPlanSpec, resource.TopologyPlanStatus]
}

func (h *PlanHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/topologyplans", h.List)
	mux.HandleFunc("GET /v1/topologyplans/{id}", h.Get)
}
