package openchoreo

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Spec 035 T041: an app that works is asked once per rollout; one where
// nothing listens is said so only after a while, and asked until it does.
func TestSilentPort(t *testing.T) {
	api := newFakeAPI().withDataPlaneNamespace()
	pods := "/api/v1/namespaces/" + testDataPlaneNS + "/pods"
	api.lists = map[string][]kubernetes.Object{pods: {
		{Metadata: kubernetes.ObjectMeta{Name: "old", CreationTimestamp: "2026-12-27T01:00:00Z", DeletionTimestamp: "2026-12-27T02:00:00Z"}, Status: mustJSON(map[string]any{"phase": "Running"})},
		{Metadata: kubernetes.ObjectMeta{Name: "web", CreationTimestamp: "2026-12-27T00:00:00Z"}, Status: mustJSON(map[string]any{"phase": "Running"})},
	}}
	refuses, broken, asked := true, false, 0
	inner := api.handler(t)
	p := NewProvider(newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/proxy/") {
			inner(w, r)
			return
		}
		asked++
		if r.URL.Path != pods+"/web:80/proxy/" {
			t.Errorf("asked %s, want the running instance's open port only", r.URL.Path)
		}
		if broken {
			http.Error(w, `{"kind":"Status","message":"error trying to reach service: i/o timeout"}`, http.StatusServiceUnavailable)
			return
		}
		if refuses {
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]any{"kind": "Status", "message": "error trying to reach service: dial tcp 10.0.0.1:80: connect: connection refused"})
		}
	}), testGateway)
	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }
	binding := bindingSpec{Environment: environmentObjectName(testEnvID), Owner: ownerRef{ComponentName: componentName(testCompID)}}
	ports := []int32{80}
	look := func(when, stamp string, want int32, wantKnown, wantAgain bool, wantAsked int) {
		t.Helper()
		if p.rolledOut = map[string]string{}; stamp != "unconfirmed" {
			p.rolledOut[testDeployment(resource.DeploymentSpec{}).Metadata.ID] = stamp
		}
		silent, known, again := p.silentPort(context.Background(), testDeployment(resource.DeploymentSpec{}), projectName(testAppID), binding, ports, stamp)
		if silent != want || known != wantKnown || again != wantAgain || asked != wantAsked {
			t.Errorf("%s: silent %v, known %v, again %v, asked %d; want %v, %v, %v, %d", when, silent, known, again, asked, want, wantKnown, wantAgain, wantAsked)
		}
	}
	look("just started", "r1", 0, false, true, 1)
	now = now.Add(answerGrace)
	look("still nothing", "r1", 80, true, false, 2)
	refuses = false
	look("it listens", "r1", 0, true, false, 3)
	refuses = true
	look("the same rollout again", "r1", 0, true, false, 3)
	look("a new rollout", "r2", 0, false, true, 4)
	broken = true
	look("can't tell", "r3", 0, false, true, 5)
	look("can't tell again", "r3", 0, false, true, 6)
	look("not worth more looks", "r3", 0, true, false, 7)
	look("left alone", "r3", 0, true, false, 7)
	// One that refused, then only times out: nothing is claimed any more,
	// and it's still looked at, so a refusal is said again.
	broken, asked = false, 7
	look("refuses", "r5", 0, false, true, 8)
	now = now.Add(answerGrace)
	look("still refuses", "r5", 80, true, false, 9)
	broken = true
	look("slow once", "r5", 0, false, true, 10)
	look("slow twice", "r5", 0, false, true, 11)
	look("slow again", "r5", 0, true, false, 12)
	broken = false
	look("refuses again", "r5", 80, true, false, 13)
	asked = 7
	look("the version before may still run", "unconfirmed", 0, false, true, 7)
	p.rolledOut[testDeployment(resource.DeploymentSpec{}).Metadata.ID] = "r6" + cantTell
	if _, known, again := p.silentPort(context.Background(), testDeployment(resource.DeploymentSpec{}), projectName(testAppID), binding, ports, "r6"); known || again || asked != 7 {
		t.Errorf("a rollout that can't be told: known %v, again %v, asked %d; want it left alone", known, again, asked)
	}
	ports = nil
	look("no open port", "r4", 0, true, false, 7)
	p.forgetRollout(testDeployment(resource.DeploymentSpec{}).Metadata.ID)
	if len(p.answers) != 0 {
		t.Errorf("an undeployed app is still remembered: %v", p.answers)
	}
}

// Two ports that never answer cost one wait, not one each.
func TestSilentPort_OneWaitForAllPorts(t *testing.T) {
	api := newFakeAPI().withDataPlaneNamespace()
	api.lists = map[string][]kubernetes.Object{"/api/v1/namespaces/" + testDataPlaneNS + "/pods": {
		{Metadata: kubernetes.ObjectMeta{Name: "web"}, Status: mustJSON(map[string]any{"phase": "Running"})}}}
	inner := api.handler(t)
	p := NewProvider(newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/proxy/") {
			<-r.Context().Done()
			return
		}
		inner(w, r)
	}), testGateway)
	binding := bindingSpec{Environment: environmentObjectName(testEnvID), Owner: ownerRef{ComponentName: componentName(testCompID)}}
	start := time.Now()
	if refused, sure := p.askPorts(context.Background(), projectName(testAppID), binding, []int32{80, 81, 82}); refused != 0 || sure {
		t.Errorf("refused %d, sure %v; want not known", refused, sure)
	}
	if took := time.Since(start); took > answerTimeout+time.Second {
		t.Errorf("took %s, want about %s", took, answerTimeout)
	}
}

// A pinned release is asked on its own ports, not the Component's.
func TestOpenPorts_AreTheReleases(t *testing.T) {
	release := kubernetes.Object{Spec: mustJSON(releaseSpec{Workload: releaseWorkload{Endpoints: map[string]workloadEndpoint{
		"http":  endpointFor(resource.ComponentPort{Port: 80, Expose: true}),
		"admin": endpointFor(resource.ComponentPort{Port: 9000, Expose: true}),
		"db":    endpointFor(resource.ComponentPort{Port: 5432}),
	}}})}
	if got := openPorts(release); len(got) != 2 || got[0] != 9000 || got[1] != 80 {
		t.Errorf("open ports %v, want 9000 and 80", got)
	}
}
