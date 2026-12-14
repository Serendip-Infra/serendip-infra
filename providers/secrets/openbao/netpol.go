package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Who may reach OpenBao (spec 036 plan decision 7). On Cilium, a
// CiliumNetworkPolicy on OpenBao's pod lets in port 8200 only from:
//   - the API server, the host and other nodes: serendipd's Service-proxy
//     hop, and the kubelet's probes;
//   - pods in FilesNamespace, the secret-files package's CSI provider;
//   - pods labelled WorkloadPodLabel, in any namespace: pods with a
//     workload identity.
//
// Every other pod is refused before it can try a sign-in. The label is
// self-asserted (anyone who may create a pod can set it), so the policy is
// defence in depth on top of TLS; the Kubernetes sign-in and the role
// remain the gate (RP-229). Elsewhere (kindnet, or a network layer
// Serendip doesn't know) there's no policy.
const NetworkPolicyName = "serendip-openbao-ingress"

const networkPolicyPath = "/apis/cilium.io/v2/namespaces/" + Namespace + "/ciliumnetworkpolicies/" + NetworkPolicyName

// podNamespaceLabel is the namespace of a pod as Cilium labels it. A
// selector naming it reaches past the policy's own namespace.
const podNamespaceLabel = "k8s:io.kubernetes.pod.namespace"

// WithCiliumPolicy says whether the cluster's network layer is Cilium:
// Ensure then applies the policy, and otherwise deletes one an earlier
// run left (it would be held by nothing), so the policy exists exactly
// where it's enforced. Checked on K3s 1.36 with Cilium 1.20.5 (T001,
// T012).
func (d *Deployer) WithCiliumPolicy(on bool) *Deployer {
	d.ciliumPolicy = on
	return d
}

// networkPolicy is the CiliumNetworkPolicy, as applied.
func networkPolicy() map[string]any {
	port8200 := []map[string]any{{"ports": []map[string]any{{"port": strconv.Itoa(ListenPort), "protocol": "TCP"}}}}
	return map[string]any{
		"apiVersion": "cilium.io/v2",
		"kind":       "CiliumNetworkPolicy",
		"metadata":   map[string]any{"name": NetworkPolicyName, "namespace": Namespace},
		"spec": map[string]any{
			// The StatefulSet's pod labels (ensureStatefulSet).
			"endpointSelector": map[string]any{"matchLabels": openBaoPodLabels()},
			"ingress": []map[string]any{
				{
					"fromEntities": []string{"kube-apiserver", "host", "remote-node"},
					"toPorts":      port8200,
				},
				{
					"fromEndpoints": []map[string]any{
						{"matchLabels": map[string]string{podNamespaceLabel: FilesNamespace}},
						{
							"matchLabels": map[string]string{WorkloadPodLabel: "true"},
							// Without a namespace term, a selector in a
							// namespaced policy matches its own namespace
							// only.
							"matchExpressions": []map[string]any{{"key": podNamespaceLabel, "operator": "Exists"}},
						},
					},
					"toPorts": port8200,
				},
			},
		},
	}
}

// ensureNetworkPolicy applies the policy on Cilium and removes it
// elsewhere. Where Cilium's API isn't served, the delete answers 404,
// which is nothing to remove.
func (d *Deployer) ensureNetworkPolicy(ctx context.Context) error {
	if d.ciliumPolicy {
		return d.client.ApplyRaw(ctx, networkPolicyPath, networkPolicy(), kubernetes.FieldManager)
	}
	if err := d.client.Delete(ctx, networkPolicyPath); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return err
	}
	return nil
}

var _ reconcile.PodAccessReporter = (*Provider)(nil)

// storedPolicy is the part of the policy as stored that PodAccessRestricted
// checks.
type storedPolicy struct {
	Spec   json.RawMessage `json:"spec"`
	Status struct {
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

// PodAccessRestricted reports whether the policy is in place as applied:
// stored with the spec networkPolicy makes (a hand edit doesn't count) and
// accepted by Cilium (its Valid condition). False without one (not on
// Cilium) or without a cluster. GET /v1/secrets/status also requires that
// the network layer enforces policies.
func (p *Provider) PodAccessRestricted(ctx context.Context) (bool, error) {
	if p.cluster == nil {
		return false, nil
	}
	raw, err := p.cluster.GetRaw(ctx, networkPolicyPath)
	switch {
	case errors.Is(err, kubernetes.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("openbao: read network policy %s: %w", NetworkPolicyName, err)
	}
	var got storedPolicy
	if err := json.Unmarshal(raw, &got); err != nil {
		return false, fmt.Errorf("openbao: decode network policy %s: %w", NetworkPolicyName, err)
	}
	same, err := sameJSON(got.Spec, networkPolicy()["spec"])
	if err != nil || !same {
		return false, err
	}
	for _, c := range got.Status.Conditions {
		if c.Type == "Valid" {
			return c.Status == "True", nil
		}
	}
	return false, nil
}

// sameJSON reports whether stored and want hold the same JSON value,
// whatever the key order.
func sameJSON(stored json.RawMessage, want any) (bool, error) {
	var a, b any
	if len(stored) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(stored, &a); err != nil {
		return false, fmt.Errorf("openbao: decode network policy %s spec: %w", NetworkPolicyName, err)
	}
	wb, err := json.Marshal(want)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(wb, &b); err != nil {
		return false, err
	}
	return reflect.DeepEqual(a, b), nil
}
