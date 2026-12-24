package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// HTTPS is store.HTTPSStore over the platform_https table (migration 0019).
type HTTPS struct{ db *sql.DB }

// NewHTTPS returns the HTTPS setting's store on db.
func NewHTTPS(db *sql.DB) *HTTPS { return &HTTPS{db: db} }

var _ store.HTTPSStore = (*HTTPS)(nil)

// Audit resource IDs under resource.KindHTTPS.
const (
	httpsAuditSetting  = "https"
	httpsAuditImported = "imported-certificate"
)

// GetHTTPS reads the setting, or the localhost default when none is stored.
func (h *HTTPS) GetHTTPS(ctx context.Context) (resource.HTTPSSetting, error) {
	s, _, err := readHTTPS(ctx, h.db)
	return s, err
}

// readHTTPS reads the row, and says whether there is one.
func readHTTPS(ctx context.Context, q queryRower) (resource.HTTPSSetting, bool, error) {
	var (
		s                                      resource.HTTPSSetting
		ds, cs, dir, email, provider, secret   string
		settings, status, updatedBy, updatedAt string
		imported                               sql.NullString
		observed                               int64
	)
	err := q.QueryRowContext(ctx, `SELECT domain, domain_source, certificate_source, acme_directory,
		acme_email, acme_dns_provider, acme_dns_credentials_secret, acme_dns_settings, imported,
		generation, observed_generation, status, updated_by, updated_at
		FROM platform_https WHERE id = 1`).Scan(&s.Spec.Domain, &ds, &cs, &dir, &email, &provider, &secret,
		&settings, &imported, &s.Generation, &observed, &status, &updatedBy, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return resource.DefaultHTTPS(), false, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("sqlite: https: %w", err)
	}
	s.Spec.DomainSource, s.Spec.CertificateSource = resource.DomainSource(ds), resource.CertificateSource(cs)
	if s.Spec.CertificateSource == resource.CertificateACME {
		a := &resource.ACMESettings{Directory: dir, Email: email, DNS: resource.ACMEDNS{Provider: provider, CredentialsSecret: secret}}
		if err := json.Unmarshal([]byte(settings), &a.DNS.Settings); err != nil {
			return s, false, fmt.Errorf("sqlite: https: acme_dns_settings: %w", err)
		}
		if len(a.DNS.Settings) == 0 {
			a.DNS.Settings = nil
		}
		s.Spec.ACME = a
	}
	if imported.Valid {
		s.Imported = new(resource.ImportedCertificate)
		if err := json.Unmarshal([]byte(imported.String), s.Imported); err != nil {
			return s, false, fmt.Errorf("sqlite: https: imported: %w", err)
		}
	}
	if err := json.Unmarshal([]byte(status), &s.Status); err != nil {
		return s, false, fmt.Errorf("sqlite: https: status: %w", err)
	}
	s.Status.ObservedGeneration = observed
	s.UpdatedBy = updatedBy
	if updatedAt != "" {
		if s.UpdatedAt, err = time.Parse(parseLayout, updatedAt); err != nil {
			return s, false, fmt.Errorf("sqlite: https: updated_at: %w", err)
		}
	}
	return s, true, nil
}

// PutHTTPS stores spec (store.HTTPSStore).
func (h *HTTPS) PutHTTPS(ctx context.Context, spec resource.HTTPSSpec, generation int64, credentials []string) (resource.HTTPSSetting, error) {
	return h.inTx(ctx, "put https", func(tx *sql.Tx) (resource.HTTPSSetting, error) {
		return putHTTPSIn(ctx, tx, spec, generation, credentials)
	})
}

// PutHTTPSIn is PutHTTPS inside a transaction DB.Atomically opened on this
// store's database (store.HTTPSStore), such as setup's confirm.
func (h *HTTPS) PutHTTPSIn(ctx context.Context, t store.Tx, spec resource.HTTPSSpec, generation int64, credentials []string) (resource.HTTPSSetting, error) {
	tx, err := sqliteTx(t, h.db)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	return putHTTPSIn(ctx, tx.tx, spec, generation, credentials)
}

