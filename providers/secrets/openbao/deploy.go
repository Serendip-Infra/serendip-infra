package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Namespace is shared with providers/storage/localpath -- both
// server-side-apply it under the same field manager with the same (empty)
// content, so whichever runs first creates it and order never matters. A dedicated namespace keeps
// every Serendip-managed object visibly separate from anything else a
// user might put in the cluster.
const Namespace = "serendip-system"

const (
	StatefulSetName = "openbao"
	ServiceName     = "openbao"
	PVCName         = "openbao-data"
	ConfigMapName   = "openbao-config"
	Image           = "quay.io/openbao/openbao:2.7.1"
	ListenPort      = 8200

	// ServiceAccountName is who OpenBao's pod runs as. Kubernetes auth
	// reviews a workload's token with this account's own token (spec 036
	// plan decision 4), so it holds TokenReviewBindingName.
	ServiceAccountName = "openbao"
	// TokenReviewBindingName binds ServiceAccountName to
	// system:auth-delegator: TokenReview and SubjectAccessReview, nothing
	// else.
	TokenReviewBindingName = "serendip-openbao-tokenreview"
)

// serverConfigHCL is OpenBao's server config -- pebbledb storage
// backend (standalone mode, single-node, non-HA, ADR 0009) and a tcp
// listener on TLS only (spec 036 plan decision 13), with the certificate
// cert-manager issues (tls.go) mounted at tlsMountPath. Plain HTTP gets a
// 400 and no data. serendipd still reaches it through the Kubernetes API
// server's Service-proxy subresource, now as https: (see doc.go). NOT
// "file": OpenBao 2.7.0 removed the
// file storage backend entirely (confirmed via oss-researcher against
// OpenBao's own issue #4077/PR #4088 -- the project's own packaged
// default config hit this exact "unknown storage type file" crash
// post-2.7.0 and was fixed by switching to pebbledb, the documented
// non-HA single-node durable replacement). Deliberately carries NO
// mlock-related directive at all: OpenBao 2.7+ removed mlock entirely,
// and any disable_mlock key (even "false") is now a fatal startup
// error, not a no-op (confirmed via oss-researcher against OpenBao's
// own current docs).
//
// OpenBao reads the certificate files at start and on SIGHUP only, so
// CertReloader signals it after a renewal.
const serverConfigHCL = `storage "pebbledb" {
  path = "/openbao/data"
}

listener "tcp" {
  address       = "0.0.0.0:8200"
  tls_cert_file = "` + tlsMountPath + `/tls.crt"
  tls_key_file  = "` + tlsMountPath + `/tls.key"
}
`

// Deployer constructs the OpenBao Kubernetes deployment directly via
// providers/kubernetes.Client -- no Helm (ADR 0009), same precedent
// providers/storage/localpath set for bypassing Helm/dynamic-
// provisioning machinery in favor of direct API object creation.
type Deployer struct {
	client *kubernetes.Client

	// waitReadyPollInterval/waitReadyTimeout default to the package
	// constants below; overridable (unexported, same-package tests
	// only) so deploy_test.go can exercise the ready-polling and
	// timeout paths in milliseconds instead of real minutes.
	waitReadyPollInterval time.Duration
	waitReadyTimeout      time.Duration
	// certManagerPollInterval and issueTimeout pace and bound the TLS
	// waits (tls.go); overridable the same way.
	certManagerPollInterval time.Duration
	issueTimeout            time.Duration

	// waiting, when set (WithWaiting), hears what Ensure waits for.
	waiting func(message string)
	// ciliumPolicy is WithCiliumPolicy's: the network layer is Cilium.
	ciliumPolicy bool
}

// NewDeployer builds a Deployer. Call Ensure to actually create the
// deployment -- construction alone performs no API calls.
func NewDeployer(client *kubernetes.Client) *Deployer {
	return &Deployer{
		client:                  client,
		waitReadyPollInterval:   defaultWaitReadyPollInterval,
		waitReadyTimeout:        defaultWaitReadyTimeout,
		certManagerPollInterval: defaultCertManagerPollInterval,
		issueTimeout:            defaultIssueTimeout,
	}
}

