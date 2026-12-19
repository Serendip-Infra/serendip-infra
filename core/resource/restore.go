package resource

import (
	"slices"
	"time"
)

// RestorePhase is where a restore into a Volume is.
type RestorePhase string

const (
	// RestoreQueued waits for other work on the backups, or for the app's
	// place on the platform.
	RestoreQueued RestorePhase = "Queued"
	// RestoreFilling copies the backup into storage nothing else uses yet.
	RestoreFilling RestorePhase = "Filling"
	// RestoreStarting: the Volume has the restored storage, and its app is
	// being started on it.
	RestoreStarting  RestorePhase = "Starting"
	RestoreSucceeded RestorePhase = "Succeeded"
	RestoreFailed    RestorePhase = "Failed"
)

// Done reports whether the phase is final.
func (p RestorePhase) Done() bool { return p == RestoreSucceeded || p == RestoreFailed }

// VolumeRestore is the last restore into a Volume (spec 032 plan decision
// 9; Azure: a restore job). The Volume's "Restored" Condition says how it's
// going and why it failed. The backup always goes into new storage, so
// until SwitchedAt the Volume has the data it had.
type VolumeRestore struct {
	// ID names its run on the platform.
	ID            string `json:"id"`
	RecoveryPoint string `json:"recoveryPoint"`
	// Approval let it replace the Volume's data; empty for a new Volume.
	Approval    string         `json:"approval,omitempty"`
	RequestedBy *ApprovalActor `json:"requestedBy,omitempty"`
	RequestedAt time.Time      `json:"requestedAt"`
	Phase       RestorePhase   `json:"phase"`
	// Claim is the new storage, and Place where on the platform it is.
	// Opaque.
	Claim     string     `json:"claim"`
	Place     string     `json:"place,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// SwitchedAt is when the Volume got the restored storage.
	SwitchedAt *time.Time `json:"switchedAt,omitempty"`
	// AppReadyAt is when the app was seen serving with it, or SwitchedAt
	// when no app used the Volume.
	AppReadyAt *time.Time `json:"appReadyAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Replaced is the storage with the data from before, kept until
	// AppReadyAt.
	Replaced []string `json:"replaced,omitempty"`
	// Settled is set once nothing more will happen, unless the app becomes
	// ready later.
	Settled bool `json:"settled,omitempty"`
}

// Active reports whether a restore hasn't ended.
func (r *VolumeRestore) Active() bool { return r != nil && !r.Phase.Done() }

// Clone is a copy that can be changed.
func (r *VolumeRestore) Clone() *VolumeRestore {
	if r == nil {
		return nil
	}
	c := *r
	c.Replaced = slices.Clone(r.Replaced)
	return &c
}