func putHTTPSIn(ctx context.Context, tx *sql.Tx, spec resource.HTTPSSpec, generation int64, credentials []string) (resource.HTTPSSetting, error) {
	if err := spec.Validate(); err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: put https: %w", err)
	}
	if err := resource.ValidateCredentialNames(credentials); err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: put https: %w", err)
	}
	if len(credentials) > 0 && (spec.ACME == nil || spec.ACME.DNS.CredentialsSecret == "") {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: put https: %w: acme.dns.credentials: only the %s source with its credentials Secret takes credentials",
			resource.ErrValidation, resource.CertificateACME)
	}
	// New credentials are a change even when the spec isn't: the audit
	// records that they were replaced, never what they are.
	force := len(credentials) > 0
	return changeIn(ctx, tx, "put https", generation, httpsAuditSetting, force, func(s *resource.HTTPSSetting) (any, any, error) {
		if spec.CertificateSource == resource.CertificateImported {
			if s.Imported == nil {
				return nil, nil, fmt.Errorf("%w: certificateSource: no certificate is imported; import one that names %s and *.%s first", resource.ErrValidation, spec.Domain, spec.Domain)
			}
			if err := s.Imported.Covers(spec.Domain); err != nil {
				return nil, nil, err
			}
		}
		before := httpsSpecAudit{Spec: s.Spec, Generation: s.Generation}
		s.Spec = spec
		after := httpsSpecAudit{Spec: s.Spec, Generation: s.Generation + 1}
		if force {
			after.Credentials = make(map[string]string, len(credentials))
			for _, c := range credentials {
				after.Credentials[c] = resource.SecretSet
			}
		}
		return before, after, nil
	})
}

// SetImportedCertificate stores the uploaded certificate's record
// (store.HTTPSStore). Its times are kept in UTC.
func (h *HTTPS) SetImportedCertificate(ctx context.Context, c resource.ImportedCertificate, generation int64) (resource.HTTPSSetting, error) {
	return h.inTx(ctx, "set imported certificate", func(tx *sql.Tx) (resource.HTTPSSetting, error) {
		return setImportedIn(ctx, tx, c, generation)
	})
}

// SetImportedCertificateIn is SetImportedCertificate inside a transaction
// DB.Atomically opened on this store's database (store.HTTPSStore).
func (h *HTTPS) SetImportedCertificateIn(ctx context.Context, t store.Tx, c resource.ImportedCertificate, generation int64) (resource.HTTPSSetting, error) {
	tx, err := sqliteTx(t, h.db)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	return setImportedIn(ctx, tx.tx, c, generation)
}

func setImportedIn(ctx context.Context, tx *sql.Tx, c resource.ImportedCertificate, generation int64) (resource.HTTPSSetting, error) {
	if err := c.Validate(); err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: set imported certificate: %w", err)
	}
	c.NotBefore, c.NotAfter, c.ImportedAt = c.NotBefore.UTC(), c.NotAfter.UTC(), c.ImportedAt.UTC()
	return changeIn(ctx, tx, "set imported certificate", generation, httpsAuditImported, false, func(s *resource.HTTPSSetting) (any, any, error) {
		if s.Spec.CertificateSource == resource.CertificateImported {
			if err := c.Covers(s.Spec.Domain); err != nil {
				return nil, nil, err
			}
		}
		before := httpsImportedAudit{Imported: s.Imported}
		s.Imported = &c
		return before, httpsImportedAudit{Imported: &c}, nil
	})
}

// RemoveImportedCertificate removes the uploaded certificate's record, with
// the Approval ctx carries (store.HTTPSStore).
func (h *HTTPS) RemoveImportedCertificate(ctx context.Context) (resource.HTTPSSetting, error) {
	intent, ok := store.ApprovalFrom(ctx)
	if !ok {
		return resource.HTTPSSetting{}, store.ErrNoApproval
	}
	const what = "remove imported certificate"
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: %w", what, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	was, _, err := readHTTPS(ctx, tx)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	if was.Imported == nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: none is imported: %w", what, store.ErrNotFound)
	}
	rec := *was.Imported
	if t := intent.Approval.Spec.Action.Target; t.Kind == resource.KindImportedCertificate && t.ID != rec.SHA256 {
		return resource.HTTPSSetting{}, fmt.Errorf("%w: the approval names certificate %s, and %s is imported now", store.ErrStale, t.ID, rec.SHA256)
	}
	if err := checkIntent(intent, resource.KindImportedCertificate, rec.SHA256, false); err != nil {
		return resource.HTTPSSetting{}, err
	}
	s, err := changeIn(ctx, tx, what, was.Generation, httpsAuditImported, false, func(s *resource.HTTPSSetting) (any, any, error) {
		if s.Spec.CertificateSource == resource.CertificateImported {
			return nil, nil, fmt.Errorf("the certificate is in use: the certificate source is %s; choose another first: %w", resource.CertificateImported, store.ErrInUse)
		}
		before := httpsImportedAudit{Imported: s.Imported}
		s.Imported = nil
		return before, httpsImportedAudit{}, nil
	})
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	recJSON, err := json.Marshal(rec)
	if err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: %w", what, err)
	}
	name := strings.Join(rec.Names, ", ")
	target := resource.Metadata{Kind: resource.KindImportedCertificate, ID: rec.SHA256, Name: name}
	removed := []removedRow{{ref: graph.ResourceRef{Kind: resource.KindImportedCertificate, ID: rec.SHA256}, name: name, spec: recJSON}}
	// No bus here: the Approval's created event isn't published, and
	// nothing waits on a policy-approved one.
	if _, err := recordApproval(ctx, tx, intent, target, nil, removed, s.UpdatedAt); err != nil {
		return resource.HTTPSSetting{}, err
	}
	if err := tx.Commit(); err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: %w", what, err)
	}
	return s, nil
}

