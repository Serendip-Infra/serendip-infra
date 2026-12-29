package terminal

// Reason is why a session ended, or why one wasn't opened. It's what the
// end's entry holds, so a value never changes its meaning.
type Reason string

const (
	// Exited: the shell ended, by "exit" or by itself.
	Exited Reason = "exited"
	// Closed: the person closed the terminal.
	Closed Reason = "closed"
	// Idle: nothing was typed for IdleLimit.
	Idle Reason = "idle"
	// TooLong: it was open for TotalLimit.
	TooLong Reason = "tooLong"
	// SignedOut: the person signed out, or their sign-in ended.
	SignedOut Reason = "signedOut"
	// NotPermitted: the person's roles don't allow it, or no longer do.
	NotPermitted Reason = "notPermitted"
	// NotAPerson: an agent, an assistant or an API key asked.
	NotAPerson Reason = "notAPerson"
	// NotAllowedHere: the Environment doesn't allow terminals, or no longer
	// does.
	NotAllowedHere Reason = "notAllowedHere"
	// InstanceGone: the instance stopped or was replaced.
	InstanceGone Reason = "instanceGone"
	// Disconnected: the console or the CLI went away.
	Disconnected Reason = "disconnected"
	// ConnectionLost: the connection to the container broke.
	ConnectionLost Reason = "connectionLost"
	// NoShell: the image has no shell.
	NoShell Reason = "noShell"
	// NotOpened: the shell couldn't be started.
	NotOpened Reason = "notOpened"
	// CheckFailed: whether it's still allowed couldn't be found out, twice in
	// a row.
	CheckFailed Reason = "checkFailed"
	// ServerStopped: Serendip stopped, or was stopped.
	ServerStopped Reason = "serverStopped"
)

var texts = map[Reason]string{
	Exited:         "The shell ended.",
	Closed:         "The terminal was closed.",
	Idle:           "Nothing was typed for 10 minutes.",
	TooLong:        "A terminal stays open for 60 minutes at most.",
	SignedOut:      "You're signed out.",
	NotPermitted:   "You need a role that allows terminals here: Terminal User or Owner.",
	NotAPerson:     "Only a person who signed in themselves can open a terminal, not an agent, an assistant or an API key.",
	NotAllowedHere: "This environment doesn't allow terminals. An Owner can change that in its settings.",
	InstanceGone:   "The instance is no longer running.",
	Disconnected:   "The connection to you was lost.",
	ConnectionLost: "The connection to the container was lost.",
	NoShell:        "This image has no shell, so a terminal can't be opened in it.",
	NotOpened:      "The terminal couldn't be opened.",
	CheckFailed:    "Serendip couldn't check that you may still use this terminal.",
	ServerStopped:  "Serendip stopped.",
}

// Text is r in words for the person at the terminal.
func (r Reason) Text() string { return texts[r] }

// showsRest says whether output still waiting is shown after the end: not
// when the person may no longer see it.
func (r Reason) showsRest() bool {
	switch r {
	case Exited, NoShell, InstanceGone, ConnectionLost, ServerStopped:
		return true
	}
	return false
}

// Refused is a terminal that may not be opened. Nothing records it here: the
// caller does, as for any refused request.
type Refused struct{ Reason Reason }

func (e *Refused) Error() string { return e.Reason.Text() }
