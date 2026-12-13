package main

import (
	"context"
	"errors"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

type plainSecrets struct{}

func (plainSecrets) Exists(context.Context, resource.Secret) (bool, error) { return false, nil }
func (plainSecrets) WriteValue(context.Context, resource.Secret, map[string]any) error {
	return nil
}
func (plainSecrets) ReadValue(context.Context, resource.Secret) (map[string]any, error) {
	return nil, nil
}
func (plainSecrets) Delete(context.Context, resource.Secret) error { return nil }

type reportingSecrets struct{ plainSecrets }

func (reportingSecrets) EncryptionAtRest(context.Context) (reconcile.EncryptionReport, error) {
	return reconcile.EncryptionReport{State: reconcile.EncryptionAtRestOn, Reason: "EncryptionConfigured"}, nil
}

// The lazy handle forwards the optional report, and answers unknown for a
// provider that has none (spec 026 T005).
func TestLazySecrets_EncryptionAtRest(t *testing.T) {
	ctx := context.Background()
	var l lazySecrets
	l.set(reportingSecrets{})
	if got, err := l.EncryptionAtRest(ctx); err != nil || got.State != reconcile.EncryptionAtRestOn {
		t.Errorf("with a reporter = %+v, %v; want on", got, err)
	}
	l.set(plainSecrets{})
	if got, err := l.EncryptionAtRest(ctx); err != nil || got != reconcile.EncryptionNotReported() {
		t.Errorf("without a reporter = %+v, %v; want NotReported", got, err)
	}
}

type guardedSecrets struct{ plainSecrets }

func (guardedSecrets) PodAccessRestricted(context.Context) (bool, error) { return true, nil }

// The lazy handle forwards the pod-access report (spec 036 T012), answers
// false for a provider without one, and not ready before one is set.
func TestLazySecrets_PodAccessRestricted(t *testing.T) {
	ctx := context.Background()
	var l lazySecrets
	if _, err := l.PodAccessRestricted(ctx); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("before a provider: err = %v, want ErrProviderNotReady", err)
	}
	l.set(guardedSecrets{})
	if got, err := l.PodAccessRestricted(ctx); err != nil || !got {
		t.Errorf("with a reporter = %v, %v; want true", got, err)
	}
	l.set(plainSecrets{})
	if got, err := l.PodAccessRestricted(ctx); err != nil || got {
		t.Errorf("without a reporter = %v, %v; want false", got, err)
	}
}

type filesSecrets struct{ plainSecrets }

func (filesSecrets) SecretFilesSource(context.Context, reconcile.WorkloadAccess, []reconcile.SecretFileRef) (reconcile.MountSource, error) {
	return reconcile.MountSource{Provider: "p"}, nil
}

// The lazy handle forwards the secret files' source (spec 036), answers
// unsupported for a provider without one, and not ready before one is set.
func TestLazySecrets_SecretFilesSource(t *testing.T) {
	ctx := context.Background()
	var l lazySecrets
	if _, err := l.SecretFilesSource(ctx, reconcile.WorkloadAccess{}, nil); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("before a provider: err = %v, want ErrProviderNotReady", err)
	}
	l.set(filesSecrets{})
	if got, err := l.SecretFilesSource(ctx, reconcile.WorkloadAccess{}, nil); err != nil || got.Provider != "p" {
		t.Errorf("with a source = %+v, %v", got, err)
	}
	l.set(plainSecrets{})
	if _, err := l.SecretFilesSource(ctx, reconcile.WorkloadAccess{}, nil); !errors.Is(err, reconcile.ErrIdentityUnsupported) {
		t.Errorf("without one: err = %v, want ErrIdentityUnsupported", err)
	}
}

type versionedSecrets struct{ plainSecrets }

func (versionedSecrets) ValueVersion(context.Context, resource.Secret) (int64, error) { return 5, nil }
func (versionedSecrets) WriteValueVersioned(context.Context, resource.Secret, map[string]any) (int64, error) {
	return 6, nil
}
func (versionedSecrets) ProviderPath(resource.Secret) string { return "kv/data/x" }