type httpsSpecAudit struct {
	Spec       resource.HTTPSSpec `json:"spec"`
	Generation int64              `json:"generation"`
	// Credentials are the DNS credentials replaced with the change, each
	// resource.SecretSet.
	Credentials map[string]string `json:"credentials,omitempty"`
}

type httpsImportedAudit struct {
	Imported *resource.ImportedCertificate `json:"imported"`
}

// inTx runs fn in a transaction of its own and commits what it wrote.
func (h *HTTPS) inTx(ctx context.Context, what string, fn func(*sql.Tx) (resource.HTTPSSetting, error)) (resource.HTTPSSetting, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: %w", what, err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	s, err := fn(tx)
	if err != nil {
		return resource.HTTPSSetting{}, err
	}
	if err := tx.Commit(); err != nil {
		return resource.HTTPSSetting{}, fmt.Errorf("sqlite: %s: %w", what, err)
	}
	return s, nil
}

// changeIn runs one change to the setting's spec or imported record inside
// tx: the generation check (a stale one is a conflict even when nothing
// would change), edit (which answers the audit's before and after), a
// no-op when nothing changed (unless force), then the write with the next
// generation and its audit row.
func changeIn(ctx context.Context, tx *sql.Tx, what string, generation int64, auditID string, force bool, edit func(*resource.HTTPSSetting) (before, after any, err error)) (resource.HTTPSSetting, error) {
	fail := func(err error) (resource.HTTPSSetting, error) { return resource.HTTPSSetting{}, err }
	was, _, err := readHTTPS(ctx, tx)
	if err != nil {
		return fail(err)
	}
	if was.Generation != generation {
		return fail(fmt.Errorf("sqlite: %s: generation %d, stored %d: %w", what, generation, was.Generation, store.ErrConflict))
	}
	s := was
	before, after, err := edit(&s)
	if err != nil {
		return fail(fmt.Errorf("sqlite: %s: %w", what, err))
	}
	if same, err := sameHTTPS(was, s); err != nil {
		return fail(fmt.Errorf("sqlite: %s: %w", what, err))
	} else if same && !force {
		return was, nil
	}
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		return fail(fmt.Errorf("sqlite: %s: %w", what, err))
	}
	afterJSON, err := json.Marshal(after)
	if err != nil {
		return fail(fmt.Errorf("sqlite: %s: %w", what, err))
	}
	s.Generation++
	s.UpdatedBy = audit.ActorFrom(ctx)
	now := time.Now().UTC()
	s.UpdatedAt = now
	if err := writeHTTPS(ctx, tx, s); err != nil {
		return fail(fmt.Errorf("sqlite: %s: %w", what, err))
	}
	if err := writeAudit(ctx, tx, httpsAuditRecord(ctx, auditID, beforeJSON, afterJSON, now)); err != nil {
		return fail(err)
	}
	return s, nil
}

// sameHTTPS says whether a and b have the same spec and imported record.
func sameHTTPS(a, b resource.HTTPSSetting) (bool, error) {
	type desired struct {
		Spec     resource.HTTPSSpec
		Imported *resource.ImportedCertificate
	}
	aj, err := json.Marshal(desired{a.Spec, a.Imported})
	if err != nil {
		return false, err
	}
	bj, err := json.Marshal(desired{b.Spec, b.Imported})
	if err != nil {
		return false, err
	}
	return bytes.Equal(aj, bj), nil
}

