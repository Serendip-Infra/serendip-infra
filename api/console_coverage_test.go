package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The console coverage check (spec 035 item 26): every route is called
// somewhere in ui/src, or listed in ui/console-omissions.json with a reason.
//
// It reads the console's source, not a running console. It understands the
// ways the console writes a request (callers, props and request objects
// below) and follows consts and one-line path functions. A request written
// some new way is reported as missing: teach it here, don't list it as left
// out.

// callers are the functions that send a request to a path: which methods
// (none when it's the first argument), where the path is among their
// arguments, and what they add to it.
var callers = map[string]struct {
	methods []string
	path    int
	adds    string
}{
	"apiFetch":        {path: 1},
	"setupFetch":      {path: 1},
	"apiSend":         {methods: []string{"POST"}},
	"apiDocument":     {methods: []string{"GET"}},
	"apiList":         {methods: []string{"GET"}},
	"apiPage":         {methods: []string{"GET"}},
	"apiStream":       {methods: []string{"GET"}},
	"putSpec":         {methods: []string{"GET", "PUT"}},
	"get":             {methods: []string{"GET"}},
	"readPage":        {methods: []string{"GET"}},
	"useQuery":        {methods: []string{"GET"}},
	"useRunningLines": {methods: []string{"GET"}},
	"useStoredLines":  {methods: []string{"GET"}, adds: "/search"},
	".run":            {methods: []string{"POST"}}, // useWrite's, with a method first, or a POST
}

// props are the components that send a request to their path. DeleteConfirm
// may be given its target's kind instead.
var props = map[string][]string{
	"DeleteConfirm": {"DELETE"},
	"NameForm":      {"GET", "PUT"},
	"LogSearch":     {"GET"},
	"ChatAction":    {"POST"},
}

// chosen are the console's requests with a word picked while it runs, and
// every word it may be.
var chosen = map[string][]string{
	"POST /v1/approvals/{}/{}":                {"approve", "reject"},
	"POST /v1/deployments/{}/terminals/{}/{}": {"input", "size"},
	"POST /v1/nodes/{}/{}":                    {"cordon", "uncordon"},
	"POST /v1/people/{}/{}":                   {"block", "unblock", "signOut"},
	"POST /v1/templates/{}/{}":                {"create", "preview"},
}

type sourceFile struct{ name, text string }

type console struct {
	files []sourceFile
	calls map[string]string // "GET /v1/projects/{}" to where it's called
}

var (
	callRE    = regexp.MustCompile(`(\.run|\b[A-Za-z]+)(<)?`)
	requestRE = regexp.MustCompile(`method: ([^,{}]+), path\b`)
	tagRE     = regexp.MustCompile(`<([A-Z]\w*)`)
	propRE    = regexp.MustCompile(`\s(path|url)=(\{|")`)
	targetRE  = regexp.MustCompile(`<DeleteConfirm\s+target=\{\{ kind: "(\w+)"`)
	paramRE   = regexp.MustCompile(`\{[^}]*\}`)
	methodRE  = regexp.MustCompile(`"(GET|POST|PUT|DELETE)"`)
	identRE   = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	applyRE   = regexp.MustCompile(`^([A-Za-z_]\w*)\(`)
)

func readConsole(t *testing.T) *console {
	t.Helper()
	sources := map[string]string{}
	err := filepath.WalkDir("../ui/src", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".ts") && !strings.HasSuffix(p, ".tsx") ||
			strings.Contains(d.Name(), ".test.") || strings.HasPrefix(d.Name(), "test-") {
			return err
		}
		b, err := os.ReadFile(p)
		sources[strings.TrimPrefix(filepath.ToSlash(p), "../")] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return newConsole(sources)
}

func newConsole(sources map[string]string) *console {
	c := &console{calls: map[string]string{}}
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		c.files = append(c.files, sourceFile{name, withoutComments(sources[name])})
	}
	c.scan()
	return c
}

