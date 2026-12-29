// Command serendip is Serendip's CLI (spec 021): a client of Serendip's
// API, with the same identity, permissions, approvals and audit as the
// console. Its commands come from api/catalog, so every API action is a
// command. It holds no authority of its own.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/buildinfo"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}

// env is the CLI's environment and the parts tests replace.
type env struct {
	getenv func(string) string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	login  loginOptions
	// screen is the person's terminal, nil when there's none.
	screen screen
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runWith(ctx, args, env{getenv: getenv, stdin: stdin, stdout: stdout, stderr: stderr, screen: openScreen(stdin, stdout), login: loginOptions{
		listen: loopbackAddr, openBrowser: openBrowser, in: stdin, out: stderr, timeout: 5 * time.Minute,
	}})
}

// splitGlobals takes the flags every command accepts out of args.
func splitGlobals(args []string) (globals, []string, error) {
	var g globals
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		takeValue := func() (string, error) {
			if hasValue {
				return value, nil
			}
			if i+1 >= len(args) {
				return "", usageError{name + " needs a value"}
			}
			i++
			return args[i], nil
		}
		var err error
		switch name {
		case "--server":
			g.server, err = takeValue()
		case "--reason":
			g.reason, err = takeValue()
		case "--json":
			g.json = true
		case "--dry-run":
			g.dryRun = true
		case "--show-value":
			g.showValue = true
		case "--insecure":
			g.insecure = true
		case "--code-file":
			g.codeFile, err = takeValue()
		case "--help", "-h":
			g.help = true
		default:
			rest = append(rest, a)
		}
		if err != nil {
			return g, nil, err
		}
	}
	return g, rest, nil
}

