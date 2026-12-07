package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"
)

// KindJoinInvitation is a one-time, expiring code that lets one machine
// ask to join (spec 031 plan decision 2). Azure: Arc's onboarding script,
// run with a service principal holding the Azure Connected Machine
// Onboarding role.
const KindJoinInvitation Kind = "JoinInvitation"

const (
	// DefaultInvitationTTL is how long an invitation lasts when its
	// creator doesn't say.
	DefaultInvitationTTL = time.Hour
	// MaxInvitationTTL bounds an invitation's life: a code on the wire
	// should be short-lived.
	MaxInvitationTTL = 24 * time.Hour
	// MaxInvitationNoteLen bounds the note.
	MaxInvitationNoteLen = 256
)

// JoinInvitationSpec is what its creator chose.
type JoinInvitationSpec struct {
	ExpiresAt time.Time `json:"expiresAt"`
	// Role is the role its creator expects, shown to the approver. The
	// approval decides.
	Role NodeRole `json:"role,omitempty"`
	Note string   `json:"note,omitempty"`
}

// InvitationPhase is where an invitation is.
type InvitationPhase string

const (
	InvitationActive  InvitationPhase = "Active"
	InvitationUsed    InvitationPhase = "Used"
	InvitationExpired InvitationPhase = "Expired"
	InvitationRevoked InvitationPhase = "Revoked"
)

// JoinInvitationStatus is recorded by the server. The code itself is
// returned once, when the invitation is created, and never stored: only
// its SHA-256.
type JoinInvitationStatus struct {
	Status
	Phase InvitationPhase `json:"phase"`
	// CodeHash is the hex SHA-256 of the code. Stored, but the API
	// leaves it out of every answer.
	CodeHash string    `json:"codeHash,omitempty"`
	UsedBy   string    `json:"usedBy,omitempty"` // the Node it created
	UsedAt   time.Time `json:"usedAt,omitzero"`
}

type JoinInvitation = Resource[JoinInvitationSpec, JoinInvitationStatus]

// MaxInvitationCodeLen bounds a code a machine presents; a real one is
// far shorter.
const MaxInvitationCodeLen = 256

// InvitationCodeHash is the hex SHA-256 of an invitation's code: the
// only form the store keeps, and how a redeemed code is found.
func InvitationCodeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// JoinInvitationKey is the JoinInvitation store's unique key: its code's
// hash. Two invitations never share a code, and a redeemed code is found
// through the key's index rather than by reading every invitation.
func JoinInvitationKey(i JoinInvitation) string { return i.Status.CodeHash }

// invitationMoves are the legal phase changes; all but Active are final.
var invitationMoves = map[InvitationPhase][]InvitationPhase{
	InvitationActive: {InvitationUsed, InvitationExpired, InvitationRevoked},
}

// InvitationTransition checks a phase change, so a used, expired or
// revoked invitation can never be used again.
func InvitationTransition(from, to InvitationPhase) error {
	if slices.Contains(invitationMoves[from], to) {
		return nil
	}
	return invalid("an invitation can't move from %q to %q", from, to)
}

// ValidateJoinInvitation checks a new invitation at now.
func ValidateJoinInvitation(m Metadata, s JoinInvitationSpec, now time.Time) error {
	if len(m.OwnerRefs) != 0 {
		return invalid("metadata.ownerRefs: an invitation belongs to the platform (no owner)")
	}
	if !s.ExpiresAt.After(now) {
		return invalid("expiresAt: must be in the future")
	}
	if s.ExpiresAt.Sub(now) > MaxInvitationTTL {
		return invalid("expiresAt: at most %s from now", MaxInvitationTTL)
	}
	if s.Role != "" && !s.Role.Valid() {
		return invalid("role: controlPlane or worker")
	}
	if !validText(s.Note, MaxInvitationNoteLen) {
		return invalid("note: at most %d characters, no control characters", MaxInvitationNoteLen)
	}
	return nil
}

// InvitationUnusable says why an invitation can't be redeemed at now, or
// "" when it can: "used", "expired" or "revoked".
func InvitationUnusable(spec JoinInvitationSpec, phase InvitationPhase, now time.Time) string {
	switch {
	case phase == InvitationUsed:
		return "used"
	case phase == InvitationRevoked:
		return "revoked"
	case phase == InvitationExpired || !now.Before(spec.ExpiresAt):
		return "expired"
	}
	return ""
}
