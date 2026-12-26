package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/agent/install"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The agent channel (spec 031 plan decision 6): a second listener that a
// machine's agent reaches over the LAN. It serves only the install
// script, the agent's binaries, an invitation's redemption and its
// status, and the /v1/agent/nodes/{id}/… routes, the last through the
// same middleware and authorizing mux as every /v1 route. The console's
// listener serves none of /agent/* nor /v1/agent/*.
//
// Since spec 034 (plan decision 9) the channel is TLS, with a certificate
// from the internal CA naming its address. serendipd's listener tells a
// TLS connection from a plain one by its first byte, and plain HTTP is
// served only for a joined agent's own node routes with its credential
// (plainServed): an agent that joined before moves to TLS later.

// AgentInterfaceName is the audit interface of every call on the agent
// channel.
const AgentInterfaceName = "agent"

// AgentChannelCapability is the agent channel's entry in GET
// /v1/readiness.
const AgentChannelCapability = "agentChannel"

// AgentTrust is what the channel's TLS serves now.
type AgentTrust struct {
	// Pin is the served key's SHA-256 over its SubjectPublicKeyInfo,
	// base64: curl's --pinnedpubkey 'sha256//<Pin>'.
	Pin string
	// CA is the internal CA's certificate, PEM, which issued the
	// channel's certificate: the install script hands it to the agent.
	CA []byte
}

// AgentChannel is the agent listener's handler, filled by NewServer when
// given through WithAgentChannel.
type AgentChannel struct {
	// Addr is the channel's host:port, as new machines reach it: a new
	// invitation's join command names it (spec 031 plan decision 16).
	Addr string
	// Binaries is the directory holding serendip-agent-linux-amd64 and
	// serendip-agent-linux-arm64; empty serves none.
	Binaries string
	// Heartbeats, when set, is shared with the Node reconciler; otherwise
	// the channel keeps its own.
	Heartbeats *reconcile.NodeHeartbeats
	// Trust answers the key and CA the channel's TLS serves now; false
	// while it serves none (no certificate yet). Nil serves none: then no
	// invitation prints a command and no install script is served.
	Trust func() (AgentTrust, bool)
	// Readiness, when set, is the channel's entry in GET /v1/readiness:
	// whether it serves, and why not.
	Readiness func(context.Context) provider.Readiness

	handler http.Handler
	ch      *agentChannel
}

// trusted is c's Trust, false without one.
func (c *AgentChannel) trusted() (AgentTrust, bool) {
	if c == nil || c.Trust == nil {
		return AgentTrust{}, false
	}
	return c.Trust()
}

// Handler is the agent listener's whole handler (request IDs included),
// or nil before NewServer has run.
func (c *AgentChannel) Handler() http.Handler { return c.handler }

// JoinTokenHeld reports whether a join token for forNode's use operation
// waits in memory for its claim, or is being claimed now
// (reconcile.NodeJoin.TokenHeld). False before NewServer has run. c.ch
// is read without a lock: NewServer sets it before serendipd starts the
// reconcile engine, which is the only caller.
func (c *AgentChannel) JoinTokenHeld(forNode string, use resource.NodeOperationType) bool {
	return c != nil && c.ch != nil && c.ch.tokens.holds(forNode, use)
}

// WithAgentChannel builds the agent channel's handler into c. Without it
// the agent routes still exist on the authorizing mux, but no listener
// serves them.
func WithAgentChannel(c *AgentChannel) ServerOption {
	return func(o *serverOptions) { o.agentChannel = c }
}

// agentArchs are the binaries the channel serves, by the name in the
// download path.
var agentArchs = map[string]string{
	"linux-amd64": "serendip-agent-linux-amd64",
	"linux-arm64": "serendip-agent-linux-arm64",
}

// downloadDeadline is how long one binary download may take: about 40 MB
// at 1 Mb/s, with room.
const downloadDeadline = 10 * time.Minute

// Redemption limits (plan decision 6): per remote address.
const (
	redeemPerMinute = 10
	redeemBurst     = 10
)

// agentChannel holds what the agent routes and the redemption share.
type agentChannel struct {
	db          *sql.DB
	atom        *sqlite.DB
	nodes       sqlite.NodeStores
	assignments *sqlite.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	heartbeats  *reconcile.NodeHeartbeats
	tokens      *joinTokens
	limiter     *rateLimiter
	binaries    string
	addr        string
	trust       func() (AgentTrust, bool)
	hashes      *binaryHashes
	now         func() time.Time
	// plain is whether plain HTTP is still served for agents that joined
	// before spec 034 (T014).
	plain plainHTTP
}

