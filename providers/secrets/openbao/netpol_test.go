package openbao

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// On Cilium, Ensure applies the policy (spec 036 plan decision 7) under
// Serendip's field manager, after the token-review binding and before the
// StatefulSet, so OpenBao's pod never runs unguarded.
func TestDeployer_Ensure_AppliesNetworkPolicyOnCilium(t *testing.T) {
	var got []appliedObject
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			t.Errorf("unexpected delete %s on Cilium", r.URL.Path)
		}
		applyRecorder(t, &got)(w, r)
	})
	if err := NewDeployer(client).WithCiliumPolicy(true).Ensure(context.Background()); err != nil {
		t.Fatalf("Ensure() = %v", err)
	}
	if len(got) != 12 {
		t.Fatalf("applied %d objects, want 12 (the 11 plus the policy)", len(got))
	}
	pol, sts := got[10], got[11]
	if pol.path != networkPolicyPath || sts.path != statefulSetPath {
		t.Fatalf("applies [10], [11] = %s, %s; want the policy, then the StatefulSet", pol.path, sts.path)
	}
	if pol.fieldManager != "serendip" || pol.force != "true" {
		t.Errorf("policy fieldManager=%q force=%q, want serendip/true", pol.fieldManager, pol.force)
	}

	var cnp struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
		Spec struct {
			EndpointSelector struct {
				MatchLabels map[string]string `json:"matchLabels"`
			} `json:"endpointSelector"`
			Ingress []struct {
				FromEntities  []string `json:"fromEntities"`
				FromEndpoints []struct {
					MatchLabels      map[string]string `json:"matchLabels"`
					MatchExpressions []struct {
						Key, Operator string
					} `json:"matchExpressions"`
				} `json:"fromEndpoints"`
				ToPorts []struct {
					Ports []struct{ Port, Protocol string } `json:"ports"`
				} `json:"toPorts"`
			} `json:"ingress"`
			Egress json.RawMessage `json:"egress"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(pol.raw, &cnp); err != nil {
		t.Fatal(err)
	}
	if cnp.APIVersion != "cilium.io/v2" || cnp.Kind != "CiliumNetworkPolicy" ||
		cnp.Metadata.Name != "serendip-openbao-ingress" || cnp.Metadata.Namespace != "serendip-system" {
		t.Errorf("policy object = %s %s %s/%s", cnp.APIVersion, cnp.Kind, cnp.Metadata.Namespace, cnp.Metadata.Name)
	}
	// It selects the pod the StatefulSet runs, and only that.
	if !reflect.DeepEqual(cnp.Spec.EndpointSelector.MatchLabels, openBaoPodLabels()) ||
		!strings.Contains(string(sts.body.Spec), `"template":{"metadata":{"labels":{"app":"openbao"}}`) {
		t.Errorf("endpointSelector %v doesn't match the StatefulSet's pod labels: %s", cnp.Spec.EndpointSelector.MatchLabels, sts.body.Spec)
	}
	// Ingress only: OpenBao's own calls (TokenReview) stay open.
	if cnp.Spec.Egress != nil {
		t.Errorf("policy restricts egress: %s", cnp.Spec.Egress)
	}
	if len(cnp.Spec.Ingress) != 2 {
		t.Fatalf("ingress rules = %d, want 2", len(cnp.Spec.Ingress))
	}
	for i, rule := range cnp.Spec.Ingress {
		if len(rule.ToPorts) != 1 || len(rule.ToPorts[0].Ports) != 1 ||
			rule.ToPorts[0].Ports[0].Port != "8200" || rule.ToPorts[0].Ports[0].Protocol != "TCP" {
			t.Errorf("ingress[%d] ports = %+v, want 8200/TCP only", i, rule.ToPorts)
		}
	}
	// serendipd's Service-proxy hop and the kubelet.
	if want := []string{"kube-apiserver", "host", "remote-node"}; !reflect.DeepEqual(cnp.Spec.Ingress[0].FromEntities, want) {
		t.Errorf("fromEntities = %v, want %v", cnp.Spec.Ingress[0].FromEntities, want)
	}
	eps := cnp.Spec.Ingress[1].FromEndpoints
	if len(eps) != 2 {
		t.Fatalf("fromEndpoints = %+v, want the CSI namespace and labelled pods", eps)
	}
	if !reflect.DeepEqual(eps[0].MatchLabels, map[string]string{"k8s:io.kubernetes.pod.namespace": "serendip-secretfiles"}) || len(eps[0].MatchExpressions) != 0 {
		t.Errorf("fromEndpoints[0] = %+v, want the secret-files namespace", eps[0])
	}
	// Labelled pods in every namespace: without the namespace term the
	// selector would match serendip-system only.
	if !reflect.DeepEqual(eps[1].MatchLabels, map[string]string{"serendip.dev/identity": "true"}) ||
		len(eps[1].MatchExpressions) != 1 || eps[1].MatchExpressions[0].Key != "k8s:io.kubernetes.pod.namespace" || eps[1].MatchExpressions[0].Operator != "Exists" {
		t.Errorf("fromEndpoints[1] = %+v, want serendip.dev/identity=true in any namespace", eps[1])
	}
}

// Elsewhere Ensure applies no policy and deletes one an earlier run left;
// a delete that fails for another reason fails Ensure, naming the policy.
func TestDeployer_Ensure_RemovesNetworkPolicyElsewhere(t *testing.T) {
	for _, tc := range []struct {
		name    string
		code    int
		wantErr bool
	}{
		{"none there", http.StatusNotFound, false},
		{"left by an earlier run", http.StatusOK, false},
		{"delete fails", http.StatusForbidden, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []appliedObject
			deletes := 0
			client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == networkPolicyPath {
					deletes++
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.code)
					w.Write([]byte(`{"kind":"Status"}`))
					return
				}
				applyRecorder(t, &got)(w, r)
			})
			err := NewDeployer(client).WithCiliumPolicy(false).Ensure(context.Background())
			if deletes != 1 {
				t.Errorf("deletes = %d, want 1", deletes)
			}
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "network policy serendip-openbao-ingress") {
					t.Errorf("Ensure() = %v, want an error naming the policy", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Ensure() = %v", err)
			}
			for _, a := range got {
				if a.path == networkPolicyPath {
					t.Errorf("applied the policy off Cilium")
				}
			}
		})
	}
}

// storedNetworkPolicy is the policy as the API server answers it: spec as
// applied, with status conditions.
func storedNetworkPolicy(t *testing.T, edit func(spec map[string]any), conditions string) []byte {
	t.Helper()
	pol := networkPolicy()
	// Through JSON, as stored: a hand edit then changes a plain map.
	b, _ := json.Marshal(pol["spec"])
	var spec map[string]any
	json.Unmarshal(b, &spec)
	if edit != nil {
		edit(spec)
	}
	out, err := json.Marshal(map[string]any{
		"apiVersion": "cilium.io/v2", "kind": "CiliumNetworkPolicy",
		"metadata": pol["metadata"], "spec": spec,
		"status": json.RawMessage(`{"conditions":` + conditions + `}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// PodAccessRestricted says whether the policy is in place as applied and
// accepted: false without it, edited by hand, not (yet) valid, or without
// a cluster; an error when the cluster can't be asked.
func TestProvider_PodAccessRestricted(t *testing.T) {
	ctx := context.Background()
	if got, err := NewProvider(nil).PodAccessRestricted(ctx); got || err != nil {
		t.Errorf("without a cluster = %v, %v; want false", got, err)
	}
	valid := `[{"type":"Valid","status":"True","message":"Policy validation succeeded"}]`
	for _, tc := range []struct {
		name    string
		code    int
		body    []byte
		want    bool
		wantErr bool
	}{
		{"in place", http.StatusOK, storedNetworkPolicy(t, nil, valid), true, false},
		{"not there", http.StatusNotFound, []byte(`{"kind":"Status"}`), false, false},
		{"can't be read", http.StatusInternalServerError, []byte(`{"kind":"Status"}`), false, true},
		{"edited by hand", http.StatusOK, storedNetworkPolicy(t, func(spec map[string]any) {
			spec["ingress"] = append(spec["ingress"].([]any), map[string]any{"fromEntities": []any{"all"}})
		}, valid), false, false},
		{"refused by Cilium", http.StatusOK, storedNetworkPolicy(t, nil, `[{"type":"Valid","status":"False"}]`), false, false},
		{"not validated yet", http.StatusOK, storedNetworkPolicy(t, nil, `[]`), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != networkPolicyPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.code)
				w.Write(tc.body)
			})
			got, err := NewProvider(nil).WithCluster(client).PodAccessRestricted(ctx)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Errorf("PodAccessRestricted() = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
