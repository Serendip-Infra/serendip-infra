package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// DefaultDataPlaneName is the name of the one DataPlane CR this spec
// registers -- a single-cluster co-located install (control plane and
// data plane are the same K3s cluster, confirmed as an officially
// supported topology, plan.md) needs exactly one.
const DefaultDataPlaneName = "default"

// clusterAgentTLSSecretName/clusterAgentTLSSecretKey are the data
// plane chart's own defaults (clusterAgent.tls.secretName,
// clusterAgent.tls.generateCerts=true's self-signed Certificate) --
// confirmed directly against the pulled chart's templates/values.yaml
// during planning, not assumed. The DataPlane CR's
// spec.clusterAgent.clientCA must reference this exact Secret for the
// control plane to trust the data plane's cluster-agent connection.
const (
	clusterAgentTLSSecretName = "cluster-agent-tls"
	clusterAgentTLSSecretKey  = "ca.crt"
)

// dataPlaneAPIPath is this CRD's REST path (group openchoreo.dev,
// version v1alpha1, namespaced, plural "dataplanes" -- confirmed
// directly against the installed CRD, crds/openchoreo.dev_dataplanes.yaml).
func dataPlaneAPIPath(namespace string) string {
	return fmt.Sprintf("/apis/openchoreo.dev/v1alpha1/namespaces/%s/dataplanes", namespace)
}

// dataPlaneSpec mirrors just the fields this package owns on the DataPlane:
// the cluster agent's client CA, and the external gateway routes attach
// to. The CRD's real schema has more (observabilityPlaneRef,
// secretStoreRef, ...), all optional and left unset here.
type dataPlaneSpec struct {
	ClusterAgent dataPlaneClusterAgent `json:"clusterAgent"`
	Gateway      dataPlaneGateway      `json:"gateway"`
}

type dataPlaneClusterAgent struct {
	ClientCA dataPlaneClientCA `json:"clientCA"`
}

type dataPlaneClientCA struct {
	SecretKeyRef dataPlaneSecretKeyRef `json:"secretKeyRef"`
}

type dataPlaneSecretKeyRef struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	Key       string `json:"key"`
}

type dataPlaneGateway struct {
	Ingress dataPlaneIngress `json:"ingress"`
}

type dataPlaneIngress struct {
	External gatewayEndpointSpec `json:"external"`
}

// DataPlane registers the one DataPlane CR this single-cluster install
// needs, and serves apps over HTTPS (spec 034 plan decision 8): it is the
// HTTPS reconciler's reconcile.ApplicationHTTPS. It keeps the domain it
// was last given, so the foundations loop's Ensure doesn't undo it.
type DataPlane struct {
	client *kubernetes.Client

	// applying (a one-slot semaphore, so a wait honours the caller's
	// context) serializes the applies of Ensure (the foundations loop)
	// and EnsureAppsHTTPS (the HTTPS reconciler), and guards what's
	// below, so an older shape never lands after a newer one.
	applying chan struct{}
	// ep is the gateway from the foundations' last Ensure.
	ep    reconcile.GatewayEndpoint
	hasEP bool
	// domain is the HTTPS domain EnsureAppsHTTPS last asked for ("" is
	// plain HTTP), kept even when its apply failed (it was asked for once
	// the gateway was ready, so the foundations loop may apply it too);
	// told says it has been asked since this process started.
	domain string
	told   bool
}

var _ reconcile.ApplicationHTTPS = (*DataPlane)(nil)

// NewDataPlane returns the DataPlane, with nothing applied yet.
func NewDataPlane(client *kubernetes.Client) *DataPlane {
	return &DataPlane{client: client, applying: make(chan struct{}, 1)}
}

// lock takes the apply lock, or gives up with ctx.
func (d *DataPlane) lock(ctx context.Context) error {
	select {
	case d.applying <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("openchoreo: wait for the DataPlane's other apply: %w", ctx.Err())
	}
}

func (d *DataPlane) unlock() { <-d.applying }

// Ensure server-side-applies the one DataPlane CR this single-cluster
// install needs, in ControlPlaneNamespace: nothing can deploy through
// OpenChoreo until it exists. It trusts the data plane chart's
// cluster-agent certificate, and points external ingress at the shared
// gateway ep, so external Workload endpoints render HTTPRoutes attached
// to it. The gateway is configured on the DataPlane rather than the
// Environment because the release controller watches DataPlanes and
// re-renders on change. Safe to call repeatedly (cmd's foundations loop
// does); a no-drift apply stores nothing.
//
// It applies the HTTPS domain EnsureAppsHTTPS last asked for. Until that
// has been asked since this process started, a DataPlane already serving
// apps over HTTPS is left as it is: the HTTPS reconciler's first pass
// applies it, and plain HTTP first would send every app's route through
// two re-renders for nothing.
func (d *DataPlane) Ensure(ctx context.Context, ep reconcile.GatewayEndpoint) error {
	if err := d.lock(ctx); err != nil {
		return err
	}
	defer d.unlock()
	d.ep, d.hasEP = ep, true
	if !d.told {
		serving, err := d.servesHTTPS(ctx)
		if err != nil {
			return err
		}
		if serving {
			return nil
		}
	}
	_, err := d.apply(ctx)
	return err
}

