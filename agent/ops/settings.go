package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Settings are a control-plane member's cluster settings, normalized to
// the set every member must share (spec 031 plan decision 10, U5): name →
// value. Only names on the allowlist below are ever read in, so a token
// or another secret flag can't reach them (M1 go-review finding 9).
type Settings map[string]string

// valueSettings take a value; boolSettings are switches. Every other
// "disable-…" switch is read too (U5: every --disable* must match).
var (
	valueSettings = []string{"cluster-cidr", "service-cidr", "cluster-dns", "cluster-domain", "flannel-backend", "disable"}
	boolSettings  = []string{"secrets-encryption"}
)

// listSettings take several values (comma lists, repeats, YAML lists):
// disable's are a set (sorted); the CIDRs' order matters (dual-stack's
// first family is the primary), so it's kept.
var listSettings = []string{"disable", "cluster-cidr", "service-cidr"}

func allowed(name string) bool {
	return slices.Contains(valueSettings, name) || slices.Contains(boolSettings, name) ||
		(strings.HasPrefix(name, "disable-") && len(name) > len("disable-"))
}

func takesValue(name string) bool { return slices.Contains(valueSettings, name) }

// String is the settings as one line: "name=value" pairs, sorted, space
// separated ("disable=servicelb,traefik flannel-backend=none …").
func (s Settings) String() string {
	names := make([]string, 0, len(s))
	for n := range s {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n + "=" + s[n]
	}
	return strings.Join(parts, " ")
}

// apply takes one source's name/value pairs (a config file, or the
// command line) as K3s does: within the source a list setting gathers
// every value; across sources the later one replaces, unless its name
// ends in "+", which appends. Names off the allowlist are dropped, and
// a switch that's off is the same as one not set.
func (s Settings) apply(pairs [][2]string) {
	type entry struct {
		vals   []string
		append bool
	}
	got := map[string]*entry{}
	var order []string
	for _, p := range pairs {
		name, plus := strings.CutSuffix(p[0], "+")
		if !allowed(name) {
			continue
		}
		e := got[name]
		if e == nil {
			e = &entry{}
			got[name] = e
			order = append(order, name)
		}
		e.append = e.append || plus
		e.vals = append(e.vals, p[1])
	}
	for _, name := range order {
		e := got[name]
		switch {
		case slices.Contains(listSettings, name):
			var vals []string
			if e.append && s[name] != "" {
				vals = strings.Split(s[name], ",")
			}
			for _, v := range e.vals {
				for _, item := range strings.Split(v, ",") {
					if item = strings.TrimSpace(item); item != "" && !slices.Contains(vals, item) {
						vals = append(vals, item)
					}
				}
			}
			if name == "disable" {
				sort.Strings(vals)
			}
			s[name] = strings.Join(vals, ",")
			if s[name] == "" {
				delete(s, name)
			}
		case takesValue(name):
			s[name] = e.vals[len(e.vals)-1]
		default: // a switch
			switch v := strings.ToLower(e.vals[len(e.vals)-1]); v {
			case "", "true":
				s[name] = "true"
			default:
				delete(s, name)
			}
		}
	}
}

// unitDropins are systemd's overrides of K3s's unit.
const unitDropins = "/etc/systemd/system/k3s.service.d"

// serverSettings reads the settings from config.yaml, then
// config.yaml.d/*.yaml in name order, then the unit's ExecStart (the
// command line last, as in K3s). A drop-in that replaces ExecStart is
// refused rather than read past: the settings would look complete and
// not be.
func (h Host) serverSettings() (Settings, error) {
	s := Settings{}
	files := []string{h.path(configFile)}
	drop, _ := filepath.Glob(filepath.Join(h.path(configDir), "*.yaml"))
	sort.Strings(drop)
	files = append(files, drop...)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		s.apply(parseConfig(string(b)))
	}
	overrides, _ := filepath.Glob(filepath.Join(h.path(unitDropins), "*.conf"))
	for _, f := range overrides {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "ExecStart=") {
				return nil, fmt.Errorf("a systemd drop-in (%s) changes how K3s starts: its settings can't be read, so they aren't reported", filepath.Base(f))
			}
		}
	}
	unit, err := os.ReadFile(h.path(serverUnit))
	if err != nil {
		return nil, fmt.Errorf("read the cluster's unit: %w", err)
	}
	args := execStart(string(unit))
	if len(args) < 2 || args[1] != "server" {
		return nil, errors.New("the cluster's unit doesn't start a server")
	}
	s.apply(parseFlags(args[2:]))
	return s, nil
}