// WithWaiting makes Ensure tell waiting what it's waiting for while
// cert-manager isn't there yet, and "" once it goes on, so the
// capability's readiness can say so.
func (d *Deployer) WithWaiting(waiting func(message string)) *Deployer {
	d.waiting = waiting
	return d
}

// Ensure server-side-applies (kubernetes.FieldManager) the namespace,
// the TLS objects (ensureTLS: it first waits for cert-manager, then for
// the certificate's Secret), the ConfigMap, PVC, Service, ServiceAccount,
// its token-review ClusterRoleBinding, the network policy in front of the
// pod (netpol.go: applied on Cilium, removed elsewhere; before the pod
// starts, so it's never reachable without it) and the StatefulSet, in
// that dependency order --
// each later object references an earlier one by name (the
// StatefulSet mounts the certificate's Secret, the ConfigMap and the PVC
// and runs as the ServiceAccount; the Service selects the StatefulSet's Pods), so
// creating them any other order would let a reference dangle, even
// though Kubernetes itself doesn't enforce creation ordering by
// reference. Finally waits for the StatefulSet's rollout to finish and
// its Pod to be ready (not just created) -- callers (wireOpenBao)
// talk to OpenBao through the Service proxy immediately after Ensure
// returns, with no reconciler/resync loop yet (spec 009's job) to paper
// over a Pod that's still pulling its image or replaying PebbleDB's
// WAL, so Ensure itself owns that wait.
//
// Apply makes every object match this code on every call: a field set
// here and later dropped is removed, a changed image rolls the StatefulSet,
// and an object deleted by hand is recreated. A no-drift apply stores
// nothing (resourceVersion unchanged).
func (d *Deployer) Ensure(ctx context.Context) error {
	if err := d.ensureNamespace(ctx); err != nil {
		return fmt.Errorf("openbao: ensure namespace %s: %w", Namespace, err)
	}
	if err := d.ensureTLS(ctx); err != nil {
		return fmt.Errorf("openbao: TLS: %w", err)
	}
	if err := d.ensureConfigMap(ctx); err != nil {
		return fmt.Errorf("openbao: ensure ConfigMap %s: %w", ConfigMapName, err)
	}
	if err := d.ensurePVC(ctx); err != nil {
		return fmt.Errorf("openbao: ensure PVC %s: %w", PVCName, err)
	}
	if err := d.ensureService(ctx); err != nil {
		return fmt.Errorf("openbao: ensure Service %s: %w", ServiceName, err)
	}
	if err := d.ensureServiceAccount(ctx); err != nil {
		return fmt.Errorf("openbao: ensure ServiceAccount %s: %w", ServiceAccountName, err)
	}
	if err := d.ensureTokenReviewBinding(ctx); err != nil {
		return fmt.Errorf("openbao: ensure ClusterRoleBinding %s: %w", TokenReviewBindingName, err)
	}
	if err := d.ensureNetworkPolicy(ctx); err != nil {
		return fmt.Errorf("openbao: ensure network policy %s: %w", NetworkPolicyName, err)
	}
	if err := d.ensureStatefulSet(ctx); err != nil {
		return fmt.Errorf("openbao: ensure StatefulSet %s: %w", StatefulSetName, err)
	}
	if err := d.waitStatefulSetReady(ctx); err != nil {
		return fmt.Errorf("openbao: wait for StatefulSet %s ready: %w", StatefulSetName, err)
	}
	return nil
}

// statefulSetStatus is the subset of a StatefulSet's status this
// package needs to tell "Pod exists but isn't ready yet" (the ordinary,
// expected state right after ensureStatefulSet creates it), and "the old
// Pod is still serving while a changed template rolls", apart from
// "actually ready."
type statefulSetStatus struct {
	ObservedGeneration int64 `json:"observedGeneration"`
	ReadyReplicas      int   `json:"readyReplicas"`
	UpdatedReplicas    int   `json:"updatedReplicas"`
}

