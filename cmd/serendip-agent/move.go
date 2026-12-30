package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/install"
	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
)

// Moving an agent that joined over plain HTTP to TLS (spec 034 plan
// decision 9, T014). Its node credential stays: only the server's address
// and the CA change. Two ways move it:
//   - `run`: it asks the channel for its CA with the node's credential
//     (GET /v1/agent/nodes/{id}/ca, over plain HTTP: a trust on first use,
//     RP-305), and tries again every moveEvery until it has moved;
//   - `join`, run again by the install script from a new invitation's
//     command: the CA came with the script, behind the command's key pin.
// Either way a call over TLS with the credential, trusting that CA alone,
// must pass before the state is saved, and the state is saved before any
// other call goes over TLS: the server counts a Node as moved at its first
// TLS heartbeat, and closes plain HTTP once all have.

// moveEvery spaces `run`'s tries to move: a control plane older than spec
// 034 answers 404, one whose channel certificate isn't issued yet 503.
var moveEvery = 5 * time.Minute

// moveToTLS moves the agent in st (joined over plain HTTP) to the channel
// at server, trusting caPEM alone: one CA certificate whose SHA-256 is
// wantSum when that's given. Nothing is saved unless a call over TLS with
// the credential passed. It answers the new client and state.
//
// With yield (`run`), a state `join` moved meanwhile stands: it's read
// again just before saving, and if it's on TLS it's answered instead
// (joined), so the CA fetched over plain HTTP never replaces the one the
// install script carried behind the command's key pin (T022's review).
func moveToTLS(ctx context.Context, dir string, st agentrun.State, credential, server string, caPEM []byte, wantSum string,
	yield bool) (next *client.Agent, moved agentrun.State, joined bool, err error) {
	if err := install.CheckServer(server); err != nil {
		return nil, st, false, fmt.Errorf("the channel's TLS address: %w", err)
	}
	ca, sum, err := install.CACertificate(caPEM)
	if err != nil {
		return nil, st, false, err
	}
	if wantSum != "" && !strings.EqualFold(wantSum, sum) {
		return nil, st, false, fmt.Errorf("the channel's CA has SHA-256 %s, not the %s named with it", sum, wantSum)
	}
	next, err = client.NewAgent(server, credential, []byte(ca))
	if err != nil {
		return nil, st, false, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := next.Operations(cctx, st.NodeID); err != nil {
		return nil, st, false, fmt.Errorf("a call over TLS to %s: %w", server, err)
	}
	if yield {
		if now, cred, err := agentrun.Load(dir); err == nil && strings.HasPrefix(now.Server, "https://") {
			agent, err := client.NewAgent(now.Server, cred, now.CA)
			if err != nil {
				return nil, st, false, fmt.Errorf("the state `join` moved to TLS: %w", err)
			}
			return agent, now, true, nil
		}
	}
	moved = st
	moved.Server, moved.CA = server, []byte(ca)
	if err := agentrun.Save(dir, moved, credential); err != nil {
		return nil, st, false, fmt.Errorf("the channel answers over TLS, but the state couldn't be kept (the agent stays on plain HTTP): %w", err)
	}
	return next, moved, false, nil
}

// moving is `run`'s agent channel for an agent that joined over plain
// HTTP: every call goes to the current client, which run replaces once
// the agent has moved to TLS.
type moving struct {
	dir, credential string
	st              agentrun.State
	cur             atomic.Pointer[client.Agent]
	logf            func(format string, args ...any)
	// lastErr is the last failure logged; only run's goroutine reads it.
	lastErr string
}

func newMoving(dir string, st agentrun.State, credential string, plain *client.Agent, logf func(string, ...any)) *moving {
	m := &moving{dir: dir, credential: credential, st: st, logf: logf}
	m.cur.Store(plain)
	return m
}

// run tries to move at once, then every moveEvery, until it has moved or
// ctx ends. A failure is logged when its reason changes, not every try.
func (m *moving) run(ctx context.Context) {
	for {
		err := m.try(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		if msg := err.Error(); msg != m.lastErr {
			m.lastErr = msg
			m.logf("serendip-agent: still on plain HTTP; trying again every %s to move to the agent channel's TLS: %v", moveEvery, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(moveEvery):
		}
	}
}

// try asks the channel for its CA and moves. A state that `join` moved
// meanwhile (the install script run again, with the CA it carried behind
// the command's key pin) is taken as it is, never replaced by one fetched
// over plain HTTP.
func (m *moving) try(ctx context.Context) error {
	cur := m.cur.Load()
	if !cur.Plain() {
		return nil
	}
	if st, credential, err := agentrun.Load(m.dir); err == nil && strings.HasPrefix(st.Server, "https://") {
		next, err := client.NewAgent(st.Server, credential, st.CA)
		if err != nil {
			return fmt.Errorf("the state `join` moved to TLS: %w", err)
		}
		m.st, m.credential = st, credential
		m.cur.Store(next)
		m.logf("serendip-agent: moved to the agent channel's TLS at %s, as `join` saved it", st.Server)
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	t, err := cur.ChannelCA(cctx, m.st.NodeID)
	cancel()
	var se *client.StatusError
	switch {
	case errors.As(err, &se) && se.Code == 404:
		return errors.New("this control plane doesn't hand out the channel's CA (its version is from before HTTPS)")
	case errors.As(err, &se) && se.Code == 403:
		return errors.New("the agent channel no longer serves plain HTTP (every other agent moved to TLS): " +
			"run the command a new invitation prints on this machine, which moves this agent to TLS")
	case err != nil:
		return fmt.Errorf("asking for the channel's CA: %w", err)
	}
	// The answer's SHA-256 came with the CA over the same plain HTTP: it
	// checks the answer is whole, not who sent it (RP-305).
	next, st, joined, err := moveToTLS(ctx, m.dir, m.st, m.credential, t.Server, []byte(t.CA), t.CASHA256, true)
	if err != nil {
		return err
	}
	m.st = st
	m.cur.Store(next)
	if joined {
		// next carries the credential `join` saved with it.
		m.logf("serendip-agent: moved to the agent channel's TLS at %s, as `join` saved it", st.Server)
		return nil
	}
	m.logf("serendip-agent: moved to the agent channel's TLS at %s, trusting its CA (SHA-256 %s) alone; the credential is unchanged",
		st.Server, t.CASHA256)
	return nil
}

func (m *moving) Heartbeat(ctx context.Context, nodeID string, hb client.Heartbeat) error {
	return m.cur.Load().Heartbeat(ctx, nodeID, hb)
}

func (m *moving) SendReport(ctx context.Context, nodeID string, rep client.Report, hw client.Hardware) error {
	return m.cur.Load().SendReport(ctx, nodeID, rep, hw)
}

func (m *moving) Operations(ctx context.Context, nodeID string) ([]client.Operation, error) {
	return m.cur.Load().Operations(ctx, nodeID)
}

func (m *moving) Claim(ctx context.Context, nodeID, opID string) (client.Claimed, error) {
	return m.cur.Load().Claim(ctx, nodeID, opID)
}

func (m *moving) Progress(ctx context.Context, nodeID, opID, message string) error {
	return m.cur.Load().Progress(ctx, nodeID, opID, message)
}

func (m *moving) Finish(ctx context.Context, nodeID, opID string, r client.Result) error {
	return m.cur.Load().Finish(ctx, nodeID, opID, r)
}
