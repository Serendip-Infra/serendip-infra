package openbao

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// OpenBao comes up sealed. It's serving only once it's unsealed, which
// State does without the longer wait between attempts.
func TestState_UnsealsAfterAStart(t *testing.T) {
	f := &fakeBao{initialized: true, sealed: true}
	p, now := unsealProvider(t, f)
	object := `{"spec":{"replicas":1},"status":{"readyReplicas":1}}`
	p.WithCluster(newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/namespaces/"+Namespace+"/pods" {
			io.WriteString(w, `{"items":[]}`)
			return
		}
		io.WriteString(w, object)
	}))
	check := func(what string, want reconcile.StateService, unseals int) {
		t.Helper()
		if got, err := p.State(t.Context()); err != nil || got != want || f.unseals != unseals {
			t.Errorf("%s = %+v, %v after %d unseals, want %+v after %d", what, got, err, f.unseals, want, unseals)
		}
	}
	check("still sealed", reconcile.StateService{}, 1)
	check("asked again at once", reconcile.StateService{}, 1)
	f.unsealOK, *now = true, now.Add(stateUnsealEvery)
	check("a second later", reconcile.StateService{Serving: true}, 2)
	object, f.down = `{"spec":{"replicas":0,"selector":{"matchLabels":{"app":"openbao"}}}}`, true
	check("stopped", reconcile.StateService{Stopped: true}, 2)
	object = `{"spec":{"replicas":1}}`
	*now = now.Add(time.Minute)
	check("starting", reconcile.StateService{}, 2)
}

func TestState_NeedsACluster(t *testing.T) {
	p, _ := unsealProvider(t, &fakeBao{})
	if _, err := p.State(t.Context()); err == nil {
		t.Error("State without a cluster answered")
	}
	if p.StopState(t.Context()) == nil || p.StartState(t.Context()) == nil {
		t.Error("stopped or started without a cluster")
	}
	if v := p.StateVersion(); v != "2.7.1" {
		t.Errorf("version = %q", v)
	}
}
