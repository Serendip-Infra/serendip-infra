package reconcile

import (
	"sync"
	"time"
)

// NodeHeartbeats is when each Node's agent last called in, kept in
// memory (spec 031 plan decision 13). The agent channel records every
// heartbeat here but writes the Node only when something it reports
// changed, or every HeartbeatPersistEvery, so a 30 s heartbeat doesn't
// write a store row and an audit row each time (RP-178). The Node
// reconciler reads the later of this and the stored time. Safe for
// concurrent use.
type NodeHeartbeats struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// HeartbeatPersistEvery is how stale a Node's stored lastHeartbeat may
// get while its agent keeps calling and nothing else changes.
const HeartbeatPersistEvery = 5 * time.Minute

// NewNodeHeartbeats returns an empty record.
func NewNodeHeartbeats() *NodeHeartbeats {
	return &NodeHeartbeats{last: map[string]time.Time{}}
}

// Seen records a heartbeat from nodeID at t; an earlier t than the one
// held is ignored.
func (h *NodeHeartbeats) Seen(nodeID string, t time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t.After(h.last[nodeID]) {
		h.last[nodeID] = t
	}
}

// Last is nodeID's latest heartbeat since this process started, or the
// zero time and false.
func (h *NodeHeartbeats) Last(nodeID string) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.last[nodeID]
	return t, ok
}

// Forget drops nodeID (a removed or rejected Node).
func (h *NodeHeartbeats) Forget(nodeID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.last, nodeID)
}
