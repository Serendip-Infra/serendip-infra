package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/install"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 034 T014: agents that joined before spec 034 move to TLS, and
// plain HTTP closes once every Node has (plan decision 9).

// joinedBefore joins name over TLS, then forgets its TLS use: a Node whose
// agent joined over plain HTTP before spec 034.
func (w *channelWorld) joinedBefore(t *testing.T, name string) joinAnswer {
	t.Helper()
	a := w.joined(t, name)
	n, err := w.stores.Nodes.Get(context.Background(), a.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	n.Status.AgentTLSSince = time.Time{}
	if _, err := w.stores.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	return a
}

// tlsSince is the Node's recorded first use of TLS.
func (w *channelWorld) tlsSince(t *testing.T, id string) time.Time {
	t.Helper()
	n, err := w.stores.Nodes.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return n.Status.AgentTLSSince
}

func heartbeatPath(id string) string { return "/v1/agent/nodes/" + id + "/heartbeat" }

func TestAgentChannel_EachNodeRecordsItsFirstTLSUse(t *testing.T) {
	w := newChannelWorld(t)
	// A redemption is over TLS: the Node is on TLS from the start.
	fresh := w.joined(t, "fresh")
	if got := w.tlsSince(t, fresh.NodeID); !got.Equal(w.clock) {
		t.Errorf("a redeemed Node's agentTlsSince = %v, want %v", got, w.clock)
	}

	old := w.joinedBefore(t, "old")
	// Plain HTTP records nothing.
	w.clock = w.clock.Add(time.Minute)
	if rec := w.sendPlain(t, old.Credential, http.MethodPost, heartbeatPath(old.NodeID), agentHeartbeat{AgentVersion: "0.31.0"}); rec.Code != http.StatusNoContent {
		t.Fatalf("plain heartbeat = %d %s", rec.Code, rec.Body)
	}
	if got := w.tlsSince(t, old.NodeID); !got.IsZero() {
		t.Fatalf("a plain heartbeat recorded TLS at %v", got)
	}
	// The first heartbeat over TLS records it, even with nothing else
	// changed; later ones keep the first time.
	w.clock = w.clock.Add(time.Minute)
	first := w.clock
	if rec := w.send(t, w.agent, old.Credential, http.MethodPost, heartbeatPath(old.NodeID), agentHeartbeat{AgentVersion: "0.31.0"}); rec.Code != http.StatusNoContent {
		t.Fatalf("TLS heartbeat = %d %s", rec.Code, rec.Body)
	}
	if got := w.tlsSince(t, old.NodeID); !got.Equal(first) {
		t.Fatalf("agentTlsSince after the first TLS heartbeat = %v, want %v", got, first)
	}
	w.clock = w.clock.Add(time.Minute)
	w.send(t, w.agent, old.Credential, http.MethodPost, heartbeatPath(old.NodeID), agentHeartbeat{AgentVersion: "0.34.0"})
	if got := w.tlsSince(t, old.NodeID); !got.Equal(first) {
		t.Errorf("a later heartbeat moved agentTlsSince to %v", got)
	}

	// A report over TLS records it too.
	other := w.joinedBefore(t, "other")
	rep := goodReport
	if rec := w.send(t, w.agent, other.Credential, http.MethodPost, "/v1/agent/nodes/"+other.NodeID+"/report", agentReport{Report: &rep}); rec.Code != http.StatusNoContent {
		t.Fatalf("TLS report = %d %s", rec.Code, rec.Body)
	}
	if got := w.tlsSince(t, other.NodeID); !got.Equal(w.clock) {
		t.Errorf("agentTlsSince after a TLS report = %v, want %v", got, w.clock)
	}
}

// The task's Verify: plain HTTP stays open while one Node hasn't used TLS,
// and is refused, for good, once every Node has.
func TestAgentChannel_PlainHTTPClosesOnceEveryNodeUsedTLS(t *testing.T) {
	w := newChannelWorld(t)
	a, b := w.joinedBefore(t, "a"), w.joinedBefore(t, "b")
	plainOK := func(who joinAnswer) bool {
		t.Helper()
		rec := w.sendPlain(t, who.Credential, http.MethodGet, "/v1/agent/nodes/"+who.NodeID+"/operations", nil)
		switch {
		case rec.Code == http.StatusOK:
			return true
		case rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "no longer serves plain HTTP"):
			return false
		}
		t.Fatalf("plain operations for %s = %d %s", who.Name, rec.Code, rec.Body)
		return false
	}
	tlsHeartbeat := func(who joinAnswer) {
		t.Helper()
		if rec := w.send(t, w.agent, who.Credential, http.MethodPost, heartbeatPath(who.NodeID), agentHeartbeat{AgentVersion: "0.34.0"}); rec.Code != http.StatusNoContent {
			t.Fatalf("TLS heartbeat for %s = %d %s", who.Name, rec.Code, rec.Body)
		}
	}
	if !plainOK(a) || !plainOK(b) {
		t.Fatal("plain HTTP refused before any Node moved")
	}

	// a moves: plain HTTP stays open, for b (and a).
	tlsHeartbeat(a)
	if !plainOK(b) || !plainOK(a) {
		t.Fatal("plain HTTP closed while b hadn't used TLS")
	}
	// c is on plain HTTP and then removed: it no longer holds plain HTTP
	// open, which the next check (within a minute) finds.
	c := w.joinedBefore(t, "c")
	tlsHeartbeat(b)
	if !plainOK(c) {
		t.Fatal("plain HTTP closed while c hadn't used TLS")
	}
	w.setPhase(t, c.NodeID, resource.NodeRemoved)
	tlsHeartbeat(a)
	if w.ch.plain.closed.Load() {
		t.Fatal("checked again within plainRecheck")
	}
	w.clock = w.clock.Add(plainRecheck)
	tlsHeartbeat(a)
	if plainOK(a) || plainOK(b) {
		t.Fatal("plain HTTP still served once every Node with a live credential had used TLS")
	}
	// Over TLS everything is served.
	if rec := w.send(t, w.agent, b.Credential, http.MethodGet, "/v1/agent/nodes/"+b.NodeID+"/operations", nil); rec.Code != http.StatusOK {
		t.Errorf("TLS operations = %d", rec.Code)
	}

	// The closing is audited once, as the call that found nothing left.
	var n int
	var actor string
	if err := w.db.QueryRow(`SELECT COUNT(*), MAX(actor) FROM audit_log WHERE kind = 'AgentChannel'`).Scan(&n, &actor); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor != "node:a" {
		t.Errorf("audit: %d rows, actor %q; want one, node:a's", n, actor)
	}

	// For good: serendipd started again refuses plain HTTP at once, and a
	// Node that later appears on plain HTTP doesn't reopen it.
	again := newAgentChannel(w.db, nil, &AgentChannel{})
	if !again.plain.closed.Load() {
		t.Error("a channel started after the closing serves plain HTTP")
	}
	d := w.joinedBefore(t, "d")
	if plainOK(d) {
		t.Error("a Node on plain HTTP reopened it")
	}
}

