package api

import (
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// joinTokenTTL is how long a join token waits in memory for the joining
// agent's claim (spec 031 plan decision 7): the bootstrap token itself
// lives 30 minutes on the cluster's side.
const joinTokenTTL = 30 * time.Minute

// maxJoinTokenLen bounds a token an agent hands over; the cluster's are
// about 100 characters.
const maxJoinTokenLen = 512

// joinTokens hands a join token from the operation that made it (on the
// primary) to the joining Node's claim of its join operation, once (plan
// decision 7). Tokens live only here: never in the store, a log line or
// an audit row. A restart loses them, and the join step asks again.
type joinTokens struct {
	now func() time.Time

	mu   sync.Mutex
	held map[joinTokenKey]heldToken
}

// joinTokenKey is the Node that will join and the operation type that
// will use the token: a worker token never serves a control-plane join,
// nor the reverse.
type joinTokenKey struct {
	forNode string
	use     resource.NodeOperationType
}

type heldToken struct {
	value   string
	expires time.Time
}

func newJoinTokens(now func() time.Time) *joinTokens {
	return &joinTokens{now: now, held: map[joinTokenKey]heldToken{}}
}

// tokenUse is the join operation a token-making operation's token is for,
// or "" when op makes none.
func tokenUse(op resource.NodeOperationType) resource.NodeOperationType {
	switch op {
	case resource.OpIssueJoinToken:
		return resource.OpJoinWorker
	case resource.OpReadServerToken:
		return resource.OpJoinServer
	}
	return ""
}

// needsToken reports whether a claim of op hands over a join token.
func needsToken(op resource.NodeOperationType) bool {
	return op == resource.OpJoinWorker || op == resource.OpJoinServer
}

// put holds token for forNode's next use operation, replacing any held.
func (j *joinTokens) put(forNode string, use resource.NodeOperationType, token string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sweepLocked()
	j.held[joinTokenKey{forNode, use}] = heldToken{value: token, expires: j.now().Add(joinTokenTTL)}
}

// take removes and returns forNode's token for use: it's handed over once.
func (j *joinTokens) take(forNode string, use resource.NodeOperationType) (heldToken, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.sweepLocked()
	k := joinTokenKey{forNode, use}
	t, ok := j.held[k]
	delete(j.held, k)
	return t, ok
}

// restore puts back a token taken for a claim that didn't land, with its
// own expiry, unless another has been put since.
func (j *joinTokens) restore(forNode string, use resource.NodeOperationType, t heldToken) {
	j.mu.Lock()
	defer j.mu.Unlock()
	k := joinTokenKey{forNode, use}
	if _, ok := j.held[k]; !ok && j.now().Before(t.expires) {
		j.held[k] = t
	}
}

func (j *joinTokens) sweepLocked() {
	now := j.now()
	for k, t := range j.held {
		if !now.Before(t.expires) {
			delete(j.held, k)
		}
	}
}
