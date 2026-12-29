package identity

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Person is someone the identity provider holds, as it holds them now.
type Person struct {
	// ID is the subject their tokens carry. It never changes.
	ID string
	// Username is the name they sign in with.
	Username string
	// Name is their full name; may be empty.
	Name  string
	Email string
	// ProviderManaged says the person was themselves given control of the
	// provider, whatever groups they're in. Whoever could sign in as them
	// would control everyone's sign-in.
	ProviderManaged bool
}

// Group is one of the provider's groups. Its name can be used again once
// it's deleted; its ID can't.
type Group struct {
	ID          string
	Name        string
	Description string
	// ProviderManaged says the group's members control the provider itself.
	// It's shown and never changed through Serendip.
	ProviderManaged bool
}

// Page is which part of a list is wanted. A Limit that's 0 or too large is
// the provider's own.
type Page struct {
	Offset int
	Limit  int
}

// Listed is one page of a list. Total counts everything that matches.
// Truncated says the provider holds more than was searched, so Total may be
// too low and a missing entry may still exist.
type Listed[T any] struct {
	Items     []T
	Total     int
	Truncated bool
}

// NewPerson is a person to add. They have no password until they choose one
// through a PasswordLink.
type NewPerson struct {
	Username string
	Name     string
	Email    string
}

// PasswordLink lets whoever opens it choose a person's password, once. It's
// as secret as a password: shown once, never stored or logged.
type PasswordLink struct {
	URL     string
	Expires time.Time
}

// String keeps the link out of a log that prints it by mistake.
func (PasswordLink) String() string { return "[a link to set a password]" }

// PeopleManager is an optional interface of the Identity capability's
// Directory: managing the people in it (ADR 0037). A provider without it has
// its people managed elsewhere.
//
// Everything is written at once and read back. Callers check who may do it
// and record it first; nothing here does. An error wraps ErrUnknownSubject
// for a person who isn't there, ErrInvalidEntry or ErrTaken for values the
// provider can't take, and reconcile.ErrProviderNotReady when the provider
// can't be reached or doesn't answer as it should: a write may then have been
// made, and can be repeated. Repeating an add that was made answers ErrTaken:
// look the person or group up by name then. Errors never contain a link,
// password or token.
type PeopleManager interface {
	// ListPeople lists the people whose username, name or email contains
	// query, ignoring case; an empty query matches everyone.
	ListPeople(ctx context.Context, query string, page Page) (Listed[Person], error)
	GetPerson(ctx context.Context, id string) (Person, error)
	// AddPerson adds a person with no password. If they were made and
	// couldn't be read back, the answer has their ID beside the error.
	AddPerson(ctx context.Context, p NewPerson) (Person, error)
	// PasswordLink makes a link with which the person chooses a password. An
	// earlier one stops working. The password they have works until then.
	PasswordLink(ctx context.Context, id string) (PasswordLink, error)
	// EndSignIns ends the person's browser sign-ins at the provider. Tokens
	// they already hold aren't touched.
	EndSignIns(ctx context.Context, id string) error
	// StampSignIns has the tokens of every later sign-in of the person carry
	// stamp (Principal.SignInStamp), and answers whether that had to be
	// changed. Tokens they already hold keep theirs, also when renewed.
	StampSignIns(ctx context.Context, id, stamp string) (changed bool, err error)
	// RemovePerson removes the person, and answers nil once they're gone,
	// also when they already were.
	RemovePerson(ctx context.Context, id string) error
	// SetOwnPassword changes the password of the person whose access token
	// this is. The caller has checked the old one. A token that's refused
	// yields ErrInvalidCredential.
	SetOwnPassword(ctx context.Context, accessToken string, password []byte) error
}

// GroupManager is PeopleManager's counterpart for groups, with the same
// rules. An error wraps ErrUnknownGroup for a group that isn't there, and
// ErrProviderManaged for a change to one that controls the provider.
type GroupManager interface {
	// ListGroups lists the groups whose name contains query, ignoring case.
	ListGroups(ctx context.Context, query string, page Page) (Listed[Group], error)
	GetGroup(ctx context.Context, id string) (Group, error)
	// GroupsOfPerson lists every group the person is directly in. It's all
	// of them or an error, never a part.
	GroupsOfPerson(ctx context.Context, person string) ([]Group, error)
	// GroupReach answers the IDs of the group and of every group around it:
	// whose roles its members get. It's all of them or an error.
	GroupReach(ctx context.Context, id string) ([]string, error)
	// GroupMembers lists the people directly in the group: their IDs and
	// usernames. Members that aren't people are left out.
	GroupMembers(ctx context.Context, id string, page Page) (Listed[DirectoryEntry], error)
	// AddGroup adds an empty group. As AddPerson, it may answer the ID
	// beside an error.
	AddGroup(ctx context.Context, name, description string) (Group, error)
	DescribeGroup(ctx context.Context, id, description string) (Group, error)
	// RemoveGroup removes the group, and answers nil once it's gone, also
	// when it already was. Its members stay.
	RemoveGroup(ctx context.Context, id string) error
	// AddMember and RemoveMember change nothing when it's already so.
	AddMember(ctx context.Context, group, person string) error
	RemoveMember(ctx context.Context, group, person string) error
}

var (
	// ErrInvalidEntry is wrapped by a person's or group's values that break
	// the rules.
	ErrInvalidEntry = errors.New("identity: invalid value")
	// ErrTaken is wrapped when a username, email or group name is in use.
	ErrTaken = errors.New("identity: already in use")
	// ErrUnknownGroup is wrapped for a group the provider doesn't hold.
	ErrUnknownGroup = errors.New("identity: no such group in the directory")
	// ErrProviderManaged is wrapped by a refusal to change a group that
	// controls the provider.
	ErrProviderManaged = errors.New("identity: the group controls the identity provider, so it can't be changed here")
)

// The longest values, in characters.
const (
	PersonNameMax       = 100
	EmailMax            = 254
	GroupNameMax        = 64
	GroupDescriptionMax = 256
)

// Validate checks a person to add. The username follows the first
// administrator's rules.
func (p NewPerson) Validate() error {
	if why := usernameProblem(p.Username); why != "" {
		return fmt.Errorf("%w: %s", ErrInvalidEntry, why)
	}
	if a, err := mail.ParseAddress(p.Email); err != nil || a.Address != p.Email || len(p.Email) > EmailMax {
		return fmt.Errorf("%w: the email isn't an address like ann@example.com", ErrInvalidEntry)
	}
	return checkText("name", p.Name, PersonNameMax)
}

// ValidateGroup checks a group's name and description.
func ValidateGroup(name, description string) error {
	if name == "" {
		return fmt.Errorf("%w: the group needs a name", ErrInvalidEntry)
	}
	if err := checkText("group's name", name, GroupNameMax); err != nil {
		return err
	}
	return checkText("description", description, GroupDescriptionMax)
}

// checkText refuses what could pass for something else on a page: characters
// that don't show, and spaces at the ends.
func checkText(what, s string, most int) error {
	if !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return fmt.Errorf("%w: the %s holds a character that doesn't show", ErrInvalidEntry, what)
	}
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("%w: the %s starts or ends with a space", ErrInvalidEntry, what)
	}
	if utf8.RuneCountInString(s) > most {
		return fmt.Errorf("%w: the %s may be at most %d characters", ErrInvalidEntry, what, most)
	}
	return nil
}
