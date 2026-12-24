package resource

import (
	"testing"
	"time"
)

func TestSetupState_CanMove(t *testing.T) {
	all := []SetupState{SetupNotSetUp, SetupRestoring, SetupInstalling, SetupInstalled, SetupDone}
	allowed := map[[2]SetupState]bool{
		{SetupNotSetUp, SetupInstalling}:  true,
		{SetupNotSetUp, SetupRestoring}:   true,
		{SetupRestoring, SetupNotSetUp}:   true,
		{SetupInstalling, SetupInstalled}: true,
		{SetupInstalled, SetupDone}:       true,
	}
	for _, from := range all {
		for _, to := range all {
			want := from == to || allowed[[2]SetupState{from, to}]
			if got := from.CanMove(to); got != want {
				t.Errorf("%s -> %s = %v, want %v", from, to, got, want)
			}
		}
	}
	if SetupState("bogus").CanMove("bogus") {
		t.Error("an unknown state may stay")
	}
}

func TestSetup_Validate(t *testing.T) {
	now := time.Now()
	choices := &SetupChoices{AdminUsername: "admin"}
	tests := []struct {
		name string
		s    Setup
		ok   bool
	}{
		{"new", Setup{State: SetupNotSetUp, CodeHash: "ab"}, true},
		{"unknown state", Setup{State: "later"}, false},
		{"installing without choices", Setup{State: SetupInstalling, ConfirmedAt: &now, ConfirmedBy: "setup"}, false},
		{"installing without who", Setup{State: SetupInstalling, Choices: choices, ConfirmedAt: &now}, false},
		{"installing", Setup{State: SetupInstalling, Choices: choices, ConfirmedAt: &now, ConfirmedBy: "setup"}, true},
		{"installed", Setup{State: SetupInstalled, Choices: choices, ConfirmedAt: &now, ConfirmedBy: "setup", InstalledAt: &now}, true},
		{"done, finished", Setup{State: SetupDone, Choices: choices, FinishedAt: &now, FinishedBy: "admin"}, true},
		{"done, adopted", Setup{State: SetupDone, Adopted: "the store holds Projects"}, true},
		{"done, neither", Setup{State: SetupDone, Choices: choices}, false},
		{"adopted, not done", Setup{State: SetupNotSetUp, Adopted: "old"}, false},
		{"installed, a code left", Setup{State: SetupInstalled, Choices: choices, ConfirmedAt: &now, ConfirmedBy: "setup", CodeHash: "ab"}, false},
		{"done, a code left", Setup{State: SetupDone, Adopted: "old", CodeHash: "ab"}, false},
	}
	for _, tt := range tests {
		if err := tt.s.Validate(); (err == nil) != tt.ok {
			t.Errorf("%s: Validate() = %v, want ok %v", tt.name, err, tt.ok)
		}
	}
}