// writeHTTPS writes s's spec, imported record, generation and who
// changed it; the status columns keep what they hold.
func writeHTTPS(ctx context.Context, tx *sql.Tx, s resource.HTTPSSetting) error {
	var dir, email, provider, secret string
	settings := []byte("{}")
	if a := s.Spec.ACME; a != nil {
		dir, email, provider, secret = a.Directory, a.Email, a.DNS.Provider, a.DNS.CredentialsSecret
		if len(a.DNS.Settings) > 0 {
			var err error
			if settings, err = json.Marshal(a.DNS.Settings); err != nil {
				return err
			}
		}
	}
	var updatedAt string
	if !s.UpdatedAt.IsZero() {
		updatedAt = s.UpdatedAt.UTC().Format(timeLayout)
	}
	var imported any
	if s.Imported != nil {
		doc, err := json.Marshal(s.Imported)
		if err != nil {
			return err
		}
		imported = string(doc)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO platform_https (id, domain, domain_source, certificate_source,
		acme_directory, acme_email, acme_dns_provider, acme_dns_credentials_secret, acme_dns_settings, imported,
		generation, updated_by, updated_at) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET domain = excluded.domain, domain_source = excluded.domain_source,
		certificate_source = excluded.certificate_source, acme_directory = excluded.acme_directory,
		acme_email = excluded.acme_email, acme_dns_provider = excluded.acme_dns_provider,
		acme_dns_credentials_secret = excluded.acme_dns_credentials_secret,
		acme_dns_settings = excluded.acme_dns_settings, imported = excluded.imported,
		generation = excluded.generation, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		s.Spec.Domain, string(s.Spec.DomainSource), string(s.Spec.CertificateSource), dir, email, provider, secret,
		string(settings), imported, s.Generation, s.UpdatedBy, updatedAt)
	return err
}

// SetHTTPSStatus writes the reconciler's status (store.HTTPSStore).
func (h *HTTPS) SetHTTPSStatus(ctx context.Context, st resource.HTTPSStatus) (bool, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	was, exists, err := readHTTPS(ctx, tx)
	if err != nil {
		return false, err
	}
	if st.ObservedGeneration < 0 || st.ObservedGeneration > was.Generation {
		return false, fmt.Errorf("sqlite: set https status: observed generation %d, stored generation %d: %w", st.ObservedGeneration, was.Generation, resource.ErrValidation)
	}
	if st.ObservedGeneration < was.Status.ObservedGeneration {
		return false, fmt.Errorf("sqlite: set https status: observed generation %d is behind the stored status's %d: %w", st.ObservedGeneration, was.Status.ObservedGeneration, store.ErrConflict)
	}
	before, err := json.Marshal(was.Status)
	if err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	after, err := json.Marshal(st)
	if err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	if bytes.Equal(before, after) {
		return false, nil
	}
	if !exists {
		// The localhost default, stored so its status has a row.
		if err := writeHTTPS(ctx, tx, was); err != nil {
			return false, fmt.Errorf("sqlite: set https status: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE platform_https SET status = ?, observed_generation = ? WHERE id = 1`,
		string(after), st.ObservedGeneration); err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	beforeAudit, err := json.Marshal(map[string]any{"status": json.RawMessage(before)})
	if err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	afterAudit, err := json.Marshal(map[string]any{"status": json.RawMessage(after)})
	if err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	if err := writeAudit(ctx, tx, httpsAuditRecord(ctx, httpsAuditSetting, beforeAudit, afterAudit, time.Now().UTC())); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("sqlite: set https status: %w", err)
	}
	return true, nil
}

func httpsAuditRecord(ctx context.Context, resourceID string, before, after []byte, at time.Time) audit.Record {
	return audit.Record{
		ID: id.New(), Actor: audit.ActorFrom(ctx), Interface: audit.InterfaceFrom(ctx),
		Kind: string(resource.KindHTTPS), ResourceID: resourceID,
		Before: before, After: after, At: at,
		PolicyDecision: audit.PolicyDecisionFrom(ctx), RequestID: audit.RequestIDFrom(ctx),
		ActorSubject: audit.SubjectFrom(ctx), ActorSponsor: audit.SponsorFrom(ctx), Cause: audit.CauseFrom(ctx),
	}
}
