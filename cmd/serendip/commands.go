package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// Exit codes (spec 021 scope item 9): scripts can tell why a command
// failed without parsing text.
const (
	exitOK            = 0
	exitError         = 1 // anything else: a network failure, a bad answer
	exitUsage         = 2
	exitDenied        = 3
	exitNeedsApproval = 4
	exitNotFound      = 5
	exitConflict      = 6
	exitServer        = 7
	exitUnauthorized  = 8
)

// needsApproval is the API's problem type for a request that waits for a
// person (api.ProblemNeedsApproval).
const needsApproval = "urn:serendip:problem:needs-approval"

// globals are the flags every command accepts.
type globals struct {
	server    string
	json      bool
	dryRun    bool
	showValue bool
	insecure  bool
	reason    string
	help      bool
	// codeFile names the file holding the setup code (spec 033).
	codeFile string
}

// findOperation matches the leading words of args to the catalogue
// operation with the longest CLI command, and returns the rest.
func findOperation(args []string) (catalog.Operation, []string, bool) {
	var best catalog.Operation
	n := 0
	for _, op := range catalog.Operations() {
		if op.CLI == nil || len(op.CLI) > len(args) || len(op.CLI) <= n {
			continue
		}
		if slices.Equal(op.CLI, args[:len(op.CLI)]) {
			best, n = op, len(op.CLI)
		}
	}
	return best, args[n:], n > 0
}

// usageError is a mistake in how a command was called.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// parseArgs turns a command's remaining arguments into the operation's
// arguments: path parameters by position, in order (or as flags), and
// every other parameter as --name value (--name=value; a bare --name for a
// boolean). --file names the JSON body document; --file - reads it from
// standard input.
func parseArgs(op catalog.Operation, rest []string, stdin io.Reader) (map[string]any, error) {
	args := map[string]any{}
	var path []catalog.Param
	byName := map[string]catalog.Param{}
	body := ""
	for _, p := range op.Params {
		if p.ByPosition() {
			path = append(path, p)
		}
		byName[p.Name] = p
		if p.In == catalog.InBody {
			body = p.Name
		}
	}
	positional := 0
	stdinBy := ""
	takeStdin := func(flag string) error {
		if stdinBy != "" {
			return usageError{fmt.Sprintf("%s and %s both read standard input: give one of them from a file", stdinBy, flag)}
		}
		stdinBy = flag
		return nil
	}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !strings.HasPrefix(a, "--") {
			for positional < len(path) && args[path[positional].Name] != nil {
				positional++ // given as a flag
			}
			if positional >= len(path) {
				return nil, usageError{fmt.Sprintf("unexpected argument %q", a)}
			}
			args[path[positional].Name] = a
			positional++
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		file := name == "file" && body != ""
		if file {
			name = body
		}
		if sp, ok := byName[strings.TrimSuffix(name, "-stdin")]; ok && sp.Stdin && strings.HasSuffix(name, "-stdin") {
			// --password-stdin (spec 033): the first line of standard input.
			if hasValue {
				return nil, usageError{fmt.Sprintf("--%s takes no value: it reads standard input", name)}
			}
			if _, dup := args[sp.Name]; dup {
				return nil, usageError{fmt.Sprintf("--%s is given twice", name)}
			}
			if err := takeStdin("--" + name); err != nil {
				return nil, err
			}
			line, err := readStdinLine(stdin)
			if err != nil {
				return nil, usageError{fmt.Sprintf("--%s: %v", name, err)}
			}
			args[sp.Name] = line
			continue
		}
		p, ok := byName[name]
		if !ok {
			return nil, usageError{fmt.Sprintf("%s has no --%s", strings.Join(op.CLI, " "), name)}
		}
		if p.Stdin {
			return nil, usageError{fmt.Sprintf("--%s is never taken from the command line, where the process list shows it: use --%s-stdin", name, name)}
		}
		if _, dup := args[name]; dup && !p.Repeat {
			return nil, usageError{fmt.Sprintf("--%s is given twice", name)}
		}
		if p.Type == catalog.Boolean && !hasValue {
			// Bare, it's true; "--flag true" and "--flag false" take the next
			// word, as the help's "(true or false)" reads.
			args[name] = true
			if i+1 < len(rest) && (rest[i+1] == "true" || rest[i+1] == "false") {
				i++
				args[name] = rest[i] == "true"
			}
			continue
		}
		if !hasValue {
			if i+1 >= len(rest) {
				return nil, usageError{fmt.Sprintf("--%s needs a value", name)}
			}
			i++
			value = rest[i]
		}
		if value == "-" && (p.FromFile || p.Type == catalog.Object) {
			if err := takeStdin(strings.SplitN(a, "=", 2)[0]); err != nil {
				return nil, err
			}
		}
		if p.FromFile {
			// A file's contents, or standard input's (spec 033: the kit).
			b, err := readLimited(value, stdin)
			if err != nil {
				return nil, usageError{fmt.Sprintf("--%s: %v", name, err)}
			}
			args[name] = string(b)
			continue
		}
		if file && value != "-" {
			value = "@" + value
		}
		if p.Repeat {
			// Taken literally: no @file or standard input.
			list, _ := args[name].([]any)
			args[name] = append(list, value)
			continue
		}
		v, err := paramValue(op, p, value, stdin)
		if err != nil {
			return nil, err
		}
		args[name] = v
	}
	for _, p := range path {
		if args[p.Name] == nil {
			return nil, usageError{fmt.Sprintf("missing <%s>", p.Name)}
		}
	}
	return args, nil
}

