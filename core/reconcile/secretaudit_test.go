package reconcile_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 036 T011: the opt-in audit.

// auditingSecrets is a versioned Secrets provider with an audit.
type auditingSecrets struct {
	versionedSecrets
	auditErr   error
	auditCalls []bool
	writer     reconcile.AuditedWriter
	writerErr  error
	writerAsks []int64
	source     reconcile.PlatformLogSource
	sourceErr  error
}

func (a *auditingSecrets) SetWorkloadAudit(_ context.Context, on bool) error {
	a.auditCalls = append(a.auditCalls, on)
	return a.auditErr
}

func (a *auditingSecrets) AuditedWriter(_ context.Context, _ resource.Secret, version int64) (reconcile.AuditedWriter, error) {
	a.writerAsks = append(a.writerAsks, version)
	return a.writer, a.writerErr
}

func (a *auditingSecrets) AuditLogSource(resource.Secret) (reconcile.PlatformLogSource, error) {
	return a.source, a.sourceErr
}

// AuditEntry reads "<op>/<who>/<principal>" lines; any other is no entry.
func (a *auditingSecrets) AuditEntry(_ resource.Secret, line string) (reconcile.SecretAccessEntry, bool) {
	var op, who, principal string
	if n, _ := fmt.Sscanf(line, "%s %s %s", &op, &who, &principal); n < 2 {
		return reconcile.SecretAccessEntry{}, false
	}
	if principal == "-" {
		principal = ""
	}
	return reconcile.SecretAccessEntry{Operation: reconcile.SecretOperation(op), Outcome: reconcile.AccessAllowed,
		By: reconcile.Accessor{Type: reconcile.AccessorType(who), PrincipalID: principal}}, true
}

func newSettingsStore(t *testing.T, db *sql.DB) store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus] {
	t.Helper()
	return sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](db, resource.KindSecretsSettings)
}

func auditCondition(s resource.SecretsSettings) *resource.Condition {
	for i := range s.Status.Conditions {
		if s.Status.Conditions[i].Type == "WorkloadAuditApplied" {
			return &s.Status.Conditions[i]
		}
	}
	return nil
}

// The reconciler asks the provider for the setting each pass, and reports
// how it went in WorkloadAuditApplied; a change on its way is checked
// again soon.
func TestSecretsSettingsReconciler(t *testing.T) {
	for _, tc := range []struct {
		name        string
		provider    reconcile.SecretsProvider
		on          bool
		want        string
		wantRequeue bool
	}{
		{name: "applied on", provider: &auditingSecrets{}, on: true, want: "True/Applied"},
		{name: "applied off", provider: &auditingSecrets{}, on: false, want: "True/Applied"},
		{name: "on its way", provider: &auditingSecrets{auditErr: fmt.Errorf("%w: soon", reconcile.ErrWorkloadAuditPending)}, on: true,
			want: "Unknown/Pending", wantRequeue: true},
		{name: "provider not ready", provider: &auditingSecrets{auditErr: reconcile.ErrProviderNotReady}, on: true,
			want: "Unknown/ProviderNotReady", wantRequeue: true},
		{name: "provider keeps no audit (handle)", provider: &auditingSecrets{auditErr: reconcile.ErrWorkloadAuditUnsupported}, on: true,
			want: "False/Unsupported"},
		{name: "provider keeps no audit (type)", provider: &fakeSecretsProvider{}, on: true, want: "False/Unsupported"},
		{name: "failed", provider: &auditingSecrets{auditErr: errors.New("boom")}, on: true, want: "False/Failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			_, db := newSecretTestStoreAndDB(t)
			settings := newSettingsStore(t, db)
			s, err := settings.Create(ctx, resource.SecretsSettings{Metadata: resource.Metadata{Name: "secrets"},
				Spec: resource.SecretsSettingsSpec{WorkloadAudit: tc.on}})
			if err != nil {
				t.Fatal(err)
			}
			r := reconcile.NewSecretsSettingsReconciler(settings, tc.provider)
			ref := graph.ResourceRef{Kind: resource.KindSecretsSettings, ID: s.Metadata.ID}
			err = r.Reconcile(ctx, ref)
			var requeue reconcile.RequeueAfter
			if got := errors.As(err, &requeue); got != tc.wantRequeue || (err != nil && !got) {
				t.Fatalf("Reconcile = %v, want requeue %v", err, tc.wantRequeue)
			}
			got, _ := settings.Get(ctx, s.Metadata.ID)
			c := auditCondition(got)
			if c == nil || string(c.Status)+"/"+c.Reason != tc.want || c.Message == "" {
				t.Fatalf("condition %+v, want %s with a message", c, tc.want)
			}
			if strings.Contains(c.Message, "boom") {
				t.Errorf("message %q holds the provider's error text", c.Message)
			}
			if a, ok := tc.provider.(*auditingSecrets); ok && (len(a.auditCalls) != 1 || a.auditCalls[0] != tc.on) {
				t.Errorf("SetWorkloadAudit calls %v, want [%v]", a.auditCalls, tc.on)
			}
			// No drift: no store write.
			_ = r.Reconcile(ctx, ref)
			again, _ := settings.Get(ctx, s.Metadata.ID)
			if again.Metadata.ResourceVersion != got.Metadata.ResourceVersion {
				t.Errorf("a second pass with nothing changed wrote the settings (%d -> %d)", got.Metadata.ResourceVersion, again.Metadata.ResourceVersion)
			}
		})
	}
}