func (c *console) scan() {
	for _, f := range c.files {
		for _, m := range callRE.FindAllStringSubmatchIndex(f.text, -1) {
			name, open := f.text[m[2]:m[3]], m[3]
			known, ok := callers[name]
			if !ok && name != ".run" {
				continue
			}
			if m[4] >= 0 {
				open = skip(f.text, open)
			}
			if open >= len(f.text) || f.text[open] != '(' {
				continue
			}
			args := split(f.text[open+1:skip(f.text, open)-1], ',')
			methods := known.methods
			if name == ".run" {
				if ms := c.methods(f, m[0], args[0]); ms != nil {
					methods, known.path = ms, 1
				}
			} else if methods == nil {
				methods = c.methods(f, m[0], args[0])
			}
			if len(args) > known.path {
				c.add(f, m[0], methods, args[known.path], known.adds)
			}
		}
		for _, m := range requestRE.FindAllStringSubmatchIndex(f.text, -1) {
			if before := f.text[:m[0]]; strings.HasPrefix(before[strings.LastIndex(before, "<")+1:], "ApiEquivalent ") {
				continue // shown, not sent
			}
			expr := "path"
			if strings.HasPrefix(f.text[m[1]:], ":") {
				expr = split(f.text[m[1]+1:closing(f.text, m[1])], ',')[0]
			}
			c.add(f, m[0], c.methods(f, m[0], f.text[m[2]:m[3]]), expr, "")
		}
		for _, m := range propRE.FindAllStringSubmatchIndex(f.text, -1) {
			tags := tagRE.FindAllStringSubmatch(f.text[:m[0]], -1)
			if len(tags) == 0 {
				continue
			}
			expr := f.text[m[4]:skip(f.text, m[4])]
			if f.text[m[4]] == '{' {
				expr = f.text[m[4]+1 : skip(f.text, m[4])-1]
			}
			c.add(f, m[0], props[tags[len(tags)-1][1]], expr, "")
		}
		for _, m := range targetRE.FindAllStringSubmatchIndex(f.text, -1) {
			tag := f.text[m[0]:]
			if tag = tag[:strings.Index(tag, "/>")]; propRE.MatchString(tag) {
				continue
			}
			// The dialog knows these kinds' addresses itself.
			_, _, known := c.constant(f, 0, "kindPaths")
			if p := regexp.MustCompile(`\b` + f.text[m[2]:m[3]] + `: ("[\w-]+")`).FindStringSubmatch(known); p != nil {
				c.add(f, m[0], []string{"DELETE"}, `"/v1/`+strings.Trim(p[1], `"`)+`/{}"`, "")
			}
		}
	}
}

// methods is the methods expr names, itself or as a const.
func (c *console) methods(f sourceFile, at int, expr string) []string {
	if strings.TrimSpace(expr) == "method" {
		_, _, expr = c.constant(f, at, "method")
	}
	var out []string
	for _, m := range methodRE.FindAllStringSubmatch(expr, -1) {
		out = append(out, m[1])
	}
	return out
}

func (c *console) add(f sourceFile, at int, methods []string, expr, more string) {
	for _, p := range c.paths(f, at, expr, 0) {
		p, _, _ = strings.Cut(p, "?")
		if !strings.HasPrefix(p, "/v1/") {
			continue
		}
		p = paramRE.ReplaceAllString(p+more, "{}")
		for _, m := range methods {
			c.calls[m+" "+p] = fmt.Sprintf("%s:%d", f.name, 1+strings.Count(f.text[:at], "\n"))
		}
	}
}

