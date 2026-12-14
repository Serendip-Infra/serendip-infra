package kubernetes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const execSuccess = `{"metadata":{},"status":"Success"}`

func TestExec(t *testing.T) {
	tests := []struct {
		name    string
		session func(p *wsPeer)
		want    string
		wantErr string
		is      error
	}{
		{
			name: "output across messages, the kubelet's empty first message skipped",
			session: func(p *wsPeer) {
				p.send(execStdout, nil)
				p.send(execStdout, []byte("-----BEGIN "))
				p.send(execStderr, []byte("a warning"))
				p.send(execStdout, []byte("CERTIFICATE-----\n"))
				p.send(execStatus, []byte(execSuccess))
				p.write(opClose, true, nil)
			},
			want: "-----BEGIN CERTIFICATE-----\n",
		},
		{
			name: "a command with no output",
			session: func(p *wsPeer) {
				p.send(execStdout, nil)
				p.send(execStatus, []byte(execSuccess))
				p.write(opClose, true, nil)
			},
			want: "",
		},
		{
			name: "non-zero exit quotes the kubelet and stderr",
			session: func(p *wsPeer) {
				p.send(execStderr, []byte("kill: can't kill pid 1: Operation not permitted"))
				p.send(execStatus, []byte(`{"metadata":{},"status":"Failure","message":"command terminated with non-zero exit code: exit status 1","reason":"NonZeroExitCode","details":{"causes":[{"reason":"ExitCode","message":"1"}]}}`))
				p.write(opClose, true, nil)
			},
			wantErr: `non-zero exit code: exit status 1 (stderr: "kill: can't kill pid 1: Operation not permitted")`,
		},
		{
			name: "a failure with only a reason",
			session: func(p *wsPeer) {
				p.send(execStatus, []byte(`{"status":"Failure","reason":"InternalError"}`))
				p.write(opClose, true, nil)
			},
			wantErr: "InternalError",
		},
		{
			name: "the stream ends without a status",
			session: func(p *wsPeer) {
				p.send(execStdout, []byte("partial"))
				p.write(opClose, true, nil)
			},
			wantErr: "without an exit status",
		},
		{
			name: "output over the bound",
			session: func(p *wsPeer) {
				chunk := make([]byte, maxMessage-1)
				for range maxExecOutput/len(chunk) + 1 {
					p.send(execStdout, chunk)
				}
				p.send(execStatus, []byte(execSuccess))
				p.write(opClose, true, nil)
			},
			is: ErrExecOutputTooLarge,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeAPI{session: tt.session}
			c := plainClient(t, newFakeAPI(f))
			got, err := c.Exec(dialCtx(t), "serendip-system", "openbao-0", "openbao", []string{"cat", "/openbao/tls/tls.crt"})
			if tt.wantErr == "" && tt.is == nil {
				if err != nil {
					t.Fatalf("Exec() = %v", err)
				}
				if string(got) != tt.want {
					t.Errorf("Exec() = %q, want %q", got, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Exec() = %q, want an error", got)
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("err = %v, want %v", err, tt.is)
			}
			if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
			if !strings.Contains(err.Error(), "serendip-system/openbao-0") {
				t.Errorf("err = %v, want it to name the pod", err)
			}
		})
	}
}

// The request names the container and every argument, asks for both
// output streams and no stdin or terminal, and offers the channel protocol.
func TestExec_Request(t *testing.T) {
	f := &fakeAPI{session: func(p *wsPeer) {
		p.send(execStatus, []byte(execSuccess))
		p.write(opClose, true, nil)
	}}
	c := plainClient(t, newFakeAPI(f))
	if _, err := c.Exec(dialCtx(t), "serendip-system", "openbao-0", "openbao", []string{"kill", "-HUP", "1"}); err != nil {
		t.Fatalf("Exec() = %v", err)
	}
	want := "/api/v1/namespaces/serendip-system/pods/openbao-0/exec?command=kill&command=-HUP&command=1&container=openbao&stderr=true&stdout=true"
	if got := <-f.gotPath; got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	if got := <-f.gotProto; got != portForwardProtocol {
		t.Errorf("subprotocol = %q, want %q", got, portForwardProtocol)
	}
	if _, err := c.Exec(dialCtx(t), "ns", "p", "c", nil); err == nil {
		t.Error("Exec() with no command succeeded, want an error")
	}
}

// A command that never ends is abandoned when ctx ends.
func TestExec_CancelStopsAWaitingRead(t *testing.T) {
	release := make(chan struct{})
	f := &fakeAPI{session: func(p *wsPeer) {
		p.send(execStdout, nil)
		<-release
	}}
	t.Cleanup(func() { close(release) })
	c := plainClient(t, newFakeAPI(f))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Exec(ctx, "ns", "p", "c", []string{"sleep", "3600"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
}
