package reconcile

import (
	"context"
	"errors"
	"time"
)

// ErrBackupsUnsupported is the answer of a backup provider that can only
// check vaults.
var ErrBackupsUnsupported = errors.New("backup: this provider can't run backups")

// ErrBackupRefused wraps the platform's refusal of a run, which trying
// again won't change.
var ErrBackupRefused = errors.New("backup: the platform refused the run")

// Reasons a backup failed, as its RecoveryPoint's Ready Condition has them.
// One that couldn't use the vault has a vault's reason.
const (
	ReasonBackedUp = "BackedUp"
	// ReasonFilesUnreadable: some files couldn't be read, so there's no
	// good backup.
	ReasonFilesUnreadable = "FilesUnreadable"
	ReasonWrongKey        = "WrongKey"
	ReasonBackupTimedOut  = "TimedOut"
	ReasonOutOfMemory     = "OutOfMemory"
	ReasonBackupFailed    = "BackupFailed"
	// ReasonBackupLost: the run is gone and nobody saw how it ended.
	ReasonBackupLost = "Lost"
	// ReasonBackupNotStarted: the platform refused the run, or never got it
	// going.
	ReasonBackupNotStarted = "NotStarted"
)

// BackupRun is one backup's run on the platform. Place and Claim are where
// the Volume's storage is (Claim), and ID is the RecoveryPoint's.
type BackupRun struct {
	ID, VolumeID, Place, Claim string
	// Limit ends a run that takes longer.
	Limit time.Duration
}

// BackupObservation is how a run is doing. With Done, an empty Reason is
// the only success.
type BackupObservation struct {
	// Found is false when the platform has no such run.
	Found bool
	// Begun is true once the copy itself runs. It says nothing after Done.
	Begun bool
	Done  bool
	// Reason and Message say why it failed, naming no credential.
	Reason, Message string
	Snapshot        string
	SizeBytes       int64
	Files           int64
	AddedBytes      int64
}

// BackupRunner is the part of a BackupProvider that runs backups (spec 032
// plan decision 7).
type BackupRunner interface {
	// StartBackup starts run, copying its claim to the vault in a. A run
	// that was started already is left as it is, whether or not it ended.
	// A refusal that's final wraps ErrBackupRefused.
	StartBackup(ctx context.Context, a BackupAccess, run BackupRun) error
	ObserveBackup(ctx context.Context, run BackupRun) (BackupObservation, error)
	// RemoveBackup removes what a run left on the platform, its copy of the
	// credentials included, stopping it if it's still going. gone is false
	// while something of it may still read the volume.
	RemoveBackup(ctx context.Context, id string) (gone bool, err error)
}
