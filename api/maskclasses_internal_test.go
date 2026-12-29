package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// A JWT-shaped token (header {"alg":"HS256","typ":"JWT"}).
const testJWT = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"

// Each class masks its cases and keeps its near misses (plan decision
// 19, criterion 20).
func TestMaskClasses(t *testing.T) {
	all := resource.AllAIMaskClasses()
	for _, tt := range []struct{ in, want string }{
		// emails
		{"from bob.smith+x@example.co.uk failed", "from [email] failed"},
		{"to: <ops@corp.example.com>.", "to: <[email]>."},
		{"module golang.org/x/net@v0.33.0", "module golang.org/x/net@v0.33.0"}, // a version, not a domain
		{"/var/lib/data@2/x", "/var/lib/data@2/x"},                             // an @ in a path
		{"image@sha256:abcd", "image@sha256:abcd"},
		// public IPs
		{"client 203.0.113.7 refused", "client [ip] refused"},
		{"dial 8.8.8.8:53", "dial [ip]:53"},
		{"peer 2001:db8::1 gone", "peer [ip] gone"},
		{"mapped ::ffff:198.51.100.2 x", "mapped [ip] x"},
		{"pod 10.42.0.15 and 192.168.1.20", "pod 10.42.0.15 and 192.168.1.20"}, // private
		{"lo 127.0.0.1 ::1 fe80::1", "lo 127.0.0.1 ::1 fe80::1"},               // loopback, link-local
		{"cgnat 100.64.3.4 tailnet", "cgnat 100.64.3.4 tailnet"},               // shared
		{"0.0.0.0:8080", "0.0.0.0:8080"},
		{"version v1.2.3.4 and 1.2.3.4.5", "version v1.2.3.4 and 1.2.3.4.5"}, // a version's shape
		{"at 12:30:45 mac aa:bb:cc:dd:ee:ff", "at 12:30:45 mac aa:bb:cc:dd:ee:ff"},
		{"999.1.1.1 Foo::Bar std::vector", "999.1.1.1 Foo::Bar std::vector"},
		// tokens
		{"jwt " + testJWT + " end", "jwt [token] end"},
		{"Authorization: Bearer abc.DEF-123_456~xyz", "Authorization: Bearer [token]"},
		{"authorization: bearer abcdefgh12345678", "authorization: bearer [token]"},
		{"key AKIAIOSFODNN7EXAMPLE used", "key [token] used"},
		{"gh ghp_" + strings.Repeat("a1B2", 9) + " x", "gh [token] x"},
		{"github_pat_11ABCDEFG0123456789_abcdefghij", "[token]"},
		{"glpat-abcdefghij0123456789 slack xoxb-1234567890-abcdef", "[token] slack [token]"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA0Z3VS5JJcds3xfn\n-----END RSA PRIVATE KEY----- after", "[token] after"},
		{"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\nAQEAxyz0123456789abcd\ncut short", "[token]\ncut short"},
		{"BearerX token eyJ alone AKIA123", "BearerX token eyJ alone AKIA123"}, // shapes too short
		{"XAKIAIOSFODNN7EXAMPLE", "XAKIAIOSFODNN7EXAMPLE"},
		{"-----BEGIN PUBLIC KEY-----", "-----BEGIN PUBLIC KEY-----"},
	} {
		if got := maskClasses(all, tt.in); got != tt.want {
			t.Errorf("maskClasses(%q)\n = %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

// A class switched off passes its text through; the others still mask.
func TestMaskClassesOff(t *testing.T) {
	line := "bob@example.com from 203.0.113.7 with " + testJWT
	for _, tt := range []struct {
		c    resource.AIMaskClasses
		want string
	}{
		{resource.AllAIMaskClasses(), "[email] from [ip] with [token]"},
		{resource.AIMaskClasses{PublicIPs: true, Tokens: true}, "bob@example.com from [ip] with [token]"},
		{resource.AIMaskClasses{Emails: true, Tokens: true}, "[email] from 203.0.113.7 with [token]"},
		{resource.AIMaskClasses{Emails: true, PublicIPs: true}, "[email] from [ip] with " + testJWT},
		{resource.AIMaskClasses{}, line},
	} {
		if got := maskClasses(tt.c, line); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.c, got, tt.want)
		}
	}
}

// In a JSON answer a match never begins inside an escape, and the result
// is still JSON that decodes to the masked text.
func TestMaskClassesJSON(t *testing.T) {
	text := "line\nbob@example.com <ops@example.org>\t203.0.113.7\n" + testJWT + "\nAKIAIOSFODNN7EXAMPLE"
	b, _ := json.Marshal(map[string]string{"log": text}) // escapes <, > as \u003c, \u003e
	masked := maskClasses(resource.AllAIMaskClasses(), string(b))
	var got map[string]string
	if err := json.Unmarshal([]byte(masked), &got); err != nil {
		t.Fatalf("masked JSON %s: %v", masked, err)
	}
	want := "line\n[email] <[email]>\t[ip]\n[token]\n[token]"
	if got["log"] != want {
		t.Errorf("log = %q, want %q (masked %s)", got["log"], want, masked)
	}
}

// Secret values come first and have no switch; the classes follow.
func TestRunMaskSecretsThenClasses(t *testing.T) {
	m := newRunMask([]maskedValue{{name: "db", value: "hunter2-secret"}}, resource.AIMaskClasses{})
	if got := m.apply("pw hunter2-secret by bob@example.com"); got != "pw [secret: db] by bob@example.com" {
		t.Errorf("classes off: %q", got)
	}
	m = newRunMask([]maskedValue{{name: "db", value: "hunter2-secret"}}, resource.AllAIMaskClasses())
	if got := m.apply("pw hunter2-secret by bob@example.com"); got != "pw [secret: db] by [email]" {
		t.Errorf("classes on: %q", got)
	}
	if m.quotesSecret("by bob@example.com") || !m.quotesSecret("pw hunter2-secret") {
		t.Error("quotesSecret counts a class match, or misses a value")
	}
	if got := m.applyClasses("pw hunter2-secret by bob@example.com"); got != "pw hunter2-secret by [email]" {
		t.Errorf("applyClasses: %q", got)
	}
}

// A delta stream split anywhere inside an email, a JWT, a Bearer value or
// a key block never sends its start: what's sent, put together, is the
// whole text masked.
func TestRunMaskStreamClasses(t *testing.T) {
	m := newRunMask(nil, resource.AllAIMaskClasses())
	long := "eyJ" + strings.Repeat("a", 700) + "." + strings.Repeat("b", 300) + ".sig" // longer than classHoldBack
	key := "-----BEGIN EC PRIVATE KEY-----\nMHcCAQEEIBkg4LVWM9nuwNSk3yByxZpYRTBnVJk5\n-----END EC PRIVATE KEY-----"
	for _, text := range []string{
		"mail bob.smith@example.com now",
		"token " + testJWT + " done",
		"token " + long + " done",
		"Authorization: Bearer abcdefgh12345678 ok",
		"from 203.0.113.7 and 2001:db8::1 ok",
		"key " + key + " ok",
		"cert -----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUQ\n-----END CERTIFICATE----- ok",
	} {
		want := maskClasses(m.classes, text)
		for split := 1; split < len(text); split++ {
			var sent, held string
			for _, delta := range []string{text[:split], text[split:]} {
				buf := held + delta
				c := m.cut(buf)
				sent += m.apply(buf[:c])
				held = buf[c:]
			}
			sent += m.apply(held)
			if sent != want {
				t.Fatalf("split %d of %q:\n sent %q\n want %q", split, text, sent, want)
			}
		}
	}
}

// A certificate holds nothing back once its BEGIN line shows it isn't a
// key; a key's BEGIN line holds the stream.
func TestClassCutPEM(t *testing.T) {
	c := resource.AllAIMaskClasses()
	cert := "x -----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIUQ\nmore "
	if got := classCut(c, cert); got != len(cert) {
		t.Errorf("certificate: cut %d of %d", got, len(cert))
	}
	key := "x -----BEGIN RSA PRIVATE KEY-----\nMIIBszCCAVmgAwIBAgIUQ\nmore "
	if got := classCut(c, key); got != 2 {
		t.Errorf("key: cut %d, want 2", got)
	}
}

// benchLog is 16 KiB of log lines, one in eight carrying an email, a
// public IP or a token, the rest private addresses and timestamps.
func benchLog() string {
	lines := []string{
		`2026-12-03T13:41:00.123Z INFO request served path=/v1/orders status=200 client=10.42.0.15 latency=12ms`,
		`2026-12-03T13:41:00.456Z WARN retrying dial tcp 192.168.1.20:5432: connection refused attempt=3`,
		`2026-12-03T13:41:01.001Z INFO cache hit key=orders:1234 node=k3s-node-1 version=v1.31.4`,
		`2026-12-03T13:41:01.002Z ERROR login failed for bob.smith@example.com from 203.0.113.7`,
		`2026-12-03T13:41:01.010Z DEBUG upstream auth header Bearer ` + testJWT,
		`2026-12-03T13:41:01.020Z INFO healthz ok pod=orders-7d9f8b6c5-x2x4z ip=10.42.1.7`,
		`2026-12-03T13:41:01.030Z INFO GC pause 1.2ms heap=34MiB goroutines=118`,
		`2026-12-03T13:41:01.040Z INFO {"msg":"served","path":"/api/items","dur_ms":4,"peer":"fe80::1"}`,
	}
	var b strings.Builder
	for i := 0; b.Len() < 16<<10; i++ {
		b.WriteString(lines[i%len(lines)])
		b.WriteByte('\n')
	}
	return b.String()[:16<<10]
}

// The cost of the classes over one read's worth of text (plan decision
// 19), and of a Secret mask alone for comparison.
func BenchmarkMask(b *testing.B) {
	text := benchLog()
	vals := []maskedValue{{"db", "hunter2-secret"}, {"api", "tok-123456789"}}
	for _, bc := range []struct {
		name    string
		classes resource.AIMaskClasses
	}{
		{"secrets", resource.AIMaskClasses{}},
		{"secrets+classes", resource.AllAIMaskClasses()},
	} {
		m := newRunMask(vals, bc.classes)
		b.Run(bc.name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			for b.Loop() {
				_ = m.apply(text)
			}
		})
	}
}

// The review's cases (T022): addresses and emails beside "-", "_" and a
// separator, a backslash that isn't a JSON escape, any case of Bearer, a
// JSON-escaped newline after it, a key block that would cross a JSON
// string's end, a token longer than any window, and multicast kept.
func TestMaskClassesEdges(t *testing.T) {
	all := resource.AllAIMaskClasses()
	longJWT := "eyJ" + strings.Repeat("a", 21<<10) + ".eyJ" + strings.Repeat("b", 100) + ".sig"
	for _, tt := range []struct{ in, want string }{
		{"ip:2001:4860:4860::8888 x", "ip:[ip] x"},
		{"from:2001:db8::1", "from:[ip]"},
		{"host-8.8.8.8 ip_8.8.8.8", "host-[ip] ip_[ip]"},
		{"alice@corp.com_backup bob@example.com-foo", "[email]_backup [email]-foo"},
		{`DOMAIN\user@example.com`, `DOMAIN\[email]`},
		{`C:\jsmith@corp.com`, `C:\[email]`},
		{"BeArEr abcdefghijkl", "BeArEr [token]"},
		{`{"h":"Bearer\nabcdefghijkl"}`, `{"h":"Bearer\n[token]"}`},
		{`{"a":"-----BEGIN PRIVATE KEY-----","b":"x -----END PRIVATE KEY-----"}`, `{"a":"[token]","b":"x -----END PRIVATE KEY-----"}`},
		{"jwt " + longJWT + " end", "jwt [token] end"},
		{"mcast 239.1.2.3 ff02::1 255.255.255.255", "mcast 239.1.2.3 ff02::1 255.255.255.255"},
	} {
		if got := maskClasses(all, tt.in); got != tt.want {
			t.Errorf("maskClasses(%.80q)\n = %.120q\nwant %.120q", tt.in, got, tt.want)
		}
	}
}

// Many candidates cost linear time: key headers, JWT starts, GitLab
// prefixes and the rest. Four times the text may take at most eight times
// as long (linear is about 4, quadratic 16). A ratio, not a wall-clock
// limit: -race (CI) slows this code about a hundredfold. Each size is the
// fastest of three tries (one under -race), so a GC pause doesn't count.
func TestMaskClassesLinear(t *testing.T) {
	all := resource.AllAIMaskClasses()
	tries := 3
	if raceOn {
		tries = 1
	}
	timed := func(unit string, size int) time.Duration {
		text := strings.Repeat(unit, size/len(unit))
		best := time.Duration(1<<63 - 1)
		for range tries {
			start := time.Now()
			maskClasses(all, text)
			best = min(best, time.Since(start))
		}
		return best
	}
	for _, unit := range []string{"-----BEGIN PRIVATE KEY-----", "eyJ", "glpat-", "bearer ", "a@", "1.2.3."} {
		// Other tests running beside it can slow one size only, so a bad ratio
		// is measured again. Quadratic code fails every time.
		var small, large time.Duration
		for range 3 {
			small, large = timed(unit, 128<<10), timed(unit, 512<<10)
			small = max(small, 2*time.Millisecond) // below the clock's noise, the ratio means nothing
			if large <= 8*small {
				break
			}
		}
		if large > 8*small {
			t.Errorf("%q: 128 KiB took %s, 512 KiB %s (more than 8 times)", unit, small, large)
		}
	}
}

// A Bearer with punctuation attached holds the stream until its value
// has come.
func TestRunMaskStreamBearer(t *testing.T) {
	m := newRunMask(nil, resource.AllAIMaskClasses())
	for _, text := range []string{
		`"Authorization": "Bearer abcdefghijkl"`,
		"Authorization:Bearer abcdefghijkl ok",
		"'Bearer abcdefghijkl' ok",
		`{"min":"` + strings.Repeat("x", 600) + `","mail":"bob@example.com","ip":"203.0.113.7"}`,
	} {
		want := maskClasses(m.classes, text)
		for split := 1; split < len(text); split++ {
			var sent, held string
			for _, delta := range []string{text[:split], text[split:]} {
				buf := held + delta
				c := m.cut(buf)
				sent += m.apply(buf[:c])
				held = buf[c:]
			}
			sent += m.apply(held)
			if sent != want {
				t.Fatalf("split %d of %.60q:\n sent %q\n want %q", split, text, sent, want)
			}
		}
	}
}