func newAgentChannel(db *sql.DB, bus event.Bus, c *AgentChannel) *agentChannel {
	ch := &agentChannel{
		db:          db,
		atom:        sqlite.NewDB(db),
		nodes:       sqlite.NewNodeStores(db, bus),
		assignments: sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus),
		now:         time.Now,
	}
	ch.tokens = newJoinTokens(func() time.Time { return ch.now() })
	ch.limiter = newRateLimiter(redeemPerMinute, redeemBurst, func() time.Time { return ch.now() })
	ch.trust = c.trusted
	if c != nil {
		ch.binaries, ch.heartbeats, ch.addr = c.Binaries, c.Heartbeats, c.Addr
	}
	ch.hashes = &binaryHashes{dir: ch.binaries}
	if ch.heartbeats == nil {
		ch.heartbeats = reconcile.NewNodeHeartbeats()
	}
	ch.loadPlain()
	return ch
}

// register puts the agent's /v1 routes on the authorizing mux.
func (ch *agentChannel) register(m Mux) {
	m.HandleFunc("POST "+agentRoutePrefix+"heartbeat", ch.heartbeat)
	m.HandleFunc("POST "+agentRoutePrefix+"report", ch.report)
	m.HandleFunc("GET "+agentRoutePrefix+"operations", ch.operations)
	m.HandleFunc("POST "+agentRoutePrefix+"operations/{opId}/claim", ch.claim)
	m.HandleFunc("POST "+agentRoutePrefix+"operations/{opId}/progress", ch.progress)
	m.HandleFunc("POST "+agentRoutePrefix+"operations/{opId}/result", ch.result)
	m.HandleFunc("GET "+agentRoutePrefix+"ca", ch.channelCA)
}

// handler is the agent listener's top handler: v1 is the authenticated
// /v1 handler, served here for /v1/agent/ only.
func (ch *agentChannel) handler(v1 http.Handler) http.Handler {
	top := http.NewServeMux()
	top.HandleFunc("GET /agent/install.sh", ch.installScript)
	top.HandleFunc("GET /agent/download/{arch}", ch.download)
	top.Handle("POST /agent/join", apiHardening(http.HandlerFunc(ch.redeem)))
	top.Handle("POST /agent/join/status", apiHardening(http.HandlerFunc(ch.joinStatus)))
	top.Handle("/v1/agent/", v1)
	top.HandleFunc("/", notFoundHandler)
	return RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.TLS != nil:
		case !plainServed(r):
			WriteProblem(w, http.StatusForbidden, "TLS required", "the agent channel serves this only over TLS: a new machine joins "+
				"at https:// with the command a new invitation prints", audit.RequestIDFrom(r.Context()))
			return
		case ch.plain.closed.Load():
			WriteProblem(w, http.StatusForbidden, "TLS required", "the agent channel no longer serves plain HTTP: every joined agent "+
				"moved to TLS. An agent still on http:// is older than spec 034 or lost its state: run the command a new invitation "+
				"prints on its machine, which moves it to TLS", audit.RequestIDFrom(r.Context()))
			return
		}
		top.ServeHTTP(w, r.WithContext(audit.WithInterface(r.Context(), AgentInterfaceName)))
	}))
}

// plainServed says whether a request that came over plain HTTP is served
// (spec 034 plan decision 9): only a joined agent's node routes, with a
// node credential (which nodeGate then holds to its own Node). The
// install script, the binaries, a redemption and its status are TLS only,
// so no script, binary or invitation code crosses the network in the
// clear; a code sent in the clear by an older agent is refused unread.
func plainServed(r *http.Request) bool {
	token, ok := bearerToken(r)
	return ok && strings.HasPrefix(token, sqlite.NodeTokenPrefix) && strings.HasPrefix(path.Clean(r.URL.Path), "/v1/agent/nodes/")
}

