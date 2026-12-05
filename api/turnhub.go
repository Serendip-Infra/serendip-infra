package api

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The turn hub (specs/029-ai-diagnosis plan decision 16): the chat answers
// being written right now, in memory only. A runner's deltas come in
// (POST …/messages/{mid}/deltas on its run session, or in process), are
// masked for Secret values, and fan out to every reader of the answer's
// stream in order. A reader that comes late gets the text so far first.
// The text the readers saw is what's stored when the answer finishes.

const (
	// maxTurns bounds the answers being written at once, across the
	// install.
	maxTurns = 64
	// turnClaimWindow is how long a pending answer waits for its runner
	// to claim it before it fails as noRunner (plan decision 16).
	turnClaimWindow = 60 * time.Second
	// turnLease is how long a claimed answer lives without a call from
	// its runner; each call extends it.
	turnLease = 5 * time.Minute
)

var (
	// errTurnFinished: the answer is done, failed or cancelled.
	errTurnFinished = errors.New("the answer is finished")
	// errAnswerTooLong: the deltas passed resource.MaxAnswerLen.
	errAnswerTooLong = errors.New("an answer is at most 16000 characters")
)

// turnHub is the table of answers being written, by message ID.
type turnHub struct {
	mu    sync.Mutex
	turns map[string]*turn
}

func newTurnHub() *turnHub { return &turnHub{turns: map[string]*turn{}} }

// add registers t, false when the hub is full.
func (h *turnHub) add(t *turn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.turns) >= maxTurns {
		return false
	}
	h.turns[t.message] = t
	return true
}

func (h *turnHub) get(mid string) *turn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.turns[mid]
}

func (h *turnHub) remove(t *turn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.turns[t.message] == t {
		delete(h.turns, t.message)
	}
}

// waiting are the unclaimed answers owner's watcher should take, oldest
// first.
func (h *turnHub) waiting(owner string) []*turn {
	h.mu.Lock()
	var out []*turn
	for _, t := range h.turns {
		if t.owner == owner && t.runner == resource.RunnerWatcher {
			out = append(out, t)
		}
	}
	h.mu.Unlock()
	out = slices.DeleteFunc(out, func(t *turn) bool {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.claimed || t.finished
	})
	slices.SortFunc(out, func(a, b *turn) int { return a.created.Compare(b.created) })
	return out
}

// turn is one answer being written.
type turn struct {
	incident, conversation, message string
	// owner is the conversation's owner (an actor); runner who was chosen
	// to answer (builtIn or watcher).
	owner, runner string
	created       time.Time

	mu       sync.Mutex
	claimed  bool
	session  *runSession
	mask     *runMask
	received int    // characters received, for the answer's limit
	held     string // received text not yet sent: it could begin a value
	sent     string // masked text sent to readers
	changed  chan struct{}
	finished bool // no more text is taken
	done     bool // the stored answer is final
	final    resource.IncidentMessage
	timer    *time.Timer
}

func newTurn(incident, conversation, message, owner, runner string, now time.Time) *turn {
	return &turn{incident: incident, conversation: conversation, message: message, owner: owner, runner: runner,
		created: now, changed: make(chan struct{})}
}

// notify wakes the readers; t.mu is held.
func (t *turn) notify() {
	close(t.changed)
	t.changed = make(chan struct{})
}

// claim marks t claimed, false when it already was or is finished.
func (t *turn) claim() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.claimed || t.finished {
		return false
	}
	t.claimed = true
	return true
}

// hold gives t its session and mask once claimed; false when it finished
// meanwhile, and the session must end.
func (t *turn) hold(s *runSession, m *runMask) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return false
	}
	t.session, t.mask = s, m
	return true
}

// holds says whether s is t's live session.
func (t *turn) holds(s *runSession) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.finished && t.session == s
}

// append takes a delta: it's masked, and what can be sent is sent. Text
// that could still begin a Secret value waits for the next delta.
func (t *turn) append(delta string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return errTurnFinished
	}
	n := utf8.RuneCountInString(delta)
	if t.received+n > resource.MaxAnswerLen {
		return errAnswerTooLong
	}
	t.received += n
	buf := t.held + delta
	c := t.mask.cut(buf)
	if out := t.mask.apply(buf[:c]); out != "" {
		t.sent += out
		t.notify()
	}
	t.held = buf[c:]
	return nil
}

// stop takes no more text and sends what was held; it returns the text
// readers got, and what to release. False when t had already stopped.
func (t *turn) stop() (text string, s *runSession, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return "", nil, false
	}
	t.finished = true
	if t.held != "" {
		t.sent += t.mask.apply(t.held)
		t.held = ""
		t.notify()
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	s, t.session, t.mask = t.session, nil, nil
	return t.sent, s, true
}

// end records the stored answer and ends every reader's stream.
func (t *turn) end(final resource.IncidentMessage) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.final, t.done = final, true
	t.notify()
}

// since is the text after off, whether the answer is final (and its
// stored form), and a channel that closes at the next change.
func (t *turn) since(off int) (string, bool, resource.IncidentMessage, <-chan struct{}) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var delta string
	if off < len(t.sent) {
		delta = t.sent[off:]
	}
	return delta, t.done, t.final, t.changed
}

// arm (re)sets t's timer to call f after d.
func (t *turn) arm(d time.Duration, f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(d, f)
}

// state is t's claim and finish, for the timers.
func (t *turn) state() (claimed, finished bool, s *runSession) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.claimed, t.finished, t.session
}

// hasText says whether the answer has any text that isn't blank.
func (t *turn) hasText() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(t.sent+t.held) != ""
}
