package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestDecideFiled: node approve-join and plan apply approve the pending
// approval the server filed for the same action (spec 031 T026: the
// reconciler files every join's approval, so asking for it was answered
// with that one and nothing was decided), never one the caller asked for
// itself, and a refused approve leaves it pending.
func TestDecideFiled(t *testing.T) {
	const pending = `{"metadata":{"id":"a1","kind":"Approval"},"status":{"phase":"Pending","requestedBy":{"actor":%q}}}`
	cases := []struct {
		name        string
		args        []string
		requester   string
		approveCode int
		wantCalls   []string
		wantOut     string
		wantErr     string
	}{
		{name: "join filed by the reconciler", args: []string{"node", "approve-join", "n1", "--role", "worker", "--address", "10.0.0.3"},
			requester: "system:reconciler", approveCode: 200,
			wantCalls: []string{"POST /v1/approvals", "POST /v1/approvals/a1/approve"}, wantOut: "Approved", wantErr: "Approved approval a1"},
		{name: "plan apply filed by the planner", args: []string{"plan", "apply", "p1"},
			requester: "system:planner", approveCode: 200,
			wantCalls: []string{"POST /v1/approvals", "POST /v1/approvals/a1/approve"}, wantOut: "Approved"},
		{name: "the caller's own request waits", args: []string{"node", "approve-join", "n1", "--role", "worker", "--address", "10.0.0.3"},
			requester: "agent:helper", approveCode: 200,
			wantCalls: []string{"POST /v1/approvals"}, wantOut: "Pending"},
		{name: "a refused approve keeps it pending", args: []string{"plan", "apply", "p1"},
			requester: "system:planner", approveCode: 403,
			wantCalls: []string{"POST /v1/approvals", "POST /v1/approvals/a1/approve"}, wantOut: "Pending", wantErr: "stays pending"},
		{name: "drain isn't decided for the caller", args: []string{"node", "drain", "n1"},
			requester: "system:reconciler", approveCode: 200,
			wantCalls: []string{"POST /v1/approvals"}, wantOut: "Pending"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls = append(calls, r.Method+" "+r.URL.Path)
				mu.Unlock()
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/approvals":
					io.WriteString(w, strings.Replace(pending, "%q", `"`+tc.requester+`"`, 1))
				case "/v1/approvals/a1/approve":
					w.WriteHeader(tc.approveCode)
					if tc.approveCode == 200 {
						io.WriteString(w, `{"metadata":{"id":"a1","kind":"Approval"},"status":{"phase":"Approved","requestedBy":{"actor":"system:reconciler"}}}`)
					} else {
						io.WriteString(w, `{"title":"Forbidden","status":403}`)
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			env := map[string]string{"SERENDIP_SERVER": srv.URL, "SERENDIP_API_KEY": "k"}
			var out, errOut bytes.Buffer
			code := run(context.Background(), tc.args, func(k string) string { return env[k] }, strings.NewReader(""), &out, &errOut)
			if code != exitOK {
				t.Fatalf("exit %d, stderr %s", code, errOut.String())
			}
			mu.Lock()
			got := strings.Join(calls, ", ")
			mu.Unlock()
			if got != strings.Join(tc.wantCalls, ", ") {
				t.Errorf("calls = %s, want %s", got, strings.Join(tc.wantCalls, ", "))
			}
			if !strings.Contains(out.String(), tc.wantOut) {
				t.Errorf("stdout = %q, want it to say %q", out.String(), tc.wantOut)
			}
			if tc.wantErr != "" && !strings.Contains(errOut.String(), tc.wantErr) {
				t.Errorf("stderr = %q, want %q", errOut.String(), tc.wantErr)
			}
		})
	}
}