// paths is what expr may be, with {} for each part known only at run time.
func (c *console) paths(f sourceFile, at int, expr string, depth int) []string {
	expr = strings.TrimSpace(expr)
	if expr == "" || depth > 8 {
		return nil
	}
	if parts := split(expr, '?'); len(parts) == 2 {
		if arms := split(parts[1], ':'); len(arms) == 2 {
			return append(c.paths(f, at, arms[0], depth+1), c.paths(f, at, arms[1], depth+1)...)
		}
	}
	switch expr[0] {
	case '"':
		return []string{strings.Trim(expr, `"`)}
	case '(':
		if skip(expr, 0) == len(expr) {
			return c.paths(f, at, expr[1:len(expr)-1], depth+1)
		}
	case '`':
		out := []string{""}
		for i := 1; i < len(expr)-1; {
			next := []string{expr[i : i+1]}
			if strings.HasPrefix(expr[i:], "${") {
				end := skip(expr, i+1)
				inner := expr[i+2 : end-1]
				next = nil
				for _, p := range c.paths(f, at, inner, depth+1) {
					if strings.HasPrefix(p, "/v1/") {
						next = append(next, p)
					}
				}
				if next == nil {
					next = []string{""} // a query, after a path's last word
					if strings.HasSuffix(out[0], "/") {
						next = []string{"{}"}
					}
				}
				i = end
			} else {
				i++
			}
			var grown []string
			for _, o := range out {
				for _, n := range next {
					grown = append(grown, o+n)
				}
			}
			out = grown
		}
		return out
	}
	name := expr
	if m := applyRE.FindStringSubmatch(expr); m != nil {
		name = m[1]
	}
	if !identRE.MatchString(name) {
		return nil
	}
	in, start, value := c.constant(f, at, name)
	if value == "" {
		return nil
	}
	if name != expr {
		_, value, _ = strings.Cut(value, "=>")
	}
	return c.paths(in, start, value, depth+1)
}

// constant is name's value: the last const before at, or another file's
// export.
func (c *console) constant(f sourceFile, at int, name string) (sourceFile, int, string) {
	re := regexp.MustCompile(`\bconst ` + name + `(: [^=]+)? = `)
	value := func(f sourceFile, m []int) (sourceFile, int, string) {
		end := m[1]
		for end < len(f.text) && !strings.ContainsRune(";,", rune(f.text[end])) {
			end = skip(f.text, end)
		}
		return f, m[0], f.text[m[1]:min(end, len(f.text))]
	}
	if all := re.FindAllStringIndex(f.text[:at], -1); all != nil {
		return value(f, all[len(all)-1])
	}
	re = regexp.MustCompile(`(?m)^(?:export )?const ` + name + ` = `)
	for _, o := range c.files {
		if m := re.FindStringIndex(o.text); m != nil {
			return value(o, m)
		}
	}
	return f, 0, ""
}

// skip is the index after what starts at i: a string, a bracketed group, or
// one character.
func skip(s string, i int) int {
	switch s[i] {
	case '"':
		if n := strings.IndexAny(s[i+1:], "\"\n"); n >= 0 {
			return i + n + 2
		}
	case '`':
		for j := i + 1; j < len(s); {
			switch {
			case s[j] == '`':
				return j + 1
			case s[j] == '\\':
				j += 2
			case strings.HasPrefix(s[j:], "${"):
				j = skip(s, j+1)
			default:
				j++
			}
		}
		return len(s)
	case '(', '[', '{':
		return closing(s, i+1) + 1
	case '<':
		for j, deep := i, 0; j < len(s); j++ {
			if s[j] == '<' {
				deep++
			} else if s[j] == '>' && s[j-1] != '=' {
				if deep--; deep == 0 {
					return j + 1
				}
			}
		}
	}
	return i + 1
}

// closing is the index of the bracket that closes the group i is in.
func closing(s string, i int) int {
	for i < len(s) && !strings.ContainsRune(")]}", rune(s[i])) {
		i = skip(s, i)
	}
	return min(i, len(s)-1)
}

// split cuts s at each sep outside strings and brackets; ?. and ?? aren't
// a ?.
func split(s string, sep byte) []string {
	var out []string
	from := 0
	for i := 0; i < len(s); {
		if sep == '?' && (strings.HasPrefix(s[i:], "?.") || strings.HasPrefix(s[i:], "??")) {
			i += 2
			continue
		}
		if s[i] == sep {
			out = append(out, s[from:i])
			from = i + 1
		}
		i = skip(s, i)
	}
	return append(out, s[min(from, len(s)):])
}

