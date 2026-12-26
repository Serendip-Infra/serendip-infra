package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/resource"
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
	// relay only carries the MCP protocol between standard input and
	// output and the watcher that started this run, which serves it with
	// the run's token (serendip investigate --watch). The token never
	// leaves the watcher.
	relay bool
	// autoStart offers the start of an investigation (runner: plugin) in
	// investigate mode, for the plugin's autoStart option; refused once a
	// run is claimed.
	autoStart bool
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
		case "--relay":
			o.relay = true
		case "--auto-start":
			o.autoStart = true
		default:
			v, ok := strings.CutPrefix(a, "--auto-start=")
			if !ok {
				return o, usageError{fmt.Sprintf("mcp has no %s", a)}
			}
			on, err := autoStartValue(v)
			if err != nil {
				return o, err
			}
			o.autoStart = on
		}
	}
	if o.runTokenStdin && !o.investigate {
		return o, usageError{"--run-token-stdin needs --investigate"}
	}
	if o.autoStart && (!o.investigate || o.runTokenStdin) {
		return o, usageError{"--auto-start needs --investigate, without --run-token-stdin (the watcher's run is already claimed)"}
	}
	if o.relay && (o.investigate || o.runTokenStdin || o.noSecretValues) {
		return o, usageError{"--relay takes no other flag: the watcher serves the run"}
	}
	return o, nil
}

// autoStartValue reads --auto-start=VALUE, which the plugin fills from its
// autoStart option (${user_config.autoStart}). A placeholder the host left
// unexpanded, or an empty value, is off: the option's default.
func autoStartValue(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return true, nil
	case "false", "0", "no", "off", "":
		return false, nil
	}
	if strings.HasPrefix(v, "${") {
		return false, nil
	}
	return false, usageError{fmt.Sprintf("--auto-start takes true or false, not %q", v)}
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
	// claimPath and claimBody are a claim the watcher already made: a
	// claim of that path is answered with its body (the token taken out),
	// so the model gets the Incident and context as a plugin run would.
	claimPath string
	claimBody []byte
	// reads are the read numbers the server gave this run's answers, and
	// submitted says a submit was accepted.
	reads     map[int]bool
	submitted bool
	// chat marks a chat answer's run: its server also offers
	// catalog.AnswerActionTool, whose calls are kept in actions for the
	// answer's submit.
	chat    bool
	actions []json.RawMessage
}

// prepare keeps one answer_prepare_action call's body (the action). The
// server checks it at submit; here only the count is bounded.
func (rc *runCredential) prepare(body []byte) mcp.Response {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.actions) >= resource.MaxMessageActions {
		h.Set("Content-Type", "application/problem+json")
		return mcp.Response{Status: http.StatusConflict, Header: h,
			Body: []byte(fmt.Sprintf(`{"title":"Conflict","status":409,"detail":"an answer carries at most %d actions"}`, resource.MaxMessageActions))}
	}
	rc.actions = append(rc.actions, append(json.RawMessage(nil), body...))
	n := len(rc.actions)
	return mcp.Response{Status: http.StatusOK, Header: h,
		Body: []byte(fmt.Sprintf(`{"action":%d,"note":"Attached to your answer as action %d; the server checks it when the answer is done, and a person applies it under their own roles. Mention it in your answer."}`, n, n))}
}

// prepared returns the actions kept for the answer.
func (rc *runCredential) prepared() []json.RawMessage {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return append([]json.RawMessage(nil), rc.actions...)
}

// preclaimed answers a claim the watcher already made.
func (rc *runCredential) preclaimed(r catalog.Request) (mcp.Response, bool) {
	path, _, _ := strings.Cut(r.Path, "?")
	if rc.claimPath == "" || r.Method != http.MethodPost || path != rc.claimPath {
		return mcp.Response{}, false
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return mcp.Response{Status: http.StatusOK, Header: h, Body: rc.claimBody}, true
}

// read says whether the server numbered n among this run's reads.
func (rc *runCredential) read(n int) bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.reads[n]
}

// claimed says whether a run is live: a claim gave a token and no submit
// has ended it.
func (rc *runCredential) claimed() bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.token != ""
}

// isStart says whether r starts an investigation (catalog.AutoStartTool:
// POST /v1/incidents/{id}/investigations).
func isStart(r catalog.Request) bool {
	path, _, _ := strings.Cut(r.Path, "?")
	rest, ok := strings.CutPrefix(path, "/v1/incidents/")
	id, tail, _ := strings.Cut(rest, "/")
	return ok && r.Method == http.MethodPost && id != "" && tail == "investigations"
}