// execStart is the unit's ExecStart command line, split as systemd
// would (continuation lines joined; single and double quotes).
func execStart(unit string) []string {
	lines := strings.Split(strings.ReplaceAll(unit, "\r\n", "\n"), "\n")
	var cmd strings.Builder
	in := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if !in {
			v, ok := strings.CutPrefix(t, "ExecStart=")
			if !ok || v == "" {
				continue
			}
			in, t = true, v
		}
		cont := strings.HasSuffix(t, `\`)
		cmd.WriteString(strings.TrimSuffix(t, `\`))
		cmd.WriteByte(' ')
		if !cont {
			break
		}
	}
	return splitWords(cmd.String())
}

// splitWords splits a command line on blanks, honouring quotes and
// backslash escapes.
func splitWords(s string) []string {
	var words []string
	var w strings.Builder
	has := false
	var quote rune
	esc := false
	for _, r := range s {
		switch {
		case esc:
			w.WriteRune(r)
			esc = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				w.WriteRune(r)
			}
		case r == '\\':
			esc, has = true, true
		case quote == '"':
			if r == '"' {
				quote = 0
			} else {
				w.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, has = r, true
		case r == ' ' || r == '\t':
			if has {
				words = append(words, w.String())
				w.Reset()
				has = false
			}
		default:
			w.WriteRune(r)
			has = true
		}
	}
	if has {
		words = append(words, w.String())
	}
	return words
}

// parseFlags reads "--name=value", "--name value" and "--switch" into
// name/value pairs. A switch takes "=false" only: "--switch false" is two
// words to K3s too. A flag whose arity isn't known takes the next word
// as its value when that word isn't a flag, so "--token X" never leaves
// X behind as a word read as something else.
func parseFlags(args []string) [][2]string {
	var out [][2]string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name := strings.TrimLeft(a, "-")
		if n, v, ok := strings.Cut(name, "="); ok {
			out = append(out, [2]string{n, v})
			continue
		}
		switchOnly := slices.Contains(boolSettings, name) || (strings.HasPrefix(name, "disable-") && !takesValue(name))
		if !switchOnly && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			out = append(out, [2]string{name, args[i+1]})
			i++
			continue
		}
		out = append(out, [2]string{name, ""})
	}
	return out
}

// parseConfig reads K3s's config.yaml: top-level "key: value" lines,
// flow lists ("[a, b]") and block lists ("- a" under a key). That is all
// K3s's config takes; anything else is skipped.
func parseConfig(doc string) [][2]string {
	var out [][2]string
	key := ""
	for _, raw := range strings.Split(strings.ReplaceAll(doc, "\r\n", "\n"), "\n") {
		line := stripComment(raw)
		t := strings.TrimSpace(line)
		if t == "" || t == "---" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(t, "- ") || t == "-" {
			if item, ok := strings.CutPrefix(t, "-"); ok && key != "" {
				out = append(out, [2]string{key, unquote(strings.TrimSpace(item))})
			}
			continue
		}
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			key = ""
			continue
		}
		key = unquote(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch {
		case v == "":
			// A block list follows (or a block scalar, whose lines are
			// read as nothing).
		case v == "|" || v == ">" || strings.HasPrefix(v, "|-") || strings.HasPrefix(v, ">-"):
			key = "" // a block scalar: its lines are no list items
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			for _, item := range strings.Split(v[1:len(v)-1], ",") {
				if item = unquote(strings.TrimSpace(item)); item != "" {
					out = append(out, [2]string{key, item})
				}
			}
		default:
			out = append(out, [2]string{key, unquote(v)})
		}
	}
	return out
}

// stripComment drops a "#" comment that isn't inside quotes.
func stripComment(line string) string {
	var quote rune
	for i, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return line[:i]
		}
	}
	return line
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		return v[1 : len(v)-1]
	}
	return v
}
