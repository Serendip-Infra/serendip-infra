package openchoreo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func TestDirectChanges(t *testing.T) {
	const at = `"time":"2026-11-24T08:21:38Z"`
	entry := func(manager, fields string) string {
		return `{"manager":"` + manager + `","operation":"Update",` + at + `,"fieldsV1":` + fields + `}`
	}
	object := func(name, labels string, entries ...string) string {
		return `{"metadata":{"name":"` + name + `","namespace":"openchoreo-control-plane","labels":` + labels + `,"managedFields":[` + strings.Join(entries, ",") + `]}}`
	}
	many := `{"f:spec":{`
	for i := range 25 {
		many += fmt.Sprintf(`"f:a%02d":{},`, i)
	}
	many = strings.TrimSuffix(many, ",") + `}}`
	lists := map[string]string{
		clusterPath("releasebindings"): object("web-production", `{"serendip.dev/id":"d1","serendip.dev/name":"web"}`,
			entry("serendip", `{"f:spec":{}}`), entry("manager", `{"f:status":{}}`), entry("helm", `{}`), entry("Go-http-client", `{}`),
			entry("kubectl-patch", `{"f:spec":{"f:state":{}}}`), strings.Replace(entry("kubectl-patch", `{"f:status":{"f:x":{}}}`), "08:21:38", "08:21:39", 1)),
		clusterPath("clusterauthzroles"): object("admin", `{"openchoreo.io/bootstrap":"true"}`, entry("kubectl-client-side-apply", `{}`)) + "," +
			object("mine", `{}`, strings.Replace(entry("kubectl-client-side-apply", many), "2026-11-24", "2026-11-25", 1)),
		apiPoliciesPath: object("somebodys", `{}`, entry("kubectl-create", `{}`)) + "," + object(apiDenyPolicyName, `{}`, entry("kubectl-edit", `{"f:spec":{"f:ingress":{}}}`)),
	}
	p := NewProtector(newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apis/openchoreo.dev/v1alpha1" {
			fmt.Fprint(w, `{"resources":[{"name":"releasebindings","kind":"ReleaseBinding","verbs":["get","list"]},{"name":"releasebindings/status","kind":"ReleaseBinding","verbs":["get"]},
				{"name":"clusterauthzroles","kind":"ClusterAuthzRole","verbs":["list"]},{"name":"environments","kind":"Environment","verbs":["list"]}]}`)
			return
		}
		items, ok := lists[r.URL.Path]
		if !ok && r.URL.Path != clusterPath("environments") {
			t.Errorf("read %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"items":[`+items+`]}`)
	}))
	got, err := p.DirectChanges(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var is []string
	for _, c := range got {
		is = append(is, c.Object.Kind+" "+c.Object.Name+" "+c.Tool)
	}
	if want := []string{"ClusterAuthzRole mine kubectl-client-side-apply", "ReleaseBinding web-production kubectl-patch", "NetworkPolicy " + apiDenyPolicyName + " kubectl-edit"}; !reflect.DeepEqual(is, want) {
		t.Fatalf("changes = %q, want %q", is, want)
	}
	if c := got[0]; len(c.Fields) != maxChangedFields || c.MoreFields != 5 || c.Resource != nil {
		t.Errorf("a change of many fields = %+v", c)
	}
	if c := got[1]; !reflect.DeepEqual(c.Fields, []string{"spec.state", "status.x"}) || c.At.Second() != 39 ||
		c.Resource == nil || *c.Resource != (resource.ChangedResource{Kind: resource.KindDeployment, ID: "d1", Name: "web"}) {
		t.Errorf("the binding's change = %+v, %+v", c, c.Resource)
	}
}

