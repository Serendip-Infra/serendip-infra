package resource

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

// KindApproval is the record of one destructive action (constitution rule
// 5, spec 019): what was asked, who asked, what it would remove, who or
// what decided, and how execution went. Every delete writes one; policy
// decides it instantly when the actor's role allows the action, and only a
// "needs approval" decision waits for a person.
const KindApproval Kind = "Approval"

// ApprovalTTL is how long a pending approval waits for a decision before
// it expires.
const ApprovalTTL = 24 * time.Hour

// ApprovalVerb is the action an approval is for: a destructive one
// (constitution 5), or one a person must always allow (spec 031: a
// machine joining, a topology plan).
type ApprovalVerb string

const (
	ApprovalVerbDelete ApprovalVerb = "delete"
	// ApprovalVerbJoin lets a Node that asked to join do so, in the role
	// and on the address the approval names (spec 031).
	ApprovalVerbJoin ApprovalVerb = "join"
	// ApprovalVerbDrain moves every pod off a Node.
	ApprovalVerbDrain ApprovalVerb = "drain"
	// ApprovalVerbRemove takes a Node out of the cluster and uninstalls
	// the cluster from its machine.
	ApprovalVerbRemove ApprovalVerb = "remove"
	// ApprovalVerbApply runs a TopologyPlan.
	ApprovalVerbApply ApprovalVerb = "apply"
	// ApprovalVerbStop stops a Deployment's app for a backup (spec 032).
	// Only the server writes one, decided by policy as the backup's own
	// request was; it isn't in approvalVerbTargets, so nobody can ask for
	// it on its own.
	ApprovalVerbStop ApprovalVerb = "stop"
	// ApprovalVerbRestore replaces a Volume's data with a backup's
	// (spec 032).
	ApprovalVerbRestore ApprovalVerb = "restore"
)

// approvalVerbTargets are the kinds each verb other than delete may
// target. Delete targets any deletable kind.
var approvalVerbTargets = map[ApprovalVerb]Kind{
	ApprovalVerbJoin:    KindNode,
	ApprovalVerbDrain:   KindNode,
	ApprovalVerbRemove:  KindNode,
	ApprovalVerbApply:   KindTopologyPlan,
	ApprovalVerbRestore: KindVolume,
}

// MaxAcknowledgedVolumes bounds a remove's acknowledged volumes.
const MaxAcknowledgedVolumes = 100

// ApprovalPhase is where an approval is in its lifecycle.
type ApprovalPhase string

const (
	ApprovalPending  ApprovalPhase = "Pending"
	ApprovalApproved ApprovalPhase = "Approved"
	ApprovalRejected ApprovalPhase = "Rejected"
	ApprovalExpired  ApprovalPhase = "Expired"
	ApprovalExecuted ApprovalPhase = "Executed"
	ApprovalFailed   ApprovalPhase = "Failed"
)

// Condition types an approval reports (spec 019 plan.md decision 10).
const (
	ApprovalConditionDecided   = "Decided"
	ApprovalConditionExecuted  = "Executed"
	ApprovalConditionCleanedUp = "CleanedUp"
	ApprovalConditionVerified  = "Verified"
)

// ApprovalAction is what an approval asks to do. Target references the
// resource by kind and ID, like a role assignment's scope; it is never
// "/".
type ApprovalAction struct {
	Verb    ApprovalVerb `json:"verb"`
	Target  Scope        `json:"target"`
	Cascade bool         `json:"cascade,omitempty"`
	// Role and Address are a join's: what the Node joins as, and the
	// address the cluster reaches it on.
	Role    NodeRole `json:"role,omitempty"`
	Address string   `json:"address,omitempty"`
	// AcknowledgeVolumes are a remove's: the volumes on the Node whose
	// data the requester accepts losing, by the volume's name (unique in
	// the cluster, unlike a claim's).
	AcknowledgeVolumes []string `json:"acknowledgeVolumes,omitempty"`
	// RecoveryPoint is a restore's: the backup whose files replace the
	// Volume's.
	RecoveryPoint string `json:"recoveryPoint,omitempty"`
}

// Equal reports whether a and b ask for the same action: one open
// approval per action.
func (a ApprovalAction) Equal(b ApprovalAction) bool {
	return a.Verb == b.Verb && a.Target == b.Target && a.Cascade == b.Cascade &&
		a.Role == b.Role && a.Address == b.Address && a.RecoveryPoint == b.RecoveryPoint && slices.Equal(a.AcknowledgeVolumes, b.AcknowledgeVolumes)
}

