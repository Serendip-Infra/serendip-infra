package resource

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// MaxSearchVolumes is how many volumes one search of a vault may name.
const MaxSearchVolumes = 100

// BackupAbout says what a backup is of. It's kept in the vault with the
// backup, encrypted like its files, so a new install can tell people what
// it found (spec 032 plan decision 8).
type BackupAbout struct {
	// Name is the RecoveryPoint's.
	Name        string            `json:"name,omitempty"`
	Consistency BackupConsistency `json:"consistency,omitempty"`
	// ComponentID and EnvironmentID are those of the install that made it.
	ComponentID   string `json:"componentId,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	BackupSource
}

// BackupSource is where a backup came from, as people know it: the names
// when it was made.
type BackupSource struct {
	Project     string `json:"project,omitempty"`
	Application string `json:"application,omitempty"`
	Component   string `json:"component,omitempty"`
	Environment string `json:"environment,omitempty"`
	// Volume is its name in the Component, MountPath where the app had it
	// and VolumeSizeBytes the size it was given.
	Volume          string `json:"volume,omitempty"`
	MountPath       string `json:"mountPath,omitempty"`
	VolumeSizeBytes int64  `json:"volumeSizeBytes,omitempty"`
}

// VaultSearchPhase is where a search of a vault is.
type VaultSearchPhase string

const (
	VaultSearchQueued    VaultSearchPhase = "Queued"
	VaultSearchRunning   VaultSearchPhase = "Running"
	VaultSearchSucceeded VaultSearchPhase = "Succeeded"
	VaultSearchFailed    VaultSearchPhase = "Failed"
)

// Done reports whether the phase is final.
func (p VaultSearchPhase) Done() bool { return p == VaultSearchSucceeded || p == VaultSearchFailed }

// VaultSearch is the last search of a vault for the backups in it. A new
// install finds an earlier one's this way. With a Project, those Serendip
// has no record of get one there, and can then be restored.
type VaultSearch struct {
	// ID names its run on the platform.
	ID      string `json:"id"`
	Project string `json:"project,omitempty"`
	// Volumes limits the search to these, by the ID their backups are
	// under; empty is all.
	Volumes     []string         `json:"volumes,omitempty"`
	RequestedBy *ApprovalActor   `json:"requestedBy,omitempty"`
	RequestedAt time.Time        `json:"requestedAt"`
	Phase       VaultSearchPhase `json:"phase"`
	StartedAt   *time.Time       `json:"startedAt,omitempty"`
	FinishedAt  *time.Time       `json:"finishedAt,omitempty"`
	// Reason and Message say why it failed.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Found is each volume with backups in the vault.
	Found []FoundVolume `json:"found,omitempty"`
	// Skipped is how many older volumes one search had no room for.
	Skipped int `json:"skipped,omitempty"`
	// Settled is set once nothing of it is left on the platform.
	Settled bool `json:"settled,omitempty"`
}

// FoundVolume is one volume's backups in a vault.
type FoundVolume struct {
	// Volume is the ID its backups are under. The Volume may be long gone.
	Volume string `json:"volume"`
	// Source is as its newest backup has it; nil when that doesn't say.
	Source  *BackupSource `json:"source,omitempty"`
	Backups int           `json:"backups"`
	// Recorded is how many of them this Serendip has a RecoveryPoint for.
	Recorded int        `json:"recorded"`
	Oldest   *time.Time `json:"oldest,omitempty"`
	Newest   *time.Time `json:"newest,omitempty"`
	// Reason and Message say why its backups couldn't be read.
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

var searchVolumeRE = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// ValidateSearchVolumes checks the volumes a search is limited to.
func ValidateSearchVolumes(ids []string) error {
	var errs FieldErrors
	if len(ids) > MaxSearchVolumes {
		errs = append(errs, FieldError{"volumes", fmt.Sprintf("at most %d; leave it out to search for all", MaxSearchVolumes)})
	}
	for i, id := range ids {
		if !searchVolumeRE.MatchString(id) {
			errs = append(errs, FieldError{fmt.Sprintf("volumes[%d]", i), "a Volume's ID, as a search shows it"})
		} else if slices.Contains(ids[:i], id) {
			errs = append(errs, FieldError{fmt.Sprintf("volumes[%d]", i), "named twice"})
		}
	}
	return orNil(errs)
}

// Clone is a copy that can be changed.
func (s *VaultSearch) Clone() *VaultSearch {
	if s == nil {
		return nil
	}
	c := *s
	c.Found = slices.Clone(s.Found)
	return &c
}
