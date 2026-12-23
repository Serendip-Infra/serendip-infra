package main

import (
	"context"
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
func runJoin(args []string) error {
	var code string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		code, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	server := fs.String("server", os.Getenv("SERENDIP_AGENT_SERVER"), "the control plane's agent channel, such as http://192.168.1.22:8089 (env: SERENDIP_AGENT_SERVER)")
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
		return errors.New("join: the invitation code is required (serendip-agent join <code> --server <url>)")
	}
	base, err := channelURL(*server)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if st, credential, err := agentrun.Load(*stateDir); err == nil {
		if !credentialRefused(ctx, st, credential) {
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

	c := client.NewAgent(base, "")
	joined, err := c.Join(ctx, code, *name, hw, rep)
	switch {
	case errors.Is(err, client.ErrUnauthorized):
		return fmt.Errorf("join: %s", refusedCode(ctx, c, code))
	case err != nil:
		return fmt.Errorf("join: %w", err)
	}
	if err := agentrun.Save(*stateDir, agentrun.State{NodeID: joined.NodeID, Name: joined.Name, Server: base}, joined.Credential); err != nil {
		return fmt.Errorf("join: the control plane enrolled Node %s, but its credential couldn't be kept (revoke it and join again with a new invitation): %w", joined.NodeID, err)
	}
	fmt.Printf("join: asked to join as %s (Node %s). A person approves or rejects the join in Serendip; `serendip-agent run` waits for it.\n", joined.Name, joined.NodeID)
	return nil
}

// credentialRefused reports whether the control plane refuses the stored
// credential (401). Any other answer, an unreachable server included,
// keeps the state: only a refusal shows the credential is dead.
func credentialRefused(ctx context.Context, st agentrun.State, credential string) bool {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := client.NewAgent(st.Server, credential).Operations(ctx, st.NodeID)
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

// channelURL checks the agent channel's address: http or https, a host,
// nothing else.
func channelURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("join: --server is required (the control plane's agent channel, such as http://192.168.1.22:8089)")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("join: --server %q: give http(s)://host:port and nothing more", raw)
	}
	return u.Scheme + "://" + u.Host, nil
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
	log.Printf("serendip-agent: running as %s (Node %s), control plane %s, version %s", st.Name, st.NodeID, st.Server, buildinfo.Version())
	host := agentops.NewHost()
	err = agentrun.Run(ctx, agentrun.Config{
		NodeID:     st.NodeID,
		API:        client.NewAgent(st.Server, credential),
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
