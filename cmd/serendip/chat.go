package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// chatStreamLimit bounds one answer's stream: the server ends it after 15
// minutes with {end: maxDuration}, so only a dead connection reaches this.
const chatStreamLimit = 16 * time.Minute

// maxQuestion is the server's limit on a question (resource.MaxQuestionLen).
const maxQuestion = 4000

var incidentName = regexp.MustCompile(`^INC-[0-9]+$`)

// chatOptions are serendip incidents chat's arguments.
type chatOptions struct {
	incident     string
	conversation string
	title        string
	// access cluster lets the conversation's answers read the live
	// cluster (plan decision 18); it's raised as the caller.
	access string
}

func parseChatArgs(args []string) (chatOptions, error) {
	var o chatOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if !strings.HasPrefix(a, "--") {
			if o.incident != "" {
				return o, usageError{fmt.Sprintf("unexpected argument %q", a)}
			}
			o.incident = a
			continue
		}
		if name != "conversation" && name != "title" && name != "access" {
			return o, usageError{"incidents chat has no --" + name}
		}
		if !hasValue {
			if i+1 >= len(args) {
				return o, usageError{"--" + name + " needs a value"}
			}
			i++
			value = args[i]
		}
		switch name {
		case "conversation":
			o.conversation = value
		case "title":
			o.title = value
		default:
			if value != "cluster" && value != "stored" {
				return o, usageError{"--access is stored (the default) or cluster"}
			}
			o.access = value
		}
	}
	if o.incident == "" {
		return o, usageError{"usage: serendip incidents chat <incident ID or INC-n> [--conversation ID] [--title TEXT] [--access cluster]"}
	}
	if o.conversation != "" && o.title != "" {
		return o, usageError{"--title names a new conversation; leave it out with --conversation"}
	}
	return o, nil
}

