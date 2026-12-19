package resource

import (
	"errors"
	"testing"
	"time"
)

func TestNewRecoveryPoint(t *testing.T) {
	vol := NewComponentVolume(Metadata{ID: "c1", Name: "web"}, "e1", ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: MinVolumeBytes})
	vol.Metadata.ID = "v1"
	p := NewRecoveryPoint(vol, "p1", "bv1", BackupStop, time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC))
	if err := ValidateRecoveryPoint(p.Metadata, p.Spec); err != nil {
		t.Fatalf("a new recovery point is invalid: %v", err)
	}
	if p.Metadata.Name != "web-data-20261219-100000" {
		t.Errorf("name = %q", p.Metadata.Name)
	}
	// It outlives the Volume, and still says what it's a copy of.
	for _, o := range p.Metadata.OwnerRefs {
		if o.Kind != KindProject {
			t.Errorf("owned by %s, want only the Project", o.Kind)
		}
	}
	for _, r := range p.Metadata.Relationships {
		if r.TargetKind == KindVolume {
			t.Error("an edge to the Volume would tie their deletes together")
		}
	}
	if p.Spec.Component != "c1" || p.Spec.Environment != "e1" || p.Spec.VolumeName != "data" {
		t.Errorf("spec = %+v", p.Spec)
	}
}

func TestValidateRecoveryPoint(t *testing.T) {
	project := Metadata{OwnerRefs: []OwnerRef{{Kind: KindProject, ID: "p1"}}}
	good := RecoveryPointSpec{Volume: "v1", Vault: "bv1", Consistency: BackupLive}
	for name, tc := range map[string]struct {
		m  Metadata
		s  func(*RecoveryPointSpec)
		ok bool
	}{
		"good":             {project, func(*RecoveryPointSpec) {}, true},
		"no owner":         {Metadata{}, func(*RecoveryPointSpec) {}, false},
		"a Volume owns it": {Metadata{OwnerRefs: []OwnerRef{{Kind: KindVolume, ID: "v1"}}}, func(*RecoveryPointSpec) {}, false},
		"no volume":        {project, func(s *RecoveryPointSpec) { s.Volume = "" }, false},
		"no vault":         {project, func(s *RecoveryPointSpec) { s.Vault = "" }, false},
		"none picked":      {project, func(s *RecoveryPointSpec) { s.Consistency = "" }, false},
		"another one":      {project, func(s *RecoveryPointSpec) { s.Consistency = "pause" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := good
			tc.s(&s)
			err := ValidateRecoveryPoint(tc.m, s)
			if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrValidation)) {
				t.Errorf("err = %v, want ok %v", err, tc.ok)
			}
		})
	}
}

// Whatever happens to the backup, the app isn't held past its end or its
// deadline.
func TestDeploymentStopHolds(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s := &DeploymentStop{Deadline: now.Add(time.Minute)}
	for name, tc := range map[string]struct {
		s     *DeploymentStop
		phase RecoveryPointPhase
		at    time.Time
		want  bool
	}{
		"not stopped":   {nil, RecoveryPointRunning, now, false},
		"stopping":      {s, RecoveryPointStopping, now, true},
		"running":       {s, RecoveryPointRunning, now, true},
		"succeeded":     {s, RecoveryPointSucceeded, now, false},
		"failed":        {s, RecoveryPointFailed, now, false},
		"backup gone":   {s, "", now, false},
		"past deadline": {s, RecoveryPointRunning, now.Add(time.Minute), false},
	} {
		if got := tc.s.Holds(tc.phase, tc.at); got != tc.want {
			t.Errorf("%s: Holds = %v, want %v", name, got, tc.want)
		}
	}
}
