package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// relayEnv names the variable that tells serendip mcp --relay where the
// watcher listens and the run's relay key. The watcher sets it only on the
// claude process it starts; Claude Code passes it on to the MCP server it
// starts from the run's config, whose env names it as ${SERENDIP_RELAY}.
// The run token itself never leaves the watcher: not in an argument, a
// file or the environment (spec 029 plan decision 7).
const relayEnv = "SERENDIP_RELAY"

// relayHello bounds how long a connection has to present the key.
const relayHello = 10 * time.Second

// relay is the watcher's end: a loopback listener that serves the run's
// MCP server to each connection presenting the key. Claude Code may
// restart its MCP server, so connections are served one after another
// for the run's life.
type relay struct {
	ln  net.Listener
	key string
	wg  sync.WaitGroup

	mu    sync.Mutex
	conns map[net.Conn]bool
}

func newRelay() (*relay, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen on loopback for the run's MCP server: %w", err)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		ln.Close()
		return nil, err
	}
	return &relay{ln: ln, key: hex.EncodeToString(b), conns: map[net.Conn]bool{}}, nil
}

// env is the relay variable for the claude process.
func (r *relay) env() string { return relayEnv + "=" + r.ln.Addr().String() + " " + r.key }

// serve accepts connections until ctx ends or close, handing each one
// that presents the key to serve. The key is read on the connection's own
// goroutine, so a connection that sends nothing holds up no other.
func (r *relay) serve(ctx context.Context, serve func(context.Context, net.Conn)) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		for {
			c, err := r.ln.Accept()
			if err != nil {
				return
			}
			if !r.track(c) {
				c.Close()
				return
			}
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				defer r.untrack(c)
				stop := context.AfterFunc(ctx, func() { c.Close() })
				defer stop()
				if r.hello(c) {
					serve(ctx, c)
				}
			}()
		}
	}()
}

// track records an open connection; false once the relay is closed.
func (r *relay) track(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns == nil {
		return false
	}
	r.conns[c] = true
	return true
}

func (r *relay) untrack(c net.Conn) {
	c.Close()
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
}

// hello reads the key line, comparing it in constant time.
func (r *relay) hello(c net.Conn) bool {
	c.SetReadDeadline(time.Now().Add(relayHello)) //nolint:errcheck // a failed deadline only fails the read
	defer c.SetReadDeadline(time.Time{})          //nolint:errcheck
	line := make([]byte, 0, len(r.key)+1)
	one := make([]byte, 1)
	for len(line) <= len(r.key) {
		if _, err := c.Read(one); err != nil {
			return false
		}
		if one[0] == '\n' {
			return subtle.ConstantTimeCompare(line, []byte(r.key)) == 1
		}
		line = append(line, one[0])
	}
	return false
}

// close stops listening, closes the connections still open (a relay
// claude left behind among them) and waits for them to end.
func (r *relay) close() {
	r.ln.Close()
	r.mu.Lock()
	for c := range r.conns {
		c.Close()
	}
	r.conns = nil
	r.mu.Unlock()
	r.wg.Wait()
}

// runRelay is serendip mcp --relay: it connects to the watcher named by
// SERENDIP_RELAY, presents the key, then copies bytes both ways until
// either side ends.
func runRelay(ctx context.Context, getenv func(string) string, in io.Reader, out io.Writer) error {
	v := getenv(relayEnv)
	addr, key, ok := strings.Cut(v, " ")
	if !ok || addr == "" || key == "" {
		return errors.New("--relay is started by serendip investigate --watch, which sets " + relayEnv)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return errors.New(relayEnv + " must name a loopback address")
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("reach the watcher: %w", err)
	}
	defer c.Close()
	if _, err := io.WriteString(c, key+"\n"); err != nil {
		return fmt.Errorf("reach the watcher: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(c, bufio.NewReader(in)) //nolint:errcheck // either side ending ends the relay
		if tc, ok := c.(*net.TCPConn); ok {
			tc.CloseWrite() //nolint:errcheck
		}
		done <- struct{}{}
	}()
	go func() {
		io.Copy(out, c) //nolint:errcheck
		done <- struct{}{}
	}()
	<-done
	return nil
}
