package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Protection of the platform's objects (spec 035 plan decision 10): two
// ValidatingAdmissionPolicies, which the API server evaluates itself, so
// they hold while Serendip is stopped and nothing has to run for them. Who
// passes was recorded over the platform's whole life (T024,
// specs/035-hardening-and-console-gaps/testdata/t024-allowed.txt).

const (
	admissionPath      = "/apis/admissionregistration.k8s.io/v1/"
	policiesPath       = admissionPath + "validatingadmissionpolicies"
	policyBindingsPath = admissionPath + "validatingadmissionpolicybindings"

	// objectsPolicy covers the platform's own objects, containersPolicy the
	// deletion of what holds them. Each policy's binding has its name.
	objectsPolicy    = "serendip-platform-objects"
	containersPolicy = "serendip-platform-containers"

	protectionMessage = "Serendip manages this object. Change it in Serendip (console, CLI or API). If Serendip is broken, see 'Break-glass' in operations.md."
)

var (
	// objectWriters, beside Serendip: the platform's controllers (statuses,
	// finalizers, what they derive), its chart's install job, and
	// Kubernetes' own clean-up of a deleted Namespace or owner.
	objectWriters = []string{
		"system:serviceaccount:openchoreo-control-plane:controller-manager",
		"system:serviceaccount:openchoreo-control-plane:openchoreo-authz-bootstrap",
		"system:serviceaccount:kube-system:namespace-controller",
		"system:serviceaccount:kube-system:generic-garbage-collector",
	}
	// containerWriters, beside Serendip: the data plane's agent, which
	// deletes an app's Namespace when its Environment or Project goes.
	containerWriters = []string{"system:serviceaccount:openchoreo-data-plane:cluster-agent-dataplane"}
)

// Protector is reconcile.PlatformProtector for OpenChoreo's objects.
type Protector struct{ client *kubernetes.Client }

// NewProtector returns a Protector that acts through client.
func NewProtector(client *kubernetes.Client) *Protector { return &Protector{client: client} }

var _ reconcile.PlatformProtector = (*Protector)(nil)

// protectionObject is one object of the protection and where it lives.
type protectionObject struct {
	collection string
	object     kubernetes.Object
}

func (o protectionObject) path() string { return o.collection + "/" + o.object.Metadata.Name }

// protectionPolicies are the two policies, with user let through.
//
// Every field that the API server fills in by itself is written out, so what
// it answers can be compared with this.
func protectionPolicies(user string) []protectionObject {
	policy := func(name string, rules []any, condition string, writers []string) protectionObject {
		return protectionObject{policiesPath, kubernetes.Object{
			APIVersion: "admissionregistration.k8s.io/v1", Kind: "ValidatingAdmissionPolicy",
			Metadata: kubernetes.ObjectMeta{Name: name},
			Spec: mustJSON(map[string]any{
				"failurePolicy": "Fail",
				"matchConstraints": map[string]any{
					"matchPolicy": "Equivalent", "namespaceSelector": map[string]any{}, "objectSelector": map[string]any{},
					"resourceRules": rules,
				},
				"matchConditions": []any{map[string]any{"name": "the-platforms", "expression": condition}},
				"validations": []any{map[string]any{
					"expression": "request.userInfo.username in [" + celStrings(append([]string{user}, writers...)) + "]",
					// Not the default, Invalid: `kubectl edit` shows that
					// one's message only inside the reopened editor.
					"reason":  "Forbidden",
					"message": protectionMessage,
				}},
			}),
		}}
	}
	rule := func(group, resources string, operations ...string) map[string]any {
		return map[string]any{"apiGroups": []string{group}, "apiVersions": []string{"*"}, "operations": operations,
			"resources": []string{resources}, "scope": "*"}
	}
	return []protectionObject{
		policy(objectsPolicy, []any{
			// Subresources too, so a status isn't written by hand either.
			rule("openchoreo.dev", "*/*", "CREATE", "UPDATE", "DELETE"),
			rule("networking.k8s.io", "networkpolicies", "CREATE", "UPDATE", "DELETE"),
		}, `request.resource.group == 'openchoreo.dev' || `+
			`(request.operation == 'DELETE' ? oldObject : object).metadata.?name.orValue('') == '`+apiDenyPolicyName+`'`,
			objectWriters),
		policy(containersPolicy, []any{
			rule("", "namespaces", "DELETE"),
			rule("apiextensions.k8s.io", "customresourcedefinitions", "DELETE"),
		}, `request.resource.resource == 'customresourcedefinitions' ? oldObject.spec.group == 'openchoreo.dev' : `+
			`(oldObject.metadata.name.startsWith('openchoreo-') || oldObject.metadata.name == 'serendip-builds' || `+
			`oldObject.metadata.name == 'workflows-serendip-builds' || `+
			`oldObject.metadata.?labels.orValue({}).exists(l, l.startsWith('openchoreo.dev/')))`,
			containerWriters),
	}
}

// protectionBindings put the policies in force: refusing, or only warning.
// Both also go to the cluster's audit log, where it has one.
func protectionBindings(mode resource.ProtectionMode) []protectionObject {
	action := "Deny"
	if mode == resource.ProtectionReport {
		action = "Warn"
	}
	var out []protectionObject
	for _, name := range []string{objectsPolicy, containersPolicy} {
		out = append(out, protectionObject{policyBindingsPath, kubernetes.Object{
			APIVersion: "admissionregistration.k8s.io/v1", Kind: "ValidatingAdmissionPolicyBinding",
			Metadata: kubernetes.ObjectMeta{Name: name},
			Spec:     mustJSON(map[string]any{"policyName": name, "validationActions": []string{action, "Audit"}}),
		}})
	}
	return out
}

