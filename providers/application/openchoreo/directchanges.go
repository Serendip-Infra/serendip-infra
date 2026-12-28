package openchoreo

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Direct changes (spec 035 plan decision 13): the platform's objects that
// something other than Serendip or the platform itself wrote to, as far as
// the cluster recorded it. The record is of tools, not of people, and each
// tool names itself.

const (
	platformGroup  = "openchoreo.dev"
	bootstrapLabel = "openchoreo.io/bootstrap"

	// maxChangedFields caps the fields named for one change.
	maxChangedFields = 20
)

var _ reconcile.DirectChangeReader = (*Protector)(nil)

// platformTools write the platform's objects without going around Serendip.
var platformTools = []string{
	kubernetes.FieldManager,
	// Serendip before it named itself on every write (T025).
	"Go-http-client",
	// Serendip runs Helm for charts, which keeps its own name.
	"helm",
	// The platform's controllers.
	"manager",
	// Kubernetes' clean-up of a deleted owner or Namespace.
	"kube-controller-manager",
}

// serendipKinds is which of Serendip's kinds the label serendip.dev/id on an
// object of the platform's is about.
var serendipKinds = map[string]resource.Kind{
	"Project":               resource.KindApplication,
	"ProjectReleaseBinding": resource.KindApplication,
	"Component":             resource.KindComponent,
	"Workload":              resource.KindComponent,
	"ComponentRelease":      resource.KindComponent,
	"ReleaseBinding":        resource.KindDeployment,
	"Environment":           resource.KindEnvironment,
	"DeploymentPipeline":    resource.KindProject,
}

// DirectChanges reads the cluster's record on every object of the platform's
// API group, and on the NetworkPolicy that closes its API. A platform that
// isn't installed has none.
func (p *Protector) DirectChanges(ctx context.Context) ([]resource.DirectChange, error) {
	raw, err := p.client.GetRaw(ctx, strings.TrimSuffix(clusterPath(""), "/"))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("openchoreo: read the platform's kinds: %w", err)
	}
	var served struct {
		Resources []struct {
			Name  string   `json:"name"`
			Kind  string   `json:"kind"`
			Verbs []string `json:"verbs"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(raw, &served); err != nil {
		return nil, fmt.Errorf("openchoreo: decode the platform's kinds: %w", err)
	}
	var out []resource.DirectChange
	read := func(kind, path string, only string) error {
		err := p.client.ListMetadata(ctx, path, func(m kubernetes.ObjectMetadata) error {
			if only != "" && m.Name != only {
				return nil
			}
			found, err := directChanges(kind, m)
			out = append(out, found...)
			return err
		})
		if err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("openchoreo: read what changed each %s: %w", kind, err)
		}
		return nil
	}
	for _, r := range served.Resources {
		if strings.Contains(r.Name, "/") || !slices.Contains(r.Verbs, "list") {
			continue
		}
		if err := read(r.Kind, clusterPath(r.Name), ""); err != nil {
			return nil, err
		}
	}
	if err := read("NetworkPolicy", apiPoliciesPath, apiDenyPolicyName); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b resource.DirectChange) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Object.Kind, b.Object.Kind), cmp.Compare(a.Object.Name, b.Object.Name), cmp.Compare(a.Tool, b.Tool))
	})
	return out, nil
}

// directChanges are one object's, one for each tool: the cluster records a
// tool's writes to a status, or by another operation, apart.
func directChanges(kind string, m kubernetes.ObjectMetadata) ([]resource.DirectChange, error) {
	var out []resource.DirectChange
	for _, f := range m.ManagedFields {
		if slices.Contains(platformTools, f.Manager) {
			continue
		}
		// The platform chart's install job runs `kubectl apply` for the
		// platform's own roles. A person's `kubectl apply` to one of those
		// looks the same.
		if f.Manager == "kubectl-client-side-apply" && m.Labels[bootstrapLabel] == "true" {
			continue
		}
		fields, err := fieldPaths(f.FieldsV1)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", kind, m.Name, err)
		}
		if i := slices.IndexFunc(out, func(c resource.DirectChange) bool { return c.Tool == f.Manager }); i >= 0 {
			if at := f.Time.UTC(); at.After(out[i].At) {
				out[i].At = at
			}
			out[i].Fields = append(out[i].Fields, fields...)
			continue
		}
		c := resource.DirectChange{Object: resource.PlatformObject{Kind: kind, Namespace: m.Namespace, Name: m.Name},
			Tool: f.Manager, At: f.Time.UTC(), Fields: fields}
		if of, ok := serendipKinds[kind]; ok && m.Labels[labelSerendipID] != "" {
			c.Resource = &resource.ChangedResource{Kind: of, ID: m.Labels[labelSerendipID], Name: m.Labels[labelSerendipName]}
		}
		out = append(out, c)
	}
	for i := range out {
		c := &out[i]
		slices.Sort(c.Fields)
		c.Fields = slices.Compact(c.Fields)
		if n := len(c.Fields); n > maxChangedFields {
			c.Fields, c.MoreFields = c.Fields[:maxChangedFields], n-maxChangedFields
		}
	}
	return out, nil
}

// fieldPaths are the fields a FieldsV1 names, sorted: "spec.state",
// "spec.ports[name=http].port", "metadata.labels[serendip.dev/id]".
func fieldPaths(raw json.RawMessage) ([]string, error) {
	out := []string{} // [] in the answer, not null
	if len(raw) == 0 {
		return out, nil
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("decode its managed fields: %w", err)
	}
	var walk func(at string, node map[string]any)
	walk = func(at string, node map[string]any) {
		leaf := true
		for key, under := range node {
			if key == "." {
				continue
			}
			leaf = false
			below, _ := under.(map[string]any)
			walk(at+fieldStep(at, key), below)
		}
		if leaf && at != "" {
			out = append(out, at)
		}
	}
	walk("", tree)
	slices.Sort(out)
	return out, nil
}

// fieldStep is one key of a FieldsV1 as a path's next step: f:<field>,
// k:<a list element's keys>, v:<a set's value> or i:<an index>.
func fieldStep(at, key string) string {
	kind, name, _ := strings.Cut(key, ":")
	switch kind {
	case "f":
		if strings.ContainsAny(name, "./") {
			return "[" + name + "]"
		}
		if at == "" {
			return name
		}
		return "." + name
	case "k":
		var keys map[string]any
		if json.Unmarshal([]byte(name), &keys) != nil {
			break
		}
		parts := make([]string, 0, len(keys))
		for k, v := range keys {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
		slices.Sort(parts)
		return "[" + strings.Join(parts, ",") + "]"
	case "v":
		var v any
		if json.Unmarshal([]byte(name), &v) == nil {
			return fmt.Sprintf("[%v]", v)
		}
	}
	return "[" + name + "]"
}