// paramValue converts one flag's text to the parameter's type. An object
// is JSON, @file, or - for standard input; a label or data object may also
// be name=value pairs separated by commas. A Secret's value is never taken
// from the command line, where the process list shows it: only from a file
// or standard input.
func paramValue(op catalog.Operation, p catalog.Param, value string, stdin io.Reader) (any, error) {
	switch p.Type {
	case catalog.Boolean:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return nil, usageError{fmt.Sprintf("--%s: want true or false", p.Name)}
		}
		return b, nil
	case catalog.Integer:
		n, err := strconv.Atoi(value)
		if err != nil {
			return nil, usageError{fmt.Sprintf("--%s: want a whole number", p.Name)}
		}
		return n, nil
	case catalog.Object:
		var raw []byte
		switch {
		case value == "-":
			b, err := io.ReadAll(io.LimitReader(stdin, maxBody))
			if err != nil {
				return nil, err
			}
			raw = b
		case strings.HasPrefix(value, "@"):
			b, err := os.ReadFile(value[1:])
			if err != nil {
				return nil, usageError{fmt.Sprintf("--%s: %v", p.Name, err)}
			}
			raw = b
		case op.SecretValue && p.Name == "data":
			return nil, usageError{fmt.Sprintf("--%s: a Secret's value is read from a file (@path) or standard input (-), never the command line", p.Name)}
		case strings.HasPrefix(strings.TrimSpace(value), "{"):
			raw = []byte(value)
		default:
			pairs := map[string]any{}
			for _, kv := range strings.Split(value, ",") {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || k == "" {
					return nil, usageError{fmt.Sprintf("--%s: want JSON, @file, - or name=value pairs", p.Name)}
				}
				pairs[k] = v
			}
			return pairs, nil
		}
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, usageError{fmt.Sprintf("--%s: not a JSON object: %v", p.Name, err)}
		}
		return v, nil
	default:
		return value, nil
	}
}

// runOperation sends one catalogue operation and prints the answer,
// returning the exit code.
func runOperation(ctx context.Context, c *apiClient, op catalog.Operation, args map[string]any, g globals, stdout, stderr io.Writer) int {
	if following(op, args) {
		return runFollow(ctx, c, op, args, g, stdout, stderr)
	}
	if editsWithoutDocument(op, args) {
		// The edits' own mistakes first, before a round trip: the same
		// edits on an empty document, without the removals it can't hold.
		check := maps.Clone(args)
		check["resource"] = map[string]any{}
		for _, remove := range []string{"remove-secret-env", "remove-secret-file"} {
			if _, ok := check[remove]; ok {
				check[remove] = nil
			}
		}
		if _, err := op.Request(check); err != nil {
			fmt.Fprintln(stderr, "serendip:", err)
			return exitUsage
		}
		doc, code := readForEdit(ctx, c, op, args, g, stdout, stderr)
		if doc == nil {
			return code
		}
		args["resource"] = doc
	}
	req, err := op.Request(args)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitUsage
	}
	if g.dryRun {
		// The console's "Same request through the API" (scope item 10).
		fmt.Fprintf(stdout, "%s %s%s\n", req.Method, strings.TrimSuffix(c.server, "/"), req.Path)
		if req.Body != nil {
			var pretty bytes.Buffer
			if op.SecretValue && !g.showValue {
				fmt.Fprintln(stdout, "(body with the Secret's value, hidden; add --show-value to print it)")
			} else if hidesBody(op) && !g.showValue {
				fmt.Fprintln(stdout, "(body with the password or the recovery kit, hidden; add --show-value to print it)")
			} else if indentJSON(&pretty, req.Body) == nil {
				fmt.Fprintln(stdout, pretty.String())
			}
		}
		return exitOK
	}
	resp, err := c.doProved(ctx, req, nil)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		if errors.Is(err, errSignedOut) {
			return exitUnauthorized
		}
		return exitError
	}
	if resp.Status >= 200 && resp.Status < 300 {
		if decided, ok := decideFiled(ctx, c, op, resp, stderr); ok {
			resp = decided
		}
		printSuccess(op, resp, g, stdout, stderr)
		if op.Name == "people_add" {
			return addedCode(resp.Body)
		}
		return exitOK
	}
	return printFailure(ctx, c, op, args, resp, g, stdout, stderr)
}

// decidesFiled names the approval shortcuts whose action the server files
// itself (spec 031: the reconciler files a join's approval, the planner
// a plan's apply). Asking for the same action is answered with that
// pending approval; these commands then approve it, as the console's
// Approve does, since asking was the decision. MCP never does: an AI
// doesn't decide.
var decidesFiled = map[string]bool{"nodes_approve_join": true, "topologyplans_apply": true}

// decideFiled approves the pending approval a decidesFiled command was
// answered with, when the server filed it (a system: requester) and so
// the answer isn't the caller's own new request. It returns the decided
// approval, or false to keep the first answer (a refusal is printed:
// the caller may not decide it, and it stays pending).
func decideFiled(ctx context.Context, c *apiClient, op catalog.Operation, resp response, stderr io.Writer) (response, bool) {
	if !decidesFiled[op.Name] {
		return response{}, false
	}
	var a struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
		Status struct {
			Phase       string `json:"phase"`
			RequestedBy struct {
				Actor string `json:"actor"`
			} `json:"requestedBy"`
		} `json:"status"`
	}
	if json.Unmarshal(resp.Body, &a) != nil || a.Metadata.ID == "" || a.Status.Phase != "Pending" ||
		!strings.HasPrefix(a.Status.RequestedBy.Actor, "system:") {
		return response{}, false
	}
	approve, ok := catalog.Lookup("approvals_approve")
	if !ok {
		return response{}, false
	}
	req, err := approve.Request(map[string]any{"id": a.Metadata.ID})
	if err != nil {
		return response{}, false
	}
	decided, err := c.do(ctx, req)
	if err != nil {
		fmt.Fprintf(stderr, "serendip: approving the pending approval %s: %v\n", a.Metadata.ID, err)
		return response{}, false
	}
	if decided.Status < 200 || decided.Status >= 300 {
		fmt.Fprintf(stderr, "serendip: approval %s, filed by the server, stays pending: approving it answered %d: %s\n",
			a.Metadata.ID, decided.Status, bytes.TrimSpace(decided.Body))
		return response{}, false
	}
	fmt.Fprintf(stderr, "Approved approval %s, which the server had filed for this.\n", a.Metadata.ID)
	return decided, true
}

