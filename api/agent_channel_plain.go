package api

import (
	"context"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/install"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Moving agents that joined before spec 034 to TLS (plan decision 9,
// T014). Such an agent speaks plain HTTP, which the channel serves only for
// its own node routes with its credential (plainServed). A new agent build
// asks GET /v1/agent/nodes/{id}/ca with that credential, keeps the CA, and
// moves to https://. Each Node records its first use of TLS
// (status.agentTlsSince, written with a heartbeat or report); once every
// Node with a live credential has, plain HTTP is refused for good
// (sqlite.ClosePlainAgentChannel, audited) and serendipd's log says so.

// plainRecheck spaces the checks for whether plain HTTP can close, made
// on a TLS heartbeat while it's open: a Node that spoke plain HTTP may
// have been removed meanwhile. A Node's first TLS use checks at once.
const plainRecheck = time.Minute

// plainLogEvery repeats the log line naming the Nodes that keep plain HTTP
// open when the list hasn't changed: a machine switched off and never
// removed keeps it open for good.
const plainLogEvery = 24 * time.Hour

// plainHTTP is whether the channel still serves plain HTTP.
type plainHTTP struct {
	closed atomic.Bool
	// mu is held by the check running; a Node's first TLS use waits for it,
	// any other call skips its own. It guards the rest.
	mu      sync.Mutex
	checked time.Time
	// logged and loggedAt are the Nodes last named as keeping plain HTTP
	// open, and when.
	logged   string
	loggedAt time.Time
}

// loadPlain reads whether plain HTTP closed earlier. A read that fails
// leaves it open (as before spec 034 T014): the next check reads it again
// and closes it.
func (ch *agentChannel) loadPlain() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	at, err := sqlite.PlainAgentChannelClosed(ctx, ch.db)
	if err != nil {
		log.Printf("api: the agent channel's plain HTTP state couldn't be read (served until the next check): %v", err)
		return
	}
	ch.plain.closed.Store(!at.IsZero())
}

// noteTLS records on n that its agent reached the channel over TLS, the
// first time it does; it reports whether this was that first time.
func noteTLS(r *http.Request, n *resource.Node, now time.Time) bool {
	if r.TLS == nil || !n.Status.AgentTLSSince.IsZero() {
		return false
	}
	n.Status.AgentTLSSince = now
	return true
}

// closePlainOnceDone closes plain HTTP once no Node needs it, checked
// once a call over TLS has written its Node, before the call is answered:
// at once on a Node's first TLS use, otherwise at most every plainRecheck.
// The closing is audited as the caller's (the Node whose call found
// nothing left on plain HTTP). While plain HTTP stays open, the Nodes
// keeping it open are logged when that list changes, and daily.
func (ch *agentChannel) closePlainOnceDone(r *http.Request, first bool) {
	if r.TLS == nil || ch.plain.closed.Load() {
		return
	}
	// A first use waits for a check running now, which may have read the
	// store before this Node's write: it checks again after. Others skip.
	if first {
		ch.plain.mu.Lock()
	} else if !ch.plain.mu.TryLock() {
		return
	}
	defer ch.plain.mu.Unlock()
	if ch.plain.closed.Load() {
		return
	}
	now := ch.now().UTC()
	if !first && now.Sub(ch.plain.checked) < plainRecheck {
		return
	}
	ch.plain.checked = now
	// The call's identity stays on the closing's audit row, but an agent
	// that hangs up after its heartbeat doesn't cancel it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	at, left, err := sqlite.ClosePlainAgentChannel(ctx, ch.db, now)
	reqID := audit.RequestIDFrom(r.Context())
	switch {
	case err != nil:
		log.Printf("api: whether the agent channel can stop serving plain HTTP wasn't checked (request %s): %v", reqID, err)
	case at.IsZero():
		if names := strings.Join(left, ", "); names != ch.plain.logged || now.Sub(ch.plain.loggedAt) >= plainLogEvery {
			ch.plain.logged, ch.plain.loggedAt = names, now
			log.Printf("api: the agent channel still serves plain HTTP for agents that haven't moved to TLS: %s "+
				"(`serendip node list` shows each as plain; a machine that's gone for good is removed through Serendip)", names)
		}
	default:
		ch.plain.closed.Store(true)
		log.Printf("api: the agent channel no longer serves plain HTTP, for good: every Node with an agent has used TLS (since %s; request %s)",
			at.Format(time.RFC3339), reqID)
	}
}

// channelCAAnswer is GET /v1/agent/nodes/{id}/ca's answer: the channel's
// https:// address and the internal CA its certificate chains to.
type channelCAAnswer struct {
	Server   string `json:"server"`
	CA       string `json:"ca"`
	CASHA256 string `json:"caSha256"`
}

// channelCA is GET /v1/agent/nodes/{id}/ca: what an agent that joined over
// plain HTTP needs to move to TLS. Over plain HTTP it's a trust on first
// use, authenticated by the node's credential (RP-305): the agent trusts
// this CA alone from then on, and moves only once a call over TLS with it
// has passed.
func (ch *agentChannel) channelCA(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	server, ok := channelServer(ch.addr)
	if !ok {
		WriteProblem(w, http.StatusServiceUnavailable, "not serving TLS", "the agent channel's address names no host its certificate can name: set SERENDIP_AGENT_ADDR on serendipd", reqID)
		return
	}
	trust, ok := ch.trust()
	if !ok {
		WriteProblem(w, http.StatusServiceUnavailable, "not serving TLS", "the agent channel has no certificate to serve yet; GET /v1/readiness says why", reqID)
		return
	}
	ca, sum, err := install.CACertificate(trust.CA)
	if err != nil {
		log.Printf("api: the agent channel's CA (request %s): %v", reqID, err)
		WriteProblem(w, http.StatusServiceUnavailable, "not serving TLS", "the agent channel's CA can't be read; serendipd's log says why", reqID)
		return
	}
	writeJSON(w, http.StatusOK, channelCAAnswer{Server: server, CA: ca, CASHA256: sum})
}

// channelServer is the channel's https:// address from its configured
// host:port, false when that names no host a machine reaches (the
// channel's certificate names the host).
func channelServer(addr string) (string, bool) {
	host, _, err := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	if err != nil || host == "" || (ip != nil && ip.IsUnspecified()) || install.CheckServer("https://"+addr) != nil {
		return "", false
	}
	return "https://" + addr, true
}
