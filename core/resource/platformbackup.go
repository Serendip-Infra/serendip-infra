package resource

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// KindPlatformBackupPolicy is where Serendip's own state is backed up to,
// and when (spec 038; Azure: a backup policy). There's one per install, at
// "/". Nothing is backed up until it's saved.
const KindPlatformBackupPolicy Kind = "PlatformBackupPolicy"

// KindPlatformRecoveryPoint is one backup of Serendip's own state. Nothing
// owns it.
const KindPlatformRecoveryPoint Kind = "PlatformRecoveryPoint"

// MaxPlatformStop is the longest a platform backup keeps the Secrets and
// Identity services stopped. After it the backup fails and both start
// again.
const MaxPlatformStop = 2 * time.Minute

// PlatformBackupPolicySpec is when and where to, and how many are kept.
type PlatformBackupPolicySpec struct {
	Vault    string         `json:"vault"`
	Schedule BackupSchedule `json:"schedule"`
	// Keep is how many good scheduled backups are kept; the oldest beyond
	// it are deleted. Those made on demand don't count and aren't deleted.
	Keep int `json:"keep"`
	// Enabled defaults to true. A schedule that's off neither makes backups
	// nor deletes any. One can still be made on demand.
	Enabled *bool `json:"enabled,omitempty"`
}

// IsEnabled is Enabled, defaulting to true.
func (s PlatformBackupPolicySpec) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

// PlatformBackupPolicyStatus's "Ready" Condition is True while platform
// backups are good and on time.
type PlatformBackupPolicyStatus struct {
	Status
	// Since is when the schedule began to apply. Nothing due before it is
	// made up for.
	Since time.Time `json:"since"`
	// SavedBy last saved the policy, and its backups are made in their
	// name. StopDecision is the policy decision that let them stop the
	// services.
	SavedBy      *ApprovalActor `json:"savedBy,omitempty"`
	StopDecision string         `json:"stopDecision,omitempty"`
	// LastDue is the last scheduled time that was dealt with, and
	// LastRecoveryPoint the last backup made.
	LastDue           *time.Time `json:"lastDue,omitempty"`
	LastRecoveryPoint string     `json:"lastRecoveryPoint,omitempty"`
	NextRun           *time.Time `json:"nextRun,omitempty"`
	// MissedAt is LastDue when that backup was left out: Serendip wasn't
	// running then, and it was too late to stop the services for it.
	MissedAt *time.Time `json:"missedAt,omitempty"`
	// Kit is the recovery kit a person confirmed they saved. No platform
	// backup runs before that.
	Kit *RecoveryKit `json:"kit,omitempty"`
	// KitShownAt and KitShownTo record the last time a recovery kit was
	// made and shown, never what was in it.
	KitShownAt *time.Time `json:"kitShownAt,omitempty"`
	KitShownTo string     `json:"kitShownTo,omitempty"`
}

type PlatformBackupPolicy = Resource[PlatformBackupPolicySpec, PlatformBackupPolicyStatus]

// PlatformBackupPolicyKey makes the policy the only one of its kind.
func PlatformBackupPolicyKey(PlatformBackupPolicySpec) string { return "platform" }

// ValidatePlatformBackupPolicy checks the policy's place and spec.
func ValidatePlatformBackupPolicy(m Metadata, s PlatformBackupPolicySpec) error {
	var errs FieldErrors
	bad := func(field, detail string) { errs = append(errs, FieldError{field, detail}) }
	if len(m.OwnerRefs) != 0 {
		bad("metadata.ownerRefs", "the platform backup's policy is the platform's, owned by nothing")
	}
	if !validRefID(s.Vault) {
		bad("vault", "a BackupVault's ID")
	}
	checkSchedule(s.Schedule, s.Keep, bad)
	return orNil(errs)
}

// PlatformBackupPolicyRelationships is the policy's depends-on edge to its
// vault.
func PlatformBackupPolicyRelationships(s PlatformBackupPolicySpec) []Relationship {
	return []Relationship{{Type: EdgeDependsOn, TargetKind: KindBackupVault, TargetID: s.Vault}}
}

// RecoveryKit says which kit a person saved, never what was in it.
type RecoveryKit struct {
	ConfirmedAt time.Time  `json:"confirmedAt"`
	ConfirmedBy string     `json:"confirmedBy"`
	From        KitSources `json:"from"`
}

