package resource

import (
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// RecoveryKitFormat is the layout of a recovery kit's text. A restore
// refuses a kit of a newer one.
const RecoveryKitFormat = 1

// MinRecoveryKitConfirm is how many of the kit's last characters a person
// repeats to show they saved it: its check code, hyphen included.
const MinRecoveryKitConfirm = 8

// RecoveryKitText is what a recovery kit holds: what a restore needs to find
// and open an install's platform backups (spec 038 plan decision 6).
// Serendip makes it on request and shows it once. It's never stored, and
// String hides it, so a log line that prints one by mistake leaks nothing.
type RecoveryKitText struct {
	Install       string
	Endpoint      string
	Bucket        string
	Prefix        string
	Region        string
	CACertificate string
	AccessKey     string
	SecretKey     string
	EncryptionKey string
}

func (RecoveryKitText) String() string   { return "RecoveryKitText{hidden}" }
func (RecoveryKitText) GoString() string { return "RecoveryKitText{hidden}" }

// kitHeader is what a person reads first. Lines beginning "#" aren't part
// of what the check code covers, so the words can change.
const kitHeader = `# Serendip recovery kit
#
# With this kit and access to the vault, anyone can read every Secret,
# sign-in and setting in this install's platform backups. Keep it offline
# and apart from the machine, as you would the vault's encryption key.
# A restore needs all of it: "serendipd restore --kit <this file>".
`

// fields are the kit's lines in their order, with whether each may be
// empty. The CA certificate is the last, since it spans lines.
func (k RecoveryKitText) fields() []kitField {
	return []kitField{
		{"format", strconv.Itoa(RecoveryKitFormat), true},
		{"install", k.Install, true},
		{"endpoint", k.Endpoint, true},
		{"bucket", k.Bucket, true},
		{"prefix", k.Prefix, false},
		{"region", k.Region, false},
		{"access-key", k.AccessKey, true},
		{"secret-key", k.SecretKey, true},
		{"encryption-key", k.EncryptionKey, true},
	}
}

type kitField struct {
	name, value string
	required    bool
}

// body is the part of the kit the check code covers, one line per field
// and the certificate indented, in "\n" endings.
func (k RecoveryKitText) body() string {
	var b strings.Builder
	for _, f := range k.fields() {
		if f.value != "" {
			fmt.Fprintf(&b, "%s: %s\n", f.name, f.value)
		}
	}
	if lines := caLines(k.CACertificate); len(lines) > 0 {
		b.WriteString("ca-certificate:\n")
		for _, line := range lines {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	return b.String()
}

// caLines are a certificate's lines as a kit holds them: trimmed, with no
// blank ones, so what an editor does to spaces can't change the check code.
func caLines(ca string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(ca, "\r\n", "\n"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// kitCheck is the kit's check code: 40 bits of a SHA-256 of its body, as two
// groups of four. It catches a kit copied short or changed; it's shown in
// the kit only, and never stored.
func kitCheck(body string) string {
	sum := sha256.Sum256([]byte(body))
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:5])
	return s[:4] + "-" + s[4:8]
}

// Validate says what's wrong with the kit's values, naming fields only.
func (k RecoveryKitText) Validate() error {
	var errs FieldErrors
	for _, f := range k.fields() {
		switch {
		case f.required && f.value == "":
			errs = append(errs, FieldError{f.name, "required"})
		case strings.TrimSpace(f.value) != f.value || strings.ContainsFunc(f.value, unicode.IsControl):
			errs = append(errs, FieldError{f.name, "one line, with no space at either end"})
		}
	}
	for _, line := range caLines(k.CACertificate) {
		if strings.ContainsFunc(line, unicode.IsControl) || strings.Contains(line, ":") {
			errs = append(errs, FieldError{"ca-certificate", "a PEM certificate"})
			break
		}
	}
	if k.Install != "" && !installRE.MatchString(k.Install) {
		errs = append(errs, FieldError{"install", "an install's ID: 32 lowercase hexadecimal characters"})
	}
	return orNil(errs)
}

// Text is the kit as a person saves it. It ends with the check code, so its
// last characters are what a person repeats to confirm it.
func (k RecoveryKitText) Text() (string, error) {
	if err := k.Validate(); err != nil {
		return "", err
	}
	body := k.body()
	text := kitHeader + "\n" + body + "check: " + kitCheck(body) + "\n"
	// A kit that a restore couldn't read is worse than none: check it here,
	// when it's made, not when it's needed.
	if _, err := ParseRecoveryKit(text); err != nil {
		return "", fmt.Errorf("the recovery kit doesn't read back: %w", err)
	}
	return text, nil
}

// CheckCode is the code the kit's text ends with.
func (k RecoveryKitText) CheckCode() string { return kitCheck(k.body()) }

// ErrRecoveryKit is wrapped by every reason a kit's text can't be read.
var ErrRecoveryKit = errors.New("recovery kit")

// ParseRecoveryKit reads a kit's text as Text wrote it. Blank lines, lines
// beginning "#", and Windows line endings are ignored. An error names
// lines and fields, never a value.
func ParseRecoveryKit(text string) (RecoveryKitText, error) {
	bad := func(format string, a ...any) (RecoveryKitText, error) {
		return RecoveryKitText{}, fmt.Errorf("%w: "+format, append([]any{ErrRecoveryKit}, a...)...)
	}
	var k RecoveryKitText
	set := map[string]*string{
		"install": &k.Install, "endpoint": &k.Endpoint, "bucket": &k.Bucket, "prefix": &k.Prefix, "region": &k.Region,
		"access-key": &k.AccessKey, "secret-key": &k.SecretKey, "encryption-key": &k.EncryptionKey,
	}
	seen := map[string]bool{}
	var format, code string
	var ca []string
	inCA := false
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		// A certificate's lines have no colon, so an indented field line
		// still ends it.
		if inCA && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && !strings.Contains(line, ":") {
			ca = append(ca, strings.TrimSpace(line))
			continue
		}
		inCA = false
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			return bad("line %d isn't \"name: value\"", n+1)
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if seen[name] {
			return bad("line %d: that field is given twice", n+1)
		}
		seen[name] = true
		switch name {
		case "format":
			format = value
		case "check":
			code = value
		case "ca-certificate":
			if value != "" {
				return bad("line %d: the CA certificate goes on the lines below it, indented", n+1)
			}
			inCA = true
		default:
			p, ok := set[name]
			if !ok {
				return bad("line %d isn't a field of a recovery kit", n+1)
			}
			*p = value
		}
	}
	k.CACertificate = strings.Join(caLines(strings.Join(ca, "\n")), "\n")
	switch f, err := strconv.Atoi(format); {
	case format == "":
		return bad("there's no format line: is this a Serendip recovery kit?")
	case err != nil || f < 1:
		return bad("the format line isn't a number")
	case f > RecoveryKitFormat:
		return bad("the kit is of format %d, and this Serendip reads format %d at most: use a newer one", f, RecoveryKitFormat)
	}
	if code == "" {
		return bad("there's no check line: the kit may have been copied short")
	}
	if !strings.EqualFold(code, k.CheckCode()) {
		return bad("the check code doesn't match: the kit was changed, or copied short or with a mistake")
	}
	if err := k.Validate(); err != nil {
		return RecoveryKitText{}, fmt.Errorf("%w: %w", ErrRecoveryKit, err)
	}
	return k, nil
}
