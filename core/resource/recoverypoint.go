package resource

import (
	"fmt"
	"time"
)

// KindRecoveryPoint is one backup of a Volume (spec 032; Azure: a recovery
// point). Its Project owns it, not the Volume, so it outlives the Volume
// and the Environment. What it names stays in the vault even when the
// record goes.
const KindRecoveryPoint Kind = "RecoveryPoint"

// BackupConsistency is what happens to the app while its files are copied.
// There's no default: a person picks.
type BackupConsistency string

const (
	// BackupStop stops the app for the copy, so the files agree with each
	// other. It's an outage.
	BackupStop BackupConsistency = "stop"
	// BackupLive copies while the app runs, and may catch a file
	// half-written.
	BackupLive BackupConsistency = "live"
)

// RecoveryPointSpec is what to back up, where to and how. It never changes.
type RecoveryPointSpec struct {
	Volume      string            `json:"volume"`
	Vault       string            `json:"vault"`
	Consistency BackupConsistency `json:"consistency"`
	// Component, Environment and VolumeName are the Volume's, set by the
	// server: they still say what this is a copy of once it's gone.
	Component   string `json:"component,omitempty"`
	Environment string `json:"environment,omitempty"`
	VolumeName  string `json:"volumeName,omitempty"`
	// Policy is the BackupPolicy that made it; empty for one a person asked
	// for. Retention only deletes those a policy made.
	Policy string `json:"policy,omitempty"`
}

// RecoveryPointPhase is where a backup is.
type RecoveryPointPhase string

const (
	RecoveryPointQueued    RecoveryPointPhase = "Queued"
	RecoveryPointStopping  RecoveryPointPhase = "Stopping"
	RecoveryPointRunning   RecoveryPointPhase = "Running"
	RecoveryPointSucceeded RecoveryPointPhase = "Succeeded"
	RecoveryPointFailed    RecoveryPointPhase = "Failed"
)

// Done reports whether the phase is final.
func (p RecoveryPointPhase) Done() bool {
	return p == RecoveryPointSucceeded || p == RecoveryPointFailed
}

// RecoveryPointStatus is what the backup did. Its "Ready" Condition is
// True once it can be restored from.
type RecoveryPointStatus struct {
	Status
	Phase RecoveryPointPhase `json:"phase,omitempty"`
	// StartedAt is when the copy began.
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Snapshot is the backup's name in the vault. Opaque.
	Snapshot string `json:"snapshot,omitempty"`
	// SizeBytes and Files are what was copied; AddedBytes is what the
	// vault grew by.
	SizeBytes  int64 `json:"sizeBytes,omitempty"`
	Files      int64 `json:"files,omitempty"`
	AddedBytes int64 `json:"addedBytes,omitempty"`
	// Consistent is true only when nothing could write during the copy.
	// False means it may be inconsistent. Not
	// meaningful until it has succeeded.
	Consistent *bool `json:"consistent,omitempty"`
	// StoppedAt and StartedAgainAt bound the app's outage, for a backup
	// that stopped it.
	StoppedAt      *time.Time `json:"stoppedAt,omitempty"`
	StartedAgainAt *time.Time `json:"startedAgainAt,omitempty"`
	// StopApproval is the Approval the stop was made under, and
	// StoppedDeployment what was stopped.
	StopApproval      string `json:"stopApproval,omitempty"`
	StoppedDeployment string `json:"stoppedDeployment,omitempty"`
	// RequestedBy asked for the backup, and StopDecision is the policy
	// decision that let them stop the app.
	RequestedBy  *ApprovalActor `json:"requestedBy,omitempty"`
	StopDecision string         `json:"stopDecision,omitempty"`
	// Source is where it came from by name, which outlives what it names.
	Source *BackupSource `json:"source,omitempty"`
	// FoundAt is when a search found it in its vault; nil for one this
	// Serendip made itself. RequestedBy is then who searched.
	FoundAt *time.Time `json:"foundAt,omitempty"`
	// Place is where on the platform it ran. Opaque.
	Place string `json:"place,omitempty"`
	// Settled is set once nothing of the backup is left on the platform.
	Settled bool `json:"settled,omitempty"`
}

