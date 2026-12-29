package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// apiPoliciesPath are the NetworkPolicies beside the platform's API, the one
// that closes it (apiDenyPolicy) among them.
const apiPoliciesPath = "/apis/networking.k8s.io/v1/namespaces/" + ControlPlaneNamespace + "/networkpolicies"

// PlatformAPI says whether NetworkPolicies keep other pods away from the
// platform's API (risk register RP-018). apiDenyPolicy goes by a label, so
// the API's pods are found by what they run instead: one whose label was
// changed is open, and this says so.
//
// It reads Kubernetes' NetworkPolicies only: a network plugin's own policies,
// or one that enforces none, it can't see.
func (p *Protector) PlatformAPI(ctx context.Context) (resource.PlatformAPI, error) {
	fail := func(what string, err error) (resource.PlatformAPI, error) {
		return resource.PlatformAPI{}, fmt.Errorf("read %s: %w", what, err)
	}
	pods, err := apiPods(ctx, p.client)
	if err != nil {
		return fail("the platform API's pods", err)
	}
	policies, err := p.client.List(ctx, apiPoliciesPath)
	if err != nil {
		return fail("the platform API's network policies", err)
	}
	if len(pods) == 0 {
		if slices.ContainsFunc(policies, func(o kubernetes.Object) bool { return o.Metadata.Name == apiDenyPolicyName }) {
			return resource.PlatformAPI{State: resource.PlatformAPINoPods}, nil
		}
		return resource.PlatformAPI{State: resource.PlatformAPINotInstalled}, nil
	}
	var open []string
	for _, pod := range pods {
		why, err := podOpen(pod, policies)
		if err != nil {
			return resource.PlatformAPI{}, err
		}
		if why != "" {
			open = append(open, "pod "+pod.Metadata.Name+": "+why)
		}
	}
	if len(open) > 0 {
		slices.Sort(open)
		return resource.PlatformAPI{State: resource.PlatformAPIOpen, Detail: "It asks for no sign-in: " + strings.Join(open, "; ")}, nil
	}
	return resource.PlatformAPI{State: resource.PlatformAPIClosed}, nil
}

// apiPods are the pods that run the platform's API, whatever their labels:
// by the container's name in the chart, or its image's.
func apiPods(ctx context.Context, client *kubernetes.Client) ([]kubernetes.Object, error) {
	pods, err := client.List(ctx, "/api/v1/namespaces/"+ControlPlaneNamespace+"/pods")
	if err != nil {
		return nil, err
	}
	var out []kubernetes.Object
	for _, pod := range pods {
		var spec struct {
			Containers []struct {
				Name  string `json:"name"`
				Image string `json:"image"`
			} `json:"containers"`
		}
		var status struct {
			Phase string `json:"phase"`
		}
		if err := errors.Join(unmarshalIf(pod.Spec, &spec), unmarshalIf(pod.Status, &status)); err != nil {
			return nil, fmt.Errorf("decode pod %s: %w", pod.Metadata.Name, err)
		}
		if status.Phase == "Succeeded" || status.Phase == "Failed" {
			continue
		}
		for _, c := range spec.Containers {
			if c.Name == "api-server" || strings.Contains(c.Image[strings.LastIndex(c.Image, "/")+1:], "openchoreo-api") {
				out = append(out, pod)
				break
			}
		}
	}
	return out, nil
}

// podOpen says why traffic can reach pod, or "" when none can: some policy
// must select it for incoming traffic, and since policies add up, none that
// does may let any in.
func podOpen(pod kubernetes.Object, policies []kubernetes.Object) (string, error) {
	covered := false
	for _, o := range policies {
		var spec struct {
			PodSelector podSelector       `json:"podSelector"`
			PolicyTypes []string          `json:"policyTypes"`
			Ingress     []json.RawMessage `json:"ingress"`
		}
		if err := unmarshalIf(o.Spec, &spec); err != nil {
			return "", fmt.Errorf("decode NetworkPolicy %s: %w", o.Metadata.Name, err)
		}
		if !slices.Contains(spec.PolicyTypes, "Ingress") || !spec.PodSelector.selects(pod.Metadata.Labels) {
			continue
		}
		if len(spec.Ingress) > 0 {
			return "the network policy " + o.Metadata.Name + " lets traffic in", nil
		}
		covered = true
	}
	if !covered {
		return "no network policy covers it", nil
	}
	return "", nil
}

func unmarshalIf(raw json.RawMessage, into any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, into)
}

// podSelector is a Kubernetes label selector; an empty one selects all.
type podSelector struct {
	MatchLabels      map[string]string `json:"matchLabels"`
	MatchExpressions []struct {
		Key      string   `json:"key"`
		Operator string   `json:"operator"`
		Values   []string `json:"values"`
	} `json:"matchExpressions"`
}

func (s podSelector) selects(labels map[string]string) bool {
	for k, want := range s.MatchLabels {
		if got, ok := labels[k]; !ok || got != want {
			return false
		}
	}
	for _, e := range s.MatchExpressions {
		got, has := labels[e.Key]
		ok := false
		switch e.Operator {
		case "In":
			ok = has && slices.Contains(e.Values, got)
		case "NotIn":
			ok = !has || !slices.Contains(e.Values, got)
		case "Exists":
			ok = has
		case "DoesNotExist":
			ok = !has
		}
		if !ok {
			return false
		}
	}
	return true
}
