package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Stopping an app for a backup (spec 032 plan decision 10) sets the
// binding's replicas to 0, and starting it takes that away again, which
// leaves the component type's own default of 1: an app with a volume never
// runs more. It's a patch of that one field, so starting an app depends on
// nothing a Deploy does.

var _ reconcile.AppStopper = (*Provider)(nil)

func (p *Provider) StopApp(ctx context.Context, comp resource.Component, env resource.Environment) error {
	return p.setReplicas(ctx, comp, env, 0)
}

func (p *Provider) StartApp(ctx context.Context, comp resource.Component, env resource.Environment) error {
	return p.setReplicas(ctx, comp, env, nil)
}

func (p *Provider) setReplicas(ctx context.Context, comp resource.Component, env resource.Environment, n any) error {
	_, err := p.client.Patch(ctx, namespacedPath("releasebindings")+"/"+p.deploymentBindingName(comp.Metadata.ID, env.Metadata.ID),
		map[string]any{"spec": map[string]any{"componentTypeEnvironmentConfigs": map[string]any{"replicas": n}}})
	if err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("set the replicas of Component %s: %w", comp.Metadata.ID, err)
	}
	return nil
}

// AppState reads the workload and its pods, not the platform's Ready: that
// stays True for an app with no replicas (T009).
func (p *Provider) AppState(ctx context.Context, comp resource.Component, env resource.Environment) (reconcile.AppState, error) {
	ns, err := p.secretEnvNamespace(ctx, comp, env)
	if err != nil {
		return reconcile.AppState{}, err
	}
	if ns == "" {
		return reconcile.AppState{Stopped: true}, nil
	}
	sel := workloadSelector(p.componentName(comp.Metadata.ID), p.environmentObjectName(env.Metadata.ID))
	workloads, err := p.client.List(ctx, "/apis/apps/v1/namespaces/"+ns+"/deployments"+sel)
	if err != nil {
		return reconcile.AppState{}, fmt.Errorf("list Component %s's workloads: %w", comp.Metadata.ID, err)
	}
	st := reconcile.AppState{Stopped: true}
	for _, w := range workloads {
		var spec struct {
			Replicas *int32 `json:"replicas"`
		}
		var status struct {
			ObservedGeneration int64 `json:"observedGeneration"`
			ReadyReplicas      int32 `json:"readyReplicas"`
		}
		if err := json.Unmarshal(w.Spec, &spec); err != nil {
			return reconcile.AppState{}, fmt.Errorf("decode the workload %s: %w", w.Metadata.Name, err)
		}
		if len(w.Status) > 0 {
			if err := json.Unmarshal(w.Status, &status); err != nil {
				return reconcile.AppState{}, fmt.Errorf("decode the workload %s's status: %w", w.Metadata.Name, err)
			}
		}
		// A pod missing for a moment isn't a stopped app: its workload
		// would make another.
		if spec.Replicas == nil || *spec.Replicas != 0 || status.ObservedGeneration < w.Metadata.Generation {
			st.Stopped = false
		}
		st.Ready = st.Ready || (status.ReadyReplicas > 0 && (spec.Replicas == nil || *spec.Replicas > 0))
	}
	// Pods that are still stopping can still write.
	pods, err := p.client.List(ctx, "/api/v1/namespaces/"+ns+"/pods"+sel)
	if err != nil {
		return reconcile.AppState{}, fmt.Errorf("list Component %s's pods: %w", comp.Metadata.ID, err)
	}
	st.Stopped = st.Stopped && len(pods) == 0
	return st, nil
}