// ApprovalSpec is everything a client says about an approval. The rest is
// status, recorded by the server.
type ApprovalSpec struct {
	Action ApprovalAction `json:"action"`
	// Reason is free text. Required when the request waits for a person;
	// optional when policy approves it.
	Reason string `json:"reason,omitempty"`
}

// ApprovalActor is who requested or decided: the audit actor, plus the
// principal behind it when there is one (a server-side actor, such as
// start-up's key revocation, has none).
type ApprovalActor struct {
	Actor     string        `json:"actor"`
	Principal *PrincipalRef `json:"principal,omitempty"`
	// Subject is the identity provider's subject for a person.
	Subject string `json:"subject,omitempty"`
	// Sponsor is the person accountable for an agent.
	Sponsor string `json:"sponsor,omitempty"`
}

// ApprovalRef is one resource an approval removes: the target first, then
// everything a cascade takes with it.
type ApprovalRef struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// LastSpec is the resource's spec as it was deleted: the input its
	// kind's clean-up needs once the record is gone (a Secret's value
	// lives at its path). Set by the store when it deletes; never returned
	// by the API.
	LastSpec json.RawMessage `json:"lastSpec,omitempty"`
	// PrincipalID is the workload principal the resource held as it was
	// deleted (a Deployment's identity, spec 036): its clean-up removes
	// what the identity was given, and the ID lived in its status. Set by
	// the store; never returned by the API.
	PrincipalID string `json:"principalId,omitempty"`
	// CleanedUp is set once the clean-up for this ref's kind succeeded.
	// Kinds without a clean-up never set it.
	CleanedUp bool `json:"cleanedUp,omitempty"`
}

// Scope returns the ref as a scope.
func (r ApprovalRef) Scope() Scope { return Scope{Kind: r.Kind, ID: r.ID} }

// ApprovalDecision is how an approval was decided. ByPolicy is true when
// the requester's own role allowed the action; otherwise By is the person
// or API key who approved or rejected it.
type ApprovalDecision struct {
	ByPolicy bool           `json:"byPolicy,omitempty"`
	By       *ApprovalActor `json:"by,omitempty"`
	At       time.Time      `json:"at"`
	Comment  string         `json:"comment,omitempty"`
	// Evidence is the policy decision that allowed the decider: the roles,
	// assignments and scopes, as recorded in audit.
	Evidence string `json:"evidence,omitempty"`
}

// ApprovalStatus is recorded by the server and never taken from a client.
type ApprovalStatus struct {
	Status
	Phase       ApprovalPhase `json:"phase"`
	RequestedBy ApprovalActor `json:"requestedBy"`
	RequestedAt time.Time     `json:"requestedAt"`
	// ExpiresAt is set only while a decision is awaited.
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
	// RequestDecision is the policy decision when the request was made:
	// "allow: …" or "needsApproval: …".
	RequestDecision string `json:"requestDecision,omitempty"`
	// TargetName and TargetVersion are the target as reviewed. Execution
	// refuses a target whose version has moved on.
	TargetName    string `json:"targetName,omitempty"`
	TargetVersion int64  `json:"targetVersion,omitempty"`
	// OwnerChain is the target's owners, nearest first, as of the request.
	// Once the target is gone, reading the approval is decided at the
	// first of them that still exists.
	OwnerChain []Scope `json:"ownerChain,omitempty"`
	// BlastRadius is everything the action removes, the target first. At
	// request time it's what the action would remove; after execution it's
	// what it did remove.
	BlastRadius []ApprovalRef `json:"blastRadius,omitempty"`
	// Preview is what a join, drain, remove or plan apply would do, as of
	// the request (spec 031 plan decision 12). The server writes it.
	Preview    *ApprovalPreview  `json:"preview,omitempty"`
	Decision   *ApprovalDecision `json:"decision,omitempty"`
	ExecutedAt time.Time         `json:"executedAt,omitzero"`
	// Settled is set once nothing more will happen to the approval:
	// rejected, expired or failed, or executed, cleaned up and verified.
	// The reconciler only revisits unsettled approvals (spec 019 T007a).
	Settled bool `json:"settled,omitempty"`
}

type Approval = Resource[ApprovalSpec, ApprovalStatus]

