package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Terminals is store.TerminalStore over terminal_sessions (migration 0026).
type Terminals struct{ db *sql.DB }

// NewTerminals returns the open terminal sessions' store on db.
func NewTerminals(db *sql.DB) *Terminals { return &Terminals{db: db} }

var _ store.TerminalStore = (*Terminals)(nil)

// terminalNote is what an audit row says of a session. audit's shown fields
// name what activity shows of it.
type terminalNote struct {
	Terminal terminalNoteFields `json:"terminal"`
}

type terminalNoteFields struct {
	Session            string `json:"session"`
	Instance           string `json:"instance"`
	Container          string `json:"container"`
	EndedBecause       string `json:"endedBecause,omitempty"`
	Seconds            *int64 `json:"seconds,omitempty"`
	ProcessesMayRemain bool   `json:"processesMayRemain,omitempty"`
}

const terminalColumns = `id, deployment, environment, instance, container, actor, subject, interface, started_at`

func scanTerminal(row interface{ Scan(...any) error }) (store.TerminalSession, error) {
	var s store.TerminalSession
	var at string
	if err := row.Scan(&s.ID, &s.Deployment, &s.Environment, &s.Instance, &s.Container, &s.Actor, &s.Subject, &s.Interface, &at); err != nil {
		return s, err
	}
	var err error
	s.StartedAt, err = time.Parse(parseLayout, at)
	return s, err
}

// StartTerminal keeps s and writes its entry (store.TerminalStore).
func (t *Terminals) StartTerminal(ctx context.Context, s store.TerminalSession) (store.TerminalSession, error) {
	fail := func(err error) (store.TerminalSession, error) {
		return store.TerminalSession{}, fmt.Errorf("sqlite: record a terminal's start: %w", err)
	}
	if s.ID == "" || s.Deployment == "" || s.Environment == "" || s.Instance == "" || s.Container == "" {
		return fail(errors.New("it needs an ID, a Deployment, an Environment, an instance and a container"))
	}
	s.Actor, s.Subject, s.Interface, s.StartedAt = audit.ActorFrom(ctx), audit.SubjectFrom(ctx), audit.InterfaceFrom(ctx), time.Now().UTC()
	after, err := json.Marshal(terminalNote{terminalNoteFields{Session: s.ID, Instance: s.Instance, Container: s.Container}})
	if err != nil {
		return fail(err)
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO terminal_sessions (`+terminalColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Deployment, s.Environment, s.Instance, s.Container, s.Actor, s.Subject, s.Interface, s.StartedAt.Format(timeLayout)); err != nil {
		return fail(err)
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: s.Actor, Interface: s.Interface, Kind: string(resource.KindDeployment), ResourceID: s.Deployment,
		After: after, At: s.StartedAt, Verb: audit.VerbSession, Result: audit.ResultDone,
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: s.Subject, ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return s, nil
}

// EndTerminal writes the end's entry, by whoever opened the session, and
// forgets it (store.TerminalStore).
func (t *Terminals) EndTerminal(ctx context.Context, sessionID string, end store.TerminalEnd) error {
	fail := func(err error) error { return fmt.Errorf("sqlite: record a terminal's end: %w", err) }
	if end.Because == "" {
		return fail(errors.New("it needs a reason"))
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	s, err := scanTerminal(tx.QueryRowContext(ctx, `DELETE FROM terminal_sessions WHERE id = ? RETURNING `+terminalColumns, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return fail(store.ErrNotFound)
	}
	if err != nil {
		return fail(err)
	}
	now := time.Now().UTC()
	seconds := max(0, int64(now.Sub(s.StartedAt)/time.Second))
	note := terminalNoteFields{Session: s.ID, Instance: s.Instance, Container: s.Container}
	before, err := json.Marshal(terminalNote{note})
	if err != nil {
		return fail(err)
	}
	note.EndedBecause, note.Seconds, note.ProcessesMayRemain = end.Because, &seconds, end.ProcessesMayRemain
	after, err := json.Marshal(terminalNote{note})
	if err != nil {
		return fail(err)
	}
	if err := writeAudit(ctx, tx, audit.Record{
		ID: id.New(), Actor: s.Actor, Interface: s.Interface, Kind: string(resource.KindDeployment), ResourceID: s.Deployment,
		Before: before, After: after, At: now, Verb: audit.VerbSession, Result: audit.ResultDone, ActorSubject: s.Subject,
	}); err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return nil
}

// OpenTerminals are the sessions without an end (store.TerminalStore).
func (t *Terminals) OpenTerminals(ctx context.Context) ([]store.TerminalSession, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT `+terminalColumns+` FROM terminal_sessions ORDER BY started_at, id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: open terminals: %w", err)
	}
	defer rows.Close()
	var out []store.TerminalSession
	for rows.Next() {
		s, err := scanTerminal(rows)
		if err != nil {
			return nil, fmt.Errorf("sqlite: open terminals: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
