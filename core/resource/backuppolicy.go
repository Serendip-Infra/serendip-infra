package resource

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// KindBackupPolicy backs a Volume up on a schedule (spec 032; Azure: a
// backup policy). Its Volume owns it, so it goes with the Volume. The
// backups it made stay.
const KindBackupPolicy Kind = "BackupPolicy"

// BackupFrequency is how often a policy runs.
type BackupFrequency string

const (
	BackupDaily  BackupFrequency = "daily"
	BackupWeekly BackupFrequency = "weekly"
)

// MaxBackupKeep is the most backups a policy keeps.
const MaxBackupKeep = 365

// BackupSchedule is when a policy runs: at a time of day in a time zone,
// every day or on one day of the week.
type BackupSchedule struct {
	Frequency BackupFrequency `json:"frequency"`
	// Weekday is for weekly only: "monday" to "sunday".
	Weekday string `json:"weekday,omitempty"`
	// At is the local time, as "02:30".
	At string `json:"at"`
	// TimeZone is an IANA name, such as "Europe/Amsterdam" or "UTC".
	TimeZone string `json:"timeZone"`
}

// BackupPolicySpec is when its Volume is backed up, where to, how, and how
// many backups are kept.
type BackupPolicySpec struct {
	Vault    string         `json:"vault"`
	Schedule BackupSchedule `json:"schedule"`
	// Keep is how many good scheduled backups of the Volume are kept; the
	// oldest beyond it are deleted. Backups made on demand don't count and
	// aren't deleted.
	Keep        int               `json:"keep"`
	Consistency BackupConsistency `json:"consistency"`
	// Enabled defaults to true. A policy that's off neither makes backups
	// nor deletes any.
	Enabled *bool `json:"enabled,omitempty"`
}

// IsEnabled is Enabled, defaulting to true.
func (s BackupPolicySpec) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

// BackupPolicyStatus's "Ready" Condition is True while the Volume's backups
// are good and on time.
type BackupPolicyStatus struct {
	Status
	// Since is when the schedule began to apply. Nothing due before it is
	// made up for.
	Since time.Time `json:"since"`
	// SavedBy last saved the policy, and its backups are made in their
	// name. StopDecision is the policy decision that let them stop the app.
	SavedBy      *ApprovalActor `json:"savedBy,omitempty"`
	StopDecision string         `json:"stopDecision,omitempty"`
	// LastDue is the last scheduled time that was dealt with, and
	// LastRecoveryPoint the last backup made.
	LastDue           *time.Time `json:"lastDue,omitempty"`
	LastRecoveryPoint string     `json:"lastRecoveryPoint,omitempty"`
	// MissedAt is LastDue when that backup was left out: Serendip wasn't
	// running, and it was too late to stop the app for it.
	MissedAt *time.Time `json:"missedAt,omitempty"`
	NextRun  *time.Time `json:"nextRun,omitempty"`
}

type BackupPolicy = Resource[BackupPolicySpec, BackupPolicyStatus]

// BackupPolicyVolume is the ID of the Volume p backs up: its owner.
func BackupPolicyVolume(p BackupPolicy) string {
	for _, o := range p.Metadata.OwnerRefs {
		if o.Kind == KindVolume {
			return o.ID
		}
	}
	return ""
}

var (
	clockRE  = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
)

// ValidateBackupPolicy checks a policy's owner and spec.
func ValidateBackupPolicy(m Metadata, s BackupPolicySpec) error {
	var errs FieldErrors
	bad := func(field, detail string) { errs = append(errs, FieldError{field, detail}) }
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindVolume {
		bad("metadata.ownerRefs", "a backup policy has exactly one owner, the Volume it backs up")
	}
	if !validRefID(s.Vault) {
		bad("vault", "a BackupVault's ID")
	}
	checkSchedule(s.Schedule, s.Keep, bad)
	if ValidateBackupConsistency(s.Consistency) != nil {
		bad("consistency", consistencyRule)
	}
	return orNil(errs)
}

// checkSchedule checks what every backup policy has: when, and how many
// are kept.
func checkSchedule(s BackupSchedule, keep int, bad func(field, detail string)) {
	if keep < 1 || keep > MaxBackupKeep {
		bad("keep", fmt.Sprintf("how many backups to keep, 1 to %d", MaxBackupKeep))
	}
	switch s.Frequency {
	case BackupDaily:
		if s.Weekday != "" {
			bad("schedule.weekday", "only a weekly schedule has a weekday")
		}
	case BackupWeekly:
		if !slices.Contains(weekdays, s.Weekday) {
			bad("schedule.weekday", `"monday" to "sunday"`)
		}
	default:
		bad("schedule.frequency", `"daily" or "weekly"`)
	}
	if !clockRE.MatchString(s.At) {
		bad("schedule.at", `a time of day, as "02:30"`)
	}
	if _, err := s.zone(); err != nil {
		bad("schedule.timeZone", `a time zone's name, such as "Europe/Amsterdam" or "UTC"`)
	}
}

// zone is the schedule's time zone. "Local" would mean whichever machine
// serendipd runs on, so it's refused, and so is an empty name.
func (s BackupSchedule) zone() (*time.Location, error) {
	if s.TimeZone == "" || strings.EqualFold(s.TimeZone, "local") {
		return nil, fmt.Errorf("%w: schedule.timeZone", ErrValidation)
	}
	return time.LoadLocation(s.TimeZone)
}

// Last is the latest scheduled time at or before now. A time that a clock
// change skips runs at the hour the clock moved to.
func (s BackupSchedule) Last(now time.Time) (time.Time, error) {
	return s.find(now, -1, func(t time.Time) bool { return !t.After(now) })
}

// Next is the first scheduled time after now.
func (s BackupSchedule) Next(now time.Time) (time.Time, error) {
	return s.find(now, 1, func(t time.Time) bool { return t.After(now) })
}

// find is the nearest scheduled time that's ok, looking from now's day one
// step (a day forward or back) at a time.
func (s BackupSchedule) find(now time.Time, step int, ok func(time.Time) bool) (time.Time, error) {
	loc, err := s.zone()
	if err != nil {
		return time.Time{}, fmt.Errorf("time zone %q: %w", s.TimeZone, err)
	}
	at, err := time.Parse("15:04", s.At)
	if err != nil {
		return time.Time{}, fmt.Errorf("schedule time %q: %w", s.At, err)
	}
	y, m, d := now.In(loc).Date()
	for range 9 { // a week, and a day for each end
		if s.Frequency != BackupWeekly || weekdays[time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Weekday()] == s.Weekday {
			if t := time.Date(y, m, d, at.Hour(), at.Minute(), 0, 0, loc); ok(t) {
				return t.UTC(), nil
			}
		}
		d += step
	}
	return time.Time{}, fmt.Errorf("%w: schedule.weekday %q", ErrValidation, s.Weekday)
}

// BackupPolicyRelationships is a policy's depends-on edge to its vault.
func BackupPolicyRelationships(s BackupPolicySpec) []Relationship {
	return []Relationship{{Type: EdgeDependsOn, TargetKind: KindBackupVault, TargetID: s.Vault}}
}
