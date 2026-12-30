package resource

import "strings"

// People, groups and memberships live in the identity provider, not here
// (ADR 0037). These kinds name them in the audit log and in the Approval that
// removes one. None is a stored resource.
const (
	KindPerson Kind = "Person"
	KindGroup  Kind = "Group"
	// KindGroupMembership is one person directly in one group; its ID is
	// MembershipID's.
	KindGroupMembership Kind = "GroupMembership"
)

// PersonEntry is what the audit log says of a person: never their email.
type PersonEntry struct {
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
}

// GroupEntry is what the audit log says of a group, beside its name.
type GroupEntry struct {
	Description string `json:"description,omitempty"`
}

// MembershipEntry is what the audit log says of a membership: both IDs.
type MembershipEntry struct {
	Group  string `json:"group"`
	Person string `json:"person"`
}

// MembershipID names a person's membership of a group.
func MembershipID(group, person string) string { return group + ":" + person }

// SplitMembershipID is MembershipID's reverse.
func SplitMembershipID(id string) (group, person string, ok bool) {
	group, person, ok = strings.Cut(id, ":")
	return group, person, ok && group != "" && person != "" && !strings.Contains(person, ":")
}

// ValidDirectoryID reports whether id can name a person or a group: one path
// segment, without the ":" that MembershipID joins two with.
func ValidDirectoryID(id string) bool { return validRefID(id) && !strings.Contains(id, ":") }
