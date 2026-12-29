package audit

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Entry is one audit record as the activity log reads it.
type Entry struct {
	Record
	// Name is the resource's name: as it was in the record, or as it is
	// now when the record doesn't hold it.
	Name string
	// Place is where reading the entry is decided: the resource, or once
	// it's gone the nearest of its recorded owners that still exists, or
	// "/". Kind is what is read there: an Approval is read as its target.
	Place resource.Scope
	// ReadAs is the kind whose read permission shows the entry.
	ReadAs resource.Kind
}

// ActivityQuery is one page of the activity log, newest first.
type ActivityQuery struct {
	// Scopes are the pages to read, merged. The caller has to have a role
	// at each, or above it.
	Scopes []resource.Scope
	// Page is the scope that was asked for, when it's one of Scopes: with
	// IncludeSerendip, Serendip's status writes about it are included. They
	// are on no other page.
	Page resource.Scope
	// From (included) and To (not included) bound the time; zero doesn't.
	From, To time.Time
	Actor    string
	// Interface matches the interface a client declared, too.
	Interface  string
	ActorType  ActorType
	Kind       string
	ResourceID string
	Result     Result
	// IncludeSerendip adds Serendip's own business (Record.Own).
	IncludeSerendip bool
	Limit           int
	// After is the last position the page before looked at.
	After Cursor
	// Allow decides whether an entry is shown. The page is filled past
	// those that aren't.
	Allow func(Entry) (bool, error)
}

// ActivityPage is a page's entries, and where the next one starts: zero at
// the end of the log. A page can hold fewer entries than asked for, or none,
// and still have a next one: how far one page looks is bounded.
type ActivityPage struct {
	Entries []Entry
	Next    Cursor
}

// Cursor is a position in the log: an entry's time as it's stored, and its
// ID. Entries added later are newer than every position already handed out.
type Cursor struct{ At, ID string }

// IsZero says whether c is no position.
func (c Cursor) IsZero() bool { return c == Cursor{} }

// String is c as a client passes it back.
func (c Cursor) String() string {
	if c.IsZero() {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(c.At + " " + c.ID))
}

// ErrCursor is a cursor no page gave.
var ErrCursor = errors.New("not a position a page gave")

// ParseCursor reads what String wrote; "" is the start.
func ParseCursor(s string) (Cursor, error) {
	if s == "" {
		return Cursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return Cursor{}, ErrCursor
	}
	at, id, ok := strings.Cut(string(b), " ")
	if !ok || at == "" || id == "" {
		return Cursor{}, ErrCursor
	}
	return Cursor{At: at, ID: id}, nil
}
