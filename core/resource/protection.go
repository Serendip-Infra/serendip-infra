package resource

import (
	"fmt"
	"time"
)

// KindProtection names the platform's protection setting in the audit log
// (spec 035 plan decision 12). Like KindHTTPS it isn't a stored resource
// kind: there is one setting, changed through its own route.
const KindProtection Kind = "PlatformProtection"

// ProtectionMode is what the cluster does with a change to a platform object
// that isn't Serendip's.
type ProtectionMode string

const (
	// ProtectionEnforce refuses it. New installs start here.
	ProtectionEnforce ProtectionMode = "enforce"
	// ProtectionReport warns and lets it through. Installs from before the
	// setting start here.
	ProtectionReport ProtectionMode = "report"
)

// Validate refuses anything but the two modes.
func (m ProtectionMode) Validate() error {
	switch m {
	case ProtectionEnforce, ProtectionReport:
		return nil
	}
	return fmt.Errorf("%w: mode: %q is neither %s nor %s", ErrValidation, m, ProtectionEnforce, ProtectionReport)
}

// ProtectionInCluster is what the cluster itself holds, whatever the setting
// says.
type ProtectionInCluster string

const (
	InClusterEnforce ProtectionInCluster = ProtectionInCluster(ProtectionEnforce)
	InClusterReport  ProtectionInCluster = ProtectionInCluster(ProtectionReport)
	// InClusterMissing: a part of it isn't there, so not everything is
	// protected.
	InClusterMissing ProtectionInCluster = "missing"
	// InClusterChanged: all of it is there, and not as Serendip writes it.
	InClusterChanged ProtectionInCluster = "changed"
	// InClusterNotAvailable: this cluster has no such rules.
	InClusterNotAvailable ProtectionInCluster = "notAvailable"
)

// ProtectionSetting is the setting and how far applying it got.
type ProtectionSetting struct {
	Mode       ProtectionMode
	Generation int64
	UpdatedBy  string
	UpdatedAt  time.Time
	Status     ProtectionStatus
}

// Conditions on the protection setting.
const (
	// ProtectionProtected is True only while the cluster refuses.
	ProtectionProtected = "Protected"
	// ProtectionIdentity is True while the cluster knows Serendip by its own
	// name. Nothing is applied before that: Serendip would lock itself out.
	ProtectionIdentity = "Identity"
)

// ProtectionStatus is what the protection reconciler last saw.
type ProtectionStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// InCluster is empty until the cluster was looked at, and keeps its last
	// value while the cluster doesn't answer (the conditions say that).
	InCluster  ProtectionInCluster `json:"inCluster,omitempty"`
	Conditions []Condition         `json:"conditions,omitempty"`
}
