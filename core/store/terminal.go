package store

import (
	"context"
	"time"
)

// TerminalSession is one terminal in a running instance (spec 035 plan
// decision 15), as it's kept while it's open: what the next start needs to
// end what a crash left behind. Nothing typed or shown is ever kept.
type TerminalSession struct {
	ID          string
	Deployment  string
	Environment string
	Instance    string
	Container   string
	StartedAt   time.Time
	// Who opened it, and through what (core/audit's context). The end's
	// entry is theirs too, whatever ended it.
	Actor, Subject, Interface string
}

// TerminalEnd is how a session ended.
type TerminalEnd struct {
	// Because is the reason, one of core/terminal's.
	Because string
	// ProcessesMayRemain says that what the session started couldn't be
	// ended for certain.
	ProcessesMayRemain bool
}

// TerminalStore keeps the open terminal sessions. A start and an end are each
// one transaction with their entry in the audit log, on the Deployment.
type TerminalStore interface {
	// StartTerminal keeps s and writes the start's entry. The caller is the
	// context's; s's Actor, Subject, Interface and StartedAt are ignored, and
	// the kept ones returned.
	StartTerminal(ctx context.Context, s TerminalSession) (TerminalSession, error)
	// EndTerminal writes the end's entry and forgets the session. One that
	// isn't kept is ErrNotFound, so an end is recorded once.
	EndTerminal(ctx context.Context, id string, end TerminalEnd) error
	// OpenTerminals are the sessions without an end, oldest first.
	OpenTerminals(ctx context.Context) ([]TerminalSession, error)
}
