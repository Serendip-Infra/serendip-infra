package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const (
	classJWT  = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
	classLine = "login failed for bob@example.com from 203.0.113.7 via 10.42.0.15 token " + classJWT
)

// Criterion 20 (unit): a log line with an email, a public IP, a JWT and
// a private IP reaches the run with the first three masked; with the
// emails class off the next run gets the email; only an Owner at "/"
// changes the classes; a report's text is masked with them, not refused.
func TestRunSession_MaskingClasses(t *testing.T) {
	w := newRunWorld(t)
	w.rt.lines = []reconcile.LogLine{{Time: time.Now().UTC(), Instance: "web-1", Line: classLine}}
	people["tok-rootcontrib"] = identity.Principal{Subject: "sub-rootcontrib", Name: "rootcontrib"}
	t.Cleanup(func() { delete(people, "tok-rootcontrib") })
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments",
		assignment(resource.PrincipalPerson, "sub-rootcontrib", policy.ContributorRoleID, resource.RootScope), http.StatusCreated)

	// Before anyone sets them, every class is on.
	var s resource.AISettings
	_ = json.Unmarshal(w.send(t, "tok-rootcontrib", http.MethodGet, "/v1/ai/settings", nil, http.StatusOK), &s)
	if s.Spec.Mask != resource.AllAIMaskClasses() || s.Metadata.ID != "" {
		t.Fatalf("default settings: %+v", s)
	}

	iid := w.start(t)
	run := w.claim(t, "tok-logreader", iid)
	got := w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/logs", nil)
	body := got.Body.String()
	for _, leaked := range []string{"bob@example.com", "203.0.113.7", classJWT} {
		if strings.Contains(body, leaked) {
			t.Errorf("the run read %q: %s", leaked, body)
		}
	}
	if !strings.Contains(body, "login failed for [email] from [ip] via 10.42.0.15 token [token]") {
		t.Fatalf("logs: %d %s", got.Code, body)
	}
	// A report quoting a class's text is masked, and its masked excerpt
	// is verified against the read.
	n := 0
	_ = json.Unmarshal([]byte(got.Header().Get("Serendip-Read")), &n)
	w.send(t, run, http.MethodPost, w.runPath(iid, "submit"),
		report(n, "login failed for bob@example.com from 203.0.113.7"), http.StatusOK)
	inv := w.get(t, iid)
	f := inv.Status.Report.RootCauses[0].Findings[0]
	if f.Excerpt != "login failed for [email] from [ip]" || f.Unverified {
		t.Errorf("finding: %+v, problems %+v", f, inv.Status.Validation)
	}

	// Only an Owner at "/" turns a class off.
	off := map[string]any{"spec": map[string]any{"mask": map[string]any{"emails": false}}}
	w.send(t, "tok-rootcontrib", http.MethodPut, "/v1/ai/settings", off, http.StatusForbidden)
	w.send(t, "tok-responder", http.MethodPut, "/v1/ai/settings", off, http.StatusForbidden)
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodPut, "/v1/ai/settings", off, http.StatusCreated), &s)
	if want := (resource.AIMaskClasses{PublicIPs: true, Tokens: true}); s.Spec.Mask != want {
		t.Fatalf("after turning emails off: %+v, want %+v (a class left out stays on)", s.Spec.Mask, want)
	}

	// The next run gets the email; the other classes still mask.
	run = w.claim(t, "tok-logreader", w.start(t))
	body = w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/logs", nil).Body.String()
	if !strings.Contains(body, "login failed for bob@example.com from [ip] via 10.42.0.15 token [token]") {
		t.Fatalf("emails off: %s", body)
	}

	// Back on, through an update.
	_ = json.Unmarshal(w.send(t, "tok-owner", http.MethodPut, "/v1/ai/settings", map[string]any{"spec": map[string]any{}}, http.StatusOK), &s)
	if s.Spec.Mask != resource.AllAIMaskClasses() {
		t.Errorf("after an empty spec: %+v", s.Spec.Mask)
	}
}
