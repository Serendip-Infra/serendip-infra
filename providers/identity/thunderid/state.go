package thunderid

import (
	"context"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// State stops and starts ThunderID for a platform backup, and says where
// its data is: SQLite files, its keys and one secret, in three volumes that
// the chart makes (spec 038 T001, ADR 0032).
type State struct {
	client *kubernetes.Client
}

var _ reconcile.StateKeeper = (*State)(nil)

func NewState(client *kubernetes.Client) *State { return &State{client: client} }

var stateWorkload = kubernetes.Workload{
	Path:      "/apis/apps/v1/namespaces/" + Namespace + "/deployments/" + Release + "-deployment",
	Namespace: Namespace,
}

func (s *State) StateVolumes() []reconcile.StateVolume {
	var out []reconcile.StateVolume
	for _, name := range []string{"database", "certs", "secrets"} {
		out = append(out, reconcile.StateVolume{Name: name, Partition: Namespace, Claim: Release + "-" + name + "-pvc"})
	}
	return out
}

func (s *State) StateVersion() string { return ImageTag }

func (s *State) StopState(ctx context.Context) error  { return s.setReplicas(ctx, 0) }
func (s *State) StartState(ctx context.Context) error { return s.setReplicas(ctx, 1) }

func (s *State) setReplicas(ctx context.Context, n int) error {
	if err := s.client.SetReplicas(ctx, stateWorkload, n); err != nil {
		return fmt.Errorf("thunderid: set replicas to %d: %w", n, err)
	}
	return nil
}

func (s *State) State(ctx context.Context) (reconcile.StateService, error) {
	w, err := s.client.WorkloadState(ctx, stateWorkload)
	if err != nil {
		return reconcile.StateService{}, fmt.Errorf("thunderid: state: %w", err)
	}
	// Not answering yet is not serving, rather than an error.
	return reconcile.StateService{Stopped: w.Stopped, Serving: w.Ready && CheckReady(ctx, s.client) == nil}, nil
}
