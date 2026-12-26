package store

import (
	"context"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// HTTPSStore keeps the platform's HTTPS setting (specs/034 plan decision
// 4): one setting, its uploaded certificate's record, and the HTTPS
// reconciler's status. Each change and its audit row, with the actor and
// interface from ctx, are one transaction.
type HTTPSStore interface {
	// GetHTTPS reads the setting; with none stored, resource.DefaultHTTPS.
	GetHTTPS(ctx context.Context) (resource.HTTPSSetting, error)
	// PutHTTPS stores spec if the stored generation is still generation
	// (0 when none was stored), and answers the setting with the next
	// generation. A stale generation is ErrConflict, even for a spec equal
	// to the stored one; with the current generation, an equal spec
	// changes nothing. spec must be valid, and with the imported source the
	// stored uploaded certificate must cover its domain
	// (resource.ErrValidation otherwise).
	//
	// credentials names the DNS provider's secret fields written with this
	// change; their values went to spec's credentials Secret, never here. A
	// change that names any is stored even when spec equals the stored
	// one, and its audit row shows each as resource.SecretSet. They go with
	// the ACME source and its credentials Secret only.
	PutHTTPS(ctx context.Context, spec resource.HTTPSSpec, generation int64, credentials []string) (resource.HTTPSSetting, error)
	// PutHTTPSIn is PutHTTPS inside a transaction Atomic opened on the
	// same database (setup's confirm stores the choice with the rest).
	PutHTTPSIn(ctx context.Context, tx Tx, spec resource.HTTPSSpec, generation int64, credentials []string) (resource.HTTPSSetting, error)
	// SetImportedCertificate stores the uploaded certificate's record on
	// the same terms as PutHTTPS. While the source is imported it must
	// cover the domain.
	SetImportedCertificate(ctx context.Context, c resource.ImportedCertificate, generation int64) (resource.HTTPSSetting, error)
	// SetImportedCertificateIn is SetImportedCertificate inside a
	// transaction Atomic opened on the same database.
	SetImportedCertificateIn(ctx context.Context, tx Tx, c resource.ImportedCertificate, generation int64) (resource.HTTPSSetting, error)
	// RemoveImportedCertificate removes the uploaded certificate's record.
	// It's a delete (constitution 5): ctx must carry an approval for
	// exactly it, named resource.KindImportedCertificate and its SHA256
	// (ErrNoApproval otherwise, ErrStale when another certificate is
	// stored now), and the Approval is recorded as Executed in the same
	// transaction. ErrNotFound with none stored; ErrInUse while the source
	// is imported.
	RemoveImportedCertificate(ctx context.Context) (resource.HTTPSSetting, error)
	// SetHTTPSStatus writes the reconciler's status, and says whether it
	// changed anything: a status equal to the stored one writes nothing.
	// Its ObservedGeneration can't be ahead of the stored generation
	// (resource.ErrValidation) or behind the stored status's
	// (ErrConflict). A status whose ObservedGeneration is behind the
	// setting's Generation is about an older spec: its Ready isn't the
	// current spec's.
	SetHTTPSStatus(ctx context.Context, st resource.HTTPSStatus) (bool, error)
}
