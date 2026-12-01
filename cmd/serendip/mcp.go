package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/mcp"
)

const tokenExchangeGrant = "urn:ietf:params:oauth:grant-type:token-exchange"

// delegation keeps a token exchanged for the assistant client: the person
// signed in to the CLI, acting through an AI assistant (spec 021 plan
// decision 1). Serendip decides its calls with the person's roles and an
// agent's guardrails. Exchanged tokens are short-lived and come without a
// refresh token, so it exchanges again shortly before each one expires;
// after the person signs out the exchange is refused, so the assistant
// stops within one token's life.
type delegation struct {
	hc     *http.Client
	dir    string
	server string

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (d *delegation) bearer(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token != "" && time.Until(d.expires) > 30*time.Second {
		return d.token, nil
	}
	c, err := loadCredentials(d.dir)
	if err != nil {
		return "", err
	}
	if err := usable(c, d.server); err != nil {
		return "", err
	}
	if c.AssistantID == "" {
		return "", errors.New("this server names no assistant client; sign in again with serendip login")
	}
	subject, err := freshToken(ctx, d.hc, d.dir, d.server)
	if err != nil {
		return "", err
	}
	t, err := tokenRequest(ctx, d.hc, c.TokenURL, url.Values{
		"grant_type": {tokenExchangeGrant}, "client_id": {c.AssistantID},
		"subject_token": {subject}, "subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
	})
	if err != nil {
		return "", fmt.Errorf("act for the person through the assistant client: %w", err)
	}
	d.token = t.AccessToken
	life := time.Duration(t.ExpiresIn) * time.Second
	if life <= 0 {
		life = time.Minute
	}
	d.expires = time.Now().Add(life)
	return d.token, nil
}

// mcpOptions are serendip mcp's flags.
type mcpOptions struct {
	noSecretValues bool
	// investigate serves the investigation tool set and the run tools
	// (spec 029 plan decision 11).
	investigate bool
	// runTokenStdin reads a run token, already claimed by the watcher,
	// from standard input's first line; the MCP protocol follows it.
	runTokenStdin bool
	// runToken is that token, once read.
	runToken string
}

func parseMCPArgs(args []string) (mcpOptions, error) {
	var o mcpOptions
	for _, a := range args {
		switch a {
		case "--no-secret-values":
			o.noSecretValues = true
		case "--investigate":
			o.investigate = true
		case "--run-token-stdin":
			o.runTokenStdin = true
		default:
			return o, usageError{fmt.Sprintf("mcp has no %s", a)}
		}
	}
	if o.runTokenStdin && !o.investigate {
		return o, usageError{"--run-token-stdin needs --investigate"}
	}
	return o, nil
}

// readRunToken reads the run token from in's first line, leaving the rest
// for the protocol. The token comes through a pipe, never an argument or a
// file (plan decision 7).
func readRunToken(in *bufio.Reader) (string, error) {
	line, err := in.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return "", errors.New("--run-token-stdin: the first line is too long to be a run token")
		}
		return "", errors.New("--run-token-stdin: standard input ended before a run token")
	}
	tok := strings.TrimSpace(string(line))
	if !strings.HasPrefix(tok, "srun_") || strings.ContainsFunc(tok, unicode.IsSpace) {
		return "", errors.New("--run-token-stdin: the first line isn't a run token")
	}
	return tok, nil
}

// runCredential is investigate mode's credential: the run token once a
// claim gives one (or from the start, with --run-token-stdin), else the
// person's delegated token, for reads only. A submit ends the run, so the
// token is dropped.
type runCredential struct {
	mu       sync.Mutex
	token    string
	fallback func(context.Context) (string, error) // nil with --run-token-stdin
}

func (rc *runCredential) bearer(ctx context.Context) (string, error) {
	rc.mu.Lock()
	tok := rc.token
	rc.mu.Unlock()
	switch {
	case tok != "":
		return tok, nil
	case rc.fallback == nil:
		return "", errors.New("the investigation's run has ended")
	}
	return rc.fallback(ctx)
}

// observe takes the run token from a claim's answer, keeping it from the
// model, and drops it after a submit. Only run routes' 2xx answers count.
func (rc *runCredential) observe(r catalog.Request, resp *mcp.Response) {
	if r.Method != http.MethodPost || resp.Status < 200 || resp.Status > 299 {
		return
	}
	path, _, _ := strings.Cut(r.Path, "?")
	seg := strings.Split(path, "/") // "", v1, incidents, id, investigations, iid, verb
	if len(seg) != 7 || seg[1] != "v1" || seg[2] != "incidents" || seg[4] != "investigations" {
		return
	}
	switch seg[6] {
	case "claim":
		var body map[string]json.RawMessage
		if json.Unmarshal(resp.Body, &body) != nil {
			return
		}
		var tok string
		if json.Unmarshal(body["runToken"], &tok) != nil || tok == "" {
			return
		}
		delete(body, "runToken")
		if b, err := json.Marshal(body); err == nil {
			resp.Body = b
		} else {
			resp.Body = nil
		}
		rc.mu.Lock()
		rc.token = tok
		rc.mu.Unlock()
	case "submit":
		rc.mu.Lock()
		rc.token = ""
		rc.mu.Unlock()
	}
}

// newMCPServer builds the stdio MCP server for an AI assistant on the
// person's machine. It refuses environment credentials: an API key or a
// token there would give the assistant a full credential of its own, and
// an AI is never anyone's full authority (spec 021 scope item 13). Hosted
// agents with their own tokens use serendipd's /mcp instead.
func newMCPServer(ctx context.Context, server string, e env, hc *http.Client, dir string, o mcpOptions) (*mcp.Server, error) {
	if e.getenv("SERENDIP_API_KEY") != "" || e.getenv("SERENDIP_TOKEN") != "" {
		return nil, errors.New("serendip mcp acts for the person signed in to the CLI; unset SERENDIP_API_KEY and SERENDIP_TOKEN (hosted agents use serendipd's /mcp)")
	}
	var bearer func(context.Context) (string, error)
	if !o.runTokenStdin {
		d := &delegation{hc: hc, dir: dir, server: server}
		// Fail at start, not at the first tool call, when the exchange can't work.
		if _, err := d.bearer(ctx); err != nil {
			return nil, err
		}
		bearer = d.bearer
	}
	var run *runCredential
	if o.investigate {
		run = &runCredential{token: o.runToken, fallback: bearer}
		bearer = run.bearer
	}
	api := &apiClient{server: server, hc: hc, clientName: "mcp", bearer: bearer}
	call := func(ctx context.Context, _ string, r catalog.Request) (mcp.Response, error) {
		resp, err := api.do(ctx, r)
		if err != nil {
			return mcp.Response{}, err
		}
		out := mcp.Response{Status: resp.Status, Header: resp.Header, Body: resp.Body}
		if run != nil {
			run.observe(r, &out)
		}
		return out, nil
	}
	// Standard output carries the protocol; logs go to standard error.
	logger := slog.New(slog.NewTextHandler(e.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return mcp.NewServer(call, mcp.Options{Version: "029", NoSecretValues: o.noSecretValues, Investigate: o.investigate, Logger: logger}), nil
}

// nopCloser lets standard output serve as the transport's writer without
// the transport closing it.
type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
