package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Workload is a Deployment or StatefulSet.
type Workload struct {
	// Path is the object's path on the API server.
	Path      string
	Namespace string
}

// SetReplicas changes how many pods w has. ErrNotFound when there's no such
// workload.
func (c *Client) SetReplicas(ctx context.Context, w Workload, n int) error {
	_, err := c.Patch(ctx, w.Path, map[string]any{"spec": map[string]any{"replicas": n}})
	return err
}

// WorkloadState is what runs of a workload.
type WorkloadState struct {
	// Stopped is true when it has no pod, not even one that's stopping, and
	// makes none.
	Stopped bool
	// Ready is true when one of its pods is.
	Ready bool
}

// WorkloadState reads w and its pods. ErrNotFound when there's no such
// workload.
func (c *Client) WorkloadState(ctx context.Context, w Workload) (WorkloadState, error) {
	obj, err := c.Get(ctx, w.Path)
	if err != nil {
		return WorkloadState{}, err
	}
	var spec struct {
		Replicas *int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
	}
	var status struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		ReadyReplicas      int   `json:"readyReplicas"`
	}
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return WorkloadState{}, fmt.Errorf("kubernetes: decode %s: %w", w.Path, err)
	}
	if len(obj.Status) > 0 {
		if err := json.Unmarshal(obj.Status, &status); err != nil {
			return WorkloadState{}, fmt.Errorf("kubernetes: decode the status of %s: %w", w.Path, err)
		}
	}
	// Until the controller has seen the change, it may still make a pod.
	if spec.Replicas == nil || *spec.Replicas != 0 || status.ObservedGeneration < obj.Metadata.Generation {
		return WorkloadState{Ready: status.ReadyReplicas > 0 && (spec.Replicas == nil || *spec.Replicas > 0)}, nil
	}
	// Its own selector: with labels written down here, a renamed one would
	// find no pod, and a service that still runs would look stopped.
	var labels []string
	for k, v := range spec.Selector.MatchLabels {
		labels = append(labels, k+"="+v)
	}
	if len(labels) == 0 {
		return WorkloadState{}, fmt.Errorf("kubernetes: %s doesn't say which pods are its own", w.Path)
	}
	slices.Sort(labels)
	pods, err := c.List(ctx, "/api/v1/namespaces/"+url.PathEscape(w.Namespace)+"/pods?labelSelector="+url.QueryEscape(strings.Join(labels, ",")))
	if err != nil {
		return WorkloadState{}, fmt.Errorf("kubernetes: list the pods of %s: %w", w.Path, err)
	}
	for _, p := range pods {
		var status struct {
			Phase string `json:"phase"`
		}
		if len(p.Status) > 0 {
			if err := json.Unmarshal(p.Status, &status); err != nil {
				return WorkloadState{}, fmt.Errorf("kubernetes: decode pod %s: %w", p.Metadata.Name, err)
			}
		}
		// One that's still stopping can still write; one that ended can't.
		if status.Phase != "Succeeded" && status.Phase != "Failed" {
			return WorkloadState{}, nil
		}
	}
	return WorkloadState{Stopped: true}, nil
}