// Turning the audit off after it was on moves the condition's message, and
// a deleted settings record is a no-op.
func TestSecretsSettingsReconciler_OffAfterOnAndGone(t *testing.T) {
	ctx := context.Background()
	_, db := newSecretTestStoreAndDB(t)
	settings := newSettingsStore(t, db)
	s, err := settings.Create(ctx, resource.SecretsSettings{Metadata: resource.Metadata{Name: "secrets"},
		Spec: resource.SecretsSettingsSpec{WorkloadAudit: true}})
	if err != nil {
		t.Fatal(err)
	}
	a := &auditingSecrets{}
	r := reconcile.NewSecretsSettingsReconciler(settings, a)
	ref := graph.ResourceRef{Kind: resource.KindSecretsSettings, ID: s.Metadata.ID}
	if err := r.Reconcile(ctx, ref); err != nil {
		t.Fatal(err)
	}
	on, _ := settings.Get(ctx, s.Metadata.ID)
	on.Spec.WorkloadAudit = false
	if _, err := settings.Update(ctx, on); err != nil {
		t.Fatal(err)
	}
	if err := r.Reconcile(ctx, ref); err != nil {
		t.Fatal(err)
	}
	off, _ := settings.Get(ctx, s.Metadata.ID)
	if c := auditCondition(off); c == nil || c.Message != "the secrets store's audit is off" {
		t.Errorf("condition after off %+v", c)
	}
	if err := r.Reconcile(ctx, graph.ResourceRef{Kind: resource.KindSecretsSettings, ID: "gone"}); err != nil {
		t.Errorf("Reconcile of a missing record = %v", err)
	}
	if want := []bool{true, false}; len(a.auditCalls) != 2 || a.auditCalls[0] != want[0] || a.auditCalls[1] != want[1] {
		t.Errorf("SetWorkloadAudit calls %v, want %v", a.auditCalls, want)
	}
}

// newAuditedWrites is newSecretWrites over a provider with an audit.
func newAuditedWrites(t *testing.T) (*secretWrites, *auditingSecrets) {
	t.Helper()
	w := newSecretWrites(t)
	a := &auditingSecrets{versionedSecrets: versionedSecrets{path: "kv/data/a"}}
	w.provider = &a.versionedSecrets
	w.r = reconcile.NewSecretReconciler(w.secrets, a).
		OnValueWritten(func(_ context.Context, id string) { w.woken = append(w.woken, id) }).
		UseWorkloadWriters(func(id string) bool { return w.writable[id] })
	return w, a
}

// A noticed write takes its writer from the audit when the audit has it:
// what was seen replaces what was inferred, either way.
func TestSecretWrites_AuditNamesTheWriter(t *testing.T) {
	for _, tc := range []struct {
		name     string
		writable bool
		writer   reconcile.AuditedWriter
		err      error
		want     *resource.ValueWriter
	}{
		{name: "a workload, named", writable: true, writer: reconcile.AuditedWriter{Found: true, PrincipalID: "p1"},
			want: &resource.ValueWriter{Type: resource.WriterWorkload, PrincipalID: "p1"}},
		{name: "a workload no grant says may write (seen beats inferred)", writable: false,
			writer: reconcile.AuditedWriter{Found: true, PrincipalID: "p2"},
			want:   &resource.ValueWriter{Type: resource.WriterWorkload, PrincipalID: "p2"}},
		{name: "not a workload, though one may write", writable: true, writer: reconcile.AuditedWriter{Found: true}, want: nil},
		{name: "the audit doesn't have it: the inference stands", writable: true,
			want: &resource.ValueWriter{Type: resource.WriterWorkload}},
		{name: "the audit can't be read: the inference stands", writable: true, err: errors.New("no log"),
			want: &resource.ValueWriter{Type: resource.WriterWorkload}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, a := newAuditedWrites(t)
			w.writable[w.id] = tc.writable
			a.writer, a.writerErr = tc.writer, tc.err
			w.reconcile(t)
			a.version = 3
			sec := w.reconcile(t)
			if got := sec.Status.LastWrittenBy; (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Errorf("lastWrittenBy %+v, want %+v", got, tc.want)
			}
			if len(a.writerAsks) != 1 || a.writerAsks[0] != 3 {
				t.Errorf("audit asked for versions %v, want [3]", a.writerAsks)
			}
			// Asked once: a pass with no new version doesn't ask again.
			w.reconcile(t)
			if len(a.writerAsks) != 1 {
				t.Errorf("audit asked again: %v", a.writerAsks)
			}
		})
	}
}

