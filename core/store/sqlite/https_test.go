package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func httpsAudits(t *testing.T, db *sql.DB, resourceID string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT actor || ' ' || interface || ' ' || after FROM audit_log
		WHERE kind = ? AND resource_id = ? ORDER BY at, rowid`, string(resource.KindHTTPS), resourceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func ownACME() resource.HTTPSSpec {
	return resource.HTTPSSpec{
		DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateACME,
		ACME: &resource.ACMESettings{
			Directory: "https://acme.example/directory", Email: "ops@example.com",
			DNS: resource.ACMEDNS{Provider: "tokenDNS", CredentialsSecret: "serendip-acme-dns", Settings: map[string]string{"zone": "example.com"}},
		},
	}
}

func imported(names ...string) resource.ImportedCertificate {
	now := time.Now().UTC().Truncate(time.Second)
	return resource.ImportedCertificate{
		SecretName: resource.CertificateImportedKeyPair, SHA256: strings.Repeat("ab", 32), Names: names,
		Issuer: "CN=Test CA", NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour),
		ImportedBy: "admin", ImportedAt: now,
	}
}

func TestHTTPS_PutAndGet(t *testing.T) {
	ctx := audit.WithInterface(audit.WithActor(context.Background(), "admin"), "api")
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)

	got, err := h.GetHTTPS(ctx)
	if err != nil || !reflect.DeepEqual(got, resource.DefaultHTTPS()) {
		t.Fatalf("a new store's setting = %+v, %v, want the localhost default", got, err)
	}

	spec := ownACME()
	put, err := h.PutHTTPS(ctx, spec, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if put.Generation != 1 || put.UpdatedBy != "admin" || put.UpdatedAt.IsZero() {
		t.Fatalf("put = %+v", put)
	}
	got, err = h.GetHTTPS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Spec, spec) || got.Generation != 1 || got.UpdatedBy != "admin" || !got.UpdatedAt.Equal(put.UpdatedAt) {
		t.Fatalf("read back %+v, want %+v", got, put)
	}
	if a := httpsAudits(t, db, "https"); len(a) != 1 || !strings.HasPrefix(a[0], "admin api ") ||
		!strings.Contains(a[0], `"generation":1`) || !strings.Contains(a[0], `"credentialsSecret":"serendip-acme-dns"`) {
		t.Fatalf("audit = %v", a)
	}

	// A stale generation is a conflict, and changes nothing.
	other := resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "other.example.com", CertificateSource: resource.CertificateInternalCA}
	if _, err := h.PutHTTPS(ctx, other, 0, nil); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a stale put = %v, want ErrConflict", err)
	}
	// The same spec again changes nothing: no new generation, no audit.
	again, err := h.PutHTTPS(ctx, ownACME(), 1, nil)
	if err != nil || again.Generation != 1 {
		t.Fatalf("the same spec = %+v, %v", again, err)
	}
	if a := httpsAudits(t, db, "https"); len(a) != 1 {
		t.Fatalf("an unchanged put wrote audit rows: %v", a)
	}
	// Back to localhost clears the ACME fields.
	back, err := h.PutHTTPS(ctx, resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}, 1, nil)
	if err != nil || back.Generation != 2 {
		t.Fatalf("back to localhost = %+v, %v", back, err)
	}
	got, _ = h.GetHTTPS(ctx)
	if got.Spec.ACME != nil || got.Spec.Domain != "" || got.Spec.On() {
		t.Fatalf("after localhost = %+v", got.Spec)
	}
	var dir, settings string
	if err := db.QueryRow(`SELECT acme_directory, acme_dns_settings FROM platform_https`).Scan(&dir, &settings); err != nil || dir != "" || settings != "{}" {
		t.Fatalf("stored ACME columns = %q, %q, %v", dir, settings, err)
	}
}

func TestHTTPS_PutRefuses(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		spec resource.HTTPSSpec
		want error
	}{
		{"an address name with ACME", resource.HTTPSSpec{DomainSource: resource.DomainAddressName, Domain: "10-0-0-5.names.example", CertificateSource: resource.CertificateACME, ACME: ownACME().ACME}, resource.ErrValidation},
		{"a bad domain", resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "Lab", CertificateSource: resource.CertificateInternalCA}, resource.ErrValidation},
		{"imported with none imported", resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateImported}, resource.ErrValidation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, db := newTestStoreAndDB(t)
			h := sqlite.NewHTTPS(db)
			if _, err := h.PutHTTPS(ctx, tt.spec, 0, nil); !errors.Is(err, tt.want) {
				t.Fatalf("PutHTTPS = %v, want %v", err, tt.want)
			}
			if got, _ := h.GetHTTPS(ctx); got.Generation != 0 {
				t.Fatalf("a refused put stored %+v", got)
			}
			if a := httpsAudits(t, db, "https"); len(a) != 0 {
				t.Fatalf("a refused put wrote audit rows: %v", a)
			}
		})
	}
}

func TestHTTPS_ImportedCertificate(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "admin")
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	covering := imported("lab.example.com", "*.lab.example.com")

	s, err := h.SetImportedCertificate(ctx, covering, 0)
	if err != nil || s.Generation != 1 || !reflect.DeepEqual(*s.Imported, covering) {
		t.Fatalf("import = %+v, %v", s, err)
	}
	spec := resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateImported}
	if s, err = h.PutHTTPS(ctx, spec, 1, nil); err != nil || s.Generation != 2 {
		t.Fatalf("put imported = %+v, %v", s, err)
	}
	got, _ := h.GetHTTPS(ctx)
	if !reflect.DeepEqual(*got.Imported, covering) || got.Spec != spec {
		t.Fatalf("read back %+v", got)
	}

	// While it's the source: removing it is refused, and a new one must
	// cover the domain.
	if _, err := h.RemoveImportedCertificate(approvedRemoval(ctx, covering.SHA256)); !errors.Is(err, store.ErrInUse) {
		t.Errorf("remove in use = %v, want ErrInUse", err)
	}
	if _, err := h.SetImportedCertificate(ctx, imported("lab.example.com"), 2); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("a non-covering replacement = %v, want ErrValidation", err)
	}
	// A domain the certificate doesn't cover is refused.
	if _, err := h.PutHTTPS(ctx, resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "other.example.com", CertificateSource: resource.CertificateImported}, 2, nil); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("an uncovered domain = %v, want ErrValidation", err)
	}
	// An invalid record is refused before anything is read.
	bad := imported("lab.example.com", "*.lab.example.com")
	bad.SHA256 = "XYZ"
	if _, err := h.SetImportedCertificate(ctx, bad, 2); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("a bad record = %v, want ErrValidation", err)
	}
	// Once another source is chosen, it can go.
	if s, err = h.PutHTTPS(ctx, resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateInternalCA}, 2, nil); err != nil {
		t.Fatal(err)
	}
	if s, err = h.RemoveImportedCertificate(approvedRemoval(ctx, covering.SHA256)); err != nil || s.Imported != nil || s.Generation != 4 {
		t.Fatalf("remove = %+v, %v", s, err)
	}
	if got, _ := h.GetHTTPS(ctx); got.Imported != nil {
		t.Fatalf("still imported: %+v", got.Imported)
	}
	if a := httpsAudits(t, db, "imported-certificate"); len(a) != 2 || !strings.Contains(a[0], covering.SHA256) || !strings.Contains(a[1], `"imported":null`) {
		t.Fatalf("audit = %v", a)
	}
}

func TestHTTPS_Status(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "system:reconciler")
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	notAfter := at.Add(90 * 24 * time.Hour)

	// The default's status gets a row; the setting stays the default.
	off := resource.HTTPSStatus{Status: resource.Status{Conditions: []resource.Condition{
		{Type: resource.HTTPSReady, Status: resource.ConditionTrue, Reason: "Off", LastTransitionTime: at},
	}}}
	if changed, err := h.SetHTTPSStatus(ctx, off); err != nil || !changed {
		t.Fatalf("first status = %v, %v", changed, err)
	}
	got, err := h.GetHTTPS(ctx)
	if err != nil || got.Generation != 0 || got.Spec != resource.DefaultHTTPS().Spec || !reflect.DeepEqual(got.Status, off) {
		t.Fatalf("after the first status = %+v, %v", got, err)
	}
	// The same status writes nothing.
	if changed, err := h.SetHTTPSStatus(ctx, off); err != nil || changed {
		t.Fatalf("the same status = %v, %v, want unchanged", changed, err)
	}
	// A put on the row the status made starts from generation 0.
	if _, err := h.PutHTTPS(ctx, ownACME(), 0, nil); err != nil {
		t.Fatal(err)
	}
	// Ahead of the stored generation is refused.
	if _, err := h.SetHTTPSStatus(ctx, resource.HTTPSStatus{ObservedGeneration: 2}); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("observed ahead = %v, want ErrValidation", err)
	}
	on := resource.HTTPSStatus{
		Status: resource.Status{Conditions: []resource.Condition{
			{Type: resource.HTTPSReady, Status: resource.ConditionFalse, Reason: "CertificatesNotReady", LastTransitionTime: at},
			{Type: resource.HTTPSCertificatesReady, Status: resource.ConditionFalse, Reason: "Issuing", LastTransitionTime: at},
		}},
		ObservedGeneration: 1,
		Certificates: []resource.CertificateStatus{{
			Name: resource.CertificateWildcard, DNSNames: []string{"*.lab.example.com"}, Source: resource.CertificateACME,
			NotAfter: &notAfter, Status: resource.Status{Conditions: []resource.Condition{
				{Type: resource.CertificateRenewing, Status: resource.ConditionTrue, LastTransitionTime: at},
			}},
		}},
		Issuer: "http://identity.localhost:30080",
	}
	if changed, err := h.SetHTTPSStatus(ctx, on); err != nil || !changed {
		t.Fatalf("status = %v, %v", changed, err)
	}
	got, _ = h.GetHTTPS(ctx)
	if !reflect.DeepEqual(got.Status, on) || got.Generation != 1 || got.UpdatedBy != "system:reconciler" {
		t.Fatalf("read back %+v, want status %+v", got, on)
	}
	var observed int64
	if err := db.QueryRow(`SELECT observed_generation FROM platform_https`).Scan(&observed); err != nil || observed != 1 {
		t.Fatalf("observed_generation column = %d, %v", observed, err)
	}
	// A spec change keeps the status.
	spec := ownACME()
	spec.ACME.Email = ""
	if _, err := h.PutHTTPS(ctx, spec, 1, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = h.GetHTTPS(ctx); !reflect.DeepEqual(got.Status, on) || got.Generation != 2 {
		t.Fatalf("after a put the status is %+v", got.Status)
	}
	// Two status writes and two puts that changed something, each audited
	// once.
	if a := httpsAudits(t, db, "https"); len(a) != 4 {
		t.Fatalf("audit rows = %d, want 4: %v", len(a), a)
	}
}

func TestHTTPS_EmptySettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	spec := ownACME()
	spec.ACME.DNS.Settings = map[string]string{}
	if _, err := h.PutHTTPS(ctx, spec, 0, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := h.GetHTTPS(ctx)
	if got.Spec.ACME.DNS.Settings != nil {
		t.Fatalf("settings read back as %#v, want nil", got.Spec.ACME.DNS.Settings)
	}
	// Nil and empty are the same spec: no new generation.
	spec.ACME.DNS.Settings = nil
	if s, err := h.PutHTTPS(ctx, spec, 1, nil); err != nil || s.Generation != 1 {
		t.Fatalf("the same spec with nil settings = %+v, %v", s, err)
	}
}

func TestHTTPS_ConcurrentPuts(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	domains := []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"}
	errs := make(chan error, len(domains))
	for _, d := range domains {
		go func() {
			_, err := h.PutHTTPS(ctx, resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: d, CertificateSource: resource.CertificateInternalCA}, 0, nil)
			errs <- err
		}()
	}
	won := 0
	for range domains {
		switch err := <-errs; {
		case err == nil:
			won++
		case !errors.Is(err, store.ErrConflict):
			t.Errorf("a losing put = %v, want ErrConflict", err)
		}
	}
	if got, _ := h.GetHTTPS(ctx); won != 1 || got.Generation != 1 {
		t.Fatalf("%d puts won, generation %d; want one and 1", won, got.Generation)
	}
}

func TestHTTPS_StatusDoesNotGoBack(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	if _, err := h.PutHTTPS(ctx, ownACME(), 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PutHTTPS(ctx, resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetHTTPSStatus(ctx, resource.HTTPSStatus{ObservedGeneration: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetHTTPSStatus(ctx, resource.HTTPSStatus{ObservedGeneration: 1, Issuer: "stale"}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a status behind the stored one = %v, want ErrConflict", err)
	}
	if got, _ := h.GetHTTPS(ctx); got.Status.ObservedGeneration != 2 || got.Status.Issuer != "" {
		t.Fatalf("status = %+v", got.Status)
	}
}

func TestHTTPS_PutInTransaction(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	spec := resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateInternalCA}

	// A failure later in the transaction leaves nothing.
	boom := errors.New("boom")
	err := sqlite.NewDB(db).Atomically(ctx, func(tx store.Tx) error {
		if _, err := h.PutHTTPSIn(ctx, tx, spec, 0, nil); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Atomically = %v", err)
	}
	if got, _ := h.GetHTTPS(ctx); got.Generation != 0 || len(httpsAudits(t, db, "https")) != 0 {
		t.Fatalf("a rolled-back put left %+v", got)
	}
	// Committed, it's stored with its audit row.
	if err := sqlite.NewDB(db).Atomically(ctx, func(tx store.Tx) error {
		_, err := h.PutHTTPSIn(ctx, tx, spec, 0, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.GetHTTPS(ctx); got.Generation != 1 || got.Spec != spec || len(httpsAudits(t, db, "https")) != 1 {
		t.Fatalf("after commit %+v", got)
	}
}

func TestHTTPS_ImportedTimesInUTC(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	c := imported("lab.example.com", "*.lab.example.com")
	colombo := time.FixedZone("+0530", 5*3600+1800)
	c.NotBefore, c.NotAfter, c.ImportedAt = c.NotBefore.In(colombo), c.NotAfter.In(colombo), c.ImportedAt.In(colombo)
	if _, err := h.SetImportedCertificate(ctx, c, 0); err != nil {
		t.Fatal(err)
	}
	got, _ := h.GetHTTPS(ctx)
	if got.Imported == nil || got.Imported.ImportedAt.Location() != time.UTC || !got.Imported.ImportedAt.Equal(c.ImportedAt) || !got.Imported.NotAfter.Equal(c.NotAfter) {
		t.Fatalf("read back %+v", got.Imported)
	}
	// The same certificate again, in another zone, changes nothing.
	if s, err := h.SetImportedCertificate(ctx, c, 1); err != nil || s.Generation != 1 {
		t.Fatalf("the same certificate = %+v, %v", s, err)
	}
}

// approvedRemoval is ctx carrying a policy-decided approval for removing
// the imported certificate sha.
func approvedRemoval(ctx context.Context, sha string) context.Context {
	return store.WithApproval(ctx, intent(resource.Scope{Kind: resource.KindImportedCertificate, ID: sha}, false))
}

// Removing an uploaded certificate is a delete: refused without an
// approval or with one for another certificate, and recorded with its
// Approval, Executed, in the same transaction.
func TestHTTPS_RemoveImportedNeedsItsApproval(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "admin")
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	if _, err := h.RemoveImportedCertificate(approvedRemoval(ctx, strings.Repeat("ab", 32))); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("remove with none imported = %v, want ErrNotFound", err)
	}
	c := imported("lab.example.com", "*.lab.example.com")
	if _, err := h.SetImportedCertificate(ctx, c, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RemoveImportedCertificate(ctx); !errors.Is(err, store.ErrNoApproval) {
		t.Errorf("remove without an approval = %v, want ErrNoApproval", err)
	}
	if _, err := h.RemoveImportedCertificate(approvedRemoval(ctx, strings.Repeat("cd", 32))); !errors.Is(err, store.ErrStale) {
		t.Errorf("remove with another certificate's approval = %v, want ErrStale", err)
	}
	other := store.WithApproval(ctx, intent(resource.Scope{Kind: resource.KindSecret, ID: c.SHA256}, false))
	if _, err := h.RemoveImportedCertificate(other); !errors.Is(err, store.ErrNoApproval) {
		t.Errorf("remove with an approval for another kind = %v, want ErrNoApproval", err)
	}
	if got, _ := h.GetHTTPS(ctx); got.Imported == nil || got.Generation != 1 {
		t.Fatalf("a refused removal changed it: %+v", got)
	}

	s, err := h.RemoveImportedCertificate(approvedRemoval(ctx, c.SHA256))
	if err != nil || s.Imported != nil || s.Generation != 2 {
		t.Fatalf("remove = %+v, %v", s, err)
	}
	approvals, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).
		List(ctx, store.ListOptions{Kind: resource.KindApproval})
	if err != nil {
		t.Fatal(err)
	}
	if len(approvals) != 1 {
		t.Fatalf("approvals = %d, want 1", len(approvals))
	}
	a := approvals[0]
	if a.Status.Phase != resource.ApprovalExecuted || a.Spec.Action.Target != (resource.Scope{Kind: resource.KindImportedCertificate, ID: c.SHA256}) ||
		a.Status.TargetName != "lab.example.com, *.lab.example.com" || len(a.Status.BlastRadius) != 1 {
		t.Fatalf("approval = %+v", a)
	}
	if a := httpsAudits(t, db, "imported-certificate"); len(a) != 2 || !strings.Contains(a[1], `"imported":null`) {
		t.Fatalf("audit = %v", a)
	}
}

// New DNS credentials are a change even when the spec isn't: stored with
// the next generation and audited as set, never with a value.
func TestHTTPS_CredentialsAreAChange(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "admin")
	_, db := newTestStoreAndDB(t)
	h := sqlite.NewHTTPS(db)
	spec := ownACME()
	if s, err := h.PutHTTPS(ctx, spec, 0, []string{"apiToken"}); err != nil || s.Generation != 1 {
		t.Fatalf("put = %+v, %v", s, err)
	}
	// The same spec without credentials changes nothing; with them, it's
	// stored again.
	if s, err := h.PutHTTPS(ctx, spec, 1, nil); err != nil || s.Generation != 1 {
		t.Fatalf("the same spec = %+v, %v", s, err)
	}
	if s, err := h.PutHTTPS(ctx, spec, 1, []string{"apiToken"}); err != nil || s.Generation != 2 {
		t.Fatalf("new credentials = %+v, %v", s, err)
	}
	a := httpsAudits(t, db, "https")
	// json.Marshal writes "<set>" with its brackets escaped.
	if len(a) != 2 || !strings.Contains(a[1], `"credentials":{"apiToken":"\u003cset\u003e"}`) {
		t.Fatalf("audit = %v", a)
	}

	for name, tt := range map[string]struct {
		spec        resource.HTTPSSpec
		credentials []string
	}{
		"not acme":           {resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateInternalCA}, []string{"apiToken"}},
		"no secret named":    {func() resource.HTTPSSpec { s := ownACME(); s.ACME.DNS.CredentialsSecret = ""; return s }(), []string{"apiToken"}},
		"a bad name":         {ownACME(), []string{"api-token"}},
		"a name given twice": {ownACME(), []string{"apiToken", "apiToken"}},
	} {
		if _, err := h.PutHTTPS(ctx, tt.spec, 2, tt.credentials); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%s: %v, want ErrValidation", name, err)
		}
	}
}
