package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/install"
	agentops "github.com/serendip-infra/serendip-infra/agent/ops"
	agentrun "github.com/serendip-infra/serendip-infra/agent/run"
	"github.com/serendip-infra/serendip-infra/buildinfo"
)

// measure and machine read this host; tests replace them.
var (
	measure = agentrun.Hardware
	machine = agentrun.Machine{Instance: agentrun.LocalInstance}.Report
	reaches = agentrun.ReachesPrimary
)

// reportFor is the machine's report with its check that the primary's
// cluster API answers from each of its addresses (the agent channel's
// host is the primary's: serendipd runs there).
// The dials are redone at most once a minute, or when the machine's
// addresses change: the report is read every heartbeat.
func reportFor(server string) func(context.Context) client.Report {
	var (
		last  map[string]bool
		from  []string
		since time.Time
	)
	return func(ctx context.Context) client.Report {
		rep := machine(ctx)
		if last == nil || !slices.Equal(from, rep.Addresses) || time.Since(since) >= reachEvery {
			last, from, since = reaches(ctx, server, rep.Addresses), slices.Clone(rep.Addresses), time.Now()
		}
		rep.ReachesPrimary = maps.Clone(last)
		return rep
	}
}

// reachEvery is how often the primary's reach is checked again.
const reachEvery = time.Minute

// stateDirDefault is the resident agent's state directory: the flag, then
// SERENDIP_AGENT_STATE_DIR, then /var/lib/serendip-agent.
func stateDirDefault() string {
	if v := os.Getenv("SERENDIP_AGENT_STATE_DIR"); v != "" {
		return v
	}
	return agentrun.DefaultStateDir
}

// runJoin redeems an invitation (spec 031 plan decision 6): the machine
// asks to join and waits for a person's approval. It changes nothing on
// the host but the agent's own state directory; joining the cluster is
// an operation an approval creates, run by `serendip-agent run`.
//
// The code is the first argument, as the install script passes it
// (`sh -s -- <code>`), or the one argument left after the flags.
//
// The channel is TLS (spec 034 plan decision 9): the install script
// hands over the channel's CA (--ca-file) and its SHA-256 (--ca-sha256),
// which must match before the CA is used or kept. The CA is the channel's
// only trust root from then on.
func runJoin(args []string) error {
	var code string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		code, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	server := fs.String("server", os.Getenv("SERENDIP_AGENT_SERVER"), "the control plane's agent channel, such as https://192.168.1.22:8089 (env: SERENDIP_AGENT_SERVER)")
	caFile := fs.String("ca-file", "", "the agent channel's CA certificate (PEM), as the install script writes it")
	caSum := fs.String("ca-sha256", "", "the SHA-256 of the CA's certificate, as the install script names it")
	name := fs.String("name", "", "the node's name (default: this host's name)")
	stateDir := fs.String("state-dir", stateDirDefault(), "the agent's state directory (env: SERENDIP_AGENT_STATE_DIR)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if code == "" && fs.NArg() == 1 {
		code = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return errors.New("join: one invitation code, please")
	}
	if code == "" {
		return errors.New("join: the invitation code is required (serendip-agent join <code> --server <url> --ca-file <file> --ca-sha256 <hex>)")
	}
	base, err := channelURL(*server)
	if err != nil {
		return err
	}
	ca, err := channelCA(*caFile, *caSum)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if st, credential, err := agentrun.Load(*stateDir); err == nil {
		var refused bool
		if !strings.HasPrefix(st.Server, "https://") {
			// Joined before spec 034 (plan decision 9, T014): the install
			// script, run again, moves the agent to TLS with the CA it was
			// handed; the credential stays.
			_, moved, _, err := moveToTLS(ctx, *stateDir, st, credential, base, ca, "", false)
			switch {
			case err == nil:
				fmt.Printf("join: this machine joined already, as %s (Node %s); its agent now reaches %s over TLS, trusting the CA the install script handed over\n",
					moved.Name, moved.NodeID, moved.Server)
				return nil
			case errors.Is(err, client.ErrUnauthorized):
				refused = true
			default:
				return fmt.Errorf("join: this machine joined already, as %s (Node %s) at %s, and its agent couldn't move to TLS at %s: %w", st.Name, st.NodeID, st.Server, base, err)
			}
		} else {
			refused = credentialRefused(ctx, st, credential)
		}
		if !refused {
			// The install script may run again: joining twice isn't an error.
			fmt.Printf("join: this machine joined already, as %s (Node %s) at %s; to join again, remove %s first\n", st.Name, st.NodeID, st.Server, *stateDir)
			return nil
		}
		// A rejected or removed machine keeps a credential nobody
		// accepts: the new code replaces it (Save overwrites both files).
		fmt.Printf("join: this machine's earlier credential (Node %s at %s) is refused: it was revoked, as after a rejected join or a removal; asking to join again with the new code\n", st.NodeID, st.Server)
	} else if !errors.Is(err, agentrun.ErrNotJoined) {
		return fmt.Errorf("join: %w", err)
	}

	hw, err := measure(ctx)
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	rep := reportFor(base)(ctx)
	rep.AgentVersion = buildinfo.Version()

	c, err := client.NewAgent(base, "", ca)
	if err != nil {
		return fmt.Errorf("join: %w", err)
	}
	joined, err := c.Join(ctx, code, *name, hw, rep)
	switch {
	case errors.Is(err, client.ErrUnauthorized):
		return fmt.Errorf("join: %s", refusedCode(ctx, c, code))
	case err != nil:
		return fmt.Errorf("join: %w", err)
	}
	if err := agentrun.Save(*stateDir, agentrun.State{NodeID: joined.NodeID, Name: joined.Name, Server: base, CA: ca}, joined.Credential); err != nil {
		return fmt.Errorf("join: the control plane enrolled Node %s, but its credential couldn't be kept (revoke it and join again with a new invitation): %w", joined.NodeID, err)
	}
	fmt.Printf("join: asked to join as %s (Node %s). A person approves or rejects the join in Serendip; `serendip-agent run` waits for it.\n", joined.Name, joined.NodeID)
	return nil
}