// editsWithoutDocument reports an update given only edit flags (spec
// 026's --secret-env and --remove-secret-env), with no --file: the CLI
// then edits the resource as it is now.
func editsWithoutDocument(op catalog.Operation, args map[string]any) bool {
	if op.Method != "PUT" || args["resource"] != nil {
		return false
	}
	for _, p := range op.Params {
		if p.In == catalog.InEdit && args[p.Name] != nil {
			return true
		}
	}
	return false
}

// readForEdit reads the resource an update edits, through the kind's get
// operation, and returns its document without status. The document keeps
// metadata.resourceVersion, so a change made in between is refused as a
// conflict, never overwritten. On failure it returns nil and the exit
// code. A --dry-run still reads: the request it prints is built from the
// resource as it is.
func readForEdit(ctx context.Context, c *apiClient, op catalog.Operation, args map[string]any, g globals, stdout, stderr io.Writer) (map[string]any, int) {
	get, ok := catalog.Lookup(strings.TrimSuffix(op.Name, "_update") + "_get")
	if !ok {
		fmt.Fprintf(stderr, "serendip: %s: no get operation to read the resource from; give --file\n", strings.Join(op.CLI, " "))
		return nil, exitUsage
	}
	// The update's path parameters name the resource for its get too: an
	// ID, a package's name, or none for a singleton.
	getArgs := map[string]any{}
	for _, p := range get.Params {
		if v := args[p.Name]; p.In == catalog.InPath && v != nil {
			getArgs[p.Name] = v
		}
	}
	req, err := get.Request(getArgs)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return nil, exitUsage
	}
	resp, err := c.do(ctx, req)
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		if errors.Is(err, errSignedOut) {
			return nil, exitUnauthorized
		}
		return nil, exitError
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, printFailure(ctx, c, get, map[string]any{}, resp, g, stdout, stderr)
	}
	var doc map[string]any
	if err := json.Unmarshal(resp.Body, &doc); err != nil || doc == nil {
		fmt.Fprintln(stderr, "serendip: the resource read isn't a JSON object")
		return nil, exitError
	}
	delete(doc, "status")
	return doc, exitOK
}

func printSuccess(op catalog.Operation, resp response, g globals, stdout, stderr io.Writer) {
	body := bytes.TrimSpace(resp.Body)
	if op.SecretValue && !g.showValue && len(body) > 0 {
		body = hideValues(body)
	}
	switch {
	case len(body) == 0:
		if !g.json {
			fmt.Fprintln(stdout, "Done.")
		}
	case g.json:
		var pretty bytes.Buffer
		if indentJSON(&pretty, body) == nil {
			fmt.Fprintln(stdout, pretty.String())
		} else {
			stdout.Write(append(body, '\n'))
		}
	case op.Name == "packages_list":
		printPackages(body, stdout)
	case op.Name == "activity_list":
		printActivity(body, stdout, stderr)
	case op.Name == "joininvitations_create":
		printInvitation(body, stdout)
	case op.Name == "backupvaults_create_key":
		printBackupKey(body, stdout)
	case op.Name == "platformbackup_create_kit":
		printRecoveryKit(body, stdout, stderr)
	case op.Name == "setup_confirm":
		printSetupConfirmed(body, stdout, stderr)
	case op.Name == "people_list":
		printPeople(body, stdout, stderr)
	case op.Name == "groups_list":
		printGroups(body, stdout, stderr)
	case op.Name == "people_add":
		printAdded(body, stdout, stderr)
	case op.Name == "people_password_link":
		printPasswordLink(body, stdout, stderr)
	default:
		printHuman(body, stdout)
	}
	switch op.Name {
	case "account_sign_out":
		fmt.Fprintln(stderr, "You're signed out everywhere, here too. Sign in again with serendip login.")
	case "account_password":
		printPasswordChanged(body, stderr)
	}
	if id := resp.Header.Get("Serendip-Approval-Id"); id != "" {
		fmt.Fprintf(stderr, "Recorded as approval %s.\n", id)
	}
	if next := resp.Header.Get("Serendip-Next-After"); next != "" {
		fmt.Fprintf(stderr, "More results: add --after %s\n", next)
	}
	if op.SecretValue && !g.showValue && op.Hints.ReadOnly {
		fmt.Fprintln(stderr, "Values hidden; add --show-value to print them.")
	}
}