// chatMessage is the part of an IncidentMessage the CLI shows.
type chatMessage struct {
	Metadata struct {
		ID string `json:"id"`
	} `json:"metadata"`
	Spec struct {
		Text      string `json:"text"`
		Citations []int  `json:"citations"`
		Actions   []struct {
			Operation string          `json:"operation"`
			Args      json.RawMessage `json:"args"`
		} `json:"actions"`
	} `json:"spec"`
	Status struct {
		State   string `json:"state"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	} `json:"status"`
}

// chatLine is one line of an answer's stream (api.streamLine).
type chatLine struct {
	Delta   string       `json:"delta"`
	Done    bool         `json:"done"`
	Message *chatMessage `json:"message"`
	End     string       `json:"end"`
}

// chat is one interactive conversation: serendip incidents chat (spec 029
// plan decision 11). Each line read is a question; its answer streams as
// it's written. The conversation is the caller's own; nobody else sees it.
type chat struct {
	c        *apiClient
	g        globals
	stdout   io.Writer
	stderr   io.Writer
	incident string
	conv     string
}

// chatOp names chat's own requests to printFailure.
var chatOp = catalog.Operation{Name: "incidents_chat"}

func runChat(ctx context.Context, c *apiClient, args []string, g globals, stdin io.Reader, stdout, stderr io.Writer) int {
	o, err := parseChatArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitUsage
	}
	if g.dryRun {
		fmt.Fprintln(stderr, "serendip: incidents chat is interactive; --dry-run doesn't apply")
		return exitUsage
	}
	ch := &chat{c: c, g: g, stdout: stdout, stderr: stderr}
	if ch.incident, err = ch.resolveIncident(ctx, o.incident); err != nil {
		return ch.fail(err)
	}
	if code := ch.open(ctx, o); code != exitOK {
		return code
	}
	lines := make(chan string)
	readErr := make(chan error, 1)
	go func() {
		s := bufio.NewScanner(stdin)
		s.Buffer(make([]byte, 0, 4096), 64<<10)
		for s.Scan() {
			select {
			case lines <- s.Text():
			case <-ctx.Done():
				return
			}
		}
		readErr <- s.Err()
	}()
	for {
		fmt.Fprint(stderr, "> ")
		var q string
		select {
		case <-ctx.Done():
			fmt.Fprintln(stderr)
			return exitOK
		case err := <-readErr:
			fmt.Fprintln(stderr)
			if err != nil {
				fmt.Fprintln(stderr, "serendip: read the question:", err)
				return exitError
			}
			return exitOK
		case q = <-lines:
		}
		q = strings.TrimSpace(q)
		switch {
		case q == "":
			continue
		case q == "/quit" || q == "/exit":
			return exitOK
		case len([]rune(q)) > maxQuestion:
			fmt.Fprintf(stderr, "serendip: a question is at most %d characters\n", maxQuestion)
			continue
		}
		if code, stop := ch.ask(ctx, q); stop {
			return code
		}
	}
}

func (ch *chat) fail(err error) int {
	fmt.Fprintln(ch.stderr, "serendip:", err)
	if errors.Is(err, errSignedOut) {
		return exitUnauthorized
	}
	return exitError
}

// send makes one request; a refusal is printed and its exit code given.
func (ch *chat) send(ctx context.Context, method, path string, body any, into any) (int, bool) {
	r := catalog.Request{Method: method, Path: path}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return ch.fail(err), false
		}
		r.Body = b
	}
	resp, err := ch.c.do(ctx, r)
	if err != nil {
		return ch.fail(err), false
	}
	if resp.Status < 200 || resp.Status > 299 {
		return printFailure(ctx, ch.c, chatOp, nil, resp, globals{}, ch.stdout, ch.stderr), false
	}
	if into != nil {
		if err := json.Unmarshal(resp.Body, into); err != nil {
			fmt.Fprintln(ch.stderr, "serendip: the server's answer isn't what was expected:", err)
			return exitError, false
		}
	}
	return exitOK, true
}

// resolveIncident takes an Incident's ID, or its name (INC-n), looked up
// among the newest 500 the caller may read.
func (ch *chat) resolveIncident(ctx context.Context, ref string) (string, error) {
	if !incidentName.MatchString(ref) {
		return ref, nil
	}
	resp, err := ch.c.do(ctx, catalog.Request{Method: http.MethodGet, Path: "/v1/incidents?limit=500"})
	if err != nil {
		return "", err
	}
	if resp.Status != http.StatusOK {
		return "", fmt.Errorf("list Incidents to find %s: HTTP %d", ref, resp.Status)
	}
	var list []struct {
		Metadata struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(resp.Body, &list); err != nil {
		return "", fmt.Errorf("list Incidents to find %s: %v", ref, err)
	}
	for _, it := range list {
		if it.Metadata.Name == ref {
			return it.Metadata.ID, nil
		}
	}
	return "", fmt.Errorf("no Incident %s among the newest 500 you may read; give its ID", ref)
}

func (ch *chat) base() string {
	return "/v1/incidents/" + url.PathEscape(ch.incident) + "/conversations"
}

// open starts a conversation, or checks the one given is the caller's.
func (ch *chat) open(ctx context.Context, o chatOptions) int {
	var conv struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
		Spec struct {
			Title string `json:"title"`
		} `json:"spec"`
	}
	if o.conversation != "" {
		if code, ok := ch.send(ctx, http.MethodGet, ch.base()+"/"+url.PathEscape(o.conversation), nil, &conv); !ok {
			return code
		}
	} else {
		body := map[string]string{}
		if o.title != "" {
			body["title"] = o.title
		}
		if code, ok := ch.send(ctx, http.MethodPost, ch.base(), body, &conv); !ok {
			return code
		}
	}
	ch.conv = conv.Metadata.ID
	if o.access == "cluster" {
		if code, ok := ch.send(ctx, http.MethodPost, ch.base()+"/"+url.PathEscape(ch.conv)+"/access", map[string]string{"level": "cluster"}, nil); !ok {
			return code
		}
		fmt.Fprintln(ch.stderr, "Answers may read the live cluster too (a Deployment's runtime, events and instances' logs).")
	}
	fmt.Fprintf(ch.stderr, "Conversation %s: %s. Only you can see it. Ask a question; /quit or end of input leaves, Ctrl-C cancels an answer.\n",
		safe(ch.conv), safe(conv.Spec.Title))
	return exitOK
}

// ask sends one question and streams its answer. stop says the chat
// should end, with code.
func (ch *chat) ask(ctx context.Context, q string) (code int, stop bool) {
	var asked struct {
		Answer chatMessage `json:"answer"`
	}
	msgs := ch.base() + "/" + url.PathEscape(ch.conv) + "/messages"
	code, ok := ch.send(ctx, http.MethodPost, msgs, map[string]string{"text": q}, &asked)
	if !ok {
		// A question the server refused (too long, an answer under way,
		// the conversation full) leaves the chat open.
		return code, code != exitError && code != exitConflict
	}
	a := asked.Answer
	if a.Status.State == "failed" {
		ch.finished(&a)
		return exitOK, false
	}
	return ch.stream(ctx, msgs+"/"+url.PathEscape(a.Metadata.ID))
}

// stream prints an answer as it comes. Ctrl-C cancels the answer and ends
// the chat.
func (ch *chat) stream(parent context.Context, msg string) (int, bool) {
	ctx, cancel := context.WithTimeout(parent, chatStreamLimit)
	defer cancel()
	resp, err := ch.c.stream(ctx, catalog.Request{Method: http.MethodGet, Path: msg + "/stream"})
	if err != nil {
		if parent.Err() != nil {
			return ch.cancelAnswer(msg), true
		}
		return ch.fail(err), true
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, err := readBounded(resp.Body)
		if err != nil {
			return ch.fail(err), true
		}
		return printFailure(ctx, ch.c, chatOp, nil, response{Status: resp.StatusCode, Header: resp.Header, Body: body}, globals{}, ch.stdout, ch.stderr), true
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), maxStreamLine)
	wrote := false
	for sc.Scan() {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		if ch.g.json {
			ch.stdout.Write(append(raw, '\n'))
		}
		var l chatLine
		if err := json.Unmarshal(raw, &l); err != nil {
			fmt.Fprintln(ch.stderr, "serendip: the server sent something that isn't part of an answer")
			return exitError, true
		}
		switch {
		case l.Delta != "":
			if !ch.g.json {
				fmt.Fprint(ch.stdout, safeText(l.Delta))
				wrote = true
			}
		case l.Done && l.Message != nil:
			if wrote {
				fmt.Fprintln(ch.stdout)
			} else if !ch.g.json && l.Message.Spec.Text != "" {
				// A late reader gets the whole answer in the done line.
				fmt.Fprintln(ch.stdout, safeText(l.Message.Spec.Text))
			}
			if !ch.g.json {
				ch.finished(l.Message)
			}
			return exitOK, false
		case l.End != "":
			if wrote {
				fmt.Fprintln(ch.stdout)
			}
			fmt.Fprintf(ch.stderr, "The stream ended (%s); read the answer later with serendip incidents conversations message %s %s %s.\n",
				safe(l.End), safe(ch.incident), safe(ch.conv), safe(msg[strings.LastIndex(msg, "/")+1:]))
			return exitOK, false
		}
	}
	if parent.Err() != nil {
		if wrote {
			fmt.Fprintln(ch.stdout)
		}
		return ch.cancelAnswer(msg), true
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(ch.stderr, "serendip: the answer's stream broke off:", err)
	} else {
		fmt.Fprintln(ch.stderr, "serendip: the answer's stream ended without its answer")
	}
	return exitError, true
}

// cancelAnswer cancels the answer under way after Ctrl-C.
func (ch *chat) cancelAnswer(msg string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := ch.c.do(ctx, catalog.Request{Method: http.MethodPost, Path: msg + "/cancel"})
	switch {
	case err != nil:
		fmt.Fprintln(ch.stderr, "serendip: couldn't cancel the answer:", err)
		return exitError
	case resp.Status == http.StatusConflict:
		fmt.Fprintln(ch.stderr, "The answer had already finished.")
	case resp.Status < 200 || resp.Status > 299:
		fmt.Fprintf(ch.stderr, "serendip: couldn't cancel the answer: HTTP %d\n", resp.Status)
		return exitError
	default:
		fmt.Fprintln(ch.stderr, "Answer cancelled.")
	}
	return exitOK
}

// finished prints what follows a finished answer: why it failed, the
// reads it cites, and its prepared actions with how to apply each.
func (ch *chat) finished(m *chatMessage) {
	if m.Status.State != "done" {
		fmt.Fprintf(ch.stderr, "No answer (%s, %s): %s\n", safe(m.Status.State), safe(m.Status.Reason), safe(m.Status.Message))
		return
	}
	if len(m.Spec.Citations) > 0 {
		s := make([]string, len(m.Spec.Citations))
		for i, n := range m.Spec.Citations {
			s[i] = fmt.Sprint(n)
		}
		fmt.Fprintf(ch.stdout, "Reads cited: %s (serendip incidents conversations message %s %s %s shows them)\n",
			strings.Join(s, ", "), safe(ch.incident), safe(ch.conv), safe(m.Metadata.ID))
	}
	for i, a := range m.Spec.Actions {
		fmt.Fprintf(ch.stdout, "Action %d: %s %s", i+1, safe(a.Operation), safe(string(a.Args)))
		fmt.Fprintf(ch.stdout, "\n  apply it yourself with: serendip incidents conversations apply %s %s %s %d\n",
			safe(ch.incident), safe(ch.conv), safe(m.Metadata.ID), i+1)
	}
}

// safeText is safe for an answer's text: line breaks stay, every other
// control character is shown as \xNN.
func safeText(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			fmt.Fprintf(&b, "\\x%02x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func chatHelp(out io.Writer) {
	fmt.Fprint(out, `Usage: serendip incidents chat <incident ID or INC-n> [--conversation ID] [--title TEXT] [--access cluster]

Ask questions about an Incident in a conversation only you can see. Each line
is a question; its answer streams as the runner (the built-in runner, or your
own watcher) writes it. The answer's cited reads and prepared actions follow
it; an action is applied only by you, with serendip incidents conversations apply.

  --conversation ID  go on with one of your conversations (default: start a new one)
  --title TEXT       the new conversation's title (default: About INC-n)
  --access cluster   let answers read the live cluster too (a Deployment's
                     runtime, events and instances' logs); by default they
                     read stored logs, metrics and Serendip's records only

/quit or the end of input leaves; Ctrl-C cancels an answer under way.
`)
}
