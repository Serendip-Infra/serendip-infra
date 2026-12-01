package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// claudeFlags are the Claude Code flags the watcher passes; start-up checks
// claude --help lists each, so a CLI that renamed one fails plainly
// rather than mid-incident (plan, risks: the CLI's flags change often).
// --max-turns is passed too, but claude --help doesn't list it (2.1.333
// takes it without listing it), so it isn't checked.
var claudeFlags = []string{
	"--print", "--output-format", "--verbose", "--include-partial-messages",
	"--mcp-config", "--strict-mcp-config", "--disallowedTools", "--allowedTools",
	"--permission-mode", "--permission-prompts",
	"--session-id", "--resume", "--no-session-persistence", "--append-system-prompt", "--plugin-dir",
}

// minClaudeMajor is the oldest Claude Code major version whose stream-json
// events the watcher reads (2.x; checked with 2.1.333 on 2026-12-01).
const minClaudeMajor = 2

// watcherDisallowed are the built-in tools a run never gets: nothing that
// runs code or commands, writes, reads the machine's files (the CLI's own
// sign-in among them), or reaches the web. Everything it reads comes
// through Serendip's tools.
const watcherDisallowed = "Bash,PowerShell,Edit,Write,NotebookEdit,Read,Glob,Grep,WebFetch,WebSearch"

// watcherAllowed are pre-approved, so with no one to answer a prompt the
// run can still read through Serendip and use the plugin's subagent.
const watcherAllowed = "mcp__serendip,Agent,Task,Skill"

// errNoClaude is start-up's plain message when claude isn't on PATH.
var errNoClaude = errors.New("serendip investigate --watch runs Claude Code, and claude isn't on PATH; install Claude Code (https://claude.com/claude-code), sign in once with claude, then start the watcher again")

// claudeCLI is the checked claude command.
type claudeCLI struct {
	path    string
	version string
}

var claudeVersion = regexp.MustCompile(`^\s*(\d+)\.(\d+)\.(\d+)`)

// helpFlag finds the long flags claude --help lists.
var helpFlag = regexp.MustCompile(`--[A-Za-z][A-Za-z-]*`)