// printActivity prints the activity log, an entry a line; --json and
// activity get have the rest.
func printActivity(body []byte, out, errOut io.Writer) {
	var a struct {
		Entries []struct {
			ID         string `json:"id"`
			At         string `json:"at"`
			Actor      string `json:"actor"`
			Interface  string `json:"interface"`
			Verb       string `json:"verb"`
			Result     string `json:"result"`
			StatusOnly bool   `json:"statusOnly"`
			Resource   struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"resource"`
			Changes []struct {
				Field string `json:"field"`
			} `json:"changes"`
			MoreChanges int `json:"moreChanges"`
		} `json:"entries"`
		Next         string `json:"next"`
		OlderPending bool   `json:"olderPending"`
	}
	if json.Unmarshal(body, &a) != nil {
		printHuman(body, out)
		return
	}
	if len(a.Entries) == 0 {
		fmt.Fprintln(out, "(none)")
	} else {
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tWHEN\tWHO\tTHROUGH\tWHAT\tRESOURCE\tRESULT\tCHANGED")
		for _, e := range a.Entries {
			at, _, _ := strings.Cut(e.At, ".")
			name := e.Resource.Name
			if name == "" {
				name = e.Resource.ID
			}
			changed := ""
			if e.StatusOnly {
				changed = "status only"
			} else if e.Verb == "update" {
				var fields []string
				for _, c := range e.Changes {
					if !strings.HasPrefix(c.Field, "status.") {
						fields = append(fields, clean(c.Field))
					}
				}
				shown := min(3, len(fields))
				if more := len(fields) - shown + e.MoreChanges; more > 0 {
					fields = append(fields[:shown], fmt.Sprintf("%d more", more))
				}
				changed = strings.Join(fields, ", ")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", clean(e.ID), clean(strings.TrimSuffix(at, "Z")+"Z"), clean(e.Actor), clean(e.Interface),
				clean(e.Verb), strings.TrimSpace(clean(e.Resource.Kind)+" "+clean(name)), clean(e.Result), changed)
		}
		tw.Flush()
	}
	if a.OlderPending {
		fmt.Fprintln(errOut, "Older entries are still being prepared after an upgrade, and are missing until then.")
	}
	if a.Next != "" {
		fmt.Fprintf(errOut, "More results: add --after %s\n", clean(a.Next))
	}
}

// printInvitation prints a new join invitation's one-line command: the
// only time its code is shown (spec 031 plan decision 16).
func printInvitation(body []byte, out io.Writer) {
	var a struct {
		Invitation struct {
			Metadata struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				ExpiresAt string `json:"expiresAt"`
			} `json:"spec"`
		} `json:"invitation"`
		Code        string `json:"code"`
		Command     string `json:"command"`
		CommandNote string `json:"commandNote"`
	}
	if json.Unmarshal(body, &a) != nil || a.Code == "" {
		printHuman(body, out)
		return
	}
	inv := a.Invitation
	fmt.Fprintf(out, "Invitation %s (%s), usable once until %s.\n", clean(inv.Metadata.Name), clean(inv.Metadata.ID), clean(inv.Spec.ExpiresAt))
	if a.Command != "" {
		fmt.Fprintf(out, "Run this on the new machine (it's shown only now):\n\n  %s\n\n", clean(a.Command))
	} else {
		fmt.Fprintf(out, "Its code (shown only now): %s\nNo command: %s\n", clean(a.Code), clean(a.CommandNote))
	}
	fmt.Fprintln(out, "The machine then asks to join; approve it with: serendip node approve-join <node> --role ... --address ...")
}

// printBackupKey prints a vault's new encryption key, the only time it's
// shown (spec 032).
func printBackupKey(body []byte, out io.Writer) {
	var a struct {
		Vault struct {
			Metadata struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"vault"`
		Key string `json:"key"`
	}
	if json.Unmarshal(body, &a) != nil || a.Key == "" {
		printHuman(body, out)
		return
	}
	fmt.Fprintf(out, "Encryption key of backup vault %s (shown only now):\n\n  %s\n\n", clean(a.Vault.Metadata.Name), clean(a.Key))
	fmt.Fprintln(out, "Save it outside this cluster, hyphens included. Without it, no backup in this vault can be read.")
	fmt.Fprintf(out, "Then confirm it: serendip backup vault confirm-key %s --lastCharacters <its last two groups>\n", clean(a.Vault.Metadata.ID))
}

// printRecoveryKit prints the recovery kit, the only time it's shown (spec
// 038). The kit alone goes to out, as the server wrote it, so `> kit.txt`
// saves exactly what a restore reads; what to do next goes to errOut.
func printRecoveryKit(body []byte, out, errOut io.Writer) {
	var a struct {
		Kit string `json:"kit"`
	}
	if json.Unmarshal(body, &a) != nil || a.Kit == "" {
		printHuman(body, out)
		return
	}
	// The server checked every field for control characters; a line ending
	// is all that's left, and \r is dropped so the file reads the same on
	// every system.
	kit := strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, a.Kit)
	if !strings.HasSuffix(kit, "\n") {
		kit += "\n"
	}
	io.WriteString(out, kit)
	// The confirmation is typed from the saved copy, so the hint doesn't
	// repeat the check code: copying it from here would prove nothing.
	fmt.Fprintln(errOut, "\nThis is the recovery kit, shown only now. With it and the vault, anyone can read every Secret:")
	fmt.Fprintln(errOut, "keep it offline, outside this cluster (redirect this command's output to a file to save it as is).")
	fmt.Fprintln(errOut, "Then confirm it from your saved copy: serendip platform-backup kit confirm --lastCharacters <its last 8 characters>")
	fmt.Fprintln(errOut, "No platform backup runs until it's confirmed.")
}

// hideValues replaces a Secret value answer's values, keeping the keys.
func hideValues(body []byte) []byte {
	var v struct {
		Data map[string]any `json:"data"`
	}
	if json.Unmarshal(body, &v) != nil || v.Data == nil {
		return []byte(`"(hidden)"`)
	}
	for k := range v.Data {
		v.Data[k] = "(hidden)"
	}
	b, _ := json.Marshal(v)
	return b
}