// ApprovalPreview is a node verb's or plan apply's effect, shown to whoever
// decides: a delete shows its blast radius instead.
type ApprovalPreview struct {
	// Consequence is what the action does to the cluster's control plane.
	Consequence string `json:"consequence,omitempty"`
	// ControlPlaneMembers is how many control-plane members the cluster
	// has after the action, and their FaultTolerance how many of them it
	// survives losing.
	ControlPlaneMembers *int `json:"controlPlaneMembers,omitempty"`
	FaultTolerance      *int `json:"faultTolerance,omitempty"`
	// Pods are the pods a drain or remove evicts, as namespace/name.
	Pods []string `json:"pods,omitempty"`
	// Volumes are the bound volumes whose data lives only on the Node:
	// a remove loses them.
	Volumes []string `json:"volumes,omitempty"`
	// AppVolumes are the apps' volumes whose data lives only on the Node,
	// for a drain too: it leaves their pods where they are (spec 032). A
	// reader who may not read one sees only its Volume.
	AppVolumes []ApprovalVolume `json:"appVolumes,omitempty"`
	// Restore is what a restore puts in the Volume's place.
	Restore *ApprovalRestore `json:"restore,omitempty"`
	// Steps is how many steps an applied plan runs.
	Steps int `json:"steps,omitempty"`
	// Unknown names what couldn't be read for the preview.
	Unknown []string `json:"unknown,omitempty"`
}

// ApprovalRestore is the backup a restore uses and what it does to the
// Volume, as of the request. A reader who may not read the backup sees only
// its ID.
type ApprovalRestore struct {
	RecoveryPoint ApprovalVolRef `json:"recoveryPoint"`
	// TakenAt is when the backup's copy began: anything written since is
	// lost.
	TakenAt   *time.Time `json:"takenAt,omitempty"`
	SizeBytes int64      `json:"sizeBytes,omitempty"`
	Files     int64      `json:"files,omitempty"`
	// Consistent is false for a backup that may hold files caught
	// half-written.
	Consistent *bool `json:"consistent,omitempty"`
	// OtherVolume is true when the backup is another Volume's.
	OtherVolume bool `json:"otherVolume,omitempty"`
	// RestartsApp is true when an app uses the Volume: it stops, and starts
	// with the restored files.
	RestartsApp bool `json:"restartsApp,omitempty"`
	// LastBackup is when the data being replaced was last backed up. nil:
	// never.
	LastBackup *time.Time `json:"lastBackup,omitempty"`
}

// ApprovalVolume is an app's volume a drain or remove affects, as of the
// request.
type ApprovalVolume struct {
	// ID is the Volume's, and Volume the cluster's name for its storage,
	// which a remove's acknowledgeVolumes uses.
	ID     string `json:"id,omitempty"`
	Volume string `json:"volume"`
	// Name is the volume's name on its Component.
	Name        string         `json:"name,omitempty"`
	Component   ApprovalVolRef `json:"component,omitzero"`
	Environment ApprovalVolRef `json:"environment,omitzero"`
	// LastBackup is when its last good backup was taken. nil: never.
	LastBackup *time.Time `json:"lastBackup,omitempty"`
}

// ApprovalVolRef names a resource an ApprovalVolume belongs to. Name is
// empty when the resource is gone, or the reader may not read it.
type ApprovalVolRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// String says whose volume it is and what backs it up.
func (v ApprovalVolume) String() string {
	backup := "never backed up"
	if v.LastBackup != nil {
		backup = "last backed up " + v.LastBackup.UTC().Format("2006-01-02 15:04 UTC")
	}
	return fmt.Sprintf("%s is volume %s of %s in %s, %s", v.Volume, v.Name, cmp.Or(v.Component.Name, v.Component.ID), cmp.Or(v.Environment.Name, v.Environment.ID), backup)
}

// approvalMoves are the legal phase transitions. Rejected, Expired,
// Executed and Failed are terminal.
var approvalMoves = map[ApprovalPhase][]ApprovalPhase{
	ApprovalPending:  {ApprovalApproved, ApprovalRejected, ApprovalExpired},
	ApprovalApproved: {ApprovalExecuted, ApprovalFailed},
}

// ApprovalTransition checks a phase change. Every writer of an approval's
// phase goes through it, so a decided approval can never be moved back
// or decided again.
func ApprovalTransition(from, to ApprovalPhase) error {
	if slices.Contains(approvalMoves[from], to) {
		return nil
	}
	return fmt.Errorf("%w: an approval can't move from %q to %q", ErrValidation, from, to)
}

