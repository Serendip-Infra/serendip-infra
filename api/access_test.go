package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Access levels (specs/029-ai-diagnosis plan decision 18, T021).

var noCause = map[string]any{"report": map[string]any{
	"summary": "nothing stands out", "result": "noRootCauseIdentified", "outcome": "insufficientData", "explanation": "the live reads were refused",
}}

func (w *runWorld) raise(t *testing.T, token, iid string, want int) resource.Investigation {
	t.Helper()
	var got resource.Investigation
	raw := w.send(t, token, http.MethodPost, w.invPath("/"+iid+"/access"), map[string]any{"level": "cluster"}, want)
	if want < 300 {
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

// A run at stored access is refused the cluster reads, with the problem
// type, and the refusal is in its read log; a person's raise lets its
// very next call through. Stored reads are never refused.
func TestAccess_StoredRunRaisedMidRun(t *testing.T) {
	w := newRunWorld(t)
	iid := w.startAt(t, "")
	run := w.claim(t, "tok-logreader", iid)
	for _, p := range []string{"/events", "/logs", "/runtime"} {
		got := w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+p, nil)
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), api.ProblemNeedsClusterAccess) {
			t.Fatalf("%s at stored: %d %s", p, got.Code, got.Body)
		}
	}
	if got := w.do(run, http.MethodGet, "/v1/deployments/"+w.dep, nil); got.Code != http.StatusOK {
		t.Fatalf("a stored read: %d %s", got.Code, got.Body)
	}

	raised := w.raise(t, "tok-responder", iid, http.StatusOK)
	if raised.Spec.Access != resource.AccessCluster || raised.Status.AccessBy != "person:responder" || raised.Status.AccessAt == nil ||
		raised.Status.State != resource.InvestigationRunning {
		t.Fatalf("raised in place: %+v %+v", raised.Spec, raised.Status)
	}
	if got := w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/logs", nil); got.Code != http.StatusOK {
		t.Fatalf("logs after the raise: %d %s", got.Code, got.Body)
	}
	// Raising again changes nothing.
	if again := w.raise(t, "tok-responder", iid, http.StatusOK); again.Metadata.ResourceVersion != raised.Metadata.ResourceVersion {
		t.Errorf("a second raise wrote: %d -> %d", raised.Metadata.ResourceVersion, again.Metadata.ResourceVersion)
	}

	w.send(t, run, http.MethodPost, w.runPath(iid, "submit"), noCause, http.StatusOK)
	got := w.get(t, iid)
	if got.Status.NeedsClusterAccess {
		t.Error("marked although it ended at cluster access")
	}
	var reasons []string
	for _, u := range got.Status.Unreadable {
		reasons = append(reasons, u.Reason)
	}
	if len(reasons) != 3 || reasons[0] != resource.UnreadableNeedsClusterAccess {
		t.Errorf("unreadable: %+v", got.Status.Unreadable)
	}
}

// A run that ends at stored access with no proper cause and a refused
// cluster read is marked; raising it then starts a continuing run at
// cluster, as the asker. Another stored run with a medium cause isn't
// marked.
func TestAccess_MarkedThenContinued(t *testing.T) {
	w := newRunWorld(t)
	iid := w.startAt(t, "")
	run := w.claim(t, "tok-logreader", iid)
	w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/events", nil)
	w.send(t, run, http.MethodPost, w.runPath(iid, "submit"), noCause, http.StatusOK)
	if got := w.get(t, iid); !got.Status.NeedsClusterAccess {
		t.Fatalf("not marked: %+v", got.Status)
	}

	next := w.raise(t, "tok-responder", iid, http.StatusCreated)
	if next.Metadata.ID == iid || next.Spec.Continues != iid || next.Spec.Access != resource.AccessCluster ||
		next.Spec.Trigger != resource.TriggerOnDemand || next.Status.RequestedBy != "person:responder" ||
		next.Status.AccessBy != "person:responder" || next.Status.State != resource.InvestigationPending {
		t.Fatalf("continuing run: %+v %+v", next.Spec, next.Status)
	}
	// One active at a time: raising the finished one again is 409.
	w.raise(t, "tok-responder", iid, http.StatusConflict)

	w.send(t, "tok-responder", http.MethodPost, w.invPath("/"+next.Metadata.ID+"/cancel"), nil, http.StatusOK)
	other := w.startAt(t, "")
	run = w.claim(t, "tok-logreader", other)
	w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/events", nil)
	n := w.readN(t, run, "/v1/deployments/"+w.dep)
	w.send(t, run, http.MethodPost, w.runPath(other, "submit"), map[string]any{"report": map[string]any{
		"summary": "a bad release", "result": "rootCauseIdentified",
		"rootCauses": []any{map[string]any{"id": "rc1", "statement": "the release is bad", "confidence": "medium",
			"findings": []any{map[string]any{"read": n, "excerpt": w.dep}}}},
	}}, http.StatusOK)
	if got := w.get(t, other); got.Status.NeedsClusterAccess {
		t.Error("marked although it found a medium cause")
	}
}

