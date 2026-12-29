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
	"os/signal"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

const (
	// maxOutputLine is the longest line of a terminal's output: the server
	// holds back 1 MiB at most, and base64 makes it a third longer.
	maxOutputLine = 2 << 20
	// typedAtOnce is the most one request types.
	typedAtOnce = 32 << 10
	// resizeEvery is how often the screen's size is looked at. No system
	// tells of a change the same way.
	resizeEvery = 500 * time.Millisecond
	// renewEvery is how often the size is sent though it's the same: the
	// server learns the renewed sign-in from it, and the CLI that it's signed
	// out or cut off. A sign-in is renewed a minute before it ends.
	renewEvery = 20 * time.Second
	// lostAfter is how long a part is sent again without an answer before the
	// connection counts as lost: about as long as the server puts up with one
	// it can't check. It types a piece once however often it comes.
	lostAfter = 45 * time.Second
)

// runTerminal opens a terminal in a running app and joins it to the person's
// screen until either end closes it (spec 035 plan decision 14).
func runTerminal(ctx context.Context, c *apiClient, op catalog.Operation, args map[string]any, sc screen, g globals, stdout, stderr io.Writer) int {
	if sc == nil {
		fmt.Fprintln(stderr, "serendip: a terminal needs a screen and a keyboard: run it in a terminal window, without a pipe or a redirect")
		return exitUsage
	}
	cols, rows, err := sc.size()
	if err != nil {
		fmt.Fprintln(stderr, "serendip: the size of your screen:", err)
		return exitError
	}
	if cols < 1 || rows < 1 { // a serial line, say, doesn't know its size
		cols, rows = 80, 24
	}
	_, hasCols := args["cols"]
	_, hasRows := args["rows"]
	if !hasCols {
		args["cols"] = cols
	}
	if !hasRows {
		args["rows"] = rows
	}
	req, err := op.Request(args)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitUsage
	}
	// Closing the window or stopping the CLI must still give the screen back.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	resp, err := c.doProved(ctx, req, func() (response, bool) {
		// Whether one can be opened there at all, before asking for a password.
		may, err := c.do(ctx, catalog.Request{Method: http.MethodGet, Path: req.Path})
		return may, err == nil && may.Status != http.StatusOK
	})
	if err != nil {
		return terminalError(stderr, err)
	}
	var opened struct {
		ID        string `json:"id"`
		Instance  string `json:"instance"`
		Container string `json:"container"`
	}
	if resp.Status != http.StatusCreated {
		return printFailure(ctx, c, op, args, resp, g, stdout, stderr)
	}
	if json.Unmarshal(resp.Body, &opened) != nil || opened.ID == "" {
		fmt.Fprintln(stderr, "serendip: the server sent something that isn't a terminal")
		return exitError
	}
	// The place is the platform's, not the container's, but shown as text all
	// the same.
	fmt.Fprintf(stderr, "Connected to %s, container %s. That you opened it is recorded; what you type and see isn't.\n"+
		"Changes to its files are lost when it restarts. Type exit to leave.\n", safe(opened.Instance), safe(opened.Container))
	t := &remoteTerminal{c: c, path: req.Path + "/" + opened.ID, screen: sc, cols: args["cols"].(int), rows: args["rows"].(int), fixedCols: hasCols, fixedRows: hasRows}
	end, err := t.run(ctx)
	if err != nil {
		return terminalError(stderr, err)
	}
	fmt.Fprintf(stderr, "\n%s\n", safe(end.Message))
	switch end.End {
	case "exited", "closed":
		return exitOK
	case "signedOut":
		return exitUnauthorized
	case "notPermitted", "notAPerson", "notAllowedHere":
		return exitDenied
	}
	return exitError
}

func terminalError(stderr io.Writer, err error) int {
	if errors.Is(err, errSignedOut) {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitUnauthorized
	}
	fmt.Fprintln(stderr, "serendip: the terminal:", err)
	return exitError
}

// remoteTerminal is an open session, from the CLI's side.
type remoteTerminal struct {
	c          *apiClient
	path       string // the session's
	screen     screen
	cols, rows int
	// The person chose this one, so the screen's is ignored.
	fixedCols, fixedRows bool
}

// terminalLine is a line of the output stream.
type terminalLine struct {
	Output  []byte `json:"output"`
	End     string `json:"end"`
	Message string `json:"message"`
}

// errCut is a stream that stopped without its end.
var errCut = errors.New("the connection to Serendip was lost. The server ends the terminal")

