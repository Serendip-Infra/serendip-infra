package terminal

import (
	"context"
	"errors"
	"io"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Size is a terminal's size in characters.
type Size struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

// maxSide bounds a size. No screen comes near it.
const maxSide = 1000

// Valid says whether a terminal can have this size.
func (s Size) Valid() bool {
	return s.Cols > 0 && s.Rows > 0 && s.Cols <= maxSide && s.Rows <= maxSide
}

// Instance is one running copy of a Deployment, and the containers in it a
// terminal can be opened in, the app's own first.
type Instance struct {
	Name       string   `json:"name"`
	Containers []string `json:"containers"`
}

// Place is where a terminal is opened.
type Place struct{ Instance, Container string }

// Opener opens terminals in what a Deployment runs as. An application
// platform offers it.
type Opener interface {
	// TerminalInstances are the instances running now, newest first. One
	// that is being stopped isn't.
	TerminalInstances(ctx context.Context, d resource.Deployment, env resource.Environment) ([]Instance, error)
	// OpenTerminal starts a shell whose environment carries mark, which
	// everything it starts inherits. ctx bounds the opening only.
	OpenTerminal(ctx context.Context, d resource.Deployment, env resource.Environment, at Place, mark string, size Size) (Conn, error)
	// EndMarked ends every process that carries mark. nil means that none it
	// can see is left, also when the instance itself is gone. It can't see one
	// that dropped the mark or became another user (RP-358).
	EndMarked(ctx context.Context, d resource.Deployment, env resource.Environment, at Place, mark string) error
}

// Conn is a shell's terminal. Read answers io.EOF once the shell ended, with
// whatever code, ErrNoShell when there was none to start, and any other error
// when the connection broke. One goroutine reads; the rest may be called
// alongside. Close must end a Read or Write under way; it doesn't have to end
// the shell (EndMarked does).
type Conn interface {
	io.ReadWriteCloser
	Resize(Size) error
}

// ErrNoShell is an image without a shell.
var ErrNoShell = errors.New("the image has no shell")