func celStrings(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
	}
	return strings.Join(quoted, ", ")
}

// Protection reads the four objects and says what they amount to.
func (p *Protector) Protection(ctx context.Context, user string) (resource.ProtectionInCluster, error) {
	policies, missing, err := p.as(ctx, protectionPolicies(user))
	if err != nil {
		return "", err
	}
	if missing {
		if served, err := p.served(ctx); err != nil {
			return "", err
		} else if !served {
			return resource.InClusterNotAvailable, nil
		}
		return resource.InClusterMissing, nil
	}
	for _, mode := range []resource.ProtectionMode{resource.ProtectionEnforce, resource.ProtectionReport} {
		bound, missing, err := p.as(ctx, protectionBindings(mode))
		switch {
		case err != nil:
			return "", err
		case missing:
			return resource.InClusterMissing, nil
		case bound && policies:
			return resource.ProtectionInCluster(mode), nil
		}
	}
	return resource.InClusterChanged, nil
}

// as says whether the cluster holds want exactly, or misses one of them.
func (p *Protector) as(ctx context.Context, want []protectionObject) (same, missing bool, err error) {
	same = true
	for _, o := range want {
		got, err := p.client.Get(ctx, o.path())
		if errors.Is(err, kubernetes.ErrNotFound) {
			return false, true, nil
		}
		if err != nil {
			return false, false, protectionError("read", o, err)
		}
		if got.Metadata.DeletionTimestamp != "" {
			return false, true, nil
		}
		patch, err := specPatch(got.Spec, o.object.Spec)
		if err != nil {
			return false, false, protectionError("read", o, err)
		}
		same = same && patch == nil
	}
	return same, false, nil
}

// served says whether this cluster has admission policies at all.
func (p *Protector) served(ctx context.Context) (bool, error) {
	_, err := p.client.List(ctx, policiesPath)
	var status *kubernetes.StatusError
	if errors.Is(err, kubernetes.ErrNotFound) || (errors.As(err, &status) && status.Code == http.StatusNotFound) {
		return false, nil
	}
	if err != nil {
		return false, notAllowed(fmt.Errorf("list admission policies: %w", err))
	}
	return true, nil
}

// Protect creates or corrects whatever differs, the policies before the
// bindings that put them in force. An object already right isn't written.
func (p *Protector) Protect(ctx context.Context, mode resource.ProtectionMode, user string) error {
	if err := mode.Validate(); err != nil {
		return err
	}
	if user == "" {
		return errors.New("openchoreo: protection needs Serendip's name in the cluster: without it, it would lock Serendip out")
	}
	for _, o := range append(protectionPolicies(user), protectionBindings(mode)...) {
		got, err := p.client.Get(ctx, o.path())
		if errors.Is(err, kubernetes.ErrNotFound) {
			if _, err := p.client.Create(ctx, o.collection, o.object); err != nil {
				return protectionError("create", o, err)
			}
			continue
		}
		if err != nil {
			return protectionError("read", o, err)
		}
		patch, err := specPatch(got.Spec, o.object.Spec)
		if err != nil {
			return protectionError("read", o, err)
		}
		if patch == nil {
			continue
		}
		if _, err := p.client.Patch(ctx, o.path(), map[string]any{"spec": patch}); err != nil {
			return protectionError("change", o, err)
		}
	}
	return nil
}

// specPatch is the JSON merge patch that makes got equal want, or nil when
// it is already. A server-side apply wouldn't do: it leaves what somebody
// else added, such as a selector that lets most objects through.
func specPatch(got, want json.RawMessage) (map[string]any, error) {
	var g, w map[string]any
	if len(got) > 0 {
		if err := json.Unmarshal(got, &g); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(want, &w); err != nil {
		return nil, err
	}
	patch := mergePatch(g, w)
	if len(patch) == 0 {
		return nil, nil
	}
	return patch, nil
}

func mergePatch(got, want map[string]any) map[string]any {
	patch := map[string]any{}
	for k := range got {
		if _, keep := want[k]; !keep {
			patch[k] = nil
		}
	}
	for k, w := range want {
		g, there := got[k]
		if there && reflect.DeepEqual(g, w) {
			continue
		}
		gm, gok := g.(map[string]any)
		wm, wok := w.(map[string]any)
		if gok && wok {
			patch[k] = mergePatch(gm, wm)
			continue
		}
		patch[k] = w
	}
	return patch
}

func protectionError(did string, o protectionObject, err error) error {
	return notAllowed(fmt.Errorf("%s %s %s: %w", did, o.object.Kind, o.object.Metadata.Name, err))
}

// notAllowed marks a 403 for the reconciler, which says it differently from
// a cluster that doesn't answer.
func notAllowed(err error) error {
	var status *kubernetes.StatusError
	if errors.As(err, &status) && status.Code == http.StatusForbidden {
		return fmt.Errorf("%w: %w", reconcile.ErrProtectionNotAllowed, err)
	}
	return err
}
