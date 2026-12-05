package api

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Masking classes (specs/029-ai-diagnosis plan decision 19): besides
// Secret values, emails, public IP addresses and tokens of well-known
// shapes are masked before anything reaches a runner, each unless an
// Owner at "/" turns it off (AISettings).
//
// Candidates are found by literal and byte scans (an "@", a run of
// address characters, a token's prefix) and only they are checked:
// net/netip for addresses, hand-written matchers for tokens, and an
// anchored standard-library pattern for an email's domain and a key
// block. Every scan is linear in the text: a candidate inside a run an
// earlier one already read is skipped, and a key block's END line is
// looked up once. An unanchored pattern would run its automaton at every
// byte (T022's benchmark: about 25 times slower), and a lazy one per
// candidate is quadratic.
//
// They run over raw text and over JSON answers alike, so a match never
// starts inside a JSON escape (the "n" of "\n", the digits of "<"),
// a key block never runs past a JSON string's end, and the labels hold
// nothing JSON must escape.

const (
	maskedEmail = "[email]"
	maskedIP    = "[ip]"
	maskedToken = "[token]"
	// classHoldBack bounds, in bytes, what a stream holds back for a
	// class match still being written (runMask.cut).
	classHoldBack = 512
	// keyHoldBack bounds how far a private-key block reaches, and how far
	// back an unfinished one still holds a stream: a 4096-bit RSA key's
	// PEM is about 3.3 KiB.
	keyHoldBack = 8 << 10
	// maxDomainLen bounds an email's domain (RFC 1035: 255).
	maxDomainLen = 255
	// maxKeyHeader bounds a private-key block's BEGIN line.
	maxKeyHeader = 80
)

