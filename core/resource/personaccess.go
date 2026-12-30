package resource

import "time"

// KindPersonAccess is what Serendip itself holds about one person's sign-ins
// (spec 040 plan decision 4): the identity provider can neither block a
// person nor take back tokens. Its ID is the person's, and it exists only for
// someone who was blocked or signed out everywhere at least once.
const KindPersonAccess Kind = "PersonAccess"

// PersonAccessSpec is changed through reconcile.PersonAccessWriter only.
type PersonAccessSpec struct {
	Blocked bool `json:"blocked"`
	// Removed says that they're blocked because they were removed. Unblocking
	// clears both: a restored backup can bring someone back.
	Removed bool `json:"removed,omitempty"`
	// SignInStamp is what the person's tokens must carry. Signing them out
	// everywhere changes it.
	SignInStamp string `json:"signInStamp,omitempty"`
}

// PersonAccessSignInsEnded is True once the identity provider ended the
// person's sign-ins too, and lets them sign in again. Serendip refuses the
// earlier ones before that.
const PersonAccessSignInsEnded = "SignInsEnded"

// PersonAccessStatus is how far the identity provider has got.
type PersonAccessStatus struct {
	// ObservedStamp is the stamp the condition is about.
	ObservedStamp string `json:"observedStamp,omitempty"`
	// StampedAt is when the provider last had to be given the stamp.
	StampedAt  *time.Time  `json:"stampedAt,omitempty"`
	Conditions []Condition `json:"conditions,omitempty"`
}

// PersonAccess is one person's.
type PersonAccess = Resource[PersonAccessSpec, PersonAccessStatus]
