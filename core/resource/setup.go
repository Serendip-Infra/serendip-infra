package resource

import (
	"fmt"
	"time"
)

// KindSetup names the setup record in the audit log. It isn't a resource
// kind: there's no API for it but the setup routes.
const KindSetup Kind = "Setup"

// SetupState is how far an install's first setup has gone (spec 033 plan
// decision 1).
type SetupState string

const (
	// SetupNotSetUp: a new install waits for a person; nothing installs.
	SetupNotSetUp SetupState = "notSetUp"
	// SetupRestoring: a restore from a platform backup runs, or was cut
	// short and waits for the recovery kit again.
	SetupRestoring SetupState = "restoring"
	// SetupInstalling: the choices are confirmed and the platform installs.
	SetupInstalling SetupState = "installing"
	// SetupInstalled: every required capability is ready; the first
	// administrator signs in to finish.
	SetupInstalled SetupState = "installed"
	// SetupDone: setup is over. It never starts again.
	SetupDone SetupState = "done"
)

// setupMoves are the changes a setup may make. Done is final.
var setupMoves = map[SetupState][]SetupState{
	SetupNotSetUp:   {SetupInstalling, SetupRestoring},
	SetupRestoring:  {SetupNotSetUp},
	SetupInstalling: {SetupInstalled},
	SetupInstalled:  {SetupDone},
}

// CanMove says whether a setup in state from may go to state to. Staying
// in the same state is allowed (a progress write).
func (from SetupState) CanMove(to SetupState) bool {
	if from == to {
		return from.Valid()
	}
	for _, s := range setupMoves[from] {
		if s == to {
			return true
		}
	}
	return false
}

// Valid says whether s is a known state.
func (s SetupState) Valid() bool {
	switch s {
	case SetupNotSetUp, SetupRestoring, SetupInstalling, SetupInstalled, SetupDone:
		return true
	}
	return false
}

// Setup is an install's first setup. It isn't a resource: the store keeps
// one, and its changes are audited by the caller.
type Setup struct {
	State SetupState `json:"state"`
	// CodeHash is the hex SHA-256 of the setup code; empty once the code
	// stops working. The code itself is never stored.
	CodeHash string `json:"codeHash,omitempty"`
	// Choices is what the person confirmed; nil before confirm.
	Choices     *SetupChoices `json:"choices,omitempty"`
	ConfirmedAt *time.Time    `json:"confirmedAt,omitempty"`
	ConfirmedBy string        `json:"confirmedBy,omitempty"`
	InstalledAt *time.Time    `json:"installedAt,omitempty"`
	FinishedAt  *time.Time    `json:"finishedAt,omitempty"`
	FinishedBy  string        `json:"finishedBy,omitempty"`
	// Adopted, when set, says why an install from before spec 033 counts
	// as set up without a wizard.
	Adopted string `json:"adopted,omitempty"`
	// Version goes up with each change. The store sets it.
	Version int64 `json:"version"`
}

// SetupChoices is what a person chose in the wizard. It never holds a
// password.
type SetupChoices struct {
	// Profile is the deployment profile recommended for the machines.
	Profile string `json:"profile,omitempty"`
	// Providers maps each capability to the provider chosen for it.
	Providers map[string]string `json:"providers,omitempty"`
	// Packages are the optional packages chosen, by name.
	Packages []string `json:"packages,omitempty"`
	// AdminUsername is the first administrator's username.
	AdminUsername string `json:"adminUsername,omitempty"`
	// HTTPS is the domain and certificate source chosen (spec 034 plan
	// decision 14); nil kept the localhost default. It never holds a
	// secret: only the name of the Secret that will.
	HTTPS *HTTPSSpec `json:"https,omitempty"`
}

// Validate checks s on its own: a known state, and the fields that state
// needs.
func (s Setup) Validate() error {
	if !s.State.Valid() {
		return fmt.Errorf("setup: unknown state %q", s.State)
	}
	if s.Adopted != "" && s.State != SetupDone {
		return fmt.Errorf("setup: only a done setup can be adopted, not %s", s.State)
	}
	if s.CodeHash != "" && (s.State == SetupInstalled || s.State == SetupDone) {
		return fmt.Errorf("setup: the setup code stops working at %s, so its hash must be gone", s.State)
	}
	switch s.State {
	case SetupInstalling, SetupInstalled:
		if s.Choices == nil || s.ConfirmedAt == nil || s.ConfirmedBy == "" {
			return fmt.Errorf("setup: %s needs the confirmed choices, when and by whom", s.State)
		}
	case SetupDone:
		if s.Adopted == "" && (s.Choices == nil || s.FinishedAt == nil || s.FinishedBy == "") {
			return fmt.Errorf("setup: done needs the choices and when and by whom it finished, or why it was adopted")
		}
	}
	return nil
}

// ForAudit is s as the audit log keeps it: the code's hash is only said to
// be set.
func (s Setup) ForAudit() Setup {
	if s.CodeHash != "" {
		s.CodeHash = "(set)"
	}
	return s
}