// The lazy handle forwards value versions and the provider path (spec 036
// T010): unsupported without versions, so the reconciler uses Exists; a
// plain write with the version unknown; no path before a provider is set.
func TestLazySecrets_VersionsAndPath(t *testing.T) {
	ctx := context.Background()
	var l lazySecrets
	if _, err := l.ValueVersion(ctx, resource.Secret{}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("before a provider: err = %v, want ErrProviderNotReady", err)
	}
	if got := l.ProviderPath(resource.Secret{}); got != "" {
		t.Errorf("before a provider: path = %q, want none", got)
	}
	l.set(versionedSecrets{})
	if v, err := l.ValueVersion(ctx, resource.Secret{}); err != nil || v != 5 {
		t.Errorf("ValueVersion = %d, %v; want 5", v, err)
	}
	if v, err := l.WriteValueVersioned(ctx, resource.Secret{}, nil); err != nil || v != 6 {
		t.Errorf("WriteValueVersioned = %d, %v; want 6", v, err)
	}
	if got := l.ProviderPath(resource.Secret{}); got != "kv/data/x" {
		t.Errorf("path = %q", got)
	}
	l.set(plainSecrets{})
	if _, err := l.ValueVersion(ctx, resource.Secret{}); !errors.Is(err, reconcile.ErrValueVersionsUnsupported) {
		t.Errorf("without versions: err = %v, want ErrValueVersionsUnsupported", err)
	}
	if v, err := l.WriteValueVersioned(ctx, resource.Secret{}, nil); err != nil || v != 0 {
		t.Errorf("without versions: write = %d, %v; want 0, nil", v, err)
	}
	if got := l.ProviderPath(resource.Secret{}); got != "" {
		t.Errorf("without a locator: path = %q, want none", got)
	}
}

type auditSecrets struct {
	plainSecrets
	audit *bool
}

func (a auditSecrets) SetWorkloadAudit(_ context.Context, on bool) error { *a.audit = on; return nil }
func (auditSecrets) AuditedWriter(context.Context, resource.Secret, int64) (reconcile.AuditedWriter, error) {
	return reconcile.AuditedWriter{Found: true, PrincipalID: "wp-1"}, nil
}
func (auditSecrets) AuditLogSource(resource.Secret) (reconcile.PlatformLogSource, error) {
	return reconcile.PlatformLogSource{Partition: "ns", Instance: "pod", Container: "c"}, nil
}
func (auditSecrets) AuditEntry(_ resource.Secret, line string) (reconcile.SecretAccessEntry, bool) {
	return reconcile.SecretAccessEntry{Operation: reconcile.SecretOperation(line)}, line != ""
}

// The lazy handle forwards the audit methods (spec 036 T011), and answers
// what the reconciler expects for a provider without them: unsupported,
// nothing found, not collected, no entry. Before a provider is set none is
// ready.
func TestLazySecrets_Audit(t *testing.T) {
	ctx := context.Background()
	sec := resource.Secret{}
	t.Run("no provider set", func(t *testing.T) {
		var l lazySecrets
		if err := l.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Errorf("SetWorkloadAudit err = %v, want ErrProviderNotReady", err)
		}
		if _, err := l.AuditedWriter(ctx, sec, 1); !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Errorf("AuditedWriter err = %v, want ErrProviderNotReady", err)
		}
		if _, err := l.AuditLogSource(sec); !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Errorf("AuditLogSource err = %v, want ErrProviderNotReady", err)
		}
		if _, ok := l.AuditEntry(sec, "x"); ok {
			t.Error("AuditEntry ok with no provider, want false")
		}
	})
	t.Run("provider without audit", func(t *testing.T) {
		var l lazySecrets
		l.set(plainSecrets{})
		if err := l.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrWorkloadAuditUnsupported) {
			t.Errorf("SetWorkloadAudit err = %v, want ErrWorkloadAuditUnsupported", err)
		}
		if got, err := l.AuditedWriter(ctx, sec, 1); err != nil || got != (reconcile.AuditedWriter{}) {
			t.Errorf("AuditedWriter = %+v, %v; want zero, nil", got, err)
		}
		if _, err := l.AuditLogSource(sec); !errors.Is(err, reconcile.ErrNotCollected) {
			t.Errorf("AuditLogSource err = %v, want ErrNotCollected", err)
		}
		if _, ok := l.AuditEntry(sec, "x"); ok {
			t.Error("AuditEntry ok without a reader, want false")
		}
	})
	t.Run("provider with audit", func(t *testing.T) {
		var on bool
		var l lazySecrets
		l.set(auditSecrets{audit: &on})
		if err := l.SetWorkloadAudit(ctx, true); err != nil || !on {
			t.Errorf("SetWorkloadAudit err = %v, on = %v; want forwarded", err, on)
		}
		if got, err := l.AuditedWriter(ctx, sec, 1); err != nil || !got.Found || got.PrincipalID != "wp-1" {
			t.Errorf("AuditedWriter = %+v, %v", got, err)
		}
		if got, err := l.AuditLogSource(sec); err != nil || got.Instance != "pod" {
			t.Errorf("AuditLogSource = %+v, %v", got, err)
		}
		if got, ok := l.AuditEntry(sec, "read"); !ok || got.Operation != "read" {
			t.Errorf("AuditEntry = %+v, %v", got, ok)
		}
		if _, ok := l.AuditEntry(sec, ""); ok {
			t.Error("AuditEntry of a non-entry line ok, want false")
		}
	})
}