func TestDirectChanges_NotInstalledAndFailing(t *testing.T) {
	p := NewProtector(newTestKubeClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	if got, err := p.DirectChanges(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("without a platform = %v, %v", got, err)
	}
	p = NewProtector(newTestKubeClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	if _, err := p.DirectChanges(t.Context()); err == nil {
		t.Error("a cluster that fails must not read as no changes")
	}
}

func TestFieldPaths(t *testing.T) {
	got, err := fieldPaths(json.RawMessage(`{"f:metadata":{"f:labels":{".":{},"f:serendip.dev/id":{}},"f:finalizers":{"v:\"a/b\"":{}}},
		"f:spec":{"f:ports":{"k:{\"port\":80,\"name\":\"http\"}":{".":{},"f:port":{}}},"f:empty":{".":{}},"f:list":{"i:0":{}}}}`))
	want := []string{"metadata.finalizers[a/b]", "metadata.labels[serendip.dev/id]", "spec.empty", "spec.list[0]", "spec.ports[name=http,port=80].port"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("paths = %q, %v; want %q", got, err, want)
	}
}

func TestPlatformAPI(t *testing.T) {
	apiLabels := map[string]string{"app.kubernetes.io/component": "api-server"}
	pod := func(name, phase string, labels map[string]string, container, image string) kubernetes.Object {
		return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: name, Labels: labels},
			Spec:   mustJSON(map[string]any{"containers": []any{map[string]any{"name": container, "image": image}}}),
			Status: mustJSON(map[string]any{"phase": phase})}
	}
	policy := func(name, spec string) kubernetes.Object {
		return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: name}, Spec: json.RawMessage(spec)}
	}
	const image = "ghcr.io/openchoreo/openchoreo-api:v1.3.1"
	running := pod("api-1", "Running", apiLabels, "api-server", image)
	relabelled := pod("api-0", "Running", map[string]string{"app.kubernetes.io/component": "x"}, "renamed", image)
	other := pod("controller", "Running", map[string]string{"app.kubernetes.io/component": "controller-manager"}, "manager", "ghcr.io/openchoreo/controller:v1.3.1")
	deny := apiDenyPolicy()
	for name, tt := range map[string]struct {
		pods, policies []kubernetes.Object
		want           resource.PlatformAPIState
		detail         string
	}{
		"closed":              {[]kubernetes.Object{running, other}, []kubernetes.Object{deny}, resource.PlatformAPIClosed, ""},
		"a relabelled pod":    {[]kubernetes.Object{running, relabelled}, []kubernetes.Object{deny}, resource.PlatformAPIOpen, "It asks for no sign-in: pod api-0: no network policy covers it"},
		"the policy is gone":  {[]kubernetes.Object{running}, nil, resource.PlatformAPIOpen, "It asks for no sign-in: pod api-1: no network policy covers it"},
		"another lets in":     {[]kubernetes.Object{running}, []kubernetes.Object{deny, policy("let-in", `{"podSelector":{},"policyTypes":["Ingress"],"ingress":[{}]}`)}, resource.PlatformAPIOpen, "It asks for no sign-in: pod api-1: the network policy let-in lets traffic in"},
		"another, for others": {[]kubernetes.Object{running}, []kubernetes.Object{deny, policy("let-in", `{"podSelector":{"matchExpressions":[{"key":"app.kubernetes.io/component","operator":"NotIn","values":["api-server"]}]},"policyTypes":["Ingress"],"ingress":[{}]}`)}, resource.PlatformAPIClosed, ""},
		"only for outgoing":   {[]kubernetes.Object{running}, []kubernetes.Object{policy("out", `{"podSelector":{},"policyTypes":["Egress"]}`)}, resource.PlatformAPIOpen, "It asks for no sign-in: pod api-1: no network policy covers it"},
		"matches nothing":     {[]kubernetes.Object{other, pod("api-old", "Failed", apiLabels, "api-server", image)}, []kubernetes.Object{deny}, resource.PlatformAPINoPods, ""},
		"not installed":       {nil, nil, resource.PlatformAPINotInstalled, ""},
	} {
		t.Run(name, func(t *testing.T) {
			api, p := protectedAPI(t)
			api.lists["/api/v1/namespaces/"+ControlPlaneNamespace+"/pods"], api.lists[apiPoliciesPath] = tt.pods, tt.policies
			if got, err := p.PlatformAPI(t.Context()); err != nil || got.State != tt.want || got.Detail != tt.detail {
				t.Errorf("= %+v, %v; want %s, %q", got, err, tt.want, tt.detail)
			}
		})
	}
}

func TestPodSelector(t *testing.T) {
	labels := map[string]string{"a": "1"}
	for spec, want := range map[string]bool{
		`{}`:                        true,
		`{"matchLabels":{"a":"1"}}`: true,
		`{"matchLabels":{"a":"2"}}`: false,
		`{"matchLabels":{"b":""}}`:  false,
		`{"matchExpressions":[{"key":"a","operator":"In","values":["1","2"]}]}`:          true,
		`{"matchExpressions":[{"key":"b","operator":"In","values":["1"]}]}`:              false,
		`{"matchExpressions":[{"key":"b","operator":"NotIn","values":["1"]}]}`:           true,
		`{"matchExpressions":[{"key":"a","operator":"NotIn","values":["1"]}]}`:           false,
		`{"matchExpressions":[{"key":"a","operator":"Exists"}]}`:                         true,
		`{"matchExpressions":[{"key":"a","operator":"DoesNotExist"}]}`:                   false,
		`{"matchLabels":{"a":"1"},"matchExpressions":[{"key":"b","operator":"Exists"}]}`: false,
	} {
		var s podSelector
		if err := json.Unmarshal([]byte(spec), &s); err != nil {
			t.Fatal(err)
		}
		if got := s.selects(labels); got != want {
			t.Errorf("%s selects = %v, want %v", spec, got, want)
		}
	}
}
