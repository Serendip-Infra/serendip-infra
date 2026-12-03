package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Masking: exact and JSON-escaped forms, longest first, short values left.
func TestRunMask(t *testing.T) {
	m := newRunMask([]maskedValue{
		{"db", "p@ss<word>&\"x\""}, {"api", "tok-123456"}, {"long", "tok-123456789"}, {"short", "abc"},
	}, resource.AIMaskClasses{})
	for in, want := range map[string]string{
		`pw p@ss<word>&"x"`:                    "pw [secret: db]",
		`{"line":"p@ss<word>&\"x\""}`:          `{"line":"[secret: db]"}`,
		escHTML(`{"line":"p@ss<word>&\"x\""}`): `{"line":"[secret: db]"}`,
		"tok-123456789 and tok-123456":         "[secret: long] and [secret: api]",
		"abc stays":                            "abc stays",
	} {
		if got := m.apply(in); got != want {
			t.Errorf("apply(%q) = %q, want %q", in, got, want)
		}
	}
	if len(m.values) != 3 {
		t.Errorf("values: %q", m.values)
	}
}

// escHTML is s as writeJSON escapes it.
func escHTML(s string) string {
	return strings.NewReplacer("<", `<`, ">", `>`, "&", `&`).Replace(s)
}

// Without the Secrets capability a claim can't be masked, so it's refused
// (503) before anything is claimed.
func TestSecretValuesWithoutCapability(t *testing.T) {
	_, err := secretValues(context.Background(), nil, runSecrets{}, resource.Incident{})
	if !errors.Is(err, errNoSecrets) || !strings.Contains(err.Error(), "masked") {
		t.Errorf("err = %v", err)
	}
}

// A streamed answer holds back only what could still begin a value, and
// never cuts inside a value or a UTF-8 character (T009).
func TestRunMaskCut(t *testing.T) {
	m := newRunMask([]maskedValue{{name: "db", value: "hunter2-secret"}}, resource.AIMaskClasses{})
	for _, tt := range []struct {
		buf  string
		want int
	}{
		{"", 0},
		{"short", 0}, // under the longest needle: all held
		{strings.Repeat("x", 40), 40 - 13},
		{strings.Repeat("x", 30) + "hunter2-secret" + strings.Repeat("y", 3), 30}, // the value straddles the cut
		{strings.Repeat("é", 20), 26},                                             // 40 bytes; cut 27 is mid-rune
	} {
		if got := m.cut(tt.buf); got != tt.want {
			t.Errorf("cut(%q) = %d, want %d", tt.buf, got, tt.want)
		}
	}
	if got := (*runMask)(nil).cut("abc"); got != 3 {
		t.Errorf("no mask: cut = %d, want 3", got)
	}
}
