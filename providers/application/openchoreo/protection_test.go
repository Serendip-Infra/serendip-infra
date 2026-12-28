package openchoreo

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const self = "serendip:control-plane"

func protectedAPI(t *testing.T) (*fakeAPI, *Protector) {
	t.Helper()
	api := newFakeAPI()
	api.lists = map[string][]kubernetes.Object{policiesPath: {}}
	return api, NewProtector(newTestKubeClient(t, api.handler(t)))
}

func expectProtection(t *testing.T, p *Protector, want resource.ProtectionInCluster) {
	t.Helper()
	if got, err := p.Protection(t.Context(), self); err != nil || got != want {
		t.Fatalf("protection = %q, %v; want %q", got, err, want)
	}
}

func TestProtection_AppliedChangedAndPutBack(t *testing.T) {
	api, p := protectedAPI(t)
	expectProtection(t, p, resource.InClusterMissing)
	for _, mode := range []resource.ProtectionMode{resource.ProtectionReport, resource.ProtectionEnforce} {
		if err := p.Protect(t.Context(), mode, self); err != nil {
			t.Fatal(err)
		}
		expectProtection(t, p, resource.ProtectionInCluster(mode))
	}
	if n := api.count("POST"); n != 4 {
		t.Errorf("%d creates, want 4", n)
	}
	// Only the two bindings differ between the modes, and a second pass
	// writes nothing.
	if n := api.count("PATCH"); n != 2 {
		t.Errorf("%d patches, want 2", n)
	}
	if err := p.Protect(t.Context(), resource.ProtectionEnforce, self); err != nil {
		t.Fatal(err)
	}
	if n := api.count("PATCH") + api.count("POST"); n != 6 {
		t.Errorf("a pass with nothing to do wrote: %d writes, want 6", n)
	}

	policy, binding := policiesPath+"/"+objectsPolicy, policyBindingsPath+"/"+containersPolicy
	for name, spec := range map[string]struct{ path, patch string }{
		"an exempt label":        {policy, `{"matchConstraints":{"objectSelector":{"matchLabels":{"a":"b"}}}}`},
		"a writer added":         {policy, `{"validations":[{"expression":"true"}]}`},
		"failures let through":   {policy, `{"failurePolicy":"Ignore"}`},
		"a rule excluded":        {policy, `{"matchConstraints":{"excludeResourceRules":[{"resources":["*"]}]}}`},
		"only some namespaces":   {binding, `{"matchResources":{"namespaceSelector":{"matchLabels":{"a":"b"}}}}`},
		"one binding only warns": {binding, `{"validationActions":["Warn","Audit"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			obj := api.objects[spec.path]
			obj.Spec = mergeJSON(obj.Spec, json.RawMessage(spec.patch))
			api.put(spec.path, obj)
			expectProtection(t, p, resource.InClusterChanged)
			if err := p.Protect(t.Context(), resource.ProtectionEnforce, self); err != nil {
				t.Fatal(err)
			}
			expectProtection(t, p, resource.InClusterEnforce)
		})
	}

	delete(api.objects, binding)
	expectProtection(t, p, resource.InClusterMissing)
}

func TestProtection_WhoPasses(t *testing.T) {
	for _, o := range protectionPolicies(self) {
		var spec struct {
			Validations []struct{ Expression string } `json:"validations"`
		}
		if err := json.Unmarshal(o.object.Spec, &spec); err != nil {
			t.Fatal(err)
		}
		expr := spec.Validations[0].Expression
		if !strings.Contains(expr, "['"+self+"', ") {
			t.Errorf("%s doesn't let Serendip through: %s", o.object.Metadata.Name, expr)
		}
		agent := strings.Contains(expr, "cluster-agent-dataplane")
		if agent != (o.object.Metadata.Name == containersPolicy) {
			t.Errorf("%s: the data plane's agent passes = %v", o.object.Metadata.Name, agent)
		}
	}
	if got, want := celStrings([]string{`a'b\c`}), `'a\'b\\c'`; got != want {
		t.Errorf("celStrings = %s, want %s", got, want)
	}
}

func TestProtection_NotAvailableAndNotAllowed(t *testing.T) {
	_, p := func() (*fakeAPI, *Protector) {
		api := newFakeAPI() // 404 for the collection too
		return api, NewProtector(newTestKubeClient(t, api.handler(t)))
	}()
	expectProtection(t, p, resource.InClusterNotAvailable)

	p = NewProtector(newTestKubeClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	if _, err := p.Protection(t.Context(), self); !errors.Is(err, reconcile.ErrProtectionNotAllowed) {
		t.Errorf("err = %v, want ErrProtectionNotAllowed", err)
	}

	api, p := protectedAPI(t)
	if err := p.Protect(t.Context(), resource.ProtectionEnforce, ""); err == nil || api.count("POST") != 0 {
		t.Errorf("protected without knowing who Serendip is: %v", err)
	}
	if err := p.Protect(t.Context(), "off", self); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("err = %v, want ErrValidation", err)
	}
}