// withoutComments blanks comments, keeping line numbers.
func withoutComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		end := i + 1
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			if n := strings.Index(s[i:], "*/"); n >= 0 {
				end = i + n + 2
				b.WriteString(strings.Repeat("\n", strings.Count(s[i:end], "\n")))
				i = end
				continue
			}
		case strings.HasPrefix(s[i:], "//") && (i == 0 || strings.ContainsRune(" \t\n", rune(s[i-1]))):
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n
				continue
			}
			return b.String()
		case s[i] == '"' || s[i] == '`':
			end = skip(s, i)
		}
		b.WriteString(s[i:end])
		i = end
	}
	return b.String()
}

// omission is an entry of ui/console-omissions.json.
type omission struct {
	Reason     string   `json:"reason"`
	Operations []string `json:"operations"`
}

func readOmissions(t *testing.T) []omission {
	t.Helper()
	f, err := os.Open("../ui/console-omissions.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	var out []omission
	if err := d.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// coverageErrors checks every route is called by the console or left out
// with a reason, and never both.
func coverageErrors(table map[string]rule, c *console, left []omission) []string {
	called, errs := c.routes(table)
	listed := map[string]bool{}
	for _, o := range left {
		if strings.TrimSpace(o.Reason) == "" {
			errs = append(errs, fmt.Sprintf("%q are left out without a reason", o.Operations))
		}
		for _, r := range o.Operations {
			if _, ok := table[r]; !ok {
				errs = append(errs, r+" is left out, but the API doesn't have it")
			}
			if listed[r] {
				errs = append(errs, r+" is left out twice")
			}
			if called[r] != "" {
				errs = append(errs, r+" is left out, but "+called[r]+" calls it")
			}
			listed[r] = true
		}
	}
	for _, r := range slices.Sorted(maps.Keys(table)) {
		if called[r] == "" && !listed[r] {
			errs = append(errs, r+" isn't called in ui/src: put it in the console, or in ui/console-omissions.json with a reason")
		}
	}
	return errs
}

func TestConsoleCoversEveryRoute(t *testing.T) {
	for _, e := range coverageErrors(routeTable(), readConsole(t), readOmissions(t)) {
		t.Error(e)
	}
}

func TestConsoleCoverageCatches(t *testing.T) {
	c, left := readConsole(t), readOmissions(t)
	notCalled := func(r string) string {
		return r + " isn't called in ui/src: put it in the console, or in ui/console-omissions.json with a reason"
	}
	tests := []struct {
		name  string
		plant func(table map[string]rule, left []omission) []omission
		want  string
	}{
		{"a new route", func(table map[string]rule, left []omission) []omission {
			table["GET /v1/unmapped"] = rule{authOnly: true}
			return left
		}, notCalled("GET /v1/unmapped")},
		{"a new method on a path the console reads", func(table map[string]rule, left []omission) []omission {
			table["PUT /v1/readiness"] = rule{authOnly: true}
			return left
		}, notCalled("PUT /v1/readiness")},
		{"a new word beside an ID", func(table map[string]rule, left []omission) []omission {
			table["GET /v1/projects/summary"] = rule{authOnly: true}
			return left
		}, notCalled("GET /v1/projects/summary")},
		{"a new action on a machine", func(table map[string]rule, left []omission) []omission {
			table["POST /v1/nodes/{id}/restart"] = rule{authOnly: true}
			return left
		}, notCalled("POST /v1/nodes/{id}/restart")},
		{"an entry the console now calls", func(_ map[string]rule, left []omission) []omission {
			return append(left, omission{"why", []string{"GET /v1/readiness"}})
		}, "GET /v1/readiness is left out, but " + c.calls["GET /v1/readiness"] + " calls it"},
		{"an entry for a route that's gone", func(_ map[string]rule, left []omission) []omission {
			return append(left, omission{"why", []string{"GET /v1/gone"}})
		}, "GET /v1/gone is left out, but the API doesn't have it"},
		{"an entry with no reason", func(table map[string]rule, left []omission) []omission {
			table["GET /v1/unmapped"] = rule{authOnly: true}
			return append(left, omission{" ", []string{"GET /v1/unmapped"}})
		}, `["GET /v1/unmapped"] are left out without a reason`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			table := routeTable()
			got := coverageErrors(table, c, tt.plant(table, slices.Clone(left)))
			if !slices.Equal(got, []string{tt.want}) {
				t.Errorf("errors = %q, want only %q", got, tt.want)
			}
		})
	}
}

// What counts as a request, and what doesn't.
func TestConsoleScan(t *testing.T) {
	tests := []struct {
		name, source string
		want         []string
	}{
		{"a call", "apiFetch<Map<A, B[]>>(\"GET\", `/v1/a/${enc(id)}/b?x=${y}`)", []string{"GET /v1/a/{}/b"}},
		{"a call over lines", "apiFetch(\n  \"PUT\",\n  \"/v1/a\",\n)", []string{"PUT /v1/a"}},
		{"a const and a query after it", "const path = `/v1/a${q ? `?${q}` : \"\"}`;\napiList(path, s)", []string{"GET /v1/a"}},
		{"a path function", "const one = (id: string) => `/v1/a/${id}`;\napiSend(`${one(x)}/close`, {})", []string{"POST /v1/a/{}/close"}},
		{"either of two", "w.run(\"POST\", x?.y ? \"/v1/a\" : \"/v1/b\", body)", []string{"POST /v1/a", "POST /v1/b"}},
		{"a request to confirm", "<ActionConfirm request={{ method: \"POST\", path: \"/v1/a\", body }}>", []string{"POST /v1/a"}},
		{"a delete by path", "<DeleteConfirm target={{ kind: \"X\", id }} path={`/v1/a/${id}`} />", []string{"DELETE /v1/a/{}"}},
		{"a delete by kind", "const kindPaths = {\n  X: \"xs\",\n};\n<DeleteConfirm target={{ kind: \"X\", id }} />", []string{"DELETE /v1/xs/{}"}},
		{"only shown", "<ApiEquivalent request={{ method: \"GET\", path: \"/v1/a\" }} />", nil},
		{"a comment", "// apiList(\"/v1/a\")\n/* apiList(\"/v1/b\") */", nil},
		{"an address of the console", "navigate(\"/v1/a\")", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slices.Sorted(maps.Keys(newConsole(map[string]string{"a.tsx": tt.source}).calls))
			if !slices.Equal(got, tt.want) {
				t.Errorf("calls = %q, want %q", got, tt.want)
			}
		})
	}
}

// routes is the table's routes the console calls, and where. A route with
// the console's own words wins over one with a parameter there, as in the
// server: /v1/secrets/status isn't a Secret.
func (c *console) routes(table map[string]rule) (called map[string]string, errs []string) {
	called = map[string]string{}
	calls := maps.Clone(c.calls)
	for r, words := range chosen {
		where, ok := calls[r]
		if !ok {
			errs = append(errs, "chosen lists "+r+", which the console doesn't send")
		}
		for _, w := range words {
			calls[strings.TrimSuffix(r, "{}")+w] = where
		}
	}
	for r, where := range calls {
		best := ""
		for t := range table {
			if fits(t, r) && (best == "" || fits(best, paramRE.ReplaceAllString(t, "{}"))) {
				best = t
			}
		}
		if best != "" {
			called[best] = where
		}
	}
	return called, errs
}

// fits says whether the request r may be the route: a part only known at
// run time fits a parameter, never a word.
func fits(route, r string) bool {
	return slices.EqualFunc(strings.Split(route, "/"), strings.Split(r, "/"), func(a, b string) bool {
		return a == b || strings.HasPrefix(a, "{")
	})
}