// run joins the screen to the session until it ends. Leaving the stream ends
// the session, so nothing else has to on the way out.
func (t *remoteTerminal) run(ctx context.Context) (terminalLine, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := t.c.stream(ctx, catalog.Request{Method: http.MethodGet, Path: t.path + "/output"})
	if err != nil {
		return terminalLine{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return terminalLine{}, fmt.Errorf("its output: %s", resp.Status)
	}
	restore, err := t.screen.raw()
	if err != nil {
		return terminalLine{}, fmt.Errorf("prepare your screen: %w", err)
	}
	defer restore()
	// The reader of the keyboard can't be stopped; the CLI's end takes it.
	typed := make(chan []byte)
	go func() {
		for {
			p := make([]byte, 4<<10)
			n, err := t.screen.Read(p)
			if n > 0 {
				select {
				case typed <- p[:n]:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				cancel(fmt.Errorf("your keyboard: %w", err))
				return
			}
		}
	}()
	go func() { cancel(t.sendTyped(ctx, typed)) }()
	go func() { cancel(t.sendSize(ctx)) }()

	show := wholeRunes{w: t.screen}
	lines := bufio.NewScanner(resp.Body)
	lines.Buffer(make([]byte, 64<<10), maxOutputLine)
	for lines.Scan() {
		var l terminalLine
		if json.Unmarshal(lines.Bytes(), &l) != nil {
			return l, errors.New("the server sent something that isn't a terminal's output")
		}
		if l.End != "" {
			return l, nil
		}
		if _, err := show.Write(l.Output); err != nil {
			return l, fmt.Errorf("your screen: %w", err)
		}
	}
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return terminalLine{}, cause
	}
	return terminalLine{}, errCut
}

// errGone is an answer that the session isn't there any more. The stream says
// why, so whoever gets it leaves the word to that for a moment.
var errGone = errors.New("the terminal ended")

// post sends one part, again while there's no answer.
func (t *remoteTerminal) post(ctx context.Context, part string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	answered := time.Now()
	for {
		resp, err := t.c.do(ctx, catalog.Request{Method: http.MethodPost, Path: t.path + "/" + part, Body: b})
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errSignedOut) && !errors.Is(err, errNoAnswer):
			return err
		case err == nil && resp.Status == http.StatusNoContent:
			return nil
		case err == nil && resp.Status == http.StatusConflict:
			// The program isn't taking input now. It may later, and the server
			// ends the terminal if it never does.
			answered = time.Now()
		case err == nil && resp.Status < http.StatusInternalServerError:
			// Refused or ended: the server ends the stream with the reason
			// within its 30 seconds.
			select {
			case <-ctx.Done():
			case <-time.After(45 * time.Second):
			}
			return errGone
		case time.Since(answered) > lostAfter:
			return errCut
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// sendTyped sends what's typed, one request at a time; what comes meanwhile
// goes with the next.
func (t *remoteTerminal) sendTyped(ctx context.Context, typed <-chan []byte) error {
	type input struct {
		Seq  int64  `json:"seq"`
		Data []byte `json:"data"`
	}
	sent := make(chan error, 1)
	var waiting []byte
	var seq int64
	busy := false
	for {
		if len(waiting) > 0 && !busy {
			n := min(len(waiting), typedAtOnce)
			seq++
			in := input{Seq: seq, Data: bytes.Clone(waiting[:n])}
			waiting = waiting[n:]
			busy = true
			go func() { sent <- t.post(ctx, "input", in) }()
		}
		from := typed
		if len(waiting) >= typedAtOnce {
			from = nil // a long paste waits in the screen
		}
		select {
		case p := <-from:
			waiting = append(waiting, p...)
		case err := <-sent:
			if err != nil {
				return err
			}
			busy = false
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// sendSize sends the screen's size when it changes, and now and then anyway
// (renewEvery).
func (t *remoteTerminal) sendSize(ctx context.Context) error {
	type size struct {
		Seq  int64 `json:"seq"`
		Cols int   `json:"cols"`
		Rows int   `json:"rows"`
	}
	look := time.NewTicker(resizeEvery)
	defer look.Stop()
	last := time.Now()
	for seq := int64(1); ; {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-look.C:
		}
		cols, rows := t.cols, t.rows
		if c, r, err := t.screen.size(); err == nil && c > 0 && r > 0 {
			if !t.fixedCols {
				cols = c
			}
			if !t.fixedRows {
				rows = r
			}
		}
		if cols == t.cols && rows == t.rows && time.Since(last) < renewEvery {
			continue
		}
		if err := t.post(ctx, "size", size{seq, cols, rows}); err != nil {
			return err
		}
		t.cols, t.rows, last = cols, rows, time.Now()
		seq++
	}
}

// wholeRunes passes output on without splitting a character over two writes,
// which a Windows console shows as two wrong ones.
type wholeRunes struct {
	w    io.Writer
	rest []byte
}

func (o *wholeRunes) Write(p []byte) (int, error) {
	b := append(o.rest, p...)
	end := len(b)
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if c := b[len(b)-i]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-i:]) {
				end = len(b) - i
			}
			break
		}
	}
	o.rest = bytes.Clone(b[end:])
	if _, err := o.w.Write(b[:end]); err != nil {
		return 0, err
	}
	return len(p), nil
}