type RecoveryPoint = Resource[RecoveryPointSpec, RecoveryPointStatus]

// ValidateRecoveryPoint checks a backup's spec and that a Project owns it.
func ValidateRecoveryPoint(m Metadata, s RecoveryPointSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindProject {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a recovery point is owned by its Project"})
	}
	if !validRefID(s.Volume) {
		errs = append(errs, FieldError{"volume", "a Volume's ID"})
	}
	if !validRefID(s.Vault) {
		errs = append(errs, FieldError{"vault", "a BackupVault's ID"})
	}
	if err := ValidateBackupConsistency(s.Consistency); err != nil {
		errs = append(errs, FieldError{"consistency", consistencyRule})
	}
	return orNil(errs)
}

const consistencyRule = `"stop" (the app is stopped during the copy) or "live" (no outage, but files may be caught half-written)`

// ValidateBackupConsistency checks that one of the two was picked.
func ValidateBackupConsistency(c BackupConsistency) error {
	if c != BackupStop && c != BackupLive {
		return fmt.Errorf("%w: consistency: %s", ErrValidation, consistencyRule)
	}
	return nil
}

// NewRecoveryPoint is a backup of vol, an app's Volume in project, to
// vault. The vault can't be deleted while Serendip has backups in it (the
// store's delete guard).
func NewRecoveryPoint(vol Volume, project, vault string, c BackupConsistency, at time.Time) RecoveryPoint {
	return RecoveryPoint{
		Metadata: Metadata{
			Name: vol.Metadata.Name + "-" + at.UTC().Format("20060102-150405"), Kind: KindRecoveryPoint,
			OwnerRefs:     []OwnerRef{{Kind: KindProject, ID: project}},
			Relationships: []Relationship{{Type: EdgeDependsOn, TargetKind: KindBackupVault, TargetID: vault}},
		},
		Spec: RecoveryPointSpec{Volume: vol.Metadata.ID, Vault: vault, Consistency: c,
			Component: vol.Spec.Component, Environment: vol.Spec.Environment, VolumeName: vol.Spec.Name},
		Status: RecoveryPointStatus{Phase: RecoveryPointQueued},
	}
}

// NewFoundPoint is the record of a backup that a search found in vault, for
// project. It has the ID the backup was made under, so it's never recorded
// twice and can be deleted from the vault like any other.
func NewFoundPoint(id, project, vault, volume string, about BackupAbout) RecoveryPoint {
	c := about.Consistency
	if ValidateBackupConsistency(c) != nil {
		c = BackupLive // the weaker claim, for one that doesn't say
	}
	p := RecoveryPoint{
		Metadata: Metadata{
			ID: id, Name: about.Name, Kind: KindRecoveryPoint,
			OwnerRefs:     []OwnerRef{{Kind: KindProject, ID: project}},
			Relationships: []Relationship{{Type: EdgeDependsOn, TargetKind: KindBackupVault, TargetID: vault}},
		},
		Spec: RecoveryPointSpec{Volume: volume, Vault: vault, Consistency: c,
			Component: about.ComponentID, Environment: about.EnvironmentID, VolumeName: about.Volume},
	}
	if p.Metadata.Name == "" {
		p.Metadata.Name = "backup-" + id
	}
	if about.BackupSource != (BackupSource{}) {
		source := about.BackupSource
		p.Status.Source = &source
	}
	return p
}

// MaxBackupStop is the longest a backup keeps an app stopped. After it the
// backup is abandoned and the app starts again.
const MaxBackupStop = 30 * time.Minute

// DeploymentStop says a backup has the app stopped. It's written before
// the app is stopped, and the app runs again whenever it's gone, its
// backup has ended or its deadline has passed, so no crash can leave the
// app down.
type DeploymentStop struct {
	RecoveryPoint string    `json:"recoveryPoint"`
	Approval      string    `json:"approval"`
	Since         time.Time `json:"since"`
	Deadline      time.Time `json:"deadline"`
}

// Holds reports whether the app stays stopped at now, given its backup's
// phase ("" when the backup is gone).
func (s *DeploymentStop) Holds(phase RecoveryPointPhase, now time.Time) bool {
	return s != nil && phase != "" && !phase.Done() && now.Before(s.Deadline)
}