// installScript is GET /agent/install.sh (T016): the script rendered
// with this channel's address, the SHA-256 of each binary served (empty
// for one that isn't) and the channel's CA (spec 034).
func (ch *agentChannel) installScript(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	trust, ok := ch.trust()
	if !ok {
		WriteProblem(w, http.StatusServiceUnavailable, "not serving TLS", "the agent channel has no certificate to serve yet; GET /v1/readiness says why", reqID)
		return
	}
	text, err := ch.renderInstall(r.Host, trust.CA)
	if err != nil {
		log.Printf("api: agent install script (request %s): %v", reqID, err)
		WriteProblem(w, http.StatusInternalServerError, "internal error", "the install script couldn't be made; serendipd's log says why", reqID)
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, text)
}

// renderInstall renders the script with the channel's CA. Its server is
// the channel's configured address when that names a host, as the join
// command does; otherwise the one the machine used (its Host header,
// checked by install.Render). serendipd always names a host: the
// channel's certificate names it.
func (ch *agentChannel) renderInstall(host string, ca []byte) (string, error) {
	amd64, err := ch.hashes.sum(agentArchs["linux-amd64"])
	if err != nil {
		return "", err
	}
	arm64, err := ch.hashes.sum(agentArchs["linux-arm64"])
	if err != nil {
		return "", err
	}
	if h, _, err := net.SplitHostPort(ch.addr); err == nil && h != "" {
		if ip := net.ParseIP(h); ip == nil || !ip.IsUnspecified() {
			host = ch.addr
		}
	}
	return install.Render(install.Params{Server: "https://" + host, SHA256AMD64: amd64, SHA256ARM64: arm64, CA: ca})
}

// binaryHashes caches each binary's SHA-256 by its size and modification
// time, so the script doesn't read about 30 MB per request.
type binaryHashes struct {
	dir string
	mu  sync.Mutex
	got map[string]binaryHash
}

type binaryHash struct {
	size int64
	mod  time.Time
	sum  string
}

