package thunderid

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func TestState(t *testing.T) {
	f, client := newFake(t)
	s := NewState(client)
	set := func(spec, status string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.objects[stateWorkload.Path] = kubernetes.Object{Spec: json.RawMessage(spec), Status: json.RawMessage(status)}
	}
	set(`{"replicas":1}`, `{"readyReplicas":1}`)
	if got, err := s.State(t.Context()); err != nil || got != (reconcile.StateService{Serving: true}) {
		t.Errorf("running = %+v, %v", got, err)
	}
	f.readiness = http.StatusServiceUnavailable
	if got, err := s.State(t.Context()); err != nil || got != (reconcile.StateService{}) {
		t.Errorf("its pod is ready but it doesn't answer = %+v, %v", got, err)
	}
	for n, change := range []func(context.Context) error{s.StopState, s.StartState} {
		if err := change(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := string(f.objects[stateWorkload.Path].Spec); got != map[int]string{0: `{"replicas":0}`, 1: `{"replicas":1}`}[n] {
			t.Errorf("spec sent = %s", got)
		}
	}
}

// A backup cut short left it stopped: setting up starts it before Helm
// waits for it.
func TestDeployerEnsure_StartsAStoppedService(t *testing.T) {
	f, client := newFake(t)
	f.objects[stateWorkload.Path] = kubernetes.Object{Spec: json.RawMessage(`{"replicas":0}`)}
	d := &Deployer{client: client, run: func(_ context.Context, args ...string) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if got := string(f.objects[stateWorkload.Path].Spec); args[0] == "upgrade" && got != `{"replicas":1}` {
			t.Errorf("at helm's run its spec is %s", got)
		}
		return nil, nil
	}}
	if err := d.Ensure(t.Context(), "http://identity.localhost:30080"); err != nil {
		t.Fatal(err)
	}
}
