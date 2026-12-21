package resource_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidatePlatformBackupPolicy(t *testing.T) {
	good := resource.PlatformBackupPolicySpec{Vault: "v1", Keep: 7,
		Schedule: resource.BackupSchedule{Frequency: resource.BackupDaily, At: "03:00", TimeZone: "UTC"}}
	if err := resource.ValidatePlatformBackupPolicy(resource.Metadata{Name: "platform"}, good); err != nil {
		t.Fatal(err)
	}
	if !good.IsEnabled() {
		t.Error("a saved policy is off without anyone turning it off")
	}
	for name, tc := range map[string]struct {
		field  string
		change func(*resource.Metadata, *resource.PlatformBackupPolicySpec)
	}{
		"owned": {"metadata.ownerRefs", func(m *resource.Metadata, _ *resource.PlatformBackupPolicySpec) {
			m.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}
		}},
		"no vault":     {"vault", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Vault = "" }},
		"keeps none":   {"keep", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Keep = 0 }},
		"keeps a lot":  {"keep", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Keep = resource.MaxBackupKeep + 1 }},
		"no frequency": {"schedule.frequency", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Schedule.Frequency = "" }},
		"a weekday daily": {"schedule.weekday", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) {
			s.Schedule.Weekday = "monday"
		}},
		"no time": {"schedule.at", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Schedule.At = "" }},
		"no zone": {"schedule.timeZone", func(_ *resource.Metadata, s *resource.PlatformBackupPolicySpec) { s.Schedule.TimeZone = "" }},
	} {
		m, s := resource.Metadata{Name: "platform"}, good
		tc.change(&m, &s)
		if err := resource.ValidatePlatformBackupPolicy(m, s); !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%s: %v, want it to name %s", name, err, tc.field)
		}
	}
}

func TestNewPlatformRecoveryPoint(t *testing.T) {
	p := resource.NewPlatformRecoveryPoint("v1", "0123456789abcdef0123456789abcdef", true, time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC))
	if err := resource.ValidatePlatformRecoveryPoint(p.Metadata, p.Spec); err != nil {
		t.Fatal(err)
	}
	if p.Metadata.Name != "platform-20261220-030000" || !p.Spec.Scheduled || p.Status.Phase != resource.PlatformBackupQueued {
		t.Errorf("new backup = %+v", p)
	}
	p.Metadata.OwnerRefs, p.Spec.Vault = []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}, ""
	err := resource.ValidatePlatformRecoveryPoint(p.Metadata, p.Spec)
	if !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), "metadata.ownerRefs") || !strings.Contains(err.Error(), "vault") {
		t.Errorf("an owned backup with no vault: %v", err)
	}
}

// Every way out of the outage lets the services run again.
func TestPlatformStop_Holds(t *testing.T) {
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	stop := &resource.PlatformStop{Since: now.Add(-time.Minute), Deadline: now.Add(time.Minute)}
	for name, tc := range map[string]struct {
		s    resource.PlatformRecoveryPointStatus
		want bool
	}{
		"copying":                {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupCopying, Stop: stop}, true},
		"recorded, not yet made": {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupPreparing, Stop: stop}, true},
		"no stop":                {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupCopying}, false},
		"copied":                 {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupUploading, Stop: stop}, false},
		"failed":                 {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupFailed, Stop: stop}, false},
		"at the deadline":        {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupCopying, Stop: &resource.PlatformStop{Deadline: now}}, false},
		"serving again": {resource.PlatformRecoveryPointStatus{Phase: resource.PlatformBackupCopying,
			Stop: &resource.PlatformStop{Deadline: now.Add(time.Minute), StartedAgainAt: &now}}, false},
	} {
		if got := tc.s.Holds(now); got != tc.want {
			t.Errorf("%s: holds = %t, want %t", name, got, tc.want)
		}
	}
}

func TestPlatformBackup_Whole(t *testing.T) {
	all := func() []resource.PlatformPartResult {
		var out []resource.PlatformPartResult
		for _, p := range resource.PlatformParts() {
			out = append(out, resource.PlatformPartResult{Part: p, Snapshot: "s-" + string(p)})
		}
		return out
	}
	if err := (resource.PlatformRecoveryPointStatus{Parts: all()}).Whole(); err != nil {
		t.Errorf("every part is there: %v", err)
	}
	for i, p := range resource.PlatformParts() {
		missing, failed, unsaved := all(), all(), all()
		missing = append(missing[:i], missing[i+1:]...)
		failed[i].Error = "disk full"
		unsaved[i].Snapshot = ""
		for name, parts := range map[string][]resource.PlatformPartResult{"missing": missing, "failed": failed, "not in the vault": unsaved} {
			if err := (resource.PlatformRecoveryPointStatus{Parts: parts}).Whole(); err == nil || !strings.HasSuffix(err.Error(), ": "+string(p)) {
				t.Errorf("%s is %s: %v", p, name, err)
			}
		}
	}
}

