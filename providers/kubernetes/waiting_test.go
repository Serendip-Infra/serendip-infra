package kubernetes

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestWaitingFor(t *testing.T) {
	pod := func(node, status string) string {
		return `{"spec":{"nodeName":"` + node + `"},"status":` + status + `}`
	}
	starting := `{"phase":"Pending","conditions":[{"type":"Ready","status":"False"}],"containerStatuses":[{"image":"a:1","state":{"waiting":{"reason":"ContainerCreating"}}}]}`
	for name, tc := range map[string]struct {
		pods []string
		want string
	}{
		"nothing there yet":  {nil, ""},
		"only starting":      {[]string{pod("on", starting)}, ""},
		"its machine is off": {[]string{pod("off", starting), pod("off", starting)}, "machine off is off or can't be reached"},
		"a finished job":     {[]string{pod("off", `{"phase":"Succeeded"}`)}, ""},
		"running":            {[]string{pod("on", `{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}`)}, ""},
		"no room":            {[]string{pod("", `{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable","message":"0/2 nodes are available: 2 Insufficient memory."}]}`)}, "no machine has room for all of it"},
		"nowhere to go":      {[]string{pod("", `{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable","message":"0/2 nodes are available: 2 node(s) had untolerated taint(s)."}]}`)}, "a part of it can't be placed on any machine yet"},
		"no image":           {[]string{pod("on", strings.Replace(starting, "ContainerCreating", "ImagePullBackOff", 1))}, "the image a:1 can't be fetched"},
		"an init that stops": {[]string{pod("on", `{"phase":"Pending","initContainerStatuses":[{"image":"i:1","state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}`)}, "a program in it keeps stopping (i:1)"},
		"more than fits":     {[]string{pod("off", starting), pod("", `{"conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable","message":"0/2 nodes are available: 2 Insufficient memory."}]}`), pod("on", strings.Replace(starting, "ContainerCreating", "ErrImagePull", 1)), pod("on", strings.NewReplacer("ContainerCreating", "ErrImagePull", "a:1", "b:1").Replace(starting))}, "machine off is off or can't be reached; no machine has room for all of it; the image a:1 can't be fetched; 1 more"},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newTestServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/namespaces/ns/pods":
					w.Write([]byte(`{"items":[` + strings.Join(tc.pods, ",") + `]}`))
				case "/api/v1/nodes":
					w.Write([]byte(`{"items":[{"metadata":{"name":"on"},"status":{"conditions":[{"type":"Ready","status":"True"}]}},{"metadata":{"name":"off"},"status":{"conditions":[{"type":"Ready","status":"Unknown"}]}}]}`))
				default:
					http.NotFound(w, r)
				}
			})
			got, err := WaitingFor(context.Background(), client, "ns")
			if err != nil || got != tc.want {
				t.Errorf("%q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