func runWith(ctx context.Context, args []string, e env) int {
	g, rest, err := splitGlobals(args)
	if err != nil {
		fmt.Fprintln(e.stderr, "serendip:", err)
		return exitUsage
	}
	if len(rest) == 0 || rest[0] == "help" {
		usage(e.stdout)
		if len(rest) == 0 && !g.help {
			return exitUsage
		}
		return exitOK
	}
	if rest[0] == "version" {
		if len(rest) > 1 {
			fmt.Fprintln(e.stderr, "serendip: version takes no arguments")
			return exitUsage
		}
		// The build stamp, and the CLI's own version, which the MCP server
		// and the Claude Code plugin carry.
		fmt.Fprintf(e.stdout, "serendip %s (CLI %s)\n", buildinfo.Version(), cliVersion)
		return exitOK
	}
	dir, err := configDir(e.getenv)
	if err != nil {
		fmt.Fprintln(e.stderr, "serendip:", err)
		return exitError
	}
	stored, err := loadCredentials(dir)
	if err != nil {
		fmt.Fprintln(e.stderr, "serendip:", err)
		return exitError
	}
	server := serverAddress(g, e.getenv, stored)
	if _, err := checkURL(server, g.insecure); err != nil {
		fmt.Fprintln(e.stderr, "serendip: server:", err)
		return exitUsage
	}
	// Login reads the kept root itself: it may forget it (--reset-trust).
	var trust *serverTrust
	if rest[0] != "login" {
		if trust, err = loadTrust(dir, server); err != nil {
			fmt.Fprintln(e.stderr, "serendip:", err)
			return exitError
		}
	}
	hc := newHTTPClient(trust)

	if g.codeFile != "" && (slices.Contains([]string{"login", "logout", "mcp", "investigate"}, rest[0]) ||
		len(rest) >= 2 && rest[0] == "incidents" && rest[1] == "chat") {
		fmt.Fprintf(e.stderr, "serendip: %s takes no setup code: --code-file is for the setup commands that need it\n", rest[0])
		return exitUsage
	}
	switch rest[0] {
	case "login":
		o := e.login
		o.insecure = g.insecure
		o.dir = dir
		args := rest[1:]
		for i := 0; i < len(args); i++ {
			switch a := args[i]; {
			case a == "--no-browser":
				o.noBrowser = true
			case a == "--yes":
				o.yes = true
			case a == "--reset-trust":
				o.trust.reset = true
			case a == "--ca-sha256" && i+1 < len(args):
				i++
				o.trust.caSHA256 = args[i]
			case strings.HasPrefix(a, "--ca-sha256="):
				o.trust.caSHA256 = strings.TrimPrefix(a, "--ca-sha256=")
			default:
				fmt.Fprintf(e.stderr, "serendip: login has no %s\n", a)
				return exitUsage
			}
		}
		if o.trust.caSHA256 != "" && !validFingerprint(o.trust.caSHA256) {
			fmt.Fprintln(e.stderr, "serendip: --ca-sha256 takes a SHA-256: 64 hex digits, colons allowed")
			return exitUsage
		}
		c, err := login(ctx, server, o)
		if err != nil {
			fmt.Fprintln(e.stderr, "serendip: sign-in failed:", err)
			return exitError
		}
		unlock, err := lockCredentials(ctx, dir)
		if err != nil {
			fmt.Fprintln(e.stderr, "serendip: save the sign-in:", err)
			return exitError
		}
		err = saveCredentials(dir, c)
		unlock()
		if err != nil {
			fmt.Fprintln(e.stderr, "serendip: save the sign-in:", err)
			return exitError
		}
		fmt.Fprintf(e.stdout, "Signed in to %s.\n", server)
		return exitOK
	case "mcp":
		o, err := parseMCPArgs(rest[1:])
		if err != nil {
			fmt.Fprintln(e.stderr, "serendip:", err)
			return exitUsage
		}
		if o.relay {
			if err := runRelay(ctx, e.getenv, e.stdin, e.stdout); err != nil {
				fmt.Fprintln(e.stderr, "serendip mcp:", err)
				return exitError
			}
			return exitOK
		}
		in := bufio.NewReader(e.stdin)
		if o.runTokenStdin {
			if o.runToken, err = readRunToken(in); err != nil {
				fmt.Fprintln(e.stderr, "serendip mcp:", err)
				return exitUsage
			}
		}
		s, err := newMCPServer(ctx, server, e, hc, dir, o)
		// (newMCPServer refuses environment credentials.)
		if err != nil {
			fmt.Fprintln(e.stderr, "serendip mcp:", err)
			if errors.Is(err, errSignedOut) {
				return exitUnauthorized
			}
			return exitError
		}
		if err := s.ServeIO(ctx, io.NopCloser(in), nopCloser{e.stdout}); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
			fmt.Fprintln(e.stderr, "serendip mcp:", err)
			return exitError
		}
		return exitOK
	case "logout":
		if err := logout(ctx, hc, dir, e.stdout); err != nil {
			fmt.Fprintln(e.stderr, "serendip:", err)
			return exitError
		}
		return exitOK
	}

	if rest[0] == "investigate" {
		if g.help {
			watchHelp(e.stdout)
			return exitOK
		}
		return runWatch(ctx, e, server, hc, dir, rest[1:])
	}
	if len(rest) >= 2 && rest[0] == "https" && rest[1] == "ca" {
		if g.help {
			httpsCAHelp(e.stdout)
			return exitOK
		}
		return runHTTPSCA(ctx, hc, server, rest[2:], g, e.stdout, e.stderr)
	}
	if len(rest) >= 2 && rest[0] == "incidents" && rest[1] == "chat" {
		if g.help {
			chatHelp(e.stdout)
			return exitOK
		}
		c := &apiClient{server: server, hc: hc, clientName: "cli", bearer: bearerFrom(e.getenv, hc, dir, server)}
		return runChat(ctx, c, rest[2:], g, e.stdin, e.stdout, e.stderr)
	}
	op, opArgs, ok := findOperation(rest)
	if !ok {
		fmt.Fprintf(e.stderr, "serendip: unknown command %q; see serendip help\n", strings.Join(rest, " "))
		return exitUsage
	}
	if g.help {
		commandHelp(op, e.stdout)
		return exitOK
	}
	lo := e.login
	if op.PasswordAgain {
		opArgs = slices.DeleteFunc(slices.Clone(opArgs), func(a string) bool {
			lo.noBrowser = lo.noBrowser || a == "--no-browser"
			return a == "--no-browser"
		})
	}
	parsed, err := parseArgs(op, opArgs, e.stdin)
	if err != nil {
		fmt.Fprintln(e.stderr, "serendip:", err)
		var ue usageError
		if errors.As(err, &ue) {
			return exitUsage
		}
		return exitError
	}
	// --reason is global (it files a delete's approval request), but it's
	// also approvals request's own parameter.
	if g.reason != "" && slices.ContainsFunc(op.Params, func(p catalog.Param) bool { return p.Name == "reason" }) {
		if _, set := parsed["reason"]; !set {
			parsed["reason"] = g.reason
		}
	}
	scheme, cred, err := credentialFor(op, g, e, hc, dir, server)
	if err != nil {
		fmt.Fprintln(e.stderr, "serendip:", err)
		return exitUsage
	}
	c := &apiClient{server: server, hc: hc, clientName: "cli", bearer: cred, scheme: scheme}
	if op.PasswordAgain {
		lo.insecure, lo.dir = g.insecure, dir
		c.prove = func(ctx context.Context) (string, error) { return askPassword(ctx, hc, server, lo) }
	}
	if op.Name == catalog.TerminalOperation && !g.dryRun {
		return runTerminal(ctx, c, op, parsed, e.screen, g, e.stdout, e.stderr)
	}
	return runOperation(ctx, c, op, parsed, g, e.stdout, e.stderr)
}

// serverAddress is --server, SERENDIP_SERVER, the server signed in to, or
// a local serendipd.
func serverAddress(g globals, getenv func(string) string, stored *credentials) string {
	switch {
	case g.server != "":
		return g.server
	case getenv("SERENDIP_SERVER") != "":
		return getenv("SERENDIP_SERVER")
	case stored != nil && stored.Server != "":
		return stored.Server
	default:
		return "http://localhost:8080"
	}
}

// bearerFrom picks the credential: an API key or token from the
// environment, for scripts, or the stored sign-in. Never a command-line
// argument, which the process list shows (scope item 8).
func bearerFrom(getenv func(string) string, hc *http.Client, dir, server string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		if k := getenv("SERENDIP_API_KEY"); k != "" {
			return k, nil
		}
		if t := getenv("SERENDIP_TOKEN"); t != "" {
			return t, nil
		}
		return freshToken(ctx, hc, dir, server)
	}
}
