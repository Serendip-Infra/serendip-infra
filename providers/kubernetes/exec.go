package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"
)

// Exec over the same WebSocket channel protocol as port-forward
// (v4.channel.k8s.io). Each message is one byte of channel index followed
// by payload: 1 is the command's standard output, 2 its standard error,
// and 3 the exit status, a JSON metav1.Status the kubelet sends when the
// command ends ("Success", or "Failure" with the exit code). The kubelet
// first sends an empty message on the lowest output channel, which is
// skipped like any empty message.

const (
	execStdout = 1
	execStderr = 2
	execStatus = 3

	// maxExecOutput bounds the standard output Exec keeps: its callers
	// read small files and run signals, never bulk data.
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
	if len(command) == 0 {
		return nil, errors.New("kubernetes: exec: no command")
	}
	q := url.Values{"container": {container}, "stdout": {"true"}, "stderr": {"true"}, "command": command}
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/exec?%s", url.PathEscape(namespace), url.PathEscape(pod), q.Encode())
	target := fmt.Sprintf("%s/%s", namespace, pod)
	ws, err := c.dialWebSocket(ctx, path, portForwardProtocol)
	if err != nil {
		return nil, fmt.Errorf("kubernetes: exec in %s: %w", target, err)
	}
	defer ws.Close()
	// Cancelling ctx unblocks a read waiting on a command that doesn't end.
	stop := context.AfterFunc(ctx, func() { ws.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	var stdout, stderr, status []byte
	for {
		msg, err := ws.readMessage()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("kubernetes: exec in %s: %w", target, ctx.Err())
			}
			return nil, fmt.Errorf("kubernetes: exec in %s: %w", target, err)
		}
		if len(msg) < 2 {
			continue
		}
		data := msg[1:]
		switch msg[0] {
		case execStdout:
			if len(stdout)+len(data) > maxExecOutput {
				return nil, fmt.Errorf("kubernetes: exec in %s: %w", target, ErrExecOutputTooLarge)
			}
			stdout = append(stdout, data...)
		case execStderr:
			stderr = append(stderr, data[:min(len(data), maxExecStderr-len(stderr))]...)
		case execStatus:
			if len(status)+len(data) > maxExecStderr {
				return nil, fmt.Errorf("kubernetes: exec in %s: exit status too large", target)
			}
			status = append(status, data...)
		}
	}
	if len(status) == 0 {
		return nil, fmt.Errorf("kubernetes: exec in %s: the stream ended without an exit status", target)
	}
	var st execStatusMessage
	if err := json.Unmarshal(status, &st); err != nil {
		return nil, fmt.Errorf("kubernetes: exec in %s: decode exit status: %w", target, err)
	}
	if st.Status != "Success" {
		msg := st.Message
		if msg == "" {
			msg = st.Reason
		}
		if len(stderr) > 0 {
			return nil, fmt.Errorf("kubernetes: exec in %s: %s (stderr: %q)", target, msg, stderr)
		}
		return nil, fmt.Errorf("kubernetes: exec in %s: %s", target, msg)
	}
	return stdout, nil
}