// Only a person raises or starts at cluster: an agent with Incident
// Responder, and a run token, are refused; so is a raise to anything but
// cluster.
func TestAccess_OnlyAPerson(t *testing.T) {
	withAgentTokens(t)
	w := newRunWorld(t)
	// Through the API, so the engine sees it: Incident Responder holds
	// the access action, and the agent still may not use it.
	w.send(t, "tok-owner", http.MethodPost, "/v1/authorization/roleAssignments", map[string]any{"metadata": map[string]any{}, "spec": map[string]any{
		"principal":        map[string]any{"type": resource.PrincipalAgent, "id": "am-dev/agent-1", "sponsor": map[string]any{"type": resource.PrincipalPerson, "id": "sub-owner"}},
		"roleDefinitionId": policy.IncidentResponderRoleID, "scope": resource.Scope{Kind: resource.KindProject, ID: w.proj},
	}}, http.StatusCreated)
	// The Owner through an assistant (Via) is guarded as an agent is.
	for _, tok := range []string{"tok-agent", "tok-owner-ai"} {
		got := w.do(tok, http.MethodPost, w.invPath(""), map[string]any{"access": "cluster"})
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), policy.ActionInvestigationsAccess) {
			t.Errorf("%s starts at cluster: %d %s", tok, got.Code, got.Body)
		}
	}
	w.send(t, "tok-agent", http.MethodPost, w.invPath(""), map[string]any{"access": "everything"}, http.StatusBadRequest)

	iid := w.startAt(t, "")
	for _, tok := range []string{"tok-agent", "tok-owner-ai"} {
		got := w.do(tok, http.MethodPost, w.invPath("/"+iid+"/access"), map[string]any{"level": "cluster"})
		if got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "only a person") {
			t.Errorf("%s raises: %d %s", tok, got.Code, got.Body)
		}
	}
	run := w.claim(t, "tok-logreader", iid)
	w.raise(t, run, iid, http.StatusForbidden)
	w.send(t, "tok-responder", http.MethodPost, w.invPath("/"+iid+"/access"), map[string]any{"level": "stored"}, http.StatusBadRequest)
	if got := w.get(t, iid); got.Spec.Access != "" {
		t.Errorf("access changed to %q", got.Spec.Access)
	}
}

// A conversation's level is its owner's alone to raise, and a turn
// claimed after it reads at cluster.
func TestAccess_ChatOwnerOnly(t *testing.T) {
	w := newChatWorld(t)
	cid := w.startConv(t, "tok-responder")
	path := w.convs() + "/" + cid + "/access"
	w.send(t, "tok-logreader", http.MethodPost, path, map[string]any{"level": "cluster"}, http.StatusNotFound)
	var c resource.IncidentConversation
	if err := json.Unmarshal(w.send(t, "tok-responder", http.MethodPost, path, map[string]any{"level": "cluster"}, http.StatusOK), &c); err != nil || c.Spec.Access != resource.AccessCluster {
		t.Fatalf("raised: %+v %v", c.Spec, err)
	}
	w.watch(t, "tok-responder")
	mid := w.ask(t, "tok-responder", cid, "what do the events say?").Answer.Metadata.ID
	run := w.claimTurn(t, "tok-responder", cid, mid)
	// Events: the responder has no Log Reader, and that's not the point.
	if got := w.do(run, http.MethodGet, "/v1/deployments/"+w.dep+"/events", nil); got.Code == http.StatusForbidden {
		t.Fatalf("events on a cluster turn: %d %s", got.Code, got.Body)
	}
}