// findsRun says whether r is a read that finds a run to claim: the
// Incidents, an Incident's investigations, or one investigation. These go
// as the person before a claim; every other read waits for the run.
func findsRun(r catalog.Request) bool {
	path, _, _ := strings.Cut(r.Path, "?")
	seg := strings.Split(strings.TrimSuffix(path, "/"), "/") // "", v1, incidents, id, investigations, iid
	if len(seg) < 3 || seg[1] != "v1" || seg[2] != "incidents" {
		return false
	}
	switch len(seg) {
	case 3:
		return true
	case 5, 6:
		return seg[3] != "" && seg[4] == "investigations" && (len(seg) == 5 || seg[5] != "")
	}
	return false
}

// done says whether a submit was accepted.
func (rc *runCredential) done() bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.submitted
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
	if resp.Status < 200 || resp.Status > 299 {
		return
	}
	if n, err := strconv.Atoi(resp.Header.Get(mcp.ReadHeader)); err == nil && n > 0 {
		rc.mu.Lock()
		if rc.reads == nil {
			rc.reads = map[int]bool{}
		}
		rc.reads[n] = true
		rc.mu.Unlock()
	}
	if r.Method != http.MethodPost {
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
		rc.submitted = true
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
	return serveMCP(api, run, o, e.stderr), nil
}

// newRunServer is the investigate-mode server the watcher serves itself
// for one run, with the run's token and nothing else.
func newRunServer(server string, hc *http.Client, run *runCredential, logs io.Writer) *mcp.Server {
	api := &apiClient{server: server, hc: hc, clientName: "mcp", bearer: run.bearer}
	return serveMCP(api, run, mcpOptions{investigate: true}, logs)
}

// serveMCP builds the server over api; run, in investigate mode, watches
// each answer for the run's token, reads and submit.
func serveMCP(api *apiClient, run *runCredential, o mcpOptions, logs io.Writer) *mcp.Server {
	call := func(ctx context.Context, _ string, r catalog.Request) (mcp.Response, error) {
		if run != nil {
			if out, ok := run.preclaimed(r); ok {
				return out, nil
			}
			if run.chat && r.Method == http.MethodPost && r.Path == catalog.AnswerActionPath {
				return run.prepare(r.Body), nil
			}
			if r.Method == http.MethodGet && run.fallback != nil && !run.claimed() && !findsRun(r) {
				// Reads before a claim, or after its run ended, would go
				// out as the person: unmasked, past the access level, and
				// in no read log (found live in spec 029 T017). Only what
				// finds and claims a run goes that way.
				h := http.Header{}
				h.Set("Content-Type", "application/problem+json")
				detail := "claim the investigation first (investigation_claim): reads go through its run, masked and numbered"
				if run.done() {
					detail = "this session's investigation run has ended; start and claim a new one to read more"
				}
				body, _ := json.Marshal(map[string]any{"title": "Conflict", "status": http.StatusConflict, "detail": detail})
				return mcp.Response{Status: http.StatusConflict, Header: h, Body: body}, nil
			}
			if isStart(r) && run.claimed() {
				h := http.Header{}
				h.Set("Content-Type", "application/problem+json")
				return mcp.Response{Status: http.StatusConflict, Header: h,
					Body: []byte(`{"title":"Conflict","status":409,"detail":"this session already runs a claimed investigation; submit it before starting another"}`)}, nil
			}
		}
		if run == nil && r.Method == http.MethodPut && r.Path == catalog.CertificateImportPath {
			req, refused := importFromFiles(r.Body)
			if refused != nil {
				return *refused, nil
			}
			r = req
		}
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
	logger := slog.New(closedQuiet{slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn})})
	var extra []catalog.Operation
	switch {
	case run != nil && run.chat:
		extra = []catalog.Operation{catalog.AnswerActionTool()}
	case run == nil:
		// The import from files on this machine (spec 034 T015).
		extra = []catalog.Operation{catalog.CertificateImportTool()}
	}
	return mcp.NewServer(call, mcp.Options{Version: cliVersion, NoSecretValues: o.noSecretValues, Investigate: o.investigate, AutoStart: o.autoStart, Extra: extra, Logger: logger})
}

// closedQuiet drops the SDK's report of a session that ended because its
// connection was closed: the watcher closes each run's connection when
// the run ends, so it isn't an error (seen in spec 029 T017's live check).
type closedQuiet struct{ slog.Handler }

func (h closedQuiet) Handle(ctx context.Context, r slog.Record) error {
	closed := false
	r.Attrs(func(a slog.Attr) bool {
		if err, ok := a.Value.Any().(error); ok && errors.Is(err, net.ErrClosed) {
			closed = true
			return false
		}
		return true
	})
	if closed {
		return nil
	}
	return h.Handler.Handle(ctx, r)
}

func (h closedQuiet) WithAttrs(as []slog.Attr) slog.Handler {
	return closedQuiet{h.Handler.WithAttrs(as)}
}
func (h closedQuiet) WithGroup(name string) slog.Handler {
	return closedQuiet{h.Handler.WithGroup(name)}
}

// nopCloser lets standard output serve as the transport's writer without
// the transport closing it.
type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }
