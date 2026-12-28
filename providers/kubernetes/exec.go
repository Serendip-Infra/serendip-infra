package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"time"
)

// Exec over the same WebSocket channel protocol as port-forward
// (v4.channel.k8s.io). Each message is one byte of channel index followed
// by payload: 0 is the command's standard input, 1 its standard output,
// 2 its standard error, and 3 the exit status, a JSON metav1.Status the kubelet sends when the
// command ends ("Success", or "Failure" with the exit code). The kubelet
// first sends an empty message on the lowest output channel, which is
// skipped like any empty message.

const (
	execStdin  = 0
	execStdout = 1
	execStderr = 2
	execStatus = 3

	// maxExecOutput bounds the standard output Exec keeps: its callers
	// read small files and run signals. Bulk data goes through ExecStream.
	maxExecOutput = 1 << 20
	// maxExecStderr bounds the standard error quoted in Exec's error.
	maxExecStderr = 4 << 10
)

// ErrExecOutputTooLarge is Exec's answer when the command writes more than
// maxExecOutput to its standard output.
var ErrExecOutputTooLarge = errors.New("kubernetes: exec output too large")

// execStatusMessage is the part of the exit status Exec reads.
type execStatusMessage struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
}

// Exec runs command in container of pod, without a terminal or standard
// input, and returns its standard output once it ends. A command that
// can't start or exits non-zero is an error carrying the kubelet's message
// and the start of the command's standard error. ctx bounds the whole
// call. It needs create on pods/exec.
//
// Standard error is quoted in the error, so don't run a command that may
// write a secret value there.
func (c *Client) Exec(ctx context.Context, namespace, pod, container string, command []string) ([]byte, error) {
	var out boundedOutput
	if err := c.exec(ctx, namespace, pod, container, command, ExecIO{Stdout: &out}); err != nil {
		return nil, err
	}
	return out.b, nil
}

// boundedOutput keeps up to maxExecOutput.
type boundedOutput struct{ b []byte }

func (o *boundedOutput) Write(b []byte) (int, error) {
	if len(o.b)+len(b) > maxExecOutput {
		return 0, ErrExecOutputTooLarge
	}
	o.b = append(o.b, b...)
	return len(b), nil
}

// ExecIO is what goes in and out of a command run with ExecStream.
type ExecIO struct {
	// Stdin is the command's standard input, and StdinBytes exactly how
	// much it holds. The protocol can't tell the command that its input
	// ended, so the command must read that many bytes and no more, as
	// "head -c" does. Nil for none. A Read that blocks for ever may still be
	// waiting when ExecStream returns; closing Stdin is the caller's.
	Stdin      io.Reader
	StdinBytes int64
	// Stdout takes the standard output as it comes, of any size. What it
	// got means nothing unless ExecStream answers nil. Nil drops it.
	Stdout io.Writer
}

// ErrExecInputLength is ExecStream's answer when Stdin held less or more
// than StdinBytes.
var ErrExecInputLength = errors.New("kubernetes: exec input isn't as long as stated")

// execInputGrace is how long a command that succeeded may have ended before
// the last of its input is known to be sent.
const execInputGrace = 5 * time.Second

// holdStreams runs its arguments as a command and keeps the standard output
// and error open until that ends. Without it, a command that closes or
// redirects either one ("head -c 5 >file") makes the node close the whole
// connection: the input ends early, "head" takes that for its end, and the
// short file is reported as a success (seen on kind, spec 038 T004).
var holdStreams = []string{"sh", "-c", `"$@"; exit $?`, "sh"}

// ExecStream is Exec with a standard input, and an output of any size. It
// answers nil only when the command succeeded, all of the input was sent
// and all of the output was written. Sent isn't received: a command that
// keeps its input checks the checksum in the pod, and one whose input was
// cut short must not take what it got for the whole.
//
// The container needs a "sh" (holdStreams).
func (c *Client) ExecStream(ctx context.Context, namespace, pod, container string, command []string, stdio ExecIO) error {
	if len(command) == 0 {
		return errors.New("kubernetes: exec: no command")
	}
	return c.exec(ctx, namespace, pod, container, slices.Concat(holdStreams, command), stdio)
}