// printHuman prints a list of resources as a table, and anything else as
// indented JSON.
func printHuman(body []byte, out io.Writer) {
	var list []map[string]any
	if json.Unmarshal(body, &list) == nil {
		if len(list) == 0 {
			fmt.Fprintln(out, "(none)")
			return
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tSTATUS")
		for _, item := range list {
			id, name, status := describe(item)
			fmt.Fprintf(tw, "%s\t%s\t%s\n", id, name, status)
		}
		tw.Flush()
		return
	}
	var pretty bytes.Buffer
	if indentJSON(&pretty, body) == nil {
		fmt.Fprintln(out, pretty.String())
		return
	}
	out.Write(append(body, '\n'))
}

// indentJSON is json.Indent, then the escapes Go's encoder writes for <, >
// and & (\u003c, \u003e, \u0026) shown as the characters: a person reads
// "<set>", not "\u003cset\u003e". The JSON means the same; any other escape,
// an escaped backslash included, is left as it is. dst is untouched when src
// isn't JSON.
func indentJSON(dst *bytes.Buffer, src []byte) error {
	var b bytes.Buffer
	if err := json.Indent(&b, src, "", "  "); err != nil {
		return err
	}
	in := b.Bytes()
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' || i+1 >= len(in) {
			dst.WriteByte(in[i])
			continue
		}
		if in[i+1] == 'u' && i+6 <= len(in) {
			if c, ok := htmlEscapes[strings.ToLower(string(in[i+2:i+6]))]; ok {
				dst.WriteByte(c)
				i += 5
				continue
			}
		}
		dst.Write(in[i : i+2])
		i++
	}
	return nil
}

var htmlEscapes = map[string]byte{"003c": '<', "003e": '>', "0026": '&'}

// packageRow is a package as GET /v1/packages answers it.
type packageRow struct {
	Provider       string `json:"provider"`
	Capability     string `json:"capability"`
	Available      bool   `json:"available"`
	Installable    bool   `json:"installable"`
	NotInstallable string `json:"notInstallable"`
	Removal        string `json:"removal"`
	Requirements   *struct {
		IdleMemoryMiB     int    `json:"idleMemoryMiB"`
		IdleCPUMillicores int    `json:"idleCPUMillicores"`
		PeakMemoryMiB     int    `json:"peakMemoryMiB"`
		PeakCPUMillicores int    `json:"peakCPUMillicores"`
		MeasuredOn        string `json:"measuredOn"`
		Results           string `json:"results"`
		Note              string `json:"note"`
		Disk              *struct {
			GrowthMiBPerDay int `json:"growthMiBPerDay"`
			RetentionDays   int `json:"retentionDays"`
			BudgetMiB       int `json:"budgetMiB"`
		} `json:"disk"`
	} `json:"requirements"`
	Usage *struct {
		UsedMiB     int `json:"usedMiB"`
		CapacityMiB int `json:"capacityMiB"`
	} `json:"usage"`
	UsageError   string        `json:"usageError"`
	Storage      *packageSpace `json:"storage"`
	StorageError string        `json:"storageError"`
}

// packageSpace is what a storage package can hold, after replication.
type packageSpace struct {
	Copies             int      `json:"copies"`
	UsableBytes        int64    `json:"usableBytes"`
	FreeBytes          int64    `json:"freeBytes"`
	LargestVolumeBytes int64    `json:"largestVolumeBytes"`
	Estimate           bool     `json:"estimate"`
	Warnings           []string `json:"warnings"`
}

func (s packageSpace) words() string {
	gib := func(n int64) string { return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30)) }
	about := ""
	if s.Estimate {
		about = ", if it were installed (an estimate)"
	}
	return fmt.Sprintf("Space for apps' data, with %d copies of each volume: %s in all, %s free, %s for the largest volume%s.",
		s.Copies, gib(s.UsableBytes), gib(s.FreeBytes), gib(s.LargestVolumeBytes), about)
}

