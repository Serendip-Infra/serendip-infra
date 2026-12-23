package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// The setup commands (spec 033 plan decision 11): serendip setup … sends
// the setup code in place of a token. The code, the first administrator's
// password and the recovery kit are read from the environment, a file or
// standard input, never the command line, where the process list shows
// them.

// maxSecretInput bounds a code, password or kit read from a file or
// standard input.
const maxSecretInput = 64 << 10

// setupCode is the setup code: SERENDIP_SETUP_CODE, or the file --code-file
// names (serendipd's <store>.setup-code).
func setupCode(getenv func(string) string, codeFile string) (string, error) {
	if c := strings.TrimSpace(getenv("SERENDIP_SETUP_CODE")); c != "" {
		if codeFile != "" {
			return "", usageError{"give the setup code one way: SERENDIP_SETUP_CODE or --code-file, not both"}
		}
		if !oneCode(c) {
			return "", usageError{"SERENDIP_SETUP_CODE doesn't hold one setup code"}
		}
		return c, nil
	}
	if codeFile == "" {
		return "", usageError{"this command needs the setup code that serendipd printed: set SERENDIP_SETUP_CODE, or give --code-file <file> (serendipd keeps it in <store>.setup-code)"}
	}
	b, err := readLimited(codeFile, nil)
	if err != nil {
		return "", usageError{fmt.Sprintf("--code-file: %v", err)}
	}
	c := strings.TrimSpace(string(b))
	if !oneCode(c) {
		return "", usageError{fmt.Sprintf("--code-file: %s doesn't hold one setup code (one line of plain text; a file written by PowerShell's > is UTF-16: use Set-Content -Encoding ascii)", codeFile)}
	}
	return c, nil
}

// oneCode reports whether c can be one setup code: printable ASCII on one
// line, so a header never carries anything else.
func oneCode(c string) bool {
	if c == "" {
		return false
	}
	for _, r := range c {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// errNoCredential is an AuthOptional credential when the caller isn't
// signed in: the request goes without Authorization.
var errNoCredential = errors.New("no credential")

// credentialFor is how op authenticates: the setup code, the token when
// signed in (AuthOptional), or the token.
func credentialFor(op catalog.Operation, g globals, e env, hc *http.Client, dir, server string) (scheme string, cred func(context.Context) (string, error), err error) {
	if g.codeFile != "" && op.Auth != catalog.AuthSetupCode {
		return "", nil, usageError{fmt.Sprintf("serendip %s takes no setup code: --code-file is for the setup commands that need it", strings.Join(op.CLI, " "))}
	}
	bearer := bearerFrom(e.getenv, hc, dir, server)
	switch op.Auth {
	case catalog.AuthSetupCode:
		if g.dryRun {
			// Nothing is sent: the code isn't needed.
			return "Setup", func(context.Context) (string, error) { return "", errors.New("dry run") }, nil
		}
		code, err := setupCode(e.getenv, g.codeFile)
		if err != nil {
			return "", nil, err
		}
		return "Setup", func(context.Context) (string, error) { return code, nil }, nil
	case catalog.AuthOptional:
		return "Bearer", func(ctx context.Context) (string, error) {
			tok, err := bearer(ctx)
			if errors.Is(err, errSignedOut) {
				return "", errNoCredential // answered without sign-in
			}
			return tok, err
		}, nil
	default:
		return "Bearer", bearer, nil
	}
}

// readLimited reads a file, or standard input for "-", up to
// maxSecretInput.
func readLimited(name string, stdin io.Reader) ([]byte, error) {
	var r io.Reader
	if name == "-" {
		if stdin == nil {
			return nil, errors.New("standard input isn't available here")
		}
		r = stdin
	} else {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxSecretInput+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSecretInput {
		return nil, fmt.Errorf("more than %d bytes", maxSecretInput)
	}
	return b, nil
}

// readStdinLine reads the first line of standard input, without its line end.
func readStdinLine(stdin io.Reader) (string, error) {
	line, err := bufio.NewReaderSize(io.LimitReader(stdin, maxSecretInput+1), 4096).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(line) > maxSecretInput {
		return "", fmt.Errorf("standard input's first line is longer than %d bytes", maxSecretInput)
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return "", errors.New("standard input's first line is empty")
	}
	return line, nil
}

// hidesBody reports whether op's request carries a value the command line
// never takes (a password, a kit), which --dry-run then hides.
func hidesBody(op catalog.Operation) bool {
	for _, p := range op.Params {
		if p.Stdin || p.FromFile {
			return true
		}
	}
	return false
}

// printSetupConfirmed prints confirm's answer, and a generated password,
// the only time it's shown.
func printSetupConfirmed(body []byte, out, errOut io.Writer) {
	var a struct {
		State   string `json:"state"`
		Choices struct {
			AdminUsername string `json:"adminUsername"`
		} `json:"choices"`
		Password string `json:"password"`
	}
	if json.Unmarshal(body, &a) != nil {
		printHuman(body, out)
		return
	}
	fmt.Fprintf(out, "Setup confirmed: the install is %s.\n", clean(a.State))
	if a.Password != "" {
		fmt.Fprintf(out, "The administrator %s's password (shown only now):\n\n  %s\n\n", clean(a.Choices.AdminUsername), clean(a.Password))
		fmt.Fprintln(errOut, "Save it now: it isn't shown again.")
	}
	fmt.Fprintln(errOut, "Follow the install with: serendip setup progress. When it's ready, sign in (serendip login) and run serendip setup finish.")
}
