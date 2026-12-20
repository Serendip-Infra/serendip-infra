package resource

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ComponentVolume is storage a Component keeps its files in (spec 032;
// Azure: a storage mount backed by a managed disk). Each Deployment gets
// a Volume of its own for it, so Environments never share data. Like
// SecretFiles it isn't part of a release.
type ComponentVolume struct {
	// Name is unique in the Component, and a DNS label.
	Name string `json:"name"`
	// MountPath is the directory in the container, absolute.
	MountPath string `json:"mountPath"`
	// SizeBytes is the size asked for. Storage that doesn't enforce sizes
	// says so in the Volume's status.
	SizeBytes int64 `json:"sizeBytes"`
	// Storage is where the data is kept; empty is local.
	Storage VolumeStorage `json:"storage,omitempty"`
}

// VolumeStorage is the kind of storage a volume is kept on (Azure: a
// managed disk's redundancy).
type VolumeStorage string

const (
	// StorageLocal keeps one copy, on the disk of the node the app runs on.
	// It's the default, and stored as the empty string.
	StorageLocal VolumeStorage = "local"
	// StorageReplicated keeps copies on several nodes, so the app can move
	// when one is lost. It needs the replicated storage package.
	StorageReplicated VolumeStorage = "replicated"
)

// Or is s, or other when s isn't set.
func (s VolumeStorage) Or(other VolumeStorage) VolumeStorage {
	if s == "" {
		return other
	}
	return s
}

// Replicated reports whether s asks for replicated storage.
func (s VolumeStorage) Replicated() bool { return s == StorageReplicated }

// VolumeOverride is one Environment's own size or storage for a declared
// volume. What's left out is the Component's.
type VolumeOverride struct {
	Name      string        `json:"name"`
	SizeBytes int64         `json:"sizeBytes,omitempty"`
	Storage   VolumeStorage `json:"storage,omitempty"`
}

// Limits on declared volumes.
const (
	MaxComponentVolumes = 8
	MinVolumeBytes      = 1 << 20
	MaxVolumeBytes      = 16 << 40
)

// volumeNameRE is a DNS label; the length leaves room for the prefix a
// provider puts before it.
var volumeNameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,48}[a-z0-9])?$`)

// ValidateComponentVolumes checks a Component's volumes: names, paths,
// sizes, the limit, and that no directory is inside another volume's or
// the secret files'.
func ValidateComponentVolumes(s ComponentSpec) error {
	if len(s.Volumes) > MaxComponentVolumes {
		return fmt.Errorf("%w: volumes: at most %d", ErrValidation, MaxComponentVolumes)
	}
	for i, v := range s.Volumes {
		at := fmt.Sprintf("volumes[%d]", i)
		if !volumeNameRE.MatchString(v.Name) {
			return fmt.Errorf("%w: %s.name: %q isn't a name (lowercase letters, digits and '-', at most 50)", ErrValidation, at, v.Name)
		}
		if err := validateMountPath(at+".mountPath", v.MountPath); err != nil {
			return err
		}
		if err := validateVolumeSize(at+".sizeBytes", v.SizeBytes); err != nil {
			return err
		}
		if err := validateVolumeStorage(at+".storage", v.Storage); err != nil {
			return err
		}
		for _, o := range s.Volumes[:i] {
			if o.Name == v.Name {
				return fmt.Errorf("%w: %s.name: %s is named twice", ErrValidation, at, v.Name)
			}
			if pathsOverlap(o.MountPath, v.MountPath) {
				return fmt.Errorf("%w: %s.mountPath: %s overlaps volume %s at %s", ErrValidation, at, v.MountPath, o.Name, o.MountPath)
			}
		}
	}
	return checkVolumesBesideSecretFiles(s.Volumes, MergeSecretFiles(s.SecretFiles, nil))
}

// validateVolumeOverrides checks the list on its own; whether each name
// is declared needs the Component (ValidateDeploymentVolumes).
func validateVolumeOverrides(list []VolumeOverride) error {
	if len(list) > MaxComponentVolumes {
		return fmt.Errorf("%w: overrides.volumes: at most %d", ErrValidation, MaxComponentVolumes)
	}
	seen := map[string]bool{}
	for i, v := range list {
		at := fmt.Sprintf("overrides.volumes[%d]", i)
		if !volumeNameRE.MatchString(v.Name) {
			return fmt.Errorf("%w: %s.name: the name of one of the Component's volumes is required", ErrValidation, at)
		}
		if seen[v.Name] {
			return fmt.Errorf("%w: %s.name: %s is named twice", ErrValidation, at, v.Name)
		}
		seen[v.Name] = true
		if v.SizeBytes != 0 || v.Storage == "" {
			if err := validateVolumeSize(at+".sizeBytes", v.SizeBytes); err != nil {
				return err
			}
		}
		if err := validateVolumeStorage(at+".storage", v.Storage); err != nil {
			return err
		}
	}
	return nil
}

// ValidateDeploymentVolumes checks a Deployment's overrides against its
// Component's volumes: each overridden volume is declared, and the secret
// files' directory is clear of them.
func ValidateDeploymentVolumes(o DeploymentOverrides, comp ComponentSpec) error {
	for i, v := range o.Volumes {
		if !slices.ContainsFunc(comp.Volumes, func(c ComponentVolume) bool { return c.Name == v.Name }) {
			return fmt.Errorf("%w: overrides.volumes[%d].name: the Component declares no volume %q", ErrValidation, i, v.Name)
		}
	}
	return checkVolumesBesideSecretFiles(comp.Volumes, MergeSecretFiles(comp.SecretFiles, o.SecretFiles))
}

// ValidateVolumeReplicas refuses more than one replica for a Deployment
// whose Component has volumes, since one pod at a time may write to them.
func ValidateVolumeReplicas(o DeploymentOverrides, comp ComponentSpec) error {
	if len(comp.Volumes) == 0 {
		return nil
	}
	if n, ok := replicasOf(o.Config); ok && n > 1 {
		return fmt.Errorf("%w: overrides.config.replicas: the Component has a volume, which one pod at a time may use, so it runs at most 1 replica", ErrValidation)
	}
	return nil
}

func checkVolumesBesideSecretFiles(volumes []ComponentVolume, files *SecretFiles) error {
	if files == nil {
		return nil
	}
	for _, v := range volumes {
		if pathsOverlap(v.MountPath, files.MountPath) {
			return fmt.Errorf("%w: volume %s: %s overlaps the secret files' directory %s", ErrValidation, v.Name, v.MountPath, files.MountPath)
		}
	}
	return nil
}

// pathsOverlap reports whether two clean absolute paths are the same or
// one is inside the other.
func pathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func validateVolumeSize(field string, n int64) error {
	if n < MinVolumeBytes || n > MaxVolumeBytes {
		return fmt.Errorf("%w: %s: between 1 MiB and 16 TiB, in bytes", ErrValidation, field)
	}
	return nil
}

func validateVolumeStorage(field string, s VolumeStorage) error {
	switch s {
	case "", StorageLocal, StorageReplicated:
		return nil
	}
	return fmt.Errorf("%w: %s: %q isn't a kind of storage; use local or replicated", ErrValidation, field, s)
}

// replicasOf reads config.replicas, whichever number type the decoder
// gave it. What isn't a number is the platform schema's to refuse.
func replicasOf(config map[string]any) (float64, bool) {
	switch n := config["replicas"].(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		// One too large for a float64 parses to +Inf with an error, and is
		// still more than 1.
		f, err := strconv.ParseFloat(n.String(), 64)
		return f, err == nil || math.IsInf(f, 1)
	}
	return 0, false
}

// MergeVolumes is what a Deployment mounts: the Component's volumes, each
// with the override's size and storage if there are any, sorted by name.
func MergeVolumes(declared []ComponentVolume, overrides []VolumeOverride) []ComponentVolume {
	out := slices.Clone(declared)
	for i := range out {
		for _, o := range overrides {
			if o.Name != out[i].Name {
				continue
			}
			if o.SizeBytes != 0 {
				out[i].SizeBytes = o.SizeBytes
			}
			out[i].Storage = o.Storage.Or(out[i].Storage)
		}
	}
	slices.SortFunc(out, func(a, b ComponentVolume) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// ForComponent reports whether the Volume belongs to a Component in an
// Environment, rather than having been made on its own (spec 007).
func (s VolumeSpec) ForComponent() bool { return s.Component != "" }

// ValidateVolumeSpec checks a Volume: its size, and that the Component,
// the Environment and the name are given together or not at all. A Volume
// made on its own keeps spec 007's rule, which leaves its size to the
// storage provider.
func ValidateVolumeSpec(s VolumeSpec) error {
	if s.Component == "" && s.Environment == "" && s.Name == "" {
		return nil
	}
	if !validRefID(s.Component) || !validRefID(s.Environment) || !volumeNameRE.MatchString(s.Name) {
		return fmt.Errorf("%w: a Component's volume needs its component, environment and name", ErrValidation)
	}
	if err := validateVolumeStorage("storage", s.Storage); err != nil {
		return err
	}
	return validateVolumeSize("sizeBytes", s.SizeBytes)
}

// VolumeKey is a Volume's unique key in the store: one for each
// Component, Environment and name, so a Deployment deleted and made again
// finds its data, and two passes can't make two. A Volume made on its own
// has none.
func VolumeKey(s VolumeSpec) string {
	if !s.ForComponent() {
		return ""
	}
	return s.Component + "/" + s.Environment + "/" + s.Name
}

// NewComponentVolume is the Volume for v of a Component in an
// Environment. The Environment owns it and it depends on the Component,
// so it's deleted with either one (GoesWithDependency). It has no edge to
// the Deployment, whose delete leaves the data in place.
func NewComponentVolume(component Metadata, environment string, v ComponentVolume) Volume {
	storage := v.Storage
	if !storage.Replicated() {
		storage = "" // as Volumes from before there was a choice
	}
	return Volume{
		Metadata: Metadata{
			Name: component.Name + "-" + v.Name, Kind: KindVolume,
			OwnerRefs:     []OwnerRef{{Kind: KindEnvironment, ID: environment}},
			Relationships: []Relationship{{Type: EdgeDependsOn, TargetKind: KindComponent, TargetID: component.ID}},
		},
		Spec: VolumeSpec{SizeBytes: v.SizeBytes, Component: component.ID, Environment: environment, Name: v.Name, Storage: storage},
	}
}

// VolumeProtection is how far a Volume's data survives losing a node.
// It's never about backups, which are LastBackup (constitution 6).
type VolumeProtection struct {
	// Copies is how many nodes hold the data. 1 is no protection, and 0
	// means the data is gone.
	Copies int `json:"copies"`
	// Wanted is how many there should be, on replicated storage. While
	// Copies is lower, the missing ones are being made again.
	Wanted int `json:"wanted,omitempty"`
}

// VolumeUsage is the space a Volume's files took when last measured.
type VolumeUsage struct {
	Bytes      int64     `json:"bytes"`
	MeasuredAt time.Time `json:"measuredAt"`
}