// findClaude looks claude up on PATH and checks its version and flags.
func findClaude(ctx context.Context) (claudeCLI, error) {
	path, err := exec.LookPath("claude")
	if err != nil {
		return claudeCLI{}, errNoClaude
	}
	out, err := claudeOutput(ctx, path, "--version")
	if err != nil {
		return claudeCLI{}, fmt.Errorf("claude --version: %w", err)
	}
	m := claudeVersion.FindStringSubmatch(out)
	if m == nil {
		return claudeCLI{}, fmt.Errorf("claude --version said %q, not a version this watcher knows; it needs Claude Code %d.x or later", firstLine(out), minClaudeMajor)
	}
	if major, _ := strconv.Atoi(m[1]); major < minClaudeMajor {
		return claudeCLI{}, fmt.Errorf("claude is version %s.%s.%s; the watcher needs Claude Code %d.x or later (update it with claude update)", m[1], m[2], m[3], minClaudeMajor)
	}
	version := m[1] + "." + m[2] + "." + m[3]
	help, err := claudeOutput(ctx, path, "--help")
	if err != nil {
		return claudeCLI{}, fmt.Errorf("claude --help: %w", err)
	}
	listed := map[string]bool{}
	for _, f := range helpFlag.FindAllString(help, -1) {
		listed[f] = true
	}
	var missing []string
	for _, f := range claudeFlags {
		if !listed[f] {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return claudeCLI{}, fmt.Errorf("claude %s has no %s, which the watcher passes; update Claude Code (claude update), or tell Serendip's maintainers if it's current", version, strings.Join(missing, ", "))
	}
	return claudeCLI{path: path, version: version}, nil
}

func claudeOutput(ctx context.Context, path string, arg string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, arg)
	cmd.Env = childEnv(nil)
	out, err := cmd.Output()
	return string(out), err
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// droppedEnv are never passed to claude. ANTHROPIC_API_KEY, when set,
// always wins over a subscription sign-in and bills the API, so a run
// would bill by surprise (plan decision 7). Serendip's own credentials
// and a parent's relay variable aren't the run's to have.
var droppedEnv = []string{"ANTHROPIC_API_KEY", "SERENDIP_API_KEY", "SERENDIP_TOKEN", relayEnv}

// childEnv is the watcher's environment without droppedEnv, plus extra.
func childEnv(extra []string) []string {
	var out []string
	for _, kv := range environ() {
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, d := range droppedEnv {
			if strings.EqualFold(name, d) {
				drop = true
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

// streamEvent is the part of a Claude Code stream-json line the watcher
// reads.
type streamEvent struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	ParentToolUseID string `json:"parent_tool_use_id"`
	SessionID       string `json:"session_id"`
	Event           struct {
		Type  string `json:"type"`
		Delta struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"delta"`
	} `json:"event"`
	IsError       bool   `json:"is_error"`
	Result        string `json:"result"`
	RateLimitInfo struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`
}

// claudeRun is how one claude process ended.
type claudeRun struct {
	exitCode   int
	sawInit    bool
	result     *streamEvent
	limited    *streamEvent // a rejected rate_limit_event
	stderrTail string
	waitErr    error
}

// planLimitText is Claude Code's message when a subscription's limit is
// reached: "You've hit your session limit · resets 3pm (…)".
var planLimitText = regexp.MustCompile(`(?i)\bhit your\b.*\blimit\b`)

// planLimit says whether the run ended on the plan's limit, and the text
// to release with (which names the reset time).
func (c claudeRun) planLimit() (string, bool) {
	if c.result != nil && c.result.IsError && planLimitText.MatchString(c.result.Result) {
		return c.result.Result, true
	}
	if c.limited != nil && (c.result == nil || c.result.IsError) {
		msg := "Claude Code's plan limit was reached"
		if c.limited.RateLimitInfo.ResetsAt > 0 {
			msg += "; it resets at " + time.Unix(c.limited.RateLimitInfo.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		return msg, true
	}
	return "", false
}

// failure describes a run that didn't finish well, for a release message.
func (c claudeRun) failure(version string) string {
	switch {
	case !c.sawInit && c.exitCode == 0:
		return fmt.Sprintf("claude %s's output had no init event; this watcher reads Claude Code's stream-json output (2.x)", version)
	case c.result == nil && c.exitCode == 0:
		return fmt.Sprintf("claude %s's output had no result event; this watcher reads Claude Code's stream-json output (2.x)", version)
	case c.result != nil && c.result.IsError:
		return "Claude Code ended with an error: " + strings.TrimSpace(c.result.Result)
	case c.exitCode != 0:
		msg := fmt.Sprintf("claude exited with status %d", c.exitCode)
		if c.stderrTail != "" {
			msg += ": " + c.stderrTail
		}
		return msg
	case c.waitErr != nil:
		return "claude: " + c.waitErr.Error()
	}
	return ""
}

// tail keeps the last n bytes written to it.
type tail struct {
	mu  sync.Mutex
	n   int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.n {
		t.buf = t.buf[len(t.buf)-t.n:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.buf), ""))
}

// maxClaudeLine bounds one stream-json line; a longer one is skipped.
const maxClaudeLine = 8 << 20

// runClaude runs claude -p with args in dir, calling onEvent for each
// stream event as it comes. The prompt goes in on standard input: an
// argument would meet command-line limits (32 KiB on Windows) and the
// quoting of an npm .cmd shim. Nothing secret is in either.
func runClaude(ctx context.Context, cl claudeCLI, dir, prompt string, args, extraEnv []string, onEvent func(streamEvent)) claudeRun {
	cmd := exec.CommandContext(ctx, cl.path, append([]string{"-p"}, args...)...)
	cmd.Dir = dir
	cmd.Env = childEnv(extraEnv)
	cmd.Stdin = strings.NewReader(prompt)
	errTail := &tail{n: 600}
	cmd.Stderr = errTail
	cmd.WaitDelay = 5 * time.Second
	var out claudeRun
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		out.waitErr, out.exitCode = err, -1
		return out
	}
	if err := cmd.Start(); err != nil {
		out.waitErr, out.exitCode = err, -1
		return out
	}
	rd := bufio.NewReaderSize(stdout, 64<<10)
	for {
		line, err := readStreamLine(rd, maxClaudeLine)
		if err != nil {
			break
		}
		var ev streamEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "system":
			if ev.Subtype == "init" {
				out.sawInit = true
			}
		case "result":
			r := ev
			out.result = &r
		case "rate_limit_event":
			if ev.RateLimitInfo.Status == "rejected" {
				r := ev
				out.limited = &r
			}
		}
		if onEvent != nil {
			onEvent(ev)
		}
	}
	io.Copy(io.Discard, stdout) //nolint:errcheck // drain what's left
	err = cmd.Wait()
	out.stderrTail = errTail.String()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		out.exitCode = exit.ExitCode()
	case errors.Is(err, exec.ErrWaitDelay):
		// claude exited 0, but something it started kept its output open.
	case err != nil:
		out.exitCode, out.waitErr = -1, err
	}
	return out
}

// readStreamLine reads one line, skipping (not failing on) a line longer than
// limit.
func readStreamLine(rd *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	long := false
	for {
		part, isPrefix, err := rd.ReadLine()
		if err != nil {
			return nil, err
		}
		if !long {
			line = append(line, part...)
			if len(line) > limit {
				line, long = nil, true
			}
		}
		if isPrefix {
			continue
		}
		if long {
			long = false
			continue
		}
		return line, nil
	}
}
