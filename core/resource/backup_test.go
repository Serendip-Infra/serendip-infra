package resource

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateBackupVault(t *testing.T) {
	good := BackupVaultSpec{Endpoint: "https://s3.example.com:9000", Bucket: "backups", Prefix: "home/lab-1", Region: "garage",
		AccessKeySecretID: "s1", SecretKeySecretID: "s2"}
	for _, tt := range []struct {
		name  string
		edit  func(m *Metadata, s *BackupVaultSpec)
		field string // "" is valid
	}{
		{"as given", func(*Metadata, *BackupVaultSpec) {}, ""},
		{"minimal, plain http", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint, s.Prefix, s.Region = "http://nas:9000/", "", "" }, ""},
		{"with a key", func(_ *Metadata, s *BackupVaultSpec) { s.EncryptionKeySecretID = "s3" }, ""},
		{"owned", func(m *Metadata, _ *BackupVaultSpec) { m.OwnerRefs = []OwnerRef{{Kind: KindProject, ID: "p"}} }, "metadata.ownerRefs"},
		{"no scheme", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint = "s3.example.com" }, "endpoint"},
		{"another scheme", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint = "file:///etc" }, "endpoint"},
		{"only a port", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint = "http://:9000" }, "endpoint"},
		{"credentials in the URL", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint = "https://a:b@s3.example.com" }, "endpoint"},
		{"bucket in the URL", func(_ *Metadata, s *BackupVaultSpec) { s.Endpoint = "https://s3.example.com/backups" }, "endpoint"},
		{"no bucket", func(_ *Metadata, s *BackupVaultSpec) { s.Bucket = "" }, "bucket"},
		{"bucket with a slash", func(_ *Metadata, s *BackupVaultSpec) { s.Bucket = "a/../b" }, "bucket"},
		{"bucket with dots", func(_ *Metadata, s *BackupVaultSpec) { s.Bucket = "a..b" }, "bucket"},
		{"prefix climbing out", func(_ *Metadata, s *BackupVaultSpec) { s.Prefix = "a/../b" }, "prefix"},
		{"prefix with a slash at the end", func(_ *Metadata, s *BackupVaultSpec) { s.Prefix = "a/" }, "prefix"},
		{"prefix with a space", func(_ *Metadata, s *BackupVaultSpec) { s.Prefix = "a b" }, "prefix"},
		{"region", func(_ *Metadata, s *BackupVaultSpec) { s.Region = "eu/west" }, "region"},
		{"not a certificate", func(_ *Metadata, s *BackupVaultSpec) { s.CACertificate = "hello" }, "caCertificate"},
		{"no access key", func(_ *Metadata, s *BackupVaultSpec) { s.AccessKeySecretID = "" }, "accessKeySecretId"},
		{"no secret key", func(_ *Metadata, s *BackupVaultSpec) { s.SecretKeySecretID = "" }, "secretKeySecretId"},
		{"key is a credential", func(_ *Metadata, s *BackupVaultSpec) { s.EncryptionKeySecretID = "s2" }, "encryptionKeySecretId"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, s := Metadata{Name: "v"}, good
			tt.edit(&m, &s)
			err := ValidateBackupVault(m, s)
			if tt.field == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			fe, ok := errors.AsType[FieldErrors](err)
			if !ok || len(fe) != 1 || fe[0].Field != tt.field {
				t.Fatalf("error = %v, want one about %s", err, tt.field)
			}
		})
	}
}

func TestBackupVaultRelationships(t *testing.T) {
	got := BackupVaultRelationships(BackupVaultSpec{AccessKeySecretID: "a", SecretKeySecretID: "a", EncryptionKeySecretID: "k"})
	if len(got) != 2 || got[0].TargetID != "a" || got[1].TargetID != "k" || got[0].Type != EdgeDependsOn || got[0].TargetKind != KindSecret {
		t.Errorf("relationships = %+v", got)
	}
}

func TestValidateBackupKeyNeverQuotesIt(t *testing.T) {
	if err := ValidateBackupKey(strings.Repeat("k", MinBackupKeyLen)); err != nil {
		t.Error(err)
	}
	for _, key := range []string{"short-secret", " " + strings.Repeat("k", 30), strings.Repeat("k", 30) + "\nline", strings.Repeat("k", MaxBackupKeyLen+1)} {
		err := ValidateBackupKey(key)
		if !errors.Is(err, ErrValidation) || strings.Contains(err.Error(), key) {
			t.Errorf("%.20q: %v", key, err)
		}
	}
}
