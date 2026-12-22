package resource

import "time"

// KindVolume is a primary storage request (resource-model.md
// "Cross-cutting infrastructure resources" calls this "Storage" --
// this spec names the resource kind "Volume" instead, deliberately, to
// avoid colliding with "Storage" already being used throughout
// capability-model.md/storage.md as the *capability* name. A resource
// kind and the capability it belongs to sharing one name would be
// confusing in API paths, logs, and error messages
// (specs/007-storage-local-path-provider/spec.md).
const KindVolume Kind = "Volume"

// VolumeSpec is a size and, for an app's volume (spec 032), what it's
// for. The server sets Component, Environment and Name together; a Volume
// made on its own through the API has none of them and works as spec 007
// built it.
type VolumeSpec struct {
	SizeBytes int64 `json:"sizeBytes"`
	// Component and Environment are IDs, and Name is the volume's name in
	// the Component.
	Component   string `json:"component,omitempty"`
	Environment string `json:"environment,omitempty"`
	Name        string `json:"name,omitempty"`
	// Storage is where an app's data is kept, fixed once the Volume is made.
	// Empty is local.
	Storage VolumeStorage `json:"storage,omitempty"`
}

// VolumeStatus's "Bound" Condition is True once the backing storage is
// usable, False if provisioning failed or it exists but isn't bound yet,
// Unknown if no storage provider is configured at all. The fields below
// it are for an app's volume (spec 032), and each is left out while it
// isn't known.
type VolumeStatus struct {
	Status
	// Claim is the platform's name for the storage in use now. A restore
	// replaces it. Opaque.
	Claim string `json:"claim,omitempty"`
	// AttachedTo is the ID of the Deployment using the Volume. Empty means
	// unattached: the data is kept until the Volume is deleted.
	AttachedTo string `json:"attachedTo,omitempty"`
	// Nodes are the machines that hold the data.
	Nodes      []string          `json:"nodes,omitempty"`
	Protection *VolumeProtection `json:"protection,omitempty"`
	// SizeEnforced is false when the storage lets files grow past the
	// size, as local storage does.
	SizeEnforced *bool `json:"sizeEnforced,omitempty"`
	// Expandable is true when the storage can grow the Volume in place.
	// Nothing shrinks one.
	Expandable bool         `json:"expandable,omitempty"`
	Usage      *VolumeUsage `json:"usage,omitempty"`
	// LastBackup is when the last good backup was taken. nil: never.
	LastBackup *time.Time `json:"lastBackup,omitempty"`
	// Restore is the last restore into the Volume. nil: never.
	Restore *VolumeRestore `json:"restore,omitempty"`
	// Resume is the choice made for it when Serendip resumed after a
	// platform restore (spec 038), until the Volume's reconciler has seen
	// whether its storage came back: only storage that's gone is replaced.
	Resume *VolumeResume `json:"resume,omitempty"`
}

// VolumeResume is a Volume's choice at the resume after a platform restore,
// and who made it, when.
type VolumeResume struct {
	Choice        VolumeChoice  `json:"choice"`
	RecoveryPoint string        `json:"recoveryPoint,omitempty"`
	By            ApprovalActor `json:"by"`
	At            time.Time     `json:"at"`
}

type Volume = Resource[VolumeSpec, VolumeStatus]