var (
	// emailDomainRE is conservative: a dotted domain ending in letters,
	// so a path's "@" ("pkg@v1.2.3", "/data/a@b/x") isn't an email.
	emailDomainRE = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	// keyHeaderRE is a private-key block's BEGIN line, at a candidate.
	keyHeaderRE = regexp.MustCompile(`^-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	// keyEndRE is a private-key block's whole END line.
	keyEndRE = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	// keyBodyRE is a block's base64 lines, raw or JSON-escaped, for a
	// block with no END line in reach.
	keyBodyRE = regexp.MustCompile(`^(?:(?:\s|\\[nr])*[A-Za-z0-9+/=]{16,})*`)
	// cgnat is the shared address space (RFC 6598), kept like a private
	// range.
	cgnat = netip.MustParsePrefix("100.64.0.0/10")
)

// maskClasses masks s with the classes switched on: tokens first (a JWT
// or a key block can hold anything), then emails, then IP addresses
// (IPv6 first: it may end in a dotted quad).
func maskClasses(c resource.AIMaskClasses, s string) string {
	if c.Tokens {
		s = replaceSpans(s, tokenSpans(s))
	}
	if c.Emails {
		s = replaceSpans(s, emailSpans(s))
	}
	if c.PublicIPs {
		s = replaceSpans(s, ipSpans(s, true))
		s = replaceSpans(s, ipSpans(s, false))
	}
	return s
}

// span is text to replace with label.
type span struct {
	start, end int
	label      string
}

// replaceSpans replaces spans, in order and not overlapping, in s.
func replaceSpans(s string, spans []span) string {
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range spans {
		b.WriteString(s[last:sp.start])
		b.WriteString(sp.label)
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

// Token kinds, each with its own matcher.
const (
	tokJWT = iota
	tokBearer
	tokAWS
	tokRun // a literal prefix, then a run of its characters
	tokKey
	tokKinds
)

// tokenPrefix is a literal a token starts with. For tokRun, the run's
// characters and its least length follow.
type tokenPrefix struct {
	lit  string
	kind int
	run  *[256]bool
	min  int
}

var (
	b64url    = charSet("A-Za-z0-9", "-_")
	alnum     = charSet("A-Za-z0-9", "")
	alnumU    = charSet("A-Za-z0-9", "_")
	alnumUD   = charSet("A-Za-z0-9", "_-")
	alnumD    = charSet("A-Za-z0-9", "-")
	bearerVal = charSet("A-Za-z0-9", "._~+/=-")
	upperNum  = charSet("A-Z0-9", "")

	tokenPrefixes = []tokenPrefix{
		{lit: "eyJ", kind: tokJWT},
		{lit: "bearer", kind: tokBearer}, // found in the lowered text
		{lit: "AKIA", kind: tokAWS}, {lit: "ASIA", kind: tokAWS},
		{lit: "ghp_", kind: tokRun, run: &alnum, min: 36}, {lit: "gho_", kind: tokRun, run: &alnum, min: 36},
		{lit: "ghu_", kind: tokRun, run: &alnum, min: 36}, {lit: "ghs_", kind: tokRun, run: &alnum, min: 36},
		{lit: "ghr_", kind: tokRun, run: &alnum, min: 36},
		{lit: "github_pat_", kind: tokRun, run: &alnumU, min: 22},
		{lit: "glpat-", kind: tokRun, run: &alnumUD, min: 20},
		{lit: "xoxa-", kind: tokRun, run: &alnumD, min: 10}, {lit: "xoxb-", kind: tokRun, run: &alnumD, min: 10},
		{lit: "xoxp-", kind: tokRun, run: &alnumD, min: 10}, {lit: "xoxr-", kind: tokRun, run: &alnumD, min: 10},
		{lit: "-----BEGIN", kind: tokKey},
	}
)

// charSet is a byte table of the ranges ("A-Z") and the extra bytes.
func charSet(ranges, extra string) (t [256]bool) {
	for i := 0; i+2 < len(ranges); i += 3 {
		for c := ranges[i]; c <= ranges[i+2]; c++ {
			t[c] = true
		}
	}
	for i := 0; i < len(extra); i++ {
		t[extra[i]] = true
	}
	return t
}

// runEnd is where the run of set's bytes from i ends.
func runEnd(s string, i int, set *[256]bool) int {
	for i < len(s) && set[s[i]] {
		i++
	}
	return i
}

// asciiLower lowers ASCII letters only, so every index stays the same.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// mayHoldToken says whether s holds a token's start (a stream's tail).
func mayHoldToken(s string) bool {
	lower := asciiLower(s)
	for _, p := range tokenPrefixes {
		in := s
		if p.kind == tokBearer {
			in = lower
		}
		if strings.Contains(in, p.lit) {
			return true
		}
	}
	return false
}

type tokenCandidate struct{ at, p int }

// tokenSpans finds tokens: each prefix's places, then its matcher there.
// skip[kind] is where the run the kind's last candidate read ends: a
// later candidate of the kind inside it fails as that one did, or is
// inside its token.
func tokenSpans(s string) []span {
	var cands []tokenCandidate
	lower := ""
	for pi, p := range tokenPrefixes {
		in := s
		if p.kind == tokBearer {
			if lower == "" {
				lower = asciiLower(s)
			}
			in = lower
		}
		for i := 0; ; {
			j := strings.Index(in[i:], p.lit)
			if j < 0 {
				break
			}
			cands = append(cands, tokenCandidate{i + j, pi})
			i += j + len(p.lit)
		}
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortFunc(cands, func(a, b tokenCandidate) int { return a.at - b.at })
	var out []span
	var skip [tokKinds]int
	var ends []int // key blocks' END lines, found once
	endsRead := false
	last := 0
	for _, c := range cands {
		p := tokenPrefixes[c.p]
		if c.at < last || c.at < skip[p.kind] {
			continue
		}
		var sp span
		var ok bool
		switch p.kind {
		case tokJWT:
			sp, ok, skip[tokJWT] = jwtAt(s, c.at)
		case tokBearer:
			sp, ok = bearerAt(s, c.at)
		case tokAWS:
			sp, ok = awsAt(s, c.at)
		case tokRun:
			end := runEnd(s, c.at+len(p.lit), p.run)
			skip[tokRun] = end
			sp, ok = span{c.at, end, maskedToken}, end-c.at-len(p.lit) >= p.min &&
				boundaryBefore(s, c.at, isWord) && boundaryAfter(s, end, isWord)
		case tokKey:
			if !endsRead {
				for _, loc := range keyEndRE.FindAllStringIndex(s, -1) {
					ends = append(ends, loc[1])
				}
				endsRead = true
			}
			sp, ok = keyAt(s, c.at, ends)
		}
		if ok {
			out = append(out, sp)
			last = sp.end
		}
	}
	return out
}

// jwtAt matches eyJ<8+>.<8+>.<0+> in base64url at i; skip is where its
// first segment's run ends.
func jwtAt(s string, i int) (span, bool, int) {
	e1 := runEnd(s, i+3, &b64url)
	if e1-i-3 < 8 || e1 >= len(s) || s[e1] != '.' || !boundaryBefore(s, i, isWord) {
		return span{}, false, e1
	}
	e2 := runEnd(s, e1+1, &b64url)
	if e2-e1-1 < 8 || e2 >= len(s) || s[e2] != '.' {
		return span{}, false, e1
	}
	return span{i, runEnd(s, e2+1, &b64url), maskedToken}, true, e1
}

// bearerAt matches "bearer" (any case), whitespace (raw or a JSON escape),
// and a value of 8 or more; the word stays and the value is masked.
func bearerAt(s string, i int) (span, bool) {
	if !boundaryBefore(s, i, isWord) {
		return span{}, false
	}
	p := i + len("bearer")
	for p < len(s) {
		switch {
		case s[p] == ' ' || s[p] == '\t' || s[p] == '\r' || s[p] == '\n':
			p++
			continue
		case escapeLen(s, p) == 2 && (s[p+1] == 'n' || s[p+1] == 'r' || s[p+1] == 't'):
			p += 2
			continue
		}
		break
	}
	if p == i+len("bearer") {
		return span{}, false
	}
	end := runEnd(s, p, &bearerVal)
	return span{p, end, maskedToken}, end-p >= 8
}

// awsAt matches an AWS access key ID: AKIA or ASIA and 16 more.
func awsAt(s string, i int) (span, bool) {
	end := i + 20
	if end > len(s) || runEnd(s, i+4, &upperNum) < end || !boundaryBefore(s, i, isWord) || !boundaryAfter(s, end, isWord) {
		return span{}, false
	}
	return span{i, end, maskedToken}, true
}

// keyAt matches a private-key block: its BEGIN line, then to its END line
// when one is in reach and no JSON string ends first, else through the
// base64 lines that follow.
func keyAt(s string, i int, ends []int) (span, bool) {
	h := keyHeaderRE.FindStringIndex(s[i:min(len(s), i+maxKeyHeader)])
	if h == nil {
		return span{}, false
	}
	body := i + h[1]
	reach := min(len(s), i+keyHoldBack)
	if k, _ := slices.BinarySearch(ends, body+1); k < len(ends) && ends[k] <= reach && !quoteBetween(s, body, ends[k]) {
		return span{i, ends[k], maskedToken}, true
	}
	b := keyBodyRE.FindStringIndex(s[body:reach])
	return span{i, body + b[1], maskedToken}, true
}

// quoteBetween says whether s[from:to] holds an unescaped '"': the end
// of a JSON string.
func quoteBetween(s string, from, to int) bool {
	for i := from; i < to; i++ {
		if s[i] == '"' && !escaped(s, i) {
			return true
		}
	}
	return false
}

// isLocal says whether c may be in an email's local part.
func isLocal(c byte) bool {
	return isWord(c) || c == '.' || c == '%' || c == '+'
}

// emailSpans finds emails: each "@", the local part before it, and
// emailDomainRE after.
func emailSpans(s string) []span {
	var out []span
	last := 0
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '@')
		if j < 0 {
			return out
		}
		at := i + j
		i = at + 1
		start := at
		for start > last && isLocal(s[start-1]) {
			start--
		}
		start = pastEscape(s, start)
		if start >= at {
			continue
		}
		loc := emailDomainRE.FindStringIndex(s[at+1 : min(len(s), at+1+maxDomainLen)])
		if loc == nil {
			continue
		}
		end := at + 1 + loc[1]
		if !boundaryAfter(s, end, isAlnum) {
			continue
		}
		out = append(out, span{start, end, maskedEmail})
		last, i = end, end
	}
}

// v6Chars and v4Chars are the characters an address's run is made of.
var v6Chars, v4Chars = charSet("0-9a-fA-F", ":."), charSet("0-9", ".")

// ipSpans finds public addresses: runs of address characters (with two
// colons or more for IPv6, three dots for IPv4) that net/netip parses. It
// keeps private, loopback, link-local, unspecified, shared, multicast and
// broadcast addresses, and what only looks like an address: a version
// string ("v1.2.3.4", "1.2.3.4.5"), a time, a MAC address.
func ipSpans(s string, v6 bool) []span {
	in, sep, need := &v4Chars, byte('.'), 3
	if v6 {
		in, sep, need = &v6Chars, ':', 2
	}
	var out []span
	for i := 0; i < len(s); {
		if !in[s[i]] {
			i++
			continue
		}
		j, n := i, 0
		for j < len(s) && in[s[j]] {
			if s[j] == sep {
				n++
			}
			j++
		}
		if n >= need {
			if sp, ok := ipSpan(s, i, j); ok {
				out = append(out, sp)
			}
		}
		i = j
	}
	return out
}

// broadcast is IPv4's limited broadcast address.
var broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})

// ipSpan checks one run, s[start:end].
func ipSpan(s string, start, end int) (span, bool) {
	start = pastEscape(s, start)
	// A separator before the address ("ip:2001:db8::5", ".1.2.3.4" is
	// still a version's tail and fails below); "::" is the address's own.
	if start < end && s[start] == ':' && (start+1 >= end || s[start+1] != ':') {
		start++
	}
	if start >= end || !boundaryBefore(s, start, isAlnum) || !boundaryAfter(s, end, isAlnum) {
		return span{}, false
	}
	a, err := netip.ParseAddr(s[start:end])
	// A run may end in the sentence's period or a port's colon.
	for err != nil && end-start > 2 && (s[end-1] == '.' || s[end-1] == ':') {
		end--
		a, err = netip.ParseAddr(s[start:end])
	}
	if err != nil {
		return span{}, false
	}
	a = a.Unmap()
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || cgnat.Contains(a) ||
		a.IsMulticast() || a == broadcast {
		return span{}, false
	}
	return span{start, end, maskedIP}, true
}

// escaped says whether s[i] is the first character after an escaping
// backslash: an odd run of backslashes before it.
func escaped(s string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

// escapeLen is the length of the JSON escape starting at s[j] (2, or 6
// for \uXXXX), or 0 when s[j] doesn't start one: "\user" in
// "DOMAIN\user" isn't one.
func escapeLen(s string, j int) int {
	if j+1 >= len(s) || s[j] != '\\' || escaped(s, j) {
		return 0
	}
	switch s[j+1] {
	case 'n', 'r', 't', 'b', 'f', '/', '\\', '"':
		return 2
	case 'u':
		if j+6 <= len(s) && runEnd(s, j+2, &hexDigits) >= j+6 {
			return 6
		}
	}
	return 0
}

var hexDigits = charSet("0-9a-fA-F", "")

// pastEscape moves a match's start past a JSON escape it begins inside:
// "\n" or "<" just before the text.
func pastEscape(s string, i int) int {
	for k := 1; k <= 5 && i-k >= 0; k++ {
		if n := escapeLen(s, i-k); n > k {
			return min(i-k+n, len(s))
		}
	}
	return i
}

// boundaryBefore says whether a match may start at i: the text's start,
// a byte word doesn't take, or the end of a JSON escape ("\n", "<").
func boundaryBefore(s string, i int, word func(byte) bool) bool {
	if i == 0 || !word(s[i-1]) {
		return true
	}
	return i >= 2 && escapeLen(s, i-2) == 2 || i >= 6 && escapeLen(s, i-6) == 6
}

// boundaryAfter says whether a match may end at i.
func boundaryAfter(s string, i int, word func(byte) bool) bool {
	return i == len(s) || !word(s[i])
}

// isWord is a token's word: letters, digits, '_' and '-'.
func isWord(c byte) bool {
	return c == '_' || c == '-' || isAlnum(c)
}

// isAlnum is an address's or an email's end's word: "host-8.8.8.8" and
// "bob@example.com_old" are still masked.
func isAlnum(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// isRunByte is a byte a class match can hold: where a long run with no
// whitespace may be cut without splitting one.
func isRunByte(c byte) bool {
	return isLocal(c) || c == '@' || c == ':' || c == '/' || c == '=' || c == '~'
}

// classCut is how much of streamed text may be masked now as far as the
// classes go: all but the tail after the last whitespace (at most
// classHoldBack bytes, or keyHoldBack when it may begin a token, and in a
// long run never inside a word a match could hold), a "Bearer" whose value
// may still come, and an unfinished private-key block.
func classCut(c resource.AIMaskClasses, buf string) int {
	if c == (resource.AIMaskClasses{}) {
		return len(buf)
	}
	ws := strings.LastIndexAny(buf, " \t\r\n") + 1
	// A token can be longer than the usual bound (a JWT often is).
	limit := classHoldBack
	if c.Tokens && mayHoldToken(buf[ws:]) {
		limit = keyHoldBack
	}
	cut := ws
	if len(buf)-ws > limit {
		cut = len(buf) - limit
		for floor := max(ws, len(buf)-keyHoldBack); cut > floor && isRunByte(buf[cut-1]); {
			cut--
		}
	}
	if c.Tokens {
		// "Bearer " (or `"Bearer `, "Authorization:Bearer ") and its
		// value: hold from the word while no value has followed it.
		if w := lastWordBefore(buf, cut); strings.HasSuffix(asciiLower(w.text), "bearer") {
			if b := w.start + len(w.text) - len("bearer"); boundaryBefore(buf, b, isWord) {
				cut = min(cut, b)
			}
		}
		// A key block: held whole until its END line has come and the
		// cut is past it.
		if i := strings.LastIndex(buf, "-----BEGIN"); i >= 0 && i < cut && len(buf)-i <= keyHoldBack && !notKeyBlock(buf[i:]) {
			if end := keyEndRE.FindStringIndex(buf[i:]); end == nil || i+end[1] > cut {
				cut = i
			}
		}
	}
	return cut
}

type word struct {
	text  string
	start int
}

// lastWordBefore is the word just before position i, skipping the
// whitespace between.
func lastWordBefore(buf string, i int) word {
	end := i
	for end > 0 && isSpace(buf[end-1]) {
		end--
	}
	start := end
	for start > 0 && !isSpace(buf[start-1]) {
		start--
	}
	return word{buf[start:end], start}
}

// beginLineRE is a PEM block's whole BEGIN line.
var beginLineRE = regexp.MustCompile(`^-----BEGIN ([A-Z0-9 ]*)-----`)

// notKeyBlock says whether s begins a PEM block known not to be a private
// key (a certificate): its BEGIN line is complete and says so.
func notKeyBlock(s string) bool {
	m := beginLineRE.FindStringSubmatch(s)
	return m != nil && !strings.HasSuffix(m[1], "PRIVATE KEY")
}