// KitSources are the versions of everything a recovery kit is made from. A
// kit is out of date once any of them moved. They hold no Secret value,
// and no hash of one.
type KitSources struct {
	// Install is the ID of the install whose backups the kit finds.
	Install string `json:"install"`
	// Vault is the BackupVault's ID. The next five are its settings that a
	// kit holds, and no others: a setting added to vaults later must not
	// make every saved kit look out of date.
	Vault         string `json:"vault"`
	Endpoint      string `json:"endpoint"`
	Bucket        string `json:"bucket"`
	Prefix        string `json:"prefix,omitempty"`
	Region        string `json:"region,omitempty"`
	CACertificate string `json:"caCertificate,omitempty"`
	// The Secrets whose values it holds.
	AccessKey     KitValue `json:"accessKey"`
	SecretKey     KitValue `json:"secretKey"`
	EncryptionKey KitValue `json:"encryptionKey"`
}

// KitValue is one Secret's value in a kit: which Secret, and when the value
// was written.
type KitValue struct {
	Secret    string    `json:"secret"`
	WrittenAt time.Time `json:"writtenAt"`
}

func (v KitValue) same(o KitValue) bool {
	return v.Secret == o.Secret && v.WrittenAt.Equal(o.WrittenAt)
}

// NewKitSources are the sources of a kit made now, for install's backups in
// v. writtenAt is when each Secret's value was written, by the Secret's ID.
func NewKitSources(install string, v BackupVault, writtenAt map[string]time.Time) KitSources {
	value := func(id string) KitValue { return KitValue{Secret: id, WrittenAt: writtenAt[id]} }
	s := v.Spec
	return KitSources{
		Install: install, Vault: v.Metadata.ID,
		Endpoint: s.Endpoint, Bucket: s.Bucket, Prefix: s.Prefix, Region: s.Region, CACertificate: s.CACertificate,
		AccessKey: value(s.AccessKeySecretID), SecretKey: value(s.SecretKeySecretID), EncryptionKey: value(s.EncryptionKeySecretID),
	}
}

// Same reports whether a kit made from either would be the same.
func (k KitSources) Same(o KitSources) bool {
	return k.Install == o.Install && k.Vault == o.Vault &&
		k.Endpoint == o.Endpoint && k.Bucket == o.Bucket && k.Prefix == o.Prefix && k.Region == o.Region && k.CACertificate == o.CACertificate &&
		k.AccessKey.same(o.AccessKey) && k.SecretKey.same(o.SecretKey) && k.EncryptionKey.same(o.EncryptionKey)
}

// PlatformPart is one part of a platform backup.
type PlatformPart string

const (
	// PartSecrets is the Secrets capability's data.
	PartSecrets PlatformPart = "secrets"
	// PartIdentity is the Identity capability's data: people, clients and
	// signing keys.
	PartIdentity PlatformPart = "identity"
	// PartHost is the store, the keys that open the other parts, the
	// settings, and the manifest that names the other parts. It's written
	// last, so a backup without it doesn't exist.
	PartHost PlatformPart = "host"
)

// PlatformParts are the parts a good backup has, in the order they're
// written.
func PlatformParts() []PlatformPart {
	return []PlatformPart{PartSecrets, PartIdentity, PartHost}
}

