package kubernetes

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// recvStdin reads n bytes of the client's standard input, or less when it
// stops.
func recvStdin(t *testing.T, p *wsPeer, n int) []byte {
	var in []byte
	for len(in) < n {
		op, msg := p.read()
		if op != opBinary {
			break
		}
		if len(msg) < 2 || msg[0] != execStdin {
			t.Errorf("client sent a message on channel %v, want standard input", msg[:min(1, len(msg))])
			break
		}
		in = append(in, msg[1:]...)
	}
	return in
}

func finish(p *wsPeer, status string) {
	p.send(execStatus, []byte(status))
	p.write(opClose, true, nil)
}

// More than Exec keeps goes in and comes back out, while the other side
// answers before it has everything.
func TestExecStream_RoundTrip(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), (3<<20)/16)
	f := &fakeAPI{session: func(p *wsPeer) {
		for left := len(data); left > 0; {
			in := recvStdin(t, p, 1)
			if len(in) == 0 {
				return
			}
			p.send(execStdout, in)
			left -= len(in)
		}
		finish(p, execSuccess)
	}}
	c := plainClient(t, newFakeAPI(f))
	var out bytes.Buffer
	if err := c.ExecStream(dialCtx(t), "ns", "p", "c", []string{"head", "-c", "3145728"},
		ExecIO{Stdin: bytes.NewReader(data), StdinBytes: int64(len(data)), Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("%d bytes came back, not the %d sent", out.Len(), len(data))
	}
	u, err := url.Parse(<-f.gotPath)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sh", "-c", `"$@"; exit $?`, "sh", "head", "-c", "3145728"}
	if q := u.Query(); q.Get("stdin") != "true" || !slices.Equal(q["command"], want) {
		t.Errorf("asked for %v, want standard input and %q", q, want)
	}
}

func TestExecStream_Fails(t *testing.T) {
	broken := errors.New("disk read failed")
	full := errors.New("no space left")
	tests := []struct {
		name    string
		stdio   ExecIO
		session func(p *wsPeer)
		is      error
		want    string
	}{
		{
			name:  "input shorter than stated",
			stdio: ExecIO{Stdin: strings.NewReader("abc"), StdinBytes: 10},
			// As a real command: it waits for the rest until the client goes.
			session: func(p *wsPeer) { recvStdin(t, p, 10) },
			is:      ErrExecInputLength, want: "7 bytes short of 10",
		},
		{
			name:    "input longer than stated",
			stdio:   ExecIO{Stdin: strings.NewReader("abcdef"), StdinBytes: 3},
			session: func(p *wsPeer) { recvStdin(t, p, 3); finish(p, execSuccess) },
			is:      ErrExecInputLength, want: "more than 3",
		},
		{
			name:    "input that can't be read",
			stdio:   ExecIO{Stdin: io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(broken)), StdinBytes: 10},
			session: func(p *wsPeer) { recvStdin(t, p, 10) },
			is:      broken,
		},
		{
			name:    "cut while sending",
			stdio:   ExecIO{Stdin: bytes.NewReader(make([]byte, 64<<20)), StdinBytes: 64 << 20},
			session: func(p *wsPeer) { recvStdin(t, p, 1<<20) },
		},
		{
			name:    "cut while receiving",
			session: func(p *wsPeer) { p.send(execStdout, []byte("half")) },
			want:    "without an exit status",
		},
		{
			name:  "the command gives up early",
			stdio: ExecIO{Stdin: bytes.NewReader(make([]byte, 64<<20)), StdinBytes: 64 << 20},
			session: func(p *wsPeer) {
				p.send(execStderr, []byte("disk full"))
				finish(p, `{"status":"Failure","message":"exit status 1"}`)
				recvStdin(t, p, 64<<20)
			},
			want: `exit status 1 (stderr: "disk full")`,
		},
		{
			name:    "output that can't be written",
			stdio:   ExecIO{Stdout: errWriter{full}},
			session: func(p *wsPeer) { p.send(execStdout, []byte("x")); finish(p, execSuccess) },
			is:      full,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := plainClient(t, newFakeAPI(&fakeAPI{session: tt.session}))
			err := c.ExecStream(dialCtx(t), "ns", "p", "c", []string{"x"}, tt.stdio)
			if err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want it to fail by itself", err)
			}
			if tt.is != nil && !errors.Is(err, tt.is) || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "ns/p") {
				t.Errorf("err = %v, want %v, %q and the pod", err, tt.is, tt.want)
			}
		})
	}
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

// An input that never ends doesn't hold ExecStream once the command is done.
func TestExecStream_InputNeverEnds(t *testing.T) {
	c := plainClient(t, newFakeAPI(&fakeAPI{session: func(p *wsPeer) { recvStdin(t, p, 3); finish(p, execSuccess) }}))
	in, w := io.Pipe()
	t.Cleanup(func() { w.Close() })
	go w.Write([]byte("abc"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*execInputGrace)
	defer cancel()
	err := c.ExecStream(ctx, "ns", "p", "c", []string{"x"}, ExecIO{Stdin: in, StdinBytes: 3})
	if err == nil || !strings.Contains(err.Error(), "before its input did") {
		t.Errorf("err = %v", err)
	}
}

// The command may name something private, so a missing pod doesn't quote it.
func TestExec_NotFoundHidesTheCommand(t *testing.T) {
	c := plainClient(t, newFakeAPI(&fakeAPI{status: 404}))
	if _, err := c.Exec(dialCtx(t), "ns", "p", "c", []string{"private"}); !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "private") {
		t.Errorf("err = %v", err)
	}
}

// A command that stops reading holds the sender, until ctx ends.
func TestExecStream_Cancel(t *testing.T) {
	release := make(chan struct{})
	c := plainClient(t, newFakeAPI(&fakeAPI{session: func(*wsPeer) { <-release }}))
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := c.ExecStream(ctx, "ns", "p", "c", []string{"sleep"}, ExecIO{Stdin: bytes.NewReader(make([]byte, 64<<20)), StdinBytes: 64 << 20})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
}