func (c *Client) exec(ctx context.Context, namespace, pod, container string, command []string, stdio ExecIO) error {
	if len(command) == 0 {
		return errors.New("kubernetes: exec: no command")
	}
	q := url.Values{"container": {container}, "stdout": {"true"}, "stderr": {"true"}, "command": command}
	if stdio.Stdin != nil {
		q.Set("stdin", "true")
	}
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/exec?%s", url.PathEscape(namespace), url.PathEscape(pod), q.Encode())
	if err := c.execStream(ctx, path, stdio); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("kubernetes: exec in %s/%s: %w", namespace, pod, err)
	}
	return nil
}

func (c *Client) execStream(ctx context.Context, path string, stdio ExecIO) error {
	ws, err := c.dialWebSocket(ctx, path, portForwardProtocol)
	if err != nil {
		return err
	}
	defer ws.Close()
	// Cancelling ctx unblocks a read waiting on a command that doesn't end.
	abort := func() { ws.conn.SetDeadline(time.Unix(1, 0)) }
	stop := context.AfterFunc(ctx, abort)
	defer stop()

	if stdio.Stdin == nil {
		return readExec(ws, stdio.Stdout)
	}
	sent := make(chan error, 1)
	go func() {
		err := sendStdin(ws, stdio.Stdin, stdio.StdinBytes)
		if errors.Is(err, errExecInput) {
			abort() // the command waits for input that isn't coming
		}
		sent <- err
	}()
	readErr := readExec(ws, stdio.Stdout)
	if readErr != nil {
		ws.Close() // unblocks the sender
	}
	var sendErr error
	select {
	case sendErr = <-sent:
	case <-time.After(execInputGrace):
		// Not waited for any longer: it may be stuck in a Read that this
		// can't end.
		sendErr = errors.New("the command ended before its input did")
	}
	// A bad input explains whatever else went wrong. Otherwise the command's
	// own error says more than the write it broke.
	if errors.Is(sendErr, errExecInput) || readErr == nil {
		return sendErr
	}
	return readErr
}

// errExecInput marks an error of the input itself, not of the connection.
var errExecInput = errors.New("standard input")

// sendStdin sends exactly n bytes of in.
func sendStdin(ws *wsConn, in io.Reader, n int64) error {
	msg := make([]byte, 1+maxWriteChunk)
	msg[0] = execStdin
	for left := n; left > 0; {
		got, err := io.ReadFull(in, msg[1:1+min(left, maxWriteChunk)])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: %w: %d bytes short of %d", errExecInput, ErrExecInputLength, left-int64(got), n)
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errExecInput, err)
		}
		if err := ws.writeFrame(opBinary, msg[:1+got]); err != nil {
			return fmt.Errorf("send input: %w", err)
		}
		left -= int64(got)
	}
	switch got, err := io.ReadFull(in, msg[1:2]); {
	case got > 0:
		return fmt.Errorf("%w: %w: more than %d bytes", errExecInput, ErrExecInputLength, n)
	case !errors.Is(err, io.EOF):
		return fmt.Errorf("%w: %w", errExecInput, err)
	}
	return nil
}

// readExec writes the command's output to stdout until it ends, and answers
// how it ended.
func readExec(ws *wsConn, stdout io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	var stderr, status []byte
	for {
		msg, err := ws.readMessage()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if len(msg) < 2 {
			continue
		}
		data := msg[1:]
		switch msg[0] {
		case execStdout:
			if _, err := stdout.Write(data); err != nil {
				return fmt.Errorf("write output: %w", err)
			}
		case execStderr:
			stderr = append(stderr, data[:min(len(data), maxExecStderr-len(stderr))]...)
		case execStatus:
			if len(status)+len(data) > maxExecStderr {
				return errors.New("exit status too large")
			}
			status = append(status, data...)
		}
	}
	return exitError(status, stderr)
}

// exitError is how a command ended, from the exit status the node sent: nil
// when it succeeded.
func exitError(status, stderr []byte) error {
	if len(status) == 0 {
		return errors.New("the stream ended without an exit status")
	}
	var st execStatusMessage
	if err := json.Unmarshal(status, &st); err != nil {
		return fmt.Errorf("decode exit status: %w", err)
	}
	if st.Status != "Success" {
		msg := st.Message
		if msg == "" {
			msg = st.Reason
		}
		if len(stderr) > 0 {
			return fmt.Errorf("%s (stderr: %q)", msg, stderr)
		}
		return errors.New(msg)
	}
	return nil
}