// PlatformPartResult is what became of one part.
type PlatformPartResult struct {
	Part PlatformPart `json:"part"`
	// Snapshot is the part's name in the vault, set once it's safely
	// there. Opaque.
	Snapshot  string `json:"snapshot,omitempty"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
	Files     int64  `json:"files,omitempty"`
	// Error says why the part failed. It never quotes what was copied.
	Error string `json:"error,omitempty"`
}

// PlatformRecoveryPointSpec is what was asked for. It never changes.
type PlatformRecoveryPointSpec struct {
	Vault string `json:"vault"`
	// Scheduled is true for one the schedule made. Retention only deletes
	// those.
	Scheduled bool `json:"scheduled,omitempty"`
	// Install is the install that asks for it, whose backups the vault
	// keeps under its ID. Deleting the backup later needs it, also after
	// a restore has given this store another install's ID.
	Install string `json:"install,omitempty"`
}

// PlatformBackupPhase is where a platform backup is.
type PlatformBackupPhase string

const (
	PlatformBackupQueued PlatformBackupPhase = "Queued"
	// PlatformBackupPreparing gets the copies ready to start, so the
	// services aren't stopped while anything is pulled or scheduled.
	PlatformBackupPreparing PlatformBackupPhase = "Preparing"
	// PlatformBackupCopying is the outage: both services are stopped.
	PlatformBackupCopying PlatformBackupPhase = "Copying"
	// PlatformBackupUploading starts once both serve again.
	PlatformBackupUploading PlatformBackupPhase = "Uploading"
	PlatformBackupSucceeded PlatformBackupPhase = "Succeeded"
	PlatformBackupFailed    PlatformBackupPhase = "Failed"
)

// Done reports whether the phase is final.
func (p PlatformBackupPhase) Done() bool {
	return p == PlatformBackupSucceeded || p == PlatformBackupFailed
}

// PlatformVersions is what a backup was made by. A restore refuses one
// that's newer than itself.
type PlatformVersions struct {
	// Format is the layout of the backup, and StoreSchema the store's
	// latest migration.
	Format      int `json:"format"`
	StoreSchema int `json:"storeSchema"`
	// Secrets and Identity are the versions of what serves them.
	Secrets  string `json:"secrets,omitempty"`
	Identity string `json:"identity,omitempty"`
}

// PlatformStop says a backup has the Secrets and Identity services stopped.
// It's written before they're stopped, and they run again whenever it's
// gone, its backup has ended or its deadline has passed, so no crash can
// keep people locked out once Serendip runs.
type PlatformStop struct {
	Approval string    `json:"approval"`
	Since    time.Time `json:"since"`
	Deadline time.Time `json:"deadline"`
	// StartedAgainAt is when both served again.
	StartedAgainAt *time.Time `json:"startedAgainAt,omitempty"`
}

// PlatformRecoveryPointStatus is what the backup did. Its "Ready" Condition
// is True once it can be restored from.
type PlatformRecoveryPointStatus struct {
	Status
	Phase      PlatformBackupPhase `json:"phase,omitempty"`
	StartedAt  *time.Time          `json:"startedAt,omitempty"`
	FinishedAt *time.Time          `json:"finishedAt,omitempty"`
	// Install is the ID of the install it's a backup of.
	Install  string               `json:"install,omitempty"`
	Parts    []PlatformPartResult `json:"parts,omitempty"`
	Versions *PlatformVersions    `json:"versions,omitempty"`
	// AddedBytes is what the vault grew by.
	AddedBytes int64 `json:"addedBytes,omitempty"`
	// Stop is the outage, kept after it ended.
	Stop *PlatformStop `json:"stop,omitempty"`
	// RequestedBy asked for the backup, and StopDecision is the policy
	// decision that let them stop the services.
	RequestedBy  *ApprovalActor `json:"requestedBy,omitempty"`
	StopDecision string         `json:"stopDecision,omitempty"`
	// Place is where on the platform it ran. Opaque.
	Place string `json:"place,omitempty"`
	// Settled is set once nothing of the backup is left on the platform.
	Settled bool `json:"settled,omitempty"`
}

// Holds reports whether the services stay stopped at now. A stop is
// recorded before it's made, so it already holds while the backup is still
// preparing.
func (s PlatformRecoveryPointStatus) Holds(now time.Time) bool {
	return s.Stop != nil && s.Stop.StartedAgainAt == nil && now.Before(s.Stop.Deadline) &&
		(s.Phase == PlatformBackupPreparing || s.Phase == PlatformBackupCopying)
}

// Whole answers nil when every part is in the vault, or says which isn't.
func (s PlatformRecoveryPointStatus) Whole() error {
	var missing []string
	for _, want := range PlatformParts() {
		ok := false
		for _, p := range s.Parts {
			ok = ok || p.Part == want && p.Snapshot != "" && p.Error == ""
		}
		if !ok {
			missing = append(missing, string(want))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("the backup lacks: %s", strings.Join(missing, ", "))
	}
	return nil
}

type PlatformRecoveryPoint = Resource[PlatformRecoveryPointSpec, PlatformRecoveryPointStatus]

// NewPlatformRecoveryPoint is a platform backup to vault, asked for by
// install at at.
func NewPlatformRecoveryPoint(vault, install string, scheduled bool, at time.Time) PlatformRecoveryPoint {
	return PlatformRecoveryPoint{
		Metadata: Metadata{
			Name: "platform-" + at.UTC().Format("20060102-150405"), Kind: KindPlatformRecoveryPoint,
			Relationships: []Relationship{{Type: EdgeDependsOn, TargetKind: KindBackupVault, TargetID: vault}},
		},
		Spec:   PlatformRecoveryPointSpec{Vault: vault, Scheduled: scheduled, Install: install},
		Status: PlatformRecoveryPointStatus{Phase: PlatformBackupQueued},
	}
}

// ValidatePlatformRecoveryPoint checks a platform backup's place and spec.
func ValidatePlatformRecoveryPoint(m Metadata, s PlatformRecoveryPointSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 0 {
		errs = append(errs, FieldError{"metadata.ownerRefs", "a platform backup is the platform's, owned by nothing"})
	}
	if !validRefID(s.Vault) {
		errs = append(errs, FieldError{"vault", "a BackupVault's ID"})
	}
	if s.Install != "" && !installRE.MatchString(s.Install) {
		errs = append(errs, FieldError{"install", "an install's ID: 32 lowercase hexadecimal characters"})
	}
	return orNil(errs)
}

// installRE is what an install's ID looks like.
var installRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// VaultMark is what this install knows of a vault's owner mark: the note in
// the vault that says which install makes its platform backups there. An
// install that held the mark and finds another's was replaced by a restore,
// and writes nothing there any more.
type VaultMark struct {
	// Location is where the vault was then (BackupVaultSpec.Location). The
	// mark says nothing about any other place.
	Location string `json:"location"`
	// HeldSince is when this install first wrote the mark.
	HeldSince time.Time `json:"heldSince"`
	// TakenBy is the install that has it now, and TakenAt when this one
	// noticed. Empty while this one has it.
	TakenBy string     `json:"takenBy,omitempty"`
	TakenAt *time.Time `json:"takenAt,omitempty"`
}

// Location says where a vault's backups are: two vaults with the same one
// share them.
func (s BackupVaultSpec) Location() string {
	return strings.TrimRight(s.Endpoint, "/") + "/" + s.Bucket + "/" + s.Prefix
}

// PlatformRestore is the restore this install came from. Until it's resumed
// Serendip is paused: it answers reads, and changes nothing.
type PlatformRestore struct {
	// RecoveryPoint is the backup's ID, BackupAt when its parts were
	// copied, and FromInstall the install it was made by.
	RecoveryPoint string    `json:"recoveryPoint"`
	BackupAt      time.Time `json:"backupAt"`
	FromInstall   string    `json:"fromInstall"`
	RestoredAt    time.Time `json:"restoredAt"`
	// ResumedAt and ResumedBy are set once a person reviewed it, with
	// what they chose for each Volume.
	ResumedAt *time.Time            `json:"resumedAt,omitempty"`
	ResumedBy string                `json:"resumedBy,omitempty"`
	Volumes   []RestoreVolumeChoice `json:"volumes,omitempty"`
	// Images are the images built from source that the apps ran, which
	// may not have come back with the cluster: each is looked for, and
	// built again at the same commit when it's gone. Set at the resume.
	Images []RestoreImage `json:"images,omitempty"`
	// Version goes up with each change, so nobody resumes on an old
	// review. The store sets it.
	Version int64 `json:"version"`
}

// Reasons a restore writes into the store it prepares (spec 038 plan
// decision 10).
const (
	// ReasonLostInRestore: it belonged to the old cluster, which the
	// restore left behind.
	ReasonLostInRestore = "LostInRestore"
	// ReasonRestoredFrom: this install was restored from the backup.
	ReasonRestoredFrom = "RestoredFrom"
)

// Paused reports whether Serendip waits for a person's review. A nil
// restore, an install that never was restored, isn't paused.
func (r *PlatformRestore) Paused() bool { return r != nil && r.ResumedAt == nil }

// VolumeChoice is what the resume does with a Volume's data (spec 038 plan
// decision 11).
type VolumeChoice string

const (
	// VolumeRestoreBackup restores one of the Volume's backups, through
	// spec 032's restore.
	VolumeRestoreBackup VolumeChoice = "restore"
	// VolumeStartEmpty lets the app start on an empty volume. Never a
	// default: only a person says so.
	VolumeStartEmpty VolumeChoice = "empty"
	// VolumeDecideLater leaves the app waiting, its data missing, until a
	// person restores a backup or deletes the Volume.
	VolumeDecideLater VolumeChoice = "later"
)

// RestoreVolumeChoice is one Volume's choice at the resume. RecoveryPoint
// is the backup to restore, for VolumeRestoreBackup only.
type RestoreVolumeChoice struct {
	Volume        string       `json:"volume"`
	Choice        VolumeChoice `json:"choice"`
	RecoveryPoint string       `json:"recoveryPoint,omitempty"`
}

// Validate checks the choice on its own; whether the Volume and the backup
// exist is the caller's to check.
func (c RestoreVolumeChoice) Validate() error {
	if strings.TrimSpace(c.Volume) == "" {
		return fmt.Errorf("%w: volume: required", ErrValidation)
	}
	switch c.Choice {
	case VolumeRestoreBackup:
	case VolumeStartEmpty, VolumeDecideLater:
		if c.RecoveryPoint != "" {
			return fmt.Errorf("%w: volume %s: recoveryPoint goes with %q only", ErrValidation, c.Volume, VolumeRestoreBackup)
		}
	default:
		return fmt.Errorf("%w: volume %s: choice must be %q, %q or %q", ErrValidation, c.Volume, VolumeRestoreBackup, VolumeStartEmpty, VolumeDecideLater)
	}
	return nil
}

// SavedRelease is one of a Component's releases as a platform backup holds
// it (spec 038 plan decision 13). Content is the release as the application
// platform keeps it, opaque to Serendip; Created is when the platform first
// made it, kept so the releases' order survives a restore.
type SavedRelease struct {
	Component string    `json:"component"`
	Name      string    `json:"name"`
	Created   time.Time `json:"created"`
	// Image is the container image the release runs, so a restore can
	// build it again when it was in the old cluster's registry.
	Image   string          `json:"image,omitempty"`
	Content json.RawMessage `json:"content,omitempty"`
	// Put is set once a restore put it back on the platform.
	Put bool `json:"-"`
}

// RestoreImageState is where an image built from source is after a
// restore (spec 038 plan decision 11).
type RestoreImageState string

const (
	// ImageChecking: not yet known whether the image came back.
	ImageChecking RestoreImageState = "Checking"
	// ImagePresent: the image was still there; nothing was built.
	ImagePresent RestoreImageState = "Present"
	// ImageRebuilding: it was gone, and a Build of its commit runs.
	ImageRebuilding RestoreImageState = "Rebuilding"
	// ImageRebuilt: a Build since the restore made an image again.
	ImageRebuilt RestoreImageState = "Rebuilt"
	// ImageLost: it was gone and couldn't be built again: its commit isn't
	// known, or the Build failed (the source may be gone). A later
	// successful Build ends it, as ImageRebuilt.
	ImageLost RestoreImageState = "Lost"
)

// Settled reports whether the Component may run again: its image is there.
func (s RestoreImageState) Settled() bool { return s == ImagePresent || s == ImageRebuilt }

// RestoreImage is one Component's image after a restore. Until it's
// Settled, the Component's apps aren't started: a pull of an image that
// isn't there only lengthens the wait (T001).
type RestoreImage struct {
	Component string `json:"component"`
	// Image is what the Component ran, and Commit the commit it was built
	// from, "" when no Build of it is known.
	Image  string `json:"image"`
	Commit string `json:"commit,omitempty"`
	// Pinned is an older image that only Deployments pinned to a release
	// run, not the Component's own (spec 038 T014a): only a Build that makes
	// this very image settles it.
	Pinned bool `json:"pinned,omitempty"`
	// Releases are the pinned releases that run this image: their
	// Deployments wait for it.
	Releases []string `json:"releases,omitempty"`
	// Since is the resume: a Build that succeeds after it settles the
	// image, whoever started it.
	Since time.Time `json:"since"`
	// Build is the Build that makes it again.
	Build   string            `json:"build,omitempty"`
	State   RestoreImageState `json:"state"`
	Message string            `json:"message,omitempty"`
}
