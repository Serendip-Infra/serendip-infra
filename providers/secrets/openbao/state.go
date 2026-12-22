package openbao

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// OpenBao's data is one Pebble folder, safe to copy only while no OpenBao
// runs on it (spec 038 T001, ADR 0032).
var _ reconcile.StateKeeper = (*Provider)(nil)

var stateWorkload = kubernetes.Workload{
	Path:      "/apis/apps/v1/namespaces/" + Namespace + "/statefulsets/" + StatefulSetName,
	Namespace: Namespace,
}

var errNoCluster = errors.New("openbao: not connected to the cluster it runs on")

func (p *Provider) StateVolumes() []reconcile.StateVolume {
	return []reconcile.StateVolume{{Name: "data", Partition: Namespace, Claim: PVCName}}
}

func (p *Provider) StateVersion() string { return Image[strings.LastIndex(Image, ":")+1:] }

func (p *Provider) StopState(ctx context.Context) error { return p.setReplicas(ctx, 0) }

// StartState starts OpenBao. It comes up sealed, and State unseals it.
func (p *Provider) StartState(ctx context.Context) error { return p.setReplicas(ctx, 1) }

func (p *Provider) setReplicas(ctx context.Context, n int) error {
	if p.cluster == nil {
		return errNoCluster
	}
	if err := p.cluster.SetReplicas(ctx, stateWorkload, n); err != nil {
		return fmt.Errorf("openbao: set replicas to %d: %w", n, err)
	}
	return nil
}

// State says OpenBao serves only once it's unsealed, and unseals it when it
// isn't (WithUnseal). That's at most one try per stateUnsealEvery, so a
// start isn't held up by the longer wait that calls for Secrets keep to.
func (p *Provider) State(ctx context.Context) (reconcile.StateService, error) {
	if p.cluster == nil {
		return reconcile.StateService{}, errNoCluster
	}
	w, err := p.cluster.WorkloadState(ctx, stateWorkload)
	if err != nil {
		return reconcile.StateService{}, fmt.Errorf("openbao: state: %w", err)
	}
	s := reconcile.StateService{Stopped: w.Stopped}
	if !w.Ready {
		return s, nil
	}
	if p.unseal != nil {
		s.Serving = p.unsealed(ctx, stateUnsealEvery)
	} else if h, err := p.client.Health(ctx); err == nil { // no answer is not serving yet
		s.Serving = h.Initialized && !h.Sealed
	}
	return s, nil
}

const stateUnsealEvery = time.Second
