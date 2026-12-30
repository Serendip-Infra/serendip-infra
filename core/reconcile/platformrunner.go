package reconcile

import (
	"context"
	"io"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// PlatformFormat is the layout of the platform backups this Serendip makes.
// A restore refuses one with a higher number. Format 2 adds the apps'
// releases (ReleasesFile; spec 038 plan decision 13), and format 3 the
// Secrets the certificates come from, the internal CA's among them (spec 034
// plan decision 15), which a restore by an older Serendip would leave out.
// Format 4 has Serendip's own credential at the identity provider in place
// of the administrator's password (spec 040 plan decision 13).
const PlatformFormat = 4

// PlatformRun is one platform backup's work on the platform. ID is the
// PlatformRecoveryPoint's, and Install the install it's a backup of.
type PlatformRun struct {
	ID, Install string
	// Services are the parts that are copied from volumes.
	Services []PlatformService
	// Limit ends whatever of it still runs after that.
	Limit time.Duration
}

// PlatformService is a part that's copied from a capability's volumes.
type PlatformService struct {
	Part    resource.PlatformPart
	Volumes []StateVolume
}

// PlatformFiles are a part's files: the SHA-256 of each, in hex, by its
// path in the part.
type PlatformFiles map[string]string

// PlatformFile is one file of the host part.
type PlatformFile struct {
	Name string
	// Private keeps it off the node's disk: it holds a key, a password or
	// a setting.
	Private   bool
	SizeBytes int64
	SHA256    string
	Open      func() (io.ReadCloser, error)
}

// PlatformAbout is kept with a backup in the vault, encrypted, so that a
// list of backups can say what each one is.
type PlatformAbout struct {
	Versions resource.PlatformVersions `json:"versions"`
	// CopiedAt is when the services had stopped, so it's the moment the
	// backup shows.
	CopiedAt time.Time `json:"copiedAt"`
	// Parts are the snapshots of the other parts.
	Parts map[resource.PlatformPart]string `json:"parts"`
	// Counts are how many of each kind of thing it holds, for people.
	Counts map[string]int `json:"counts,omitempty"`
}

// PlatformObservation is how one part of a run is doing.
type PlatformObservation struct {
	BackupObservation
	// Ready is true while the part waits to be copied or uploaded: the
	// vault could be opened, and nothing more has to be fetched.
	Ready bool
}

// PlatformBackupRunner is the part of a BackupProvider that backs up
// Serendip's own state (spec 038 plan decisions 1 to 3). The caller goes
// through the steps in order:
//
//  1. PreparePlatform, until every part is Ready. Nothing is stopped yet.
//  2. With the services stopped, CopyPlatformPart for each of them.
//  3. With the services started again, UploadPlatformPart for each, one
//     at a time, until it's Done.
//  4. SendPlatformHost, then UploadPlatformPart of the host part, last: a
//     backup without it is never listed.
type PlatformBackupRunner interface {
	// PreparePlatform gets every part of run ready. It may be repeated. A
	// refusal that's final wraps ErrBackupRefused, and it answers
	// ErrVolumeBusy while other work on the install's backups is running.
	PreparePlatform(ctx context.Context, a BackupAccess, run PlatformRun) error
	ObservePlatformPart(ctx context.Context, run PlatformRun, part resource.PlatformPart) (PlatformObservation, error)
	// CopyPlatformPart copies a stopped service's files aside, and answers
	// once that's done. An error means there's no copy.
	CopyPlatformPart(ctx context.Context, run PlatformRun, part resource.PlatformPart) (PlatformFiles, error)
	// SendPlatformHost hands over the host part's files, and answers once
	// each arrived whole.
	SendPlatformHost(ctx context.Context, run PlatformRun, about PlatformAbout, files []PlatformFile) error
	// UploadPlatformPart starts the part's upload. It may be repeated.
	UploadPlatformPart(ctx context.Context, run PlatformRun, part resource.PlatformPart) error
	// RemovePlatform removes what the run left on the platform, its copies
	// and credentials included, stopping what's still going. gone is false
	// while something of it is left.
	RemovePlatform(ctx context.Context, id string) (gone bool, err error)
	// ForgetPlatform deletes a backup from the vault, the host part first,
	// so a delete that's cut short leaves no backup that looks good. It's
	// called until done, like ForgetBackup.
	ForgetPlatform(ctx context.Context, a BackupAccess, install, id string) (done bool, err error)
}

// FoundPlatformBackup is a whole platform backup in a vault.
type FoundPlatformBackup struct {
	ID string
	// Host is the host part's snapshot.
	Host  string
	About PlatformAbout
}

// PlatformRestorer is the part of a BackupProvider that brings a platform
// backup back. Each call answers once it's done, and cleans up after
// itself. One at a time for an install: a call ends another's Job, taking
// it for one that was cut short.
type PlatformRestorer interface {
	// ListPlatform lists an install's whole backups, newest first.
	ListPlatform(ctx context.Context, a BackupAccess, install string) ([]FoundPlatformBackup, error)
	// FetchPlatformHost writes the backup's host files to what create
	// answers, and their checksums are compared on both ends.
	FetchPlatformHost(ctx context.Context, a BackupAccess, install string, b FoundPlatformBackup, create func(name string) (io.WriteCloser, error)) error
	// FillPlatformPart makes the volumes of a stopped service exactly what
	// the backup has, deleting what else is in them. It answers what they
	// hold then, to compare with what CopyPlatformPart answered.
	FillPlatformPart(ctx context.Context, a BackupAccess, install string, b FoundPlatformBackup, s PlatformService) (PlatformFiles, error)
}

// VaultMarker reads and writes a vault's owner mark: which install makes
// its platform backups there (spec 038 plan decision 7).
type VaultMarker interface {
	// ReadVaultMark answers the install's ID, "" when there's no mark. A
	// vault that can't be used is a *VaultError.
	ReadVaultMark(ctx context.Context, a BackupAccess) (install string, err error)
	WriteVaultMark(ctx context.Context, a BackupAccess, install string) error
}