// rolledOut reports whether the StatefulSet's one Pod runs its current
// template and is ready. A changed template (spec 036's ServiceAccount)
// rolls OpenBao: until the controller has seen the new generation and
// replaced the Pod, readyReplicas still counts the old one, which is
// about to stop. The new Pod starts sealed, and Bootstrap unseals it.
func (s statefulSetStatus) rolledOut(generation int64) bool {
	return s.ObservedGeneration >= generation && s.UpdatedReplicas >= 1 && s.ReadyReplicas >= 1
}

// defaultWaitReadyPollInterval/defaultWaitReadyTimeout bound how long
// Ensure will wait for the StatefulSet's Pod to report ready. The
// timeout is deliberately generous -- comfortably above the
// startupProbe's own 2s*30=60s budget for PebbleDB WAL replay on a
// slow/cold node (ADR 0002's reference hardware, not just this dev
// machine).
const (
	defaultWaitReadyPollInterval = 2 * time.Second
	defaultWaitReadyTimeout      = 90 * time.Second
)

// waitStatefulSetReady polls the StatefulSet's status until it has
// rolled out (rolledOut), respecting ctx cancellation and an overall
// timeout -- a fresh image pull or PebbleDB's WAL replay on first boot
// both take real wall-clock time that a single GET-then-proceed check
// would race.
func (d *Deployer) waitStatefulSetReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, d.waitReadyTimeout)
	defer cancel()

	path := fmt.Sprintf("/apis/apps/v1/namespaces/%s/statefulsets/%s", Namespace, StatefulSetName)
	ticker := time.NewTicker(d.waitReadyPollInterval)
	defer ticker.Stop()

	for {
		obj, err := d.client.Get(ctx, path)
		if err != nil {
			return err
		}
		var status statefulSetStatus
		if len(obj.Status) > 0 {
			if err := json.Unmarshal(obj.Status, &status); err != nil {
				return fmt.Errorf("decode StatefulSet status: %w", err)
			}
		}
		if status.rolledOut(obj.Metadata.Generation) {
			return nil
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("timed out waiting for ready Pod: %w", ctx.Err())
			}
			return fmt.Errorf("stopped waiting for ready Pod: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

// apply server-side-applies obj at path under kubernetes.FieldManager.
func (d *Deployer) apply(ctx context.Context, path string, obj kubernetes.Object) error {
	_, err := d.client.Apply(ctx, path, obj, kubernetes.FieldManager)
	return err
}

// openBaoPodLabels are the labels on OpenBao's pod: the Service and the
// network policy select it by them.
func openBaoPodLabels() map[string]string { return map[string]string{"app": "openbao"} }

func namespacedPath(resource, name string) string {
	return fmt.Sprintf("/api/v1/namespaces/%s/%s/%s", Namespace, resource, name)
}

func (d *Deployer) ensureNamespace(ctx context.Context) error {
	return d.apply(ctx, "/api/v1/namespaces/"+Namespace, kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Namespace",
		Metadata:   kubernetes.ObjectMeta{Name: Namespace},
	})
}

func (d *Deployer) ensureConfigMap(ctx context.Context) error {
	dataBytes, err := json.Marshal(map[string]string{"server.hcl": serverConfigHCL})
	if err != nil {
		return fmt.Errorf("marshal ConfigMap data: %w", err)
	}
	return d.apply(ctx, namespacedPath("configmaps", ConfigMapName), kubernetes.Object{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   kubernetes.ObjectMeta{Name: ConfigMapName, Namespace: Namespace},
		Data:       dataBytes,
	})
}

// ensurePVC deliberately omits storageClassName so Kubernetes picks
// the cluster's default StorageClass (K3s's bundled local-path,
// dynamic provisioning, standard WaitForFirstConsumer binding --
// untouched, not bypassed). This differs from providers/storage/
// localpath's own static PV/PVC approach: that provider had no
// consuming Pod to trigger WaitForFirstConsumer's scheduling-driven
// binding, but the StatefulSet's Pod here IS a real consuming Pod, so
// the provisioner's normal, as-designed dynamic-provisioning path
// works with zero workarounds -- see plan.md's open-question 6.
//
// Applying without storageClassName never removes the class the cluster
// defaulted in: apply only removes fields this manager applied before.
func (d *Deployer) ensurePVC(ctx context.Context) error {
	specBytes, err := json.Marshal(map[string]any{
		"accessModes": []string{"ReadWriteOnce"},
		"resources": map[string]any{
			"requests": map[string]string{"storage": "1Gi"},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal PVC spec: %w", err)
	}
	return d.apply(ctx, namespacedPath("persistentvolumeclaims", PVCName), kubernetes.Object{
		APIVersion: "v1",
		Kind:       "PersistentVolumeClaim",
		Metadata:   kubernetes.ObjectMeta{Name: PVCName, Namespace: Namespace},
		Spec:       specBytes,
	})
}

// ensureService names the port protocol explicitly: Service ports are an
// associative list keyed by port and protocol, so the applied entry must
// carry both keys.
func (d *Deployer) ensureService(ctx context.Context) error {
	specBytes, err := json.Marshal(map[string]any{
		"selector": openBaoPodLabels(),
		"ports": []map[string]any{
			{"port": ListenPort, "targetPort": ListenPort, "protocol": "TCP"},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal Service spec: %w", err)
	}
	return d.apply(ctx, namespacedPath("services", ServiceName), kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Service",
		Metadata:   kubernetes.ObjectMeta{Name: ServiceName, Namespace: Namespace},
		Spec:       specBytes,
	})
}

// ensureServiceAccount makes the account OpenBao's pod runs as. Its token
// stays mounted (the default): OpenBao reads it to call TokenReview.
func (d *Deployer) ensureServiceAccount(ctx context.Context) error {
	return d.apply(ctx, namespacedPath("serviceaccounts", ServiceAccountName), kubernetes.Object{
		APIVersion: "v1",
		Kind:       "ServiceAccount",
		Metadata:   kubernetes.ObjectMeta{Name: ServiceAccountName, Namespace: Namespace},
	})
}

// ensureTokenReviewBinding lets OpenBao's ServiceAccount review the tokens
// pods sign in with: system:auth-delegator, Kubernetes's built-in role for
// exactly TokenReview and SubjectAccessReview.
func (d *Deployer) ensureTokenReviewBinding(ctx context.Context) error {
	return d.client.ApplyRaw(ctx, "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/"+TokenReviewBindingName, map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   map[string]any{"name": TokenReviewBindingName},
		"roleRef": map[string]any{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     "system:auth-delegator",
		},
		"subjects": []map[string]any{
			{"kind": "ServiceAccount", "name": ServiceAccountName, "namespace": Namespace},
		},
	}, kubernetes.FieldManager)
}

// ensureStatefulSet's container args pass ONLY "server" -- a real,
// reproducible bug (found via T007 real-cluster verification, on both
// a WSL2 K3s cluster and an independent kind/Docker cluster, ruling
// out any host-specific flakiness) in an earlier version of this
// comment's own reasoning: the official entrypoint's default command
// is already "bao server -config=/openbao/config \"$@\"", so an
// earlier attempt at explicitly also passing "-config=/openbao/config"
// here (reasoning it "matches the image's own convention exactly")
// instead made that flag appear TWICE in the final command line --
// once from the entrypoint's own hardcoded default, once from this
// arg being appended as its "$@". Since "-config" in directory mode
// tells OpenBao to scan/merge every config file in that directory,
// processing the flag twice loads (and binds) the listener stanza
// twice within the same process, crashing immediately and
// deterministically on the very first boot with "listen tcp4
// 0.0.0.0:8200: bind: address already in use" -- not a restart race,
// reproduced identically on a pod that had never started before.
// Passing just "server" relies entirely on the entrypoint's own
// default, with no flag ever duplicated.
func (d *Deployer) ensureStatefulSet(ctx context.Context) error {
	labels := openBaoPodLabels()
	specBytes, err := json.Marshal(map[string]any{
		"serviceName": ServiceName,
		"replicas":    1,
		"selector":    map[string]any{"matchLabels": labels},
		"template": map[string]any{
			"metadata": map[string]any{"labels": labels},
			"spec": map[string]any{
				// Changing this, and the TLS mount, rolled OpenBao once
				// (spec 036); spec 026's re-unseal covers the new, sealed
				// Pod.
				"serviceAccountName":            ServiceAccountName,
				"terminationGracePeriodSeconds": 30,
				"containers": []map[string]any{
					{
						"name":  "openbao",
						"image": Image,
						"args":  []string{"server"},
						"ports": []map[string]any{
							{"containerPort": ListenPort, "protocol": "TCP"},
						},
						// For commands run in the pod (kubectl exec ... bao
						// status): the server itself doesn't read these.
						"env": []map[string]any{
							{"name": "BAO_ADDR", "value": fmt.Sprintf("https://127.0.0.1:%d", ListenPort)},
							{"name": "BAO_CACERT", "value": tlsMountPath + "/ca.crt"},
						},
						"volumeMounts": []map[string]any{
							{"name": "config", "mountPath": "/openbao/config"},
							{"name": "data", "mountPath": "/openbao/data"},
							{"name": "tls", "mountPath": tlsMountPath, "readOnly": true},
						},
						"resources": map[string]any{
							"requests": map[string]string{"cpu": "100m", "memory": "128Mi"},
							"limits":   map[string]string{"cpu": "250m", "memory": "512Mi"},
						},
						// startupProbe: PebbleDB WAL replay can take a
						// moment on a non-empty data dir -- a generous
						// failureThreshold avoids kubelet judging the
						// container unhealthy mid-init. tcpSocket only
						// (not an HTTP health check): just confirms the
						// listener actually bound, nothing OpenBao-
						// specific about readiness/seal state here.
						"startupProbe": map[string]any{
							"tcpSocket":        map[string]any{"port": ListenPort},
							"periodSeconds":    2,
							"failureThreshold": 30,
						},
						// preStop delays SIGTERM delivery by 5s -- a
						// container restart within the same Pod reuses its
						// network namespace, so the previous bao process
						// must fully release port 8200 before the next
						// attempt binds it (openbao-helm's own documented
						// preStop convention for exactly this class of
						// restart race).
						"lifecycle": map[string]any{
							"preStop": map[string]any{
								"exec": map[string]any{"command": []string{"sh", "-c", "sleep 5"}},
							},
						},
					},
				},
				"volumes": []map[string]any{
					{"name": "config", "configMap": map[string]any{"name": ConfigMapName}},
					{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": PVCName}},
					// The kubelet updates the files when cert-manager renews
					// the Secret; CertReloader then signals OpenBao.
					{"name": "tls", "secret": map[string]any{"secretName": TLSSecretName}},
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal StatefulSet spec: %w", err)
	}
	return d.apply(ctx, fmt.Sprintf("/apis/apps/v1/namespaces/%s/statefulsets/%s", Namespace, StatefulSetName), kubernetes.Object{
		APIVersion: "apps/v1",
		Kind:       "StatefulSet",
		Metadata:   kubernetes.ObjectMeta{Name: StatefulSetName, Namespace: Namespace, Labels: labels},
		Spec:       specBytes,
	})
}

// EnsureStateVolume makes OpenBao's namespace and data volume, and nothing
// that runs, so a restore can fill the volume before OpenBao first starts
// on it (spec 038 plan decision 8, step 5). Ensure later applies the rest.
func (d *Deployer) EnsureStateVolume(ctx context.Context) error {
	if err := d.ensureNamespace(ctx); err != nil {
		return fmt.Errorf("openbao: ensure namespace: %w", err)
	}
	if err := d.ensurePVC(ctx); err != nil {
		return fmt.Errorf("openbao: ensure PVC %s: %w", PVCName, err)
	}
	return nil
}