// A saved kit is out of date as soon as anything in it moved, and not for
// anything else.
func TestKitSources_Same(t *testing.T) {
	at := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	type sources struct {
		install string
		vault   resource.BackupVault
		written map[string]time.Time
	}
	kit := func(change func(*sources)) resource.KitSources {
		s := sources{"i", resource.BackupVault{Metadata: resource.Metadata{ID: "v"}, Spec: resource.BackupVaultSpec{Endpoint: "https://s3", Bucket: "b",
			AccessKeySecretID: "access", SecretKeySecretID: "secret", EncryptionKeySecretID: "key"}},
			map[string]time.Time{"access": at, "secret": at, "key": at}}
		change(&s)
		return resource.NewKitSources(s.install, s.vault, s.written)
	}
	saved := kit(func(*sources) {})
	for name, change := range map[string]func(*sources){
		"another time zone": func(s *sources) { s.written["key"] = at.In(time.FixedZone("", 3600)) },
		"the vault's name":  func(s *sources) { s.vault.Metadata.Name = "nas" },
	} {
		if !saved.Same(kit(change)) {
			t.Errorf("%s makes the kit out of date", name)
		}
	}
	for name, change := range map[string]func(*sources){
		"the install":    func(s *sources) { s.install = "i2" },
		"the vault":      func(s *sources) { s.vault.Metadata.ID = "v2" },
		"the endpoint":   func(s *sources) { s.vault.Spec.Endpoint = "https://s4" },
		"the bucket":     func(s *sources) { s.vault.Spec.Bucket = "b2" },
		"the prefix":     func(s *sources) { s.vault.Spec.Prefix = "p" },
		"the region":     func(s *sources) { s.vault.Spec.Region = "eu" },
		"the CA":         func(s *sources) { s.vault.Spec.CACertificate = "pem" },
		"the access key": func(s *sources) { s.written["access"] = at.Add(time.Second) },
		"the secret key": func(s *sources) { s.written["secret"] = at.Add(time.Second) },
		"the key":        func(s *sources) { s.written["key"] = at.Add(time.Second) },
		"another Secret": func(s *sources) { s.vault.Spec.EncryptionKeySecretID = "key2"; s.written["key2"] = at },
		"two, swapped":   func(s *sources) { s.vault.Spec.AccessKeySecretID, s.vault.Spec.SecretKeySecretID = "secret", "access" },
	} {
		if saved.Same(kit(change)) {
			t.Errorf("%s changed, and the kit still counts as current", name)
		}
	}
}

func TestPlatformRestore_Paused(t *testing.T) {
	now := time.Now()
	if (*resource.PlatformRestore)(nil).Paused() || !(&resource.PlatformRestore{}).Paused() || (&resource.PlatformRestore{ResumedAt: &now}).Paused() {
		t.Error("paused is only for a restore nobody resumed")
	}
}

func TestRestoreVolumeChoiceValidate(t *testing.T) {
	for name, c := range map[string]struct {
		in   resource.RestoreVolumeChoice
		fail bool
	}{
		"restore":                {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeRestoreBackup, RecoveryPoint: "rp"}, false},
		"restore, backup unsaid": {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeRestoreBackup}, false},
		"empty":                  {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeStartEmpty}, false},
		"later":                  {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeDecideLater}, false},
		"no volume":              {resource.RestoreVolumeChoice{Choice: resource.VolumeStartEmpty}, true},
		"no choice":              {resource.RestoreVolumeChoice{Volume: "v"}, true},
		"unknown choice":         {resource.RestoreVolumeChoice{Volume: "v", Choice: "wipe"}, true},
		"empty with a backup":    {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeStartEmpty, RecoveryPoint: "rp"}, true},
		"later with a backup":    {resource.RestoreVolumeChoice{Volume: "v", Choice: resource.VolumeDecideLater, RecoveryPoint: "rp"}, true},
	} {
		err := c.in.Validate()
		if (err != nil) != c.fail || (err != nil && !errors.Is(err, resource.ErrValidation)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