// printPackages prints the packages with their measured cost, idle and
// in use, or "not measured", never a number (spec 022 criteria 1 and 2),
// then where each cost came from and what removing each loses.
func printPackages(body []byte, out io.Writer) {
	var v struct {
		Packages []packageRow `json:"packages"`
	}
	if json.Unmarshal(body, &v) != nil {
		printHuman(body, out)
		return
	}
	if len(v.Packages) == 0 {
		fmt.Fprintln(out, "(none)")
		return
	}
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PACKAGE\tCAPABILITY\tAVAILABLE\tINSTALLABLE\tIDLE\tIN USE")
	for _, p := range v.Packages {
		idle, peak := "not measured", "not measured"
		if r := p.Requirements; r != nil {
			idle = fmt.Sprintf("%d MiB, %dm CPU", r.IdleMemoryMiB, r.IdleCPUMillicores)
			peak = fmt.Sprintf("%d MiB, %dm CPU", r.PeakMemoryMiB, r.PeakCPUMillicores)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", safe(p.Provider), safe(p.Capability), yesNo(p.Available), yesNo(p.Installable), idle, peak)
	}
	tw.Flush()
	for _, p := range v.Packages {
		var notes []string
		if r := p.Requirements; r != nil {
			notes = append(notes, fmt.Sprintf("Measured on %s (%s).", safe(r.MeasuredOn), safe(r.Results)))
			if r.Note != "" {
				notes = append(notes, safe(r.Note))
			}
			if d := r.Disk; d != nil {
				notes = append(notes, fmt.Sprintf("Disk: about %d MiB a day, kept %d days, at most %d MiB.", d.GrowthMiBPerDay, d.RetentionDays, d.BudgetMiB))
			}
		}
		if u := p.Usage; u != nil {
			used := fmt.Sprintf("Disk in use: %d MiB", u.UsedMiB)
			if u.CapacityMiB > 0 {
				used += fmt.Sprintf(" of %d MiB", u.CapacityMiB)
			}
			notes = append(notes, used+".")
		}
		if p.UsageError != "" {
			notes = append(notes, "Disk in use: "+safe(p.UsageError)+".")
		}
		if s := p.Storage; s != nil {
			notes = append(notes, s.words())
			for _, w := range s.Warnings {
				notes = append(notes, safe(w)+".")
			}
		}
		if p.StorageError != "" {
			notes = append(notes, "Space: "+safe(p.StorageError)+".")
		}
		if p.NotInstallable != "" {
			notes = append(notes, "Not installable: "+safe(p.NotInstallable)+".")
		}
		if p.Removal != "" {
			notes = append(notes, "Removing it: "+safe(p.Removal))
		}
		if len(notes) == 0 {
			continue
		}
		fmt.Fprintf(out, "\n%s:\n", safe(p.Provider))
		for _, n := range notes {
			fmt.Fprintf(out, "  %s\n", n)
		}
	}
}

// describe picks a list row's ID, name and status from the shapes the API
// returns: resources (metadata, status.phase or a Ready condition),
// approvals (the action), role definitions and assignments.
func describe(item map[string]any) (id, name, status string) {
	str := func(m map[string]any, keys ...string) string {
		var cur any = m
		for _, k := range keys {
			mm, ok := cur.(map[string]any)
			if !ok {
				return ""
			}
			cur = mm[k]
		}
		s, _ := cur.(string)
		return s
	}
	id = cmpOr(str(item, "metadata", "id"), str(item, "id"))
	name = cmpOr(str(item, "metadata", "name"), str(item, "roleName"), str(item, "name"))
	if verb := str(item, "spec", "action", "verb"); verb != "" {
		name = fmt.Sprintf("%s %s/%s", verb, str(item, "spec", "action", "target", "kind"), str(item, "spec", "action", "target", "id"))
	}
	// An Incident's status is in its spec (new, active, resolved,
	// closed), with its severity; its title follows its INC- name.
	if sev := str(item, "spec", "severity"); sev != "" && str(item, "spec", "status") != "" {
		return id, clean(name + " " + str(item, "spec", "title")), str(item, "spec", "status") + " (" + sev + ")"
	}
	// An Incident comment: its author and how it starts. People wrote
	// it, so it's cleaned of control characters.
	if text := str(item, "spec", "text"); text != "" && str(item, "status", "author") != "" {
		if r := []rune(clean(text)); len(r) > 60 {
			text = string(r[:60]) + "…"
		} else {
			text = string(r)
		}
		return id, clean(str(item, "status", "author")) + ": " + text, ""
	}
	switch str(item, "metadata", "kind") {
	case "Volume":
		return id, name, volumeStatus(item)
	case "RecoveryPoint":
		return id, name, backupStatus(item)
	case "PlatformRecoveryPoint":
		return id, name, platformBackupStatus(item)
	case "Node":
		return id, name, nodeStatus(item)
	}
	// An Alert's status is its state: firing or resolved.
	status = cmpOr(str(item, "status", "phase"), str(item, "status", "state"))
	if st, _ := item["status"].(map[string]any); status == "" && st != nil {
		if conds, ok := st["conditions"].([]any); ok {
			for _, c := range conds {
				if m, ok := c.(map[string]any); ok && m["type"] == "Ready" {
					status = "Ready=" + fmt.Sprint(m["status"])
					if reason := str(m, "reason"); m["status"] != "True" && reason != "" {
						status += " (" + clean(reason) + ")"
					}
				}
			}
			// Without Ready (an AlertRule's is Evaluating, a heartbeat's
			// Sending), the first condition, with its reason.
			if m, ok := firstCondition(conds); status == "" && ok {
				status = fmt.Sprintf("%v=%v (%v)", m["type"], m["status"], m["reason"])
			}
		}
	}
	return id, name, status
}

// volumeStatus says whether a Volume's storage is there and, for an app's,
// whether a Deployment uses it and when it was last backed up (spec 032).
// nodeStatus is a Node's phase and how its agent reaches the agent
// channel (spec 034 T014): tls once it has used TLS, plain while it speaks
// plain HTTP, which the channel serves until every Node has moved. A
// Rejected or Removed Node's agent reaches nothing.
func nodeStatus(item map[string]any) string {
	st, _ := item["status"].(map[string]any)
	phase, _ := st["phase"].(string)
	if phase == "Rejected" || phase == "Removed" {
		return clean(phase)
	}
	channel := "plain"
	if since, _ := st["agentTlsSince"].(string); since != "" {
		channel = "tls"
	}
	if phase == "" {
		return "channel " + channel
	}
	return clean(phase) + ", channel " + channel
}

func volumeStatus(item map[string]any) string {
	spec, _ := item["spec"].(map[string]any)
	st, _ := item["status"].(map[string]any)
	var parts []string
	conds, _ := st["conditions"].([]any)
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && m["type"] == "Bound" {
			bound := fmt.Sprintf("Bound=%v", m["status"])
			if m["status"] != "True" {
				bound += fmt.Sprintf(" (%v)", m["reason"])
			}
			parts = append(parts, bound)
		}
	}
	if app, _ := spec["component"].(string); app != "" {
		if d, _ := st["attachedTo"].(string); d != "" {
			parts = append(parts, "in use")
		} else {
			parts = append(parts, "unattached")
		}
		if s, _ := spec["storage"].(string); s == "replicated" {
			copies := "replicated"
			if p, ok := st["protection"].(map[string]any); ok {
				have, _ := p["copies"].(float64)
				wanted, _ := p["wanted"].(float64)
				copies = fmt.Sprintf("%.0f of %.0f copies", have, wanted)
			}
			parts = append(parts, copies)
		}
		if at, _ := st["lastBackup"].(string); at != "" {
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				at = t.UTC().Format(time.RFC3339)
			}
			parts = append(parts, "last backup "+at)
		} else {
			parts = append(parts, "never backed up")
		}
	}
	return clean(strings.Join(parts, ", "))
}

