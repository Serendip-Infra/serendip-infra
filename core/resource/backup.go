package resource

import (
	"crypto/x509"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// KindBackupVault is a place outside the cluster that backups go to (spec
// 032; Azure: a Recovery Services vault). It belongs to the platform.
const KindBackupVault Kind = "BackupVault"

// Limits on a vault's settings and its encryption key.
const (
	maxVaultEndpointLen = 2048
	maxVaultPrefixLen   = 512
	maxVaultCALen       = 64 << 10
	MinBackupKeyLen     = 20
	MaxBackupKeyLen     = 512
	// MinBackupKeyConfirm is how many of the key's last characters a
	// person repeats to show they saved it.
	MinBackupKeyConfirm = 8
)

// BackupVaultSpec is an S3-compatible store and the Secrets it's used
// with. Deleting a vault, or anything backed up to it, leaves the backups
// where they are.
type BackupVaultSpec struct {
	// Endpoint is the server's URL, without the bucket.
	Endpoint string `json:"endpoint"`
	Bucket   string `json:"bucket"`
	// Prefix is the folder in the bucket; empty is its top.
	Prefix string `json:"prefix,omitempty"`
	// Region is what requests are signed for; empty is us-east-1.
	Region string `json:"region,omitempty"`
	// CACertificate (PEM) verifies a server with a private certificate, in
	// place of the system's authorities.
	CACertificate string `json:"caCertificate,omitempty"`
	// AccessKeySecretID and SecretKeySecretID are the Secrets holding the
	// store's credentials.
	AccessKeySecretID string `json:"accessKeySecretId"`
	SecretKeySecretID string `json:"secretKeySecretId"`
	// EncryptionKeySecretID is the Secret holding the key backups are
	// encrypted with. Serendip makes one when asked, or it's the saved key
	// of an earlier install. It can't change once it's confirmed.
	EncryptionKeySecretID string `json:"encryptionKeySecretId,omitempty"`
}

// BackupVaultStatus's "Ready" Condition is True once Serendip has written,
// read, listed and deleted a test object there.
type BackupVaultStatus struct {
	Status
	// LastVerified is when that last succeeded.
	LastVerified *time.Time `json:"lastVerified,omitempty"`
	// KeyConfirmed is true once a person showed they saved the encryption
	// key. No backup starts before that.
	KeyConfirmed    bool             `json:"keyConfirmed"`
	KeyConfirmation *KeyConfirmation `json:"keyConfirmation,omitempty"`
	// Search is the last search for backups in it. It names apps of any
	// Project, so the API shows it only to who may search.
	Search *VaultSearch `json:"search,omitempty"`
}

// KeyConfirmation is who confirmed the encryption key, and when the value
// they confirmed was written (the Secret's lastSyncedAt).
type KeyConfirmation struct {
	At             time.Time  `json:"at"`
	By             string     `json:"by"`
	ValueWrittenAt *time.Time `json:"valueWrittenAt,omitempty"`
}

type BackupVault = Resource[BackupVaultSpec, BackupVaultStatus]

var (
	bucketRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	prefixRE = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
	regionRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// ValidateBackupVault checks a vault's settings. Whether the store answers
// is the reconciler's to find out.
func ValidateBackupVault(m Metadata, s BackupVaultSpec) error {
	var errs FieldErrors
	bad := func(field, detail string) { errs = append(errs, FieldError{field, detail}) }
	if len(m.OwnerRefs) != 0 {
		bad("metadata.ownerRefs", "a backup vault is the platform's, owned by nothing")
	}
	u, err := url.Parse(s.Endpoint)
	switch {
	case s.Endpoint == "" || len(s.Endpoint) > maxVaultEndpointLen || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		bad("endpoint", "an absolute http or https URL")
	case u.User != nil:
		bad("endpoint", "no credentials in the URL; use accessKeySecretId and secretKeySecretId")
	case strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		bad("endpoint", "only the server's address; the bucket and prefix have their own fields")
	}
	if !bucketRE.MatchString(s.Bucket) || strings.Contains(s.Bucket, "..") {
		bad("bucket", "a bucket's name: 3 to 63 lowercase letters, digits, dots and hyphens")
	}
	if s.Prefix != "" && (len(s.Prefix) > maxVaultPrefixLen || !prefixRE.MatchString(s.Prefix) || hasDotSegment(s.Prefix)) {
		bad("prefix", "folders of letters, digits, '.', '_' and '-', separated by '/', with none at either end")
	}
	if s.Region != "" && !regionRE.MatchString(s.Region) {
		bad("region", "letters, digits and hyphens")
	}
	if s.CACertificate != "" {
		switch {
		case len(s.CACertificate) > maxVaultCALen || !x509.NewCertPool().AppendCertsFromPEM([]byte(s.CACertificate)):
			bad("caCertificate", "one or more PEM certificates")
		case strings.Contains(s.CACertificate, "PRIVATE KEY"):
			bad("caCertificate", "certificates only, without a private key")
		case u != nil && u.Scheme == "http":
			bad("caCertificate", "only an https endpoint has a certificate to check")
		}
	}
	for _, f := range []struct {
		name, id string
		required bool
	}{
		{"accessKeySecretId", s.AccessKeySecretID, true},
		{"secretKeySecretId", s.SecretKeySecretID, true},
		{"encryptionKeySecretId", s.EncryptionKeySecretID, false},
	} {
		if (f.id == "" && f.required) || (f.id != "" && !validRefID(f.id)) {
			bad(f.name, "a Secret's ID")
		}
	}
	if k := s.EncryptionKeySecretID; k != "" && (k == s.AccessKeySecretID || k == s.SecretKeySecretID) {
		bad("encryptionKeySecretId", "a Secret of its own, not one of the store's credentials")
	}
	return orNil(errs)
}

func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// SecretIDs are the Secrets the vault uses, without repeats.
func (s BackupVaultSpec) SecretIDs() []string {
	var out []string
	seen := map[string]bool{"": true}
	for _, id := range []string{s.AccessKeySecretID, s.SecretKeySecretID, s.EncryptionKeySecretID} {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// BackupVaultRelationships are a vault's depends-on edges to its Secrets,
// so none of them can be deleted while it uses them.
func BackupVaultRelationships(s BackupVaultSpec) []Relationship {
	var out []Relationship
	for _, id := range s.SecretIDs() {
		out = append(out, Relationship{Type: EdgeDependsOn, TargetKind: KindSecret, TargetID: id})
	}
	return out
}

// ValidateBackupKey checks an encryption key a person brought. The message
// never quotes it.
func ValidateBackupKey(key string) error {
	if len(key) < MinBackupKeyLen || len(key) > MaxBackupKeyLen || strings.TrimSpace(key) != key || strings.ContainsFunc(key, unicode.IsControl) {
		return fmt.Errorf("%w: the encryption key must be %d to %d characters on one line, with no space at either end", ErrValidation, MinBackupKeyLen, MaxBackupKeyLen)
	}
	return nil
}
