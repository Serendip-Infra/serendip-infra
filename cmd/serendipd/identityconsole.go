package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
)

const (
	// defaultIdentityConsolePort is none that Serendip or ThunderID uses.
	defaultIdentityConsolePort = 8095
	identityConsoleTimeout     = 30 * time.Second
)

// identityConsole is the identity provider's own console, for this machine.
type identityConsole interface {
	http.Handler
	URL() string
	// Allow has the provider sign people in at URL, Close no longer.
	Allow(ctx context.Context) error
	Close(ctx context.Context) error
}

type identityConsoleOpener func(ctx context.Context, a identityAccess, port int, setup thunderid.SetupRecorder) (identityConsole, error)

// runIdentity is `serendipd identity console`: the identity provider's own
// console on 127.0.0.1, until ctx ends, for what Serendip has no page for
// (spec 040 plan decision 12). The console and its API stay closed on the
// public address. It takes the cluster's kubeconfig, and the store because
// what it changes at the provider is in Activity.
func runIdentity(ctx context.Context, args []string, stderr io.Writer, open identityConsoleOpener) error {
	if len(args) == 0 || args[0] != "console" {
		return errors.New("usage: serendipd identity console [--port <port>] [--kubeconfig <path>] [--db <path>]")
	}
	fs := flag.NewFlagSet("identity console", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", defaultIdentityConsolePort, "the port on 127.0.0.1")
	kubeconfig := fs.String("kubeconfig", os.Getenv("SERENDIP_KUBECONFIG"), "the cluster's kubeconfig")
	dbPath := fs.String("db", envOr("SERENDIP_DB_PATH", "serendip.db"), "serendipd's store file")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *kubeconfig == "" {
		return errors.New("the cluster's kubeconfig is needed: --kubeconfig or SERENDIP_KUBECONFIG")
	}
	db, err := openExistingStore(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	lns, err := listenLocal(*port)
	if err != nil {
		return fmt.Errorf("%w (another one: --port)", err)
	}
	defer func() {
		for _, ln := range lns {
			ln.Close()
		}
	}()

	by := func(ctx context.Context) context.Context {
		return audit.WithInterface(audit.WithActor(ctx, breakGlassActor()), breakGlassInterface)
	}
	administrator, err := administratorName(ctx, db)
	if err != nil {
		return err
	}
	octx, cancel := context.WithTimeout(ctx, identityConsoleTimeout)
	defer cancel()
	console, err := open(octx, identityAccess{*kubeconfig, administrator, func(ctx context.Context, done bool) error {
		return sqlite.RecordIdentityCredential(by(ctx), db, thunderid.CredentialSecretName, done)
	}}, lns[0].Addr().(*net.TCPAddr).Port,
		func(ctx context.Context, what string, done bool) error {
			return sqlite.RecordIdentitySetup(by(ctx), db, what, done)
		})
	if err != nil {
		return err
	}
	if err := sqlite.RecordIdentityConsole(by(ctx), db, console.URL(), true); err != nil {
		return fmt.Errorf("not recorded, so not opened: %w", err)
	}
	// Whatever happens from here, the address is taken away again.
	err = console.Allow(octx)
	if err == nil {
		fmt.Fprintf(stderr, "The identity provider's console is at %s, on this machine only. Sign in as its administrator. Ctrl+C closes it.\n", console.URL())
		fmt.Fprintln(stderr, "What Serendip set up there is put back within the hour if you change it: docs/architecture/identity.md lists it.")
		err = serveUntil(ctx, lns, console)
	}
	cctx, stop := context.WithTimeout(context.WithoutCancel(ctx), identityConsoleTimeout)
	defer stop()
	if cerr := console.Close(cctx); cerr != nil {
		fmt.Fprintf(stderr, "%s stays registered for now; serendipd takes it away within the hour: %v\n", console.URL(), cerr)
	}
	if rerr := sqlite.RecordIdentityConsole(by(cctx), db, console.URL(), false); rerr != nil {
		fmt.Fprintf(stderr, "Activity says that the console was opened, not that it's closed: %v\n", rerr)
	}
	return err
}

// listenLocal listens on port of this machine's own addresses only, on [::1]
// too where there is one: a browser may try that first for localhost, and
// somebody else's program could be there.
func listenLocal(port int) ([]net.Listener, error) {
	v4, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	probe, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		return []net.Listener{v4}, nil // no IPv6 here
	}
	probe.Close()
	v6, err := net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(v4.Addr().(*net.TCPAddr).Port)))
	if err != nil {
		v4.Close()
		return nil, err
	}
	return []net.Listener{v4, v6}, nil
}

// serveUntil serves h on lns until ctx ends.
func serveUntil(ctx context.Context, lns []net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	served := make(chan error, len(lns))
	for _, ln := range lns {
		go func() { served <- srv.Serve(ln) }()
	}
	select {
	case err := <-served:
		srv.Close()
		return err
	case <-ctx.Done():
	}
	return srv.Close()
}

func openIdentityConsole(ctx context.Context, a identityAccess, port int, setup thunderid.SetupRecorder) (identityConsole, error) {
	d, _, err := openIdentityProvider(a)
	if err != nil {
		return nil, err
	}
	return thunderid.NewConsole(ctx, d, port, setup)
}
