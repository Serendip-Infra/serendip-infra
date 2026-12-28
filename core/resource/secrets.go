package resource

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// KindSecret is a reference to a secret value held by the Secrets
// capability's provider (spec 008's OpenBao foundation; spec 009 builds
// this kind on top of it). No collision risk with the "secrets"
// capability name the way Volume/Storage had (spec 007) -- "Secret"
// (a resource) and "secrets" (the capability) read unambiguously side
// by side.
const KindSecret Kind = "Secret"

// SecretSpec deliberately holds only a reference, never the secret's
// actual value -- every mutation through core/store writes an
// unconditional, whole-resource JSON snapshot into the audit log's
// Before/After columns (core/store/sqlite/store.go), with no per-field
// redaction mechanism. If the value lived here, it would be captured
// verbatim, forever, in that audit trail -- exactly what using a
// dedicated secrets engine instead of bare Kubernetes Secrets is
// supposed to prevent (specs/009-secrets-capability/spec.md). Path is
// user-chosen (e.g. "myapp/db-password"), not derived from Metadata.ID
// the way Volume's PVC name is -- nobody wants to address secrets by
// opaque UUID, and real secrets managers universally use human-chosen
// paths. No "mount" concept here -- that's OpenBao/Vault-specific
// jargon (constitution rule 1); the KV v2 mount is a single
// deployment-wide constant (providers/secrets/openbao.DefaultKVMount),
// not a per-Secret choice.
type SecretSpec struct {
	Path string `json:"path"`
}

// MaxSecretPathLen bounds a Secret's path.
const MaxSecretPathLen = 256

// SecretKey is a Secret's unique key in the store: what it belongs to and
// its name, so one place can't hold two of a name (RP-360). The platform's
// own, which belong to nothing, share one place. One without a name has no
// key.
func SecretKey(s Resource[SecretSpec, SecretStatus]) string {
	if s.Metadata.Name == "" {
		return ""
	}
	owner := ""
	if len(s.Metadata.OwnerRefs) > 0 {
		owner = s.Metadata.OwnerRefs[0].ID
	}
	return owner + "/" + s.Metadata.Name
}

// ValidateSecretSpec checks a Secret's path: slash-separated segments, none
// empty or "." or "..", and none of the characters that change a URL's
// meaning (?, #, %). The path names the value within its own Secret only:
// providers store each value under the Secret's identity, so a path can
// never reach another Secret's value (spec 017 T011).
func ValidateSecretSpec(s SecretSpec) error {
	if s.Path == "" || len(s.Path) > MaxSecretPathLen {
		return fmt.Errorf("%w: secret path must be 1 to %d characters", ErrValidation, MaxSecretPathLen)
	}
	if strings.ContainsAny(s.Path, "?#%\\") {
		return fmt.Errorf("%w: secret path %q contains ?, #, %% or a backslash", ErrValidation, s.Path)
	}
	for _, seg := range strings.Split(s.Path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: secret path %q has an empty, \".\" or \"..\" segment", ErrValidation, s.Path)
		}
		if strings.IndexFunc(seg, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: secret path %q contains a control character", ErrValidation, s.Path)
		}
	}
	return nil
}

// SecretStatus carries one Condition, Type "Reachable" -- True when a
// value currently exists at this Secret's Path in the provider, False
// when it doesn't (never written, or removed out-of-band), Unknown on
// a check error. Named "Reachable", not "Synced": there is no desired
// value in Spec to compare against, only existence to observe
// (constitution rule 6, honest capability reporting -- this Condition
// must never imply a value-matching guarantee that doesn't exist).
// LastSyncedAt is set only by a successful value write (core/reconcile.
// SecretReconciler.WriteValue) -- it exists specifically so that write
// carries real Status content to audit through the ordinary
// store.Update path, without ever needing a core/audit change.
type SecretStatus struct {
	Status
	LastSyncedAt *time.Time `json:"lastSyncedAt,omitempty"`
	// ProviderPath is where the Secrets provider keeps the value, for an
	// application that reads it itself with its identity (spec 036 item
	// 5). It names a location, never a value.
	ProviderPath string `json:"providerPath,omitempty"`
	// ValueVersion is the provider's version of the value as Serendip
	// last saw it, so a version Serendip didn't write is noticed as a
	// workload's write (spec 036 plan decision 14). 0 when unknown.
	ValueVersion int64 `json:"valueVersion,omitempty"`
	// LastWrittenBy says who wrote the current value, when known.
	LastWrittenBy *ValueWriter `json:"lastWrittenBy,omitempty"`
}

// WriterType is who wrote a Secret's value.
type WriterType string

const (
	// WriterSerendip is a write through Serendip's API (audited there).
	WriterSerendip WriterType = "serendip"
	// WriterWorkload is a write that didn't pass through Serendip, on a
	// Secret some workload identity may write: inferred, not observed, as
	// the provider's versions don't say who wrote them. Its principal is
	// known only when the workload audit is on. A write outside Serendip
	// on a Secret no identity may write has no writer (unknown).
	WriterWorkload WriterType = "workload"
)

// ValueWriter is who wrote a Secret's current value.
type ValueWriter struct {
	Type WriterType `json:"type"`
	// PrincipalID is the workload principal, when known.
	PrincipalID string `json:"principalId,omitempty"`
}

// KindSecretsSettings is the Secrets capability's install-wide settings
// (spec 036): a singleton at "/", served at /v1/secrets/settings, Owner at
// "/" to write. A missing record means the zero value.
const KindSecretsSettings Kind = "SecretsSettings"

// SecretsSettingsSpec is what an Owner at "/" sets.
type SecretsSettingsSpec struct {
	// WorkloadAudit turns on the Secrets provider's own audit log of
	// workloads' reads and writes (spec 036 item 13). Azure: Key Vault's
	// diagnostic logs, off until someone turns them on.
	WorkloadAudit bool `json:"workloadAudit"`
}

type SecretsSettingsStatus struct {
	Status
}

type SecretsSettings = Resource[SecretsSettingsSpec, SecretsSettingsStatus]

// ValidateSecretsSettings checks the settings are at "/", owned by
// nothing.
func ValidateSecretsSettings(m Metadata) error {
	if len(m.OwnerRefs) != 0 {
		return fmt.Errorf("%w: metadata.ownerRefs: the secrets settings are at /, owned by nothing", ErrValidation)
	}
	return nil
}

type Secret = Resource[SecretSpec, SecretStatus]