// backupStatus is a backup's phase and, once it's good, its size and
// whether it may hold files caught half-written.
func backupStatus(item map[string]any) string {
	st, _ := item["status"].(map[string]any)
	phase, _ := st["phase"].(string)
	if phase != "Succeeded" {
		return clean(phase)
	}
	if n, _ := st["sizeBytes"].(float64); n < 1<<20 {
		phase += fmt.Sprintf(", %.0f bytes", n)
	} else {
		phase += fmt.Sprintf(", %.1f MiB", n/(1<<20))
	}
	if st["consistent"] == true {
		return phase + ", consistent"
	}
	return phase + ", may be inconsistent"
}

// platformBackupStatus is one of Serendip's own backups: its phase, why it
// failed, its parts' size once good, and how long sign-in and Secrets were
// stopped (spec 038).
func platformBackupStatus(item map[string]any) string {
	st, _ := item["status"].(map[string]any)
	phase, _ := st["phase"].(string)
	parts := []string{cmpOr(phase, "Queued")}
	if phase == "Failed" {
		for _, c := range asSlice(st["conditions"]) {
			m, _ := c.(map[string]any)
			if msg, _ := m["message"].(string); m["type"] == "Ready" && msg != "" {
				msg = strings.Join(strings.Fields(msg), " ")
				if r := []rune(msg); len(r) > 80 {
					msg = string(r[:80]) + "…"
				}
				parts = append(parts, msg)
			}
		}
	}
	if phase == "Succeeded" {
		var size float64
		for _, p := range asSlice(st["parts"]) {
			if m, ok := p.(map[string]any); ok {
				n, _ := m["sizeBytes"].(float64)
				size += n
			}
		}
		if size < 1<<20 {
			parts = append(parts, fmt.Sprintf("%.0f bytes", size))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f MiB", size/(1<<20)))
		}
	}
	if stop, ok := st["stop"].(map[string]any); ok {
		since, err1 := time.Parse(time.RFC3339Nano, fmt.Sprint(stop["since"]))
		again, err2 := time.Parse(time.RFC3339Nano, fmt.Sprint(stop["startedAgainAt"]))
		if err1 == nil && err2 == nil {
			parts = append(parts, fmt.Sprintf("stopped %s", again.Sub(since).Round(time.Second)))
		} else if err1 == nil {
			parts = append(parts, "services stopped")
		}
	}
	if spec, _ := item["spec"].(map[string]any); spec["scheduled"] == true {
		parts = append(parts, "scheduled")
	}
	return clean(strings.Join(parts, ", "))
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func firstCondition(conds []any) (map[string]any, bool) {
	if len(conds) == 0 {
		return nil, false
	}
	m, ok := conds[0].(map[string]any)
	return m, ok
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// problem is the API's RFC 7807 answer.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Errors is every problem with a request's fields, when the answer
	// lists them (a template's preview and create give all at once).
	Errors []struct {
		Field  string `json:"field"`
		Detail string `json:"detail"`
	} `json:"errors"`
}

func printFailure(ctx context.Context, c *apiClient, op catalog.Operation, args map[string]any, resp response, g globals, stdout, stderr io.Writer) int {
	var p problem
	_ = json.Unmarshal(resp.Body, &p)
	if g.json {
		stdout.Write(append(bytes.TrimSpace(resp.Body), '\n'))
	} else if len(p.Errors) > 0 {
		fmt.Fprintf(stderr, "serendip: %s:\n", clean(p.Title))
		for _, e := range p.Errors {
			fmt.Fprintf(stderr, "  %s: %s\n", clean(e.Field), clean(e.Detail))
		}
	} else if p.Title != "" || p.Detail != "" {
		fmt.Fprintf(stderr, "serendip: %s: %s\n", clean(p.Title), clean(p.Detail))
	} else {
		fmt.Fprintf(stderr, "serendip: HTTP %d\n", resp.Status)
	}
	switch {
	case p.Type == needsApproval:
		return fileApproval(ctx, c, op, args, g, stdout, stderr)
	case resp.Status == 401 && op.Auth == catalog.AuthSetupCode:
		fmt.Fprintln(stderr, "Check the setup code serendipd printed (SERENDIP_SETUP_CODE or --code-file); it stops working once the install is ready.")
		return exitUnauthorized
	case resp.Status == 401:
		fmt.Fprintln(stderr, "Sign in with serendip login, or set SERENDIP_API_KEY or SERENDIP_TOKEN.")
		return exitUnauthorized
	case resp.Status == 403:
		return exitDenied
	case resp.Status == 404:
		return exitNotFound
	case resp.Status == 409 || resp.Status == 412:
		return exitConflict
	case resp.Status >= 500:
		return exitServer
	default:
		return exitError
	}
}

// fileApproval handles a delete that waits for a person (scope item 11):
// with --reason it files the request, otherwise it says how to.
func fileApproval(ctx context.Context, c *apiClient, op catalog.Operation, args map[string]any, g globals, stdout, stderr io.Writer) int {
	kind := kindOf(op)
	id, _ := args["id"].(string)
	cascade, _ := args["cascade"].(bool)
	if op.Method != "DELETE" || kind == "" || id == "" {
		return exitNeedsApproval
	}
	if g.reason == "" {
		cmd := fmt.Sprintf("serendip approvals request --kind %s --id %s", kind, id)
		if cascade {
			cmd += " --cascade"
		}
		fmt.Fprintf(stderr, "To ask a person to approve it:\n  %s --reason \"why\"\nor run this delete again with --reason \"why\".\n", cmd)
		return exitNeedsApproval
	}
	req, _ := catalog.Lookup("approvals_request")
	r, err := req.Request(map[string]any{"kind": kind, "id": id, "cascade": cascade, "reason": g.reason})
	if err != nil {
		fmt.Fprintln(stderr, "serendip:", err)
		return exitError
	}
	resp, err := c.do(ctx, r)
	if err != nil {
		fmt.Fprintln(stderr, "serendip: file the approval request:", err)
		return exitError
	}
	if resp.Status != 201 && resp.Status != 200 {
		var p problem
		_ = json.Unmarshal(resp.Body, &p)
		fmt.Fprintf(stderr, "serendip: file the approval request: %s: %s\n", clean(p.Title), clean(p.Detail))
		return exitError
	}
	var a struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
		Status struct {
			Phase string `json:"phase"`
		} `json:"status"`
	}
	_ = json.Unmarshal(resp.Body, &a)
	if g.json {
		stdout.Write(append(bytes.TrimSpace(resp.Body), '\n'))
	}
	fmt.Fprintf(stderr, "Approval %s filed (%s); a person decides it. Follow it with: serendip approvals get %s\n", a.Metadata.ID, a.Status.Phase, a.Metadata.ID)
	return exitNeedsApproval
}