// Terminal reports whether nothing more will happen to an approval in
// phase p, apart from an executed one's clean-up and verification.
func (p ApprovalPhase) Terminal() bool {
	_, moves := approvalMoves[p]
	return !moves && p != ""
}

const (
	// MaxApprovalReasonLen bounds an approval's reason.
	MaxApprovalReasonLen = 2048
	// MaxApprovalCommentLen bounds a decision's comment.
	MaxApprovalCommentLen = 1024
)

// ValidateApprovalSpec checks what a client sent. Whether the caller may
// request it, and whether the target exists, are answered elsewhere.
func ValidateApprovalSpec(s ApprovalSpec) error {
	a := s.Action
	if a.Verb != ApprovalVerbDelete {
		if _, ok := approvalVerbTargets[a.Verb]; !ok {
			return fmt.Errorf("%w: action.verb: %q is not supported (delete, join, drain, remove, apply or restore)", ErrValidation, a.Verb)
		}
	}
	t := a.Target
	if t.IsRoot() || t.Kind == "" || strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("%w: action.target: kind and id are required", ErrValidation)
	}
	if !idRE.MatchString(t.ID) || t.ID == "." || t.ID == ".." {
		return fmt.Errorf("%w: action.target.id: invalid ID %q", ErrValidation, t.ID)
	}
	if err := validateVerbFields(a); err != nil {
		return err
	}
	if !validText(s.Reason, MaxApprovalReasonLen) {
		return fmt.Errorf("%w: reason: at most %d characters, no control characters", ErrValidation, MaxApprovalReasonLen)
	}
	return nil
}

// validateVerbFields checks that each verb carries its own fields and
// no other verb's.
func validateVerbFields(a ApprovalAction) error {
	if want, ok := approvalVerbTargets[a.Verb]; ok && a.Target.Kind != want {
		return fmt.Errorf("%w: action.target: %s targets a %s", ErrValidation, a.Verb, want)
	}
	if a.Cascade && a.Verb != ApprovalVerbDelete {
		return fmt.Errorf("%w: action.cascade: only a delete cascades", ErrValidation)
	}
	if a.Verb == ApprovalVerbJoin {
		if !a.Role.Valid() {
			return fmt.Errorf("%w: action.role: a join names controlPlane or worker", ErrValidation)
		}
		if net.ParseIP(a.Address) == nil {
			return fmt.Errorf("%w: action.address: a join names the IP address the cluster reaches the Node on", ErrValidation)
		}
	} else if a.Role != "" || a.Address != "" {
		return fmt.Errorf("%w: action.role and action.address: only a join has them", ErrValidation)
	}
	if a.Verb == ApprovalVerbRestore {
		if !validRefID(a.RecoveryPoint) {
			return fmt.Errorf("%w: action.recoveryPoint: a restore names the backup to restore, by its RecoveryPoint's ID", ErrValidation)
		}
	} else if a.RecoveryPoint != "" {
		return fmt.Errorf("%w: action.recoveryPoint: only a restore has one", ErrValidation)
	}
	if a.Verb != ApprovalVerbRemove && len(a.AcknowledgeVolumes) > 0 {
		return fmt.Errorf("%w: action.acknowledgeVolumes: only a remove has them", ErrValidation)
	}
	if len(a.AcknowledgeVolumes) > MaxAcknowledgedVolumes {
		return fmt.Errorf("%w: action.acknowledgeVolumes: at most %d", ErrValidation, MaxAcknowledgedVolumes)
	}
	seen := map[string]bool{}
	for i, v := range a.AcknowledgeVolumes {
		if !idRE.MatchString(v) || v == "." || v == ".." {
			return fmt.Errorf("%w: action.acknowledgeVolumes[%d]: not a volume name", ErrValidation, i)
		}
		if seen[v] {
			return fmt.Errorf("%w: action.acknowledgeVolumes: %s is named twice", ErrValidation, v)
		}
		seen[v] = true
	}
	return nil
}

// ValidateApprovalComment checks a decision's comment.
func ValidateApprovalComment(c string) error {
	if !validText(c, MaxApprovalCommentLen) {
		return fmt.Errorf("%w: comment: at most %d characters, no control characters", ErrValidation, MaxApprovalCommentLen)
	}
	return nil
}
