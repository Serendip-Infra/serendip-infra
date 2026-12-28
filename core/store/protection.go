package store

import (
	"context"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// ProtectionStore keeps the platform's protection setting (spec 035 plan
// decision 12). Each change and its audit row are one transaction.
type ProtectionStore interface {
	GetProtection(ctx context.Context) (resource.ProtectionSetting, error)
	// PutProtection stores mode. A generation, when given, must be the stored
	// one (ErrConflict otherwise). The mode already stored changes nothing.
	PutProtection(ctx context.Context, mode resource.ProtectionMode, generation *int64) (resource.ProtectionSetting, error)
	// SetProtectionStatus writes the reconciler's status unless it's the
	// stored one. One about an older generation than the stored status's is
	// ErrConflict.
	SetProtectionStatus(ctx context.Context, st resource.ProtectionStatus) error
}