// kindOf is the resource kind a delete operation acts on.
func kindOf(op catalog.Operation) string {
	path := strings.TrimSuffix(strings.TrimPrefix(op.Path, "/v1/"), "/{id}")
	for kind, p := range catalog.KindPaths() {
		if p == path {
			return kind
		}
	}
	// A backup isn't a generic kind, but its delete waits for a person the
	// same way (spec 032).
	if path == "recoverypoints" {
		return "RecoveryPoint"
	}
	return ""
}

// usage lists the commands, grouped by their first word.
func usage(out io.Writer) {
	fmt.Fprint(out, `Usage: serendip [flags] <command> [arguments] [--parameter value ...]

Sign in:
  login [--no-browser] [--yes] [--ca-sha256 SHA256] [--reset-trust]
                          sign in through the identity provider (the first time, confirm
                          the provider the server names; --yes confirms without asking).
                          A server whose certificate comes from the platform's own CA shows
                          its root's SHA-256 once, to trust; --ca-sha256 trusts that root
                          without asking, and --reset-trust forgets the root trusted before
  https ca [--out FILE]   the platform's own CA certificate and its SHA-256, without sign-in
  logout                  sign out, revoking the session
  whoami                  who you are signed in as
  version                 this CLI's build

AI assistants:
  mcp [--no-secret-values]  serve Serendip's MCP tools on stdio, acting for you with an agent's guardrails
  mcp --investigate [--run-token-stdin | --auto-start[=true|false]]
                          serve only the investigation tools, with claim, renew and submit
                          (for the Claude Code plugin and the watcher); --auto-start also
                          offers starting one for this session to claim
  incidents chat <incident> [--conversation ID] [--title TEXT] [--access cluster]
                          ask about an Incident interactively; answers stream as they're
                          written (the incident is its ID or INC-n)
  investigate --watch [--scope PROJECT_ID|/]... [--name NAME] [--plugin-dir DIR]
                          run investigations and chat answers with Claude Code on this
                          machine, as you, until Ctrl-C

Commands:
`)
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, op := range catalog.Operations() {
		if op.CLI == nil || op.Name == "session_get" {
			continue
		}
		fmt.Fprintf(tw, "  %s\t%s\n", strings.Join(append(slices.Clone(op.CLI), pathArgs(op)...), " "), op.Summary)
	}
	tw.Flush()
	fmt.Fprint(out, `
Flags:
  --server URL     Serendip's address (or SERENDIP_SERVER; default: the one you signed in to)
  --json           print the API's JSON
  --dry-run        print the request instead of sending it
  --show-value     print Secret values (hidden by default)
  --reason TEXT    on a delete that needs a person's approval, file the request with this reason
                   (the exit code is still 4: the delete waits for the person)
  --insecure       allow plain http to another machine (credentials travel in clear text)
  --code-file FILE the setup code, for the setup commands that need it (or SERENDIP_SETUP_CODE)
  --help           a command's parameters

Credentials: serendip login, or SERENDIP_API_KEY or SERENDIP_TOKEN in the environment
(never on the command line). A new install's setup commands take the setup code
serendipd printed instead.

Exit codes: 0 ok, 1 error, 2 usage, 3 denied, 4 needs approval, 5 not found,
6 conflict, 7 server error, 8 not signed in.
`)
}

func pathArgs(op catalog.Operation) []string {
	var out []string
	for _, p := range op.Params {
		if p.ByPosition() {
			out = append(out, "<"+p.Name+">")
		}
	}
	return out
}

// commandHelp describes one command's parameters.
func commandHelp(op catalog.Operation, out io.Writer) {
	fmt.Fprintf(out, "serendip %s\n\n%s.\n\n", strings.Join(append(slices.Clone(op.CLI), pathArgs(op)...), " "), op.Summary)
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, p := range op.Params {
		if p.ByPosition() {
			fmt.Fprintf(tw, "  <%s>\t%s\n", p.Name, p.Description)
			continue
		}
		flag := "--" + p.Name
		switch {
		case p.Stdin:
			flag += "-stdin"
		case p.FromFile:
			flag += " FILE|-"
		case p.Repeat:
			flag += " VALUE (repeatable)"
		case p.Type == catalog.Object:
			flag += " JSON|@file|-"
		case p.Type == catalog.Boolean:
		case p.Type == catalog.Integer:
			flag += " N"
		default:
			flag += " VALUE"
		}
		req := ""
		if p.Required {
			req = " (required)"
		}
		desc := p.Description
		if len(p.Enum) > 0 {
			desc += ": " + strings.Join(p.Enum, ", ")
		}
		fmt.Fprintf(tw, "  %s\t%s%s\n", flag, desc, req)
	}
	if op.PasswordAgain {
		fmt.Fprintf(tw, "  --no-browser\tPrint the link for entering your password, and paste back the address it ends at\n")
	}
	tw.Flush()
	fmt.Fprintf(out, "\nAPI: %s %s\n", op.Method, op.Path)
}