// EnsureAppsHTTPS points apps' routes at the gateway's https listener
// under domain, so OpenChoreo reports https URLs, or back at plain HTTP
// with "", and keeps domain for Ensure. It reports whether OpenChoreo has
// taken the change; it doesn't wait for it.
func (d *DataPlane) EnsureAppsHTTPS(ctx context.Context, domain string) (bool, string, string, error) {
	if err := d.lock(ctx); err != nil {
		return false, "", "", err
	}
	defer d.unlock()
	if !d.hasEP {
		// The foundations haven't run since start: the gateway isn't
		// known yet.
		return false, "", "", reconcile.ErrProviderNotReady
	}
	d.domain, d.told = domain, true
	applied, err := d.apply(ctx)
	if err != nil {
		return false, "", "", err
	}
	var st struct {
		ObservedGeneration int64 `json:"observedGeneration"`
	}
	if len(applied.Status) > 0 {
		if err := json.Unmarshal(applied.Status, &st); err != nil {
			return false, "", "", fmt.Errorf("openchoreo: decode DataPlane %s status: %w", DefaultDataPlaneName, err)
		}
	}
	// OpenChoreo 1.3.1 reports the DataPlane's observedGeneration
	// (VERSIONS.md). It says the platform has the change, not that every
	// app's route is rendered again: each Deployment's reachability
	// reports its own https URL when it is.
	if st.ObservedGeneration < applied.Metadata.Generation {
		return false, "DataPlaneNotObserved", "the application platform hasn't taken the DataPlane's change yet", nil
	}
	return true, "", "", nil
}

// apply applies the DataPlane in the current shape; the caller holds the
// lock.
func (d *DataPlane) apply(ctx context.Context) (kubernetes.Object, error) {
	ingress := gatewayEndpointSpec{Name: d.ep.Name, Namespace: d.ep.Namespace}
	if d.domain == "" {
		ingress.HTTP = &gatewayListener{Port: d.ep.Port, Host: d.ep.Host}
	} else {
		// https alone: the route's hostnames come from both blocks, and
		// the gateway's port 80 refuses apps' routes anyway (T002).
		ingress.HTTPS = &gatewayListener{ListenerName: httpsListenerName, Port: httpsPort, Host: d.domain}
	}
	applied, err := apply(ctx, d.client, dataPlaneAPIPath(ControlPlaneNamespace), kubernetes.Object{
		APIVersion: apiVersion,
		Kind:       "DataPlane",
		Metadata:   kubernetes.ObjectMeta{Name: DefaultDataPlaneName, Namespace: ControlPlaneNamespace},
		Spec: mustJSON(dataPlaneSpec{
			ClusterAgent: dataPlaneClusterAgent{
				ClientCA: dataPlaneClientCA{
					SecretKeyRef: dataPlaneSecretKeyRef{
						Name:      clusterAgentTLSSecretName,
						Namespace: DataPlaneNamespace,
						Key:       clusterAgentTLSSecretKey,
					},
				},
			},
			Gateway: dataPlaneGateway{Ingress: dataPlaneIngress{External: ingress}},
		}),
	})
	if err != nil {
		return kubernetes.Object{}, fmt.Errorf("openchoreo: %w", err)
	}
	return applied, nil
}

// servesHTTPS says whether the DataPlane has the https block; the caller
// holds the lock.
func (d *DataPlane) servesHTTPS(ctx context.Context) (bool, error) {
	obj, err := d.client.Get(ctx, dataPlaneAPIPath(ControlPlaneNamespace)+"/"+DefaultDataPlaneName)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("openchoreo: get DataPlane %s: %w", DefaultDataPlaneName, err)
	}
	var spec dataPlaneSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return false, fmt.Errorf("openchoreo: decode DataPlane %s: %w", DefaultDataPlaneName, err)
	}
	return spec.Gateway.Ingress.External.HTTPS != nil, nil
}

// GatewayProxyLabels are the pod labels the shared gateway's proxies must
// carry. Every component OpenChoreo renders gets a NetworkPolicy admitting
// traffic on its exposed ports only from same-namespace pods or from pods
// labeled openchoreo.dev/system-component -- the label OpenChoreo's own
// data-plane chart stamps on its gateway proxies via
// spec.infrastructure.labels. Without it the route attaches but every
// request times out at the proxy (found in spec 012's real-cluster run).
func GatewayProxyLabels() map[string]string {
	return map[string]string{"openchoreo.dev/system-component": "gateway"}
}

// httpsListenerName and httpsPort are the gateway's https listener, as
// the gateway provider names it (spec 034 plan decision 7).
const (
	httpsListenerName = "https"
	httpsPort         = 443
)

type gatewayListener struct {
	// ListenerName is the gateway listener the platform reports for;
	// OpenChoreo 1.3.1 doesn't put it in routes' parentRefs (T002).
	ListenerName string `json:"listenerName,omitempty"`
	Port         int32  `json:"port"`
	Host         string `json:"host"`
}

type gatewayEndpointSpec struct {
	Name      string           `json:"name"`
	Namespace string           `json:"namespace"`
	HTTP      *gatewayListener `json:"http,omitempty"`
	HTTPS     *gatewayListener `json:"https,omitempty"`
}