// sum is name's hex SHA-256, or "" when the directory is unset or holds
// no such regular file.
func (h *binaryHashes) sum(name string) (string, error) {
	if h.dir == "" {
		return "", nil
	}
	f, err := os.Open(filepath.Join(h.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	// The key comes from the open file, so it matches the bytes hashed.
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c, ok := h.got[name]; ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		return c.sum, nil
	}
	d := sha256.New()
	if _, err := io.Copy(d, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(d.Sum(nil))
	if h.got == nil {
		h.got = map[string]binaryHash{}
	}
	h.got[name] = binaryHash{size: fi.Size(), mod: fi.ModTime(), sum: sum}
	return sum, nil
}

// download serves one agent binary from the binaries directory.
func (ch *agentChannel) download(w http.ResponseWriter, r *http.Request) {
	name, ok := agentArchs[r.PathValue("arch")]
	if !ok || ch.binaries == "" {
		notFoundHandler(w, r)
		return
	}
	f, err := os.Open(filepath.Join(ch.binaries, name))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("api: agent download %s (request %s): %v", name, audit.RequestIDFrom(r.Context()), err)
		}
		notFoundHandler(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		notFoundHandler(w, r)
		return
	}
	// A binary over a slow link can outlast the server's write timeout.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadDeadline)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Printf("api: agent download deadline (request %s): %v", audit.RequestIDFrom(r.Context()), err)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// limited takes a token from the redemption limiter, or answers 429.
func (ch *agentChannel) limited(w http.ResponseWriter, r *http.Request) bool {
	if wait, ok := ch.limiter.allow(clientIP(r)); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		WriteProblem(w, http.StatusTooManyRequests, "too many requests", "too many join attempts from this address; retry later", audit.RequestIDFrom(r.Context()))
		return false
	}
	return true
}

// joinRequest is what a machine's agent sends to redeem an invitation.
type joinRequest struct {
	Code     string                `json:"code"`
	Name     string                `json:"name"`
	Hardware resource.NodeHardware `json:"hardware"`
	Report   resource.NodeReport   `json:"report"`
}

// joinAnswer is the redemption's answer: the only time the credential
// leaves serendipd.
type joinAnswer struct {
	NodeID     string `json:"nodeId"`
	Name       string `json:"name"`
	Credential string `json:"credential"`
}

// redeemRefused is a code that can't be redeemed, and why ("unknown",
// "used", "expired", "revoked"). The wire never says which (criterion 2):
// the audit row does, and the agent asks /agent/join/status.
type redeemRefused struct {
	reason, invitationID string
}

func (e *redeemRefused) Error() string { return "invitation " + e.reason }

var errNodeNameTaken = errors.New("api: node name in use")

// genericRedeemRefusal is the one answer for every refused code.
const genericRedeemRefusal = "the invitation code isn't valid; run the agent's join status check for the reason"

// redeem is POST /agent/join (plan decision 6): it redeems an invitation
// and creates the machine's Node in Requested, with its Node Agent
// assignment and credential, all in one transaction. Nothing changes on
// the cluster until a person approves the join.
func (ch *agentChannel) redeem(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	if !ch.limited(w, r) {
		return
	}
	var in joinRequest
	if !decodeBody(w, r, &in) {
		return
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	if in.Name == "" {
		in.Name = strings.ToLower(in.Report.Hostname)
	}
	if !resource.ValidNodeName(in.Name) {
		WriteProblem(w, http.StatusBadRequest, "invalid name", "name: the machine's name must be a valid node name (lower-case letters, digits, '-' and '.')", reqID)
		return
	}
	for _, err := range []error{resource.ValidateNodeReport(in.Report), resource.ValidateNodeHardware(in.Hardware)} {
		if err != nil {
			WriteProblem(w, http.StatusBadRequest, "invalid report", err.Error(), reqID)
			return
		}
	}
	refuse := func(reason, invitationID string) {
		ctx := audit.WithActor(r.Context(), "join:"+clientIP(r))
		if err := sqlite.RecordDenied(ctx, ch.db, resource.KindJoinInvitation, invitationID, "deny: redeem refused: "+reason); err != nil {
			log.Printf("api: audit a refused redemption (request %s): %v", reqID, err)
		}
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", genericRedeemRefusal, reqID)
	}
	if in.Code == "" || len(in.Code) > resource.MaxInvitationCodeLen {
		refuse("unknown", "")
		return
	}

	ctx := audit.WithActor(r.Context(), "node:"+in.Name)
	now := ch.now().UTC()
	var answer joinAnswer
	var invitationID string // for the audit row of a refusal
	err := ch.atom.Atomically(ctx, func(tx store.Tx) error {
		inv, err := ch.nodes.Invitations.GetByKeyIn(ctx, tx, resource.InvitationCodeHash(in.Code))
		if errors.Is(err, store.ErrNotFound) {
			return &redeemRefused{reason: "unknown"}
		}
		if err != nil {
			return err
		}
		invitationID = inv.Metadata.ID
		if why := resource.InvitationUnusable(inv.Spec, inv.Status.Phase, now); why != "" {
			return &redeemRefused{reason: why, invitationID: inv.Metadata.ID}
		}
		// The invitation is the decision behind every write that follows
		// (constitution 8; T026 found them recorded without one).
		ctx := audit.WithPolicyDecision(ctx, fmt.Sprintf("allow: invitation %s (%s) redeemed", inv.Metadata.ID, inv.Metadata.Name))
		taken, err := sqlite.NodeNameTakenIn(ctx, tx, ch.db, in.Name)
		if err != nil {
			return err
		}
		if taken {
			return errNodeNameTaken
		}
		report := in.Report
		st := resource.NodeStatus{Phase: resource.NodeRequested, Report: &report, InvitationID: inv.Metadata.ID,
			AgentVersion: report.AgentVersion, LastHeartbeat: now}
		if r.TLS != nil { // always, since spec 034: a redemption is served over TLS only
			st.AgentTLSSince = now
		}
		in.Hardware.ApplyTo(&st)
		node, err := ch.nodes.Nodes.CreateIn(ctx, tx, resource.Node{Metadata: resource.Metadata{Name: in.Name}, Status: st})
		if err != nil {
			return err
		}
		token, err := issueNodeAgent(ctx, tx, ch.db, ch.assignments, node)
		if err != nil {
			return err
		}
		if err := resource.InvitationTransition(inv.Status.Phase, resource.InvitationUsed); err != nil {
			return err
		}
		inv.Status.Phase, inv.Status.UsedBy, inv.Status.UsedAt = resource.InvitationUsed, node.Metadata.ID, now
		if _, err := ch.nodes.Invitations.UpdateIn(ctx, tx, inv); err != nil {
			return err
		}
		answer = joinAnswer{NodeID: node.Metadata.ID, Name: node.Metadata.Name, Credential: token}
		return nil
	})
	var refused *redeemRefused
	switch {
	case errors.As(err, &refused):
		refuse(refused.reason, refused.invitationID)
	case errors.Is(err, errNodeNameTaken):
		WriteProblem(w, http.StatusConflict, "name in use", fmt.Sprintf("a Node named %q is already enrolled; remove it first, or join under another name", in.Name), reqID)
	case errors.Is(err, store.ErrConflict):
		// The invitation changed under us (revoked, or redeemed at once
		// by another machine): refused like any spent code.
		refuse("changed", invitationID)
	case err != nil:
		writeStoreErr(w, r, err)
	default:
		ch.heartbeats.Seen(answer.NodeID, now)
		log.Printf("api: node %s (%s) redeemed an invitation and waits for approval (request %s)", answer.Name, answer.NodeID, reqID)
		writeJSON(w, http.StatusCreated, answer)
	}
}

// joinStatusRequest names a code by its hash, so the agent can learn why
// a code was refused without sending the code again.
type joinStatusRequest struct {
	CodeHash string `json:"codeHash"`
}

// joinStatus is POST /agent/join/status: active, used, expired, revoked
// or unknown (criterion 2). It's limited with the redemption.
func (ch *agentChannel) joinStatus(w http.ResponseWriter, r *http.Request) {
	if !ch.limited(w, r) {
		return
	}
	var in joinStatusRequest
	if !decodeBody(w, r, &in) {
		return
	}
	state := "unknown"
	if b, err := hex.DecodeString(in.CodeHash); err == nil && len(b) == 32 {
		inv, err := ch.nodes.Invitations.GetByKey(r.Context(), strings.ToLower(in.CodeHash))
		switch {
		case err == nil:
			state = "active"
			if why := resource.InvitationUnusable(inv.Spec, inv.Status.Phase, ch.now()); why != "" {
				state = why
			}
		case !errors.Is(err, store.ErrNotFound):
			writeStoreErr(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"state": state})
}

// agentHeartbeat is what the agent sends every 30 s.
type agentHeartbeat struct {
	AgentVersion string `json:"agentVersion"`
	// Membership is a control-plane member's own view of its datastore's
	// peers; whether the cluster lists it is read from the cluster.
	Membership *struct {
		ActivePeers int  `json:"activePeers"`
		HasLeader   bool `json:"hasLeader"`
	} `json:"membership,omitempty"`
	Report *resource.NodeReport `json:"report,omitempty"`
}

// maxActivePeers bounds a reported peer count.
const maxActivePeers = 64

// heartbeat is POST /v1/agent/nodes/{id}/heartbeat. Every one is kept in
// memory; the Node is written only when what the agent reports changed,
// or every reconcile.HeartbeatPersistEvery (RP-178).
func (ch *agentChannel) heartbeat(w http.ResponseWriter, r *http.Request) {
	var in agentHeartbeat
	if !decodeOptionalBody(w, r, &in) {
		return
	}
	check := resource.NodeReport{AgentVersion: in.AgentVersion}
	if in.Report != nil {
		check = *in.Report
		if in.AgentVersion != "" {
			check.AgentVersion = in.AgentVersion
		}
	}
	if err := resource.ValidateNodeReport(check); err != nil {
		WriteProblem(w, http.StatusBadRequest, "invalid heartbeat", err.Error(), audit.RequestIDFrom(r.Context()))
		return
	}
	if in.Membership != nil && (in.Membership.ActivePeers < 0 || in.Membership.ActivePeers > maxActivePeers) {
		WriteProblem(w, http.StatusBadRequest, "invalid heartbeat", fmt.Sprintf("membership.activePeers: 0 to %d", maxActivePeers), audit.RequestIDFrom(r.Context()))
		return
	}
	id, now := r.PathValue("id"), ch.now().UTC()
	var first bool
	err := ch.updateNode(r.Context(), id, func(n *resource.Node) bool {
		before := n.Status
		first = noteTLS(r, n, now)
		if in.AgentVersion != "" {
			n.Status.AgentVersion = in.AgentVersion
		}
		if in.Report != nil {
			rep := check
			n.Status.Report = &rep
		}
		if in.Membership != nil {
			m := resource.NodeMembership{ActivePeers: in.Membership.ActivePeers, HasLeader: in.Membership.HasLeader}
			if before.Membership != nil {
				m.Member = before.Membership.Member
			}
			n.Status.Membership = &m
		}
		if reflect.DeepEqual(before, n.Status) && now.Sub(before.LastHeartbeat) < reconcile.HeartbeatPersistEvery {
			return false
		}
		n.Status.LastHeartbeat = now
		return true
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Only a Node that exists is remembered (T021 forgets a removed one).
	ch.heartbeats.Seen(id, now)
	ch.closePlainOnceDone(r, first)
	w.WriteHeader(http.StatusNoContent)
}

// agentReport is the agent's full report about its machine.
type agentReport struct {
	Report   *resource.NodeReport  `json:"report"`
	Hardware resource.NodeHardware `json:"hardware"`
}

// report is POST /v1/agent/nodes/{id}/report: the machine's report and
// hardware, replacing what was there.
func (ch *agentChannel) report(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	var in agentReport
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Report == nil {
		WriteProblem(w, http.StatusBadRequest, "invalid report", "report: required", reqID)
		return
	}
	for _, err := range []error{resource.ValidateNodeReport(*in.Report), resource.ValidateNodeHardware(in.Hardware)} {
		if err != nil {
			WriteProblem(w, http.StatusBadRequest, "invalid report", err.Error(), reqID)
			return
		}
	}
	id, now := r.PathValue("id"), ch.now().UTC()
	var first bool
	err := ch.updateNode(r.Context(), id, func(n *resource.Node) bool {
		first = noteTLS(r, n, now)
		rep := *in.Report
		n.Status.Report = &rep
		in.Hardware.ApplyTo(&n.Status)
		if rep.AgentVersion != "" {
			n.Status.AgentVersion = rep.AgentVersion
		}
		n.Status.LastHeartbeat = now
		return true
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Only a Node that exists is remembered (T021 forgets a removed one).
	ch.heartbeats.Seen(id, now)
	ch.closePlainOnceDone(r, first)
	w.WriteHeader(http.StatusNoContent)
}

// maxUpdateTries bounds the retries of a write that lost a race with
// another writer (a reconciler) on the same resource.
const maxUpdateTries = 3

// updateNode re-reads and changes the Node until its write lands; change
// returns false when there's nothing to write.
func (ch *agentChannel) updateNode(ctx context.Context, id string, change func(*resource.Node) bool) error {
	for try := 1; ; try++ {
		n, err := ch.nodes.Nodes.Get(ctx, id)
		if err != nil {
			return err
		}
		if !change(&n) {
			return nil
		}
		_, err = ch.nodes.Nodes.Update(ctx, n)
		if !errors.Is(err, store.ErrConflict) || try == maxUpdateTries {
			return err
		}
	}
}

// operations is GET /v1/agent/nodes/{id}/operations: the Node's Pending
// and Claimed operations, oldest first. A Claimed one is listed so an
// agent that restarted mid-operation verifies it (plan decision 8).
func (ch *agentChannel) operations(w http.ResponseWriter, r *http.Request) {
	ops, err := sqlite.NodeOperationsFor(r.Context(), ch.db, r.PathValue("id"), resource.OpPending, resource.OpClaimed)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if ops == nil {
		ops = []resource.NodeOperation{}
	}
	writeJSON(w, http.StatusOK, ops)
}

// ownOperation reads {opId}, which must be an operation of the Node {id}:
// another Node's is 404, as if it didn't exist.
func (ch *agentChannel) ownOperation(w http.ResponseWriter, r *http.Request) (resource.NodeOperation, bool) {
	op, err := ch.nodes.Operations.Get(r.Context(), r.PathValue("opId"))
	if err == nil && (len(op.Metadata.OwnerRefs) != 1 || op.Metadata.OwnerRefs[0].Kind != resource.KindNode ||
		op.Metadata.OwnerRefs[0].ID != r.PathValue("id")) {
		err = store.ErrNotFound
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return resource.NodeOperation{}, false
	}
	return op, true
}

// claimAnswer is the claim's answer. JoinToken is there only for a join
// operation, once (plan decision 7).
type claimAnswer struct {
	Operation resource.NodeOperation `json:"operation"`
	JoinToken string                 `json:"joinToken,omitempty"`
}

// claim is POST …/operations/{opId}/claim: Pending to Claimed. A join
// operation is claimable only once its join token is held, and the token
// is in this answer and nowhere else; it's then gone from memory.
func (ch *agentChannel) claim(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	op, ok := ch.ownOperation(w, r)
	if !ok {
		return
	}
	if err := resource.NodeOperationTransition(op.Status.Phase, resource.OpClaimed); err != nil {
		WriteProblem(w, http.StatusConflict, "not claimable", fmt.Sprintf("the operation is %s, not Pending", op.Status.Phase), reqID)
		return
	}
	var token heldToken
	id := r.PathValue("id")
	if needsToken(op.Spec.Type) {
		t, ok := ch.tokens.take(id, op.Spec.Type)
		if !ok {
			WriteProblem(w, http.StatusConflict, "not ready", "no join token is held for this operation (not made yet, or already handed over); it stays Pending", reqID)
			return
		}
		token = t
	}
	op.Status.Phase, op.Status.ClaimedAt = resource.OpClaimed, ch.now().UTC()
	claimed, err := ch.nodes.Operations.Update(r.Context(), op)
	if err == nil && token.value != "" {
		ch.tokens.claimed(id, op.Spec.Type)
	}
	if err != nil {
		if token.value != "" {
			ch.tokens.restore(id, op.Spec.Type, token)
		}
		if errors.Is(err, store.ErrConflict) {
			WriteProblem(w, http.StatusConflict, "not claimable", "the operation changed; list operations again", reqID)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, claimAnswer{Operation: claimed, JoinToken: token.value})
}

// operationProgress is one line of progress.
type operationProgress struct {
	Message string `json:"message"`
}

// progress is POST …/operations/{opId}/progress: one line on a Claimed
// operation. The latest resource.MaxOperationProgress lines are kept.
func (ch *agentChannel) progress(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	var in operationProgress
	if !decodeBody(w, r, &in) {
		return
	}
	in.Message = strings.TrimSpace(in.Message)
	if in.Message == "" || strings.ContainsAny(in.Message, "\n\t") {
		WriteProblem(w, http.StatusBadRequest, "invalid progress", "message: one line, required", reqID)
		return
	}
	ok := ch.updateOperation(w, r, func(op *resource.NodeOperation) (bool, error) {
		if op.Status.Phase != resource.OpClaimed {
			return false, &operationRefusal{fmt.Sprintf("the operation is %s, not Claimed", op.Status.Phase)}
		}
		if err := resource.ValidateOperationReport(op.Spec.Type, nil, in.Message, ""); err != nil {
			return false, err
		}
		op.Status.Progress = append(op.Status.Progress, resource.OperationProgress{At: ch.now().UTC(), Message: in.Message})
		if n := len(op.Status.Progress); n > resource.MaxOperationProgress {
			op.Status.Progress = op.Status.Progress[n-resource.MaxOperationProgress:]
		}
		return true, nil
	})
	if ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// operationResult is how an operation ended. JoinToken is only a token
// operation's, on success; it goes to memory, never to the record.
type operationResult struct {
	Phase     resource.NodeOperationPhase `json:"phase"`
	Result    map[string]string           `json:"result,omitempty"`
	Error     string                      `json:"error,omitempty"`
	JoinToken string                      `json:"joinToken,omitempty"`
}

// result is POST …/operations/{opId}/result: Claimed to Succeeded or
// Failed, once.
func (ch *agentChannel) result(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	var in operationResult
	if !decodeBody(w, r, &in) {
		return
	}
	if in.Phase != resource.OpSucceeded && in.Phase != resource.OpFailed {
		WriteProblem(w, http.StatusBadRequest, "invalid result", "phase: Succeeded or Failed", reqID)
		return
	}
	if in.Phase == resource.OpFailed && strings.TrimSpace(in.Error) == "" {
		WriteProblem(w, http.StatusBadRequest, "invalid result", "error: a failed operation says why", reqID)
		return
	}
	if in.JoinToken != "" && !validJoinToken(in.JoinToken) {
		WriteProblem(w, http.StatusBadRequest, "invalid result", fmt.Sprintf("joinToken: at most %d characters, no spaces", maxJoinTokenLen), reqID)
		return
	}
	if in.JoinToken != "" && echoesToken(in, in.JoinToken) {
		// Refused without saying where: the answer mustn't quote it either.
		WriteProblem(w, http.StatusBadRequest, "invalid result", "the result and error may not contain the join token", reqID)
		return
	}
	var forNode string
	var use resource.NodeOperationType
	written := false
	ok := ch.updateOperation(w, r, func(op *resource.NodeOperation) (bool, error) {
		if op.Status.Phase == in.Phase && op.Status.Error == in.Error && maps.Equal(op.Status.Result, in.Result) {
			// The same result again (its answer was lost): done already.
			return false, nil
		}
		if op.Status.Phase != resource.OpClaimed {
			return false, &operationRefusal{fmt.Sprintf("the operation is %s, not Claimed", op.Status.Phase)}
		}
		if err := resource.ValidateOperationReport(op.Spec.Type, in.Result, "", in.Error); err != nil {
			return false, err
		}
		use, forNode = tokenUse(op.Spec.Type), op.Spec.Params["forNode"]
		switch {
		case use == "" && in.JoinToken != "":
			return false, resource.FieldErrors{{Field: "joinToken", Detail: "only a join-token operation hands one over"}}
		case use != "" && in.Phase == resource.OpSucceeded && in.JoinToken == "":
			return false, resource.FieldErrors{{Field: "joinToken", Detail: string(op.Spec.Type) + " succeeds only with the token it made"}}
		case use != "" && in.Phase == resource.OpFailed && in.JoinToken != "":
			return false, resource.FieldErrors{{Field: "joinToken", Detail: "a failed operation hands over no token"}}
		}
		op.Status.Phase, op.Status.FinishedAt = in.Phase, ch.now().UTC()
		op.Status.Result, op.Status.Error = in.Result, in.Error
		written = true
		return true, nil
	})
	if !ok {
		return
	}
	if written && in.JoinToken != "" {
		ch.holdToken(r.Context(), forNode, use, in.JoinToken)
	}
	w.WriteHeader(http.StatusNoContent)
}

// echoesToken reports whether a result quotes the token it hands over.
func echoesToken(in operationResult, token string) bool {
	if strings.Contains(in.Error, token) {
		return true
	}
	for k, v := range in.Result {
		if strings.Contains(k, token) || strings.Contains(v, token) {
			return true
		}
	}
	return false
}

// holdToken keeps a token for forNode's join while that Node is joining;
// otherwise it's dropped (the operation's result stands).
func (ch *agentChannel) holdToken(ctx context.Context, forNode string, use resource.NodeOperationType, token string) {
	n, err := ch.nodes.Nodes.Get(ctx, forNode)
	if err != nil || n.Status.Phase != resource.NodeJoining {
		log.Printf("api: a join token for Node %s was dropped: the Node can't join (%v)", forNode, err)
		return
	}
	ch.tokens.put(forNode, use, token)
}

// validJoinToken: bounded, printable, no spaces.
func validJoinToken(t string) bool {
	if len(t) > maxJoinTokenLen {
		return false
	}
	for _, c := range t {
		if c > unicode.MaxASCII || !unicode.IsPrint(c) || unicode.IsSpace(c) {
			return false
		}
	}
	return true
}

// operationRefusal is a write the operation's phase doesn't allow: 409.
type operationRefusal struct{ detail string }

func (e *operationRefusal) Error() string { return e.detail }

// updateOperation changes {opId} (the Node's own) and writes it when
// change says to, retrying a lost race. It reports whether it succeeded;
// when it didn't, it has answered.
func (ch *agentChannel) updateOperation(w http.ResponseWriter, r *http.Request, change func(*resource.NodeOperation) (bool, error)) bool {
	reqID := audit.RequestIDFrom(r.Context())
	for try := 1; ; try++ {
		op, ok := ch.ownOperation(w, r)
		if !ok {
			return false
		}
		write, err := change(&op)
		if err == nil && write {
			_, err = ch.nodes.Operations.Update(r.Context(), op)
			if errors.Is(err, store.ErrConflict) && try < maxUpdateTries {
				continue
			}
		}
		var refusal *operationRefusal
		var fe resource.FieldErrors
		switch {
		case err == nil:
		case errors.As(err, &refusal):
			WriteProblem(w, http.StatusConflict, "conflict", refusal.detail, reqID)
		case errors.As(err, &fe):
			writeFieldErrors(w, fe, reqID)
		case errors.Is(err, resource.ErrValidation):
			WriteProblem(w, http.StatusBadRequest, "invalid report", err.Error(), reqID)
		default:
			writeStoreErr(w, r, err)
		}
		return err == nil
	}
}
