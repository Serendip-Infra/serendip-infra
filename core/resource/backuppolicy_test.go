package resource_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestBackupSchedule(t *testing.T) {
	daily := resource.BackupSchedule{Frequency: resource.BackupDaily, At: "02:30", TimeZone: "Europe/Amsterdam"}
	weekly := resource.BackupSchedule{Frequency: resource.BackupWeekly, Weekday: "sunday", At: "02:30", TimeZone: "UTC"}
	for name, tc := range map[string]struct {
		s               resource.BackupSchedule
		now, last, next string
	}{
		"before today's":      {daily, "2026-12-19T01:00:00Z", "2026-12-18T01:30:00Z", "2026-12-19T01:30:00Z"},
		"exactly at it":       {daily, "2026-12-19T01:30:00Z", "2026-12-19T01:30:00Z", "2026-12-20T01:30:00Z"},
		"another day locally": {daily, "2026-12-18T23:30:00Z", "2026-12-18T01:30:00Z", "2026-12-19T01:30:00Z"},
		// 02:30 doesn't exist on 2026-03-29: it runs once, an hour later.
		"clocks go forward": {daily, "2026-03-29T12:00:00Z", "2026-03-29T01:30:00Z", "2026-03-30T00:30:00Z"},
		// 02:30 comes twice on 2026-10-25: it runs once, at the second.
		"clocks go back":      {daily, "2026-10-25T12:00:00Z", "2026-10-25T01:30:00Z", "2026-10-26T01:30:00Z"},
		"weekly, mid-week":    {weekly, "2026-12-16T12:00:00Z", "2026-12-13T02:30:00Z", "2026-12-20T02:30:00Z"},
		"weekly, on the day":  {weekly, "2026-12-20T02:00:00Z", "2026-12-13T02:30:00Z", "2026-12-20T02:30:00Z"},
		"weekly, after it":    {weekly, "2026-12-20T03:00:00Z", "2026-12-20T02:30:00Z", "2026-12-27T02:30:00Z"},
		"across the new year": {weekly, "2027-01-01T00:00:00Z", "2026-12-27T02:30:00Z", "2027-01-03T02:30:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			last, err := tc.s.Last(now)
			if err != nil || last.Format(time.RFC3339) != tc.last {
				t.Errorf("Last = %s, %v, want %s", last.Format(time.RFC3339), err, tc.last)
			}
			next, err := tc.s.Next(now)
			if err != nil || next.Format(time.RFC3339) != tc.next {
				t.Errorf("Next = %s, %v, want %s", next.Format(time.RFC3339), err, tc.next)
			}
		})
	}
}

func TestValidateBackupPolicy(t *testing.T) {
	meta := resource.Metadata{Name: "nightly", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindVolume, ID: "v1"}}}
	good := resource.BackupPolicySpec{Vault: "b1", Keep: 3, Consistency: resource.BackupLive,
		Schedule: resource.BackupSchedule{Frequency: resource.BackupDaily, At: "02:30", TimeZone: "UTC"}}
	if err := resource.ValidateBackupPolicy(meta, good); err != nil {
		t.Fatal(err)
	}
	for field, change := range map[string]func(*resource.Metadata, *resource.BackupPolicySpec){
		"metadata.ownerRefs": func(m *resource.Metadata, _ *resource.BackupPolicySpec) { m.OwnerRefs = nil },
		"vault":              func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Vault = "" },
		"keep":               func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Keep = 0 },
		"consistency":        func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Consistency = "" },
		"schedule.frequency": func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Schedule.Frequency = "hourly" },
		"schedule.weekday":   func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Schedule.Frequency = resource.BackupWeekly },
		"schedule.at":        func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Schedule.At = "24:00" },
		"schedule.timeZone":  func(_ *resource.Metadata, s *resource.BackupPolicySpec) { s.Schedule.TimeZone = "Local" },
	} {
		m, s := meta, good
		change(&m, &s)
		if err := resource.ValidateBackupPolicy(m, s); !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), field) {
			t.Errorf("a bad %s: %v", field, err)
		}
	}
}