// credentialRefused reports whether the control plane refuses the stored
// credential (401). Any other answer, an unreachable server included,
// keeps the state: only a refusal shows the credential is dead.
func credentialRefused(ctx context.Context, st agentrun.State, credential string) bool {
	c, err := client.NewAgent(st.Server, credential, st.CA)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err = c.Operations(ctx, st.NodeID)
	return errors.Is(err, client.ErrUnauthorized)
}

// refusedCode explains a refused code (criterion 2): the server's answer
// is the same for every reason, so the agent asks by the code's hash.
func refusedCode(ctx context.Context, c *client.Agent, code string) string {
	state, err := c.JoinStatus(ctx, code)
	if err != nil {
		return "the invitation code was refused, and its state couldn't be read: " + err.Error()
	}
	switch state {
	case "used":
		return "the invitation code was used already; ask for a new invitation"
	case "expired":
		return "the invitation code has expired; ask for a new invitation"
	case "revoked":
		return "the invitation was revoked; ask for a new invitation"
	case "active":
		return "the invitation code was refused, but it's still valid: try again in a minute (too many attempts from this address, or the invitation changed meanwhile)"
	default:
		return "the invitation code isn't known to this control plane; check the code and the server address"
	}
}

// channelURL checks the agent channel's address: https, a host, nothing
// else. A new machine joins over TLS only (spec 034).
func channelURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("join: --server is required (the control plane's agent channel, such as https://192.168.1.22:8089)")
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" {
		return "", fmt.Errorf("join: --server %q: the agent channel is TLS, so a machine joins at https:// with the command its invitation printed", raw)
	}
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("join: --server %q: give https://host:port and nothing more", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// channelCA reads the channel's CA from file and checks it's one CA
// certificate whose SHA-256 is want.
func channelCA(file, want string) ([]byte, error) {
	if file == "" || want == "" {
		return nil, errors.New("join: --ca-file and --ca-sha256 are required: the agent trusts the channel through the CA the install script hands over")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("join: --ca-file: %w", err)
	}
	ca, sum, err := install.CACertificate(raw)
	if err != nil {
		return nil, fmt.Errorf("join: --ca-file %s: %w", file, err)
	}
	if b, err := hex.DecodeString(want); err != nil || len(b) != sha256.Size || !strings.EqualFold(want, sum) {
		return nil, fmt.Errorf("join: the CA in %s has SHA-256 %s, not %s; nothing was sent", file, sum, want)
	}
	return []byte(ca), nil
}

// runResident is `serendip-agent run` (plan decision 8), the systemd
// unit's command: heartbeats and approved operations until stopped, or
// until the credential is revoked (exit status 3, not restarted).
func runResident(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	stateDir := fs.String("state-dir", stateDirDefault(), "the agent's state directory (env: SERENDIP_AGENT_STATE_DIR)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, credential, err := agentrun.Load(*stateDir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Measured once; if it fails, the hardware the join reported stays.
	var hw *client.Hardware
	mctx, cancel := context.WithTimeout(ctx, time.Minute)
	if h, err := measure(mctx); err != nil {
		log.Printf("serendip-agent: hardware not measured (the stored one stays): %v", err)
	} else {
		hw = &h
	}
	cancel()
	api, err := client.NewAgent(st.Server, credential, st.CA)
	if err != nil {
		return err
	}
	log.Printf("serendip-agent: running as %s (Node %s), control plane %s, version %s", st.Name, st.NodeID, st.Server, buildinfo.Version())
	var channel agentrun.API = api
	if api.Plain() {
		// Joined before spec 034: it moves to TLS (T014).
		m := newMoving(*stateDir, st, credential, api, log.Printf)
		mctx, stopMoving := context.WithCancel(ctx)
		moved := make(chan struct{})
		go func() { defer close(moved); m.run(mctx) }()
		defer func() { stopMoving(); <-moved }()
		channel = m
	}
	host := agentops.NewHost()
	err = agentrun.Run(ctx, agentrun.Config{
		NodeID:     st.NodeID,
		API:        channel,
		Executor:   agentops.Ops(host),
		Version:    buildinfo.Version(),
		Machine:    reportFor(st.Server),
		Hardware:   hw,
		Membership: host.Membership,
	})
	if err == nil {
		log.Printf("serendip-agent: stopped")
	}
	return err
}