func TestAgentChannel_CAForAnAgentMovingToTLS(t *testing.T) {
	w := newChannelWorld(t)
	w.ch.addr = "192.168.1.22:8089"
	a, b := w.joinedBefore(t, "a"), w.joinedBefore(t, "b")
	path := "/v1/agent/nodes/" + a.NodeID + "/ca"

	rec := w.sendPlain(t, a.Credential, http.MethodGet, path, nil)
	var got channelCAAnswer
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("plain GET ca = %d %s", rec.Code, rec.Body)
	}
	wantCA, wantSum, err := install.CACertificate(w.trust.caPEM)
	if err != nil {
		t.Fatal(err)
	}
	if got.Server != "https://192.168.1.22:8089" || got.CA != wantCA || got.CASHA256 != wantSum {
		t.Errorf("answer = %+v; want the channel's address, CA and its SHA-256", got)
	}
	// Asking writes nothing: the Node moves at its first TLS call.
	if since := w.tlsSince(t, a.NodeID); !since.IsZero() {
		t.Errorf("asking for the CA recorded TLS at %v", since)
	}
	// Over TLS too.
	if rec := w.send(t, w.agent, a.Credential, http.MethodGet, path, nil); rec.Code != http.StatusOK {
		t.Errorf("TLS GET ca = %d", rec.Code)
	}

	// Only the Node's own agent, with its credential.
	for _, c := range []struct {
		name  string
		h     http.Handler
		token string
		want  int
	}{
		{"another node's credential", w.agentPlain, b.Credential, http.StatusForbidden},
		{"no credential, plain", w.agentPlain, "", http.StatusForbidden},
		{"an Owner's key, plain", w.agentPlain, "key-owner", http.StatusForbidden},
		{"an Owner's key, TLS", w.agent, "key-owner", http.StatusForbidden},
		{"a made-up node token", w.agentPlain, "snode_bogus", http.StatusUnauthorized},
	} {
		if rec := w.send(t, c.h, c.token, http.MethodGet, path, nil); rec.Code != c.want || strings.Contains(rec.Body.String(), "BEGIN CERTIFICATE") {
			t.Errorf("%s: GET ca = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	// The console's listener doesn't serve it.
	if rec := w.send(t, w.console, a.Credential, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
		t.Errorf("console GET ca = %d, want 404", rec.Code)
	}

	// Nothing to hand out: no address naming a host, or no certificate.
	for _, addr := range []string{"", "0.0.0.0:8089", ":8089"} {
		w.ch.addr = addr
		if rec := w.sendPlain(t, a.Credential, http.MethodGet, path, nil); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("addr %q: GET ca = %d, want 503", addr, rec.Code)
		}
	}
	w.ch.addr, w.trust = "192.168.1.22:8089", nil
	if rec := w.sendPlain(t, a.Credential, http.MethodGet, path, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no certificate: GET ca = %d, want 503", rec.Code)
	}
}

// Agents moving at once: the last first use finds nothing left and closes
// plain HTTP at once, audited exactly once.
func TestAgentChannel_AgentsMovingAtOnceClosePlainHTTPOnce(t *testing.T) {
	w := newChannelWorld(t)
	var nodes []joinAnswer
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		nodes = append(nodes, w.joinedBefore(t, name))
	}
	// One call first, so the policy engine loads the Node Agent assignments
	// the redemptions wrote before the burst: a decision made while another
	// reloads reads the index from before (core/policy's refresh), which
	// would refuse these new assignments.
	if rec := w.sendPlain(t, nodes[0].Credential, http.MethodGet, "/v1/agent/nodes/"+nodes[0].NodeID+"/operations", nil); rec.Code != http.StatusOK {
		t.Fatalf("warm-up = %d %s", rec.Code, rec.Body)
	}
	codes := make(chan int, len(nodes))
	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- w.send(t, w.agent, n.Credential, http.MethodPost, heartbeatPath(n.NodeID), agentHeartbeat{AgentVersion: "0.34.0"}).Code
		}()
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusNoContent {
			t.Errorf("TLS heartbeat = %d", c)
		}
	}
	if !w.ch.plain.closed.Load() {
		t.Fatal("plain HTTP still open once every Node moved")
	}
	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'AgentChannel'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("closing audited %d times (%v), want once", n, err)
	}
}
