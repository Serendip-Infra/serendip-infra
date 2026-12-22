package kubernetes

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

func TestWorkloadState(t *testing.T) {
	w := Workload{Path: "/apis/apps/v1/namespaces/n/deployments/d", Namespace: "n"}
	for name, tc := range map[string]struct {
		object, pods string
		want         WorkloadState
	}{
		"ready":                       {`{"metadata":{"generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1,"readyReplicas":1}}`, `{}`, WorkloadState{Ready: true}},
		"replicas left out":           {`{"metadata":{"generation":1},"spec":{},"status":{"observedGeneration":1,"readyReplicas":1}}`, ``, WorkloadState{Ready: true}},
		"starting":                    {`{"metadata":{"generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1}}`, ``, WorkloadState{}},
		"stopped":                     {`{"metadata":{"generation":2},"spec":{"replicas":0,"selector":{"matchLabels":{"part":"x","app":"d"}}},"status":{"observedGeneration":2}}`, `{"items":[]}`, WorkloadState{Stopped: true}},
		"a pod is still stopping":     {`{"metadata":{"generation":2},"spec":{"replicas":0,"selector":{"matchLabels":{"part":"x","app":"d"}}},"status":{"observedGeneration":2}}`, `{"items":[{"metadata":{"name":"p"}}]}`, WorkloadState{}},
		"only an ended pod is left":   {`{"metadata":{"generation":2},"spec":{"replicas":0,"selector":{"matchLabels":{"part":"x","app":"d"}}},"status":{"observedGeneration":2}}`, `{"items":[{"metadata":{"name":"setup"},"status":{"phase":"Succeeded"}}]}`, WorkloadState{Stopped: true}},
		"the controller hasn't acted": {`{"metadata":{"generation":2},"spec":{"replicas":0,"selector":{"matchLabels":{"part":"x","app":"d"}}},"status":{"observedGeneration":1,"readyReplicas":1}}`, `{"items":[]}`, WorkloadState{}},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newTestServerClient(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/namespaces/n/pods" {
					if got := r.URL.Query().Get("labelSelector"); got != "app=d,part=x" {
						t.Errorf("selector = %q", got)
					}
					io.WriteString(rw, tc.pods)
					return
				}
				io.WriteString(rw, tc.object)
			})
			if got, err := c.WorkloadState(context.Background(), w); err != nil || got != tc.want {
				t.Errorf("state = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
	blind, _ := newTestServerClient(t, func(rw http.ResponseWriter, r *http.Request) {
		io.WriteString(rw, `{"spec":{"replicas":0},"items":[]}`)
	})
	if got, err := blind.WorkloadState(context.Background(), w); err == nil {
		t.Errorf("a workload whose pods can't be found = %+v, want an error", got)
	}
	c, _ := newTestServerClient(t, http.NotFound)
	if _, err := c.WorkloadState(context.Background(), w); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing workload = %v", err)
	}
	if err := c.SetReplicas(context.Background(), w, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("stopping a missing workload = %v", err)
	}
}
