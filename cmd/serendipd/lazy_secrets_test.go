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