// Serendip's own write is never looked up in the audit.
func TestSecretWrites_OwnWriteNotLookedUp(t *testing.T) {
	w, a := newAuditedWrites(t)
	if _, err := w.r.WriteValue(w.ctx, w.id, map[string]any{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	sec := w.reconcile(t)
	if len(a.writerAsks) != 0 || sec.Status.LastWrittenBy == nil || sec.Status.LastWrittenBy.Type != resource.WriterSerendip {
		t.Errorf("asks %v, lastWrittenBy %+v", a.writerAsks, sec.Status.LastWrittenBy)
	}
}

// fakeLogs is an observability provider that can read the platform's own
// logs: it answers page and records what it was asked.
type fakeLogs struct {
	fakeObservability
	page  reconcile.LogPage
	err   error
	asked []reconcile.PlatformLogSource
	q     []reconcile.LogQuery
}

func (f *fakeLogs) SearchPlatformLogs(_ context.Context, src reconcile.PlatformLogSource, q reconcile.LogQuery) (reconcile.LogPage, error) {
	f.asked = append(f.asked, src)
	f.q = append(f.q, q)
	return f.page, f.err
}

// fakeObservability satisfies ObservabilityProvider without reading
// anything.
type fakeObservability struct{}

func (fakeObservability) SearchLogs(context.Context, []reconcile.LogTarget, reconcile.LogQuery) (reconcile.LogPage, error) {
	return reconcile.LogPage{}, nil
}

func (fakeObservability) BuildLogs(context.Context, resource.Build, reconcile.LogQuery) (reconcile.LogPage, error) {
	return reconcile.LogPage{}, nil
}

func (fakeObservability) Metrics(context.Context, reconcile.LogTarget, reconcile.MetricsQuery) (reconcile.Metrics, error) {
	return reconcile.Metrics{}, nil
}

func (fakeObservability) EvaluateCondition(context.Context, reconcile.LogTarget, resource.AlertCondition, time.Duration) (reconcile.ConditionValue, error) {
	return reconcile.ConditionValue{}, nil
}

// The access log asks the logs for the provider's source, without the
// caller's text, and reads each line with the provider's AuditEntry.
func TestReadAccessLog(t *testing.T) {
	w, a := newAuditedWrites(t)
	a.source = reconcile.PlatformLogSource{Partition: "ns", Instance: "pod-0", Container: "c", Phrases: []string{"x"}}
	logs := &fakeLogs{page: reconcile.LogPage{Lines: []reconcile.StoredLogLine{
		{Line: "read workload p1"}, {Line: "not-an-entry"}, {Line: "write serendip -"},
	}, Next: "cursor", Truncated: true}}
	page, err := w.r.ReadAccessLog(w.ctx, w.id, logs, reconcile.LogQuery{Text: "caller's", Limit: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs.asked) != 1 || logs.asked[0].Instance != "pod-0" || logs.q[0].Text != "" || logs.q[0].Limit != 7 {
		t.Errorf("asked %+v with %+v", logs.asked, logs.q)
	}
	if len(page.Entries) != 2 || page.Next != "cursor" || !page.Truncated ||
		page.Entries[0].By != (reconcile.Accessor{Type: reconcile.AccessorWorkload, PrincipalID: "p1"}) ||
		page.Entries[1].Operation != reconcile.SecretOperationWrite || page.Entries[1].By.Type != reconcile.AccessorSerendip {
		t.Errorf("page %+v", page)
	}
	empty, err := w.r.ReadAccessLog(w.ctx, w.id, &fakeLogs{}, reconcile.LogQuery{})
	if err != nil || empty.Entries == nil || len(empty.Entries) != 0 {
		t.Errorf("an empty page = %+v, %v; want entries [] (not null)", empty, err)
	}
}

// What can't take part answers ErrNotCollected; a missing Secret is not
// found; a provider's error is passed on.
func TestReadAccessLog_Refusals(t *testing.T) {
	w, a := newAuditedWrites(t)
	if _, err := w.r.ReadAccessLog(w.ctx, w.id, fakeObservability{}, reconcile.LogQuery{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("logs without platform search: %v", err)
	}
	if _, err := w.r.ReadAccessLog(w.ctx, "missing", &fakeLogs{}, reconcile.LogQuery{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing Secret: %v", err)
	}
	a.sourceErr = fmt.Errorf("%w: none", reconcile.ErrNotCollected)
	if _, err := w.r.ReadAccessLog(w.ctx, w.id, &fakeLogs{}, reconcile.LogQuery{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("source refused: %v", err)
	}
	a.sourceErr = nil
	boom := errors.New("store down")
	if _, err := w.r.ReadAccessLog(w.ctx, w.id, &fakeLogs{err: boom}, reconcile.LogQuery{}); !errors.Is(err, boom) {
		t.Errorf("search failed: %v", err)
	}
	plain := reconcile.NewSecretReconciler(w.secrets, &fakeSecretsProvider{})
	if _, err := plain.ReadAccessLog(w.ctx, w.id, &fakeLogs{}, reconcile.LogQuery{}); !errors.Is(err, reconcile.ErrNotCollected) {
		t.Errorf("provider without an audit: %v", err)
	}
}
