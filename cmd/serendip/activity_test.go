package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintActivity(t *testing.T) {
	var out, errOut bytes.Buffer
	printActivity([]byte(`{"entries":[
		{"id":"e1","at":"2026-12-27T10:00:00.123Z","actor":"person:ann","interface":"console","verb":"update","result":"done","resource":{"kind":"Component","id":"c1","name":"web\u001b[2J"},
		 "changes":[{"field":"spec.image"},{"field":"status.phase"},{"field":"a"},{"field":"b"},{"field":"c"}],"moreChanges":4},
		{"id":"e2","at":"2026-12-27T09:00:00Z","actor":"person:bob","interface":"http","verb":"update","result":"refused","resource":{"kind":"Component","id":"c2"},"moreChanges":2},
		{"id":"e3","at":"2026-12-27T08:00:00Z","actor":"system:reconciler","interface":"reconcile","verb":"update","result":"done","statusOnly":true,"resource":{"kind":"Node","id":"n1"}}
	],"next":"abc","olderPending":true}`), &out, &errOut)
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(got) != 4 {
		t.Fatalf("%q", got)
	}
	for i, want := range []string{
		"ID WHEN WHO THROUGH WHAT RESOURCE RESULT CHANGED",
		"spec.image, a, b, 5 more",
		"e2 2026-12-27T09:00:00Z person:bob http update Component c2 refused 2 more",
		"e3 2026-12-27T08:00:00Z system:reconciler reconcile update Node n1 done status only",
	} {
		if line := strings.Join(strings.Fields(got[i]), " "); !strings.HasSuffix(line, want) {
			t.Errorf("line %d: %q, want …%q", i, line, want)
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Error("a name's control characters reach the terminal")
	}
	if s := errOut.String(); !strings.Contains(s, "--after abc") || !strings.Contains(s, "still being prepared") {
		t.Errorf("notes: %q", s)
	}
	out.Reset()
	errOut.Reset()
	printActivity([]byte(`{"entries":[]}`), &out, &errOut)
	if out.String() != "(none)\n" || errOut.Len() != 0 {
		t.Errorf("nothing: %q %q", out.String(), errOut.String())
	}
}
