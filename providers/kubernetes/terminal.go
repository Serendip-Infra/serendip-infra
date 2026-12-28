package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
)

// execResize is the channel a terminal's size is sent on, as JSON.
const execResize = 4

// Terminal is a command that runs in a container with a terminal, over the
// same protocol as Exec. The terminal merges the command's output and errors.
//
// Read is for one goroutine at a time; Write, Resize and Close may be called
// alongside it and each other. Closing ends the connection, not the command:
// the node leaves it running (spec 035 T030).
type Terminal struct {
	ws     *wsConn
	rest   []byte // of the last message
	status []byte
	err    error // what Read answers from now on
}

// OpenTerminal runs command in container of pod with a terminal of the given
// size. ctx bounds the opening only. A command that can't start is told by
// the first Read, not here: the node accepts the connection before it tries.
// It needs create on pods/exec.
func (c *Client) OpenTerminal(ctx context.Context, namespace, pod, container string, command []string, cols, rows uint16) (*Terminal, error) {
	if len(command) == 0 {
		return nil, errors.New("kubernetes: terminal: no command")
	}
	// No stderr: the API refuses it together with a terminal.
	q := url.Values{"container": {container}, "stdin": {"true"}, "stdout": {"true"}, "tty": {"true"}, "command": command}
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/exec?%s", url.PathEscape(namespace), url.PathEscape(pod), q.Encode())
	ws, err := c.dialWebSocket(ctx, path, portForwardProtocol)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: terminal in %s/%s: %w", namespace, pod, err)
	}
	t := &Terminal{ws: ws}
	if err := t.Resize(cols, rows); err != nil {
		ws.Close()
		return nil, fmt.Errorf("kubernetes: terminal in %s/%s: %w", namespace, pod, err)
	}
	return t, nil
}

// ExitError is a command that ended with a code other than 0.
type ExitError struct{ Message string }

func (e *ExitError) Error() string { return "kubernetes: " + e.Message }

// Read gives the terminal's output. It answers io.EOF when the command ended
// well, an *ExitError when it ended otherwise, and any other error when it
// couldn't start or the connection broke.
func (t *Terminal) Read(p []byte) (int, error) {
	for len(t.rest) == 0 {
		if t.err != nil {
			return 0, t.err
		}
		t.next()
	}
	n := copy(p, t.rest)
	t.rest = t.rest[n:]
	return n, nil
}

// next takes one message from the node.
func (t *Terminal) next() {
	msg, err := t.ws.readMessage()
	switch {
	case errors.Is(err, io.EOF):
		t.err = t.ended()
	case err != nil:
		t.err = err
	case len(msg) < 2:
	case msg[0] == execStdout:
		t.rest = msg[1:]
	case msg[0] == execStatus:
		if len(t.status)+len(msg) > maxExecStderr {
			t.err = errors.New("kubernetes: terminal: exit status too large")
			return
		}
		t.status = append(t.status, msg[1:]...)
	}
}

func (t *Terminal) ended() error {
	var st execStatusMessage
	if json.Unmarshal(t.status, &st) == nil && st.Reason == "NonZeroExitCode" {
		return &ExitError{Message: st.Message}
	}
	if err := exitError(t.status, nil); err != nil {
		return fmt.Errorf("kubernetes: terminal: %w", err)
	}
	return io.EOF
}

// Write types p.
func (t *Terminal) Write(p []byte) (int, error) {
	msg := make([]byte, 1, 1+min(len(p), maxWriteChunk))
	msg[0] = execStdin
	sent := 0
	for sent < len(p) {
		chunk := p[sent:min(len(p), sent+maxWriteChunk)]
		if err := t.ws.writeFrame(opBinary, append(msg[:1], chunk...)); err != nil {
			return sent, err
		}
		sent += len(chunk)
	}
	return sent, nil
}

// Resize tells the command the terminal's new size.
func (t *Terminal) Resize(cols, rows uint16) error {
	size, err := json.Marshal(struct{ Width, Height uint16 }{cols, rows})
	if err != nil {
		return err
	}
	return t.ws.writeFrame(opBinary, append([]byte{execResize}, size...))
}

// Close ends the connection. A Read or Write under way ends with an error.
func (t *Terminal) Close() error { return t.ws.Close() }
