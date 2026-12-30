package llamacpp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// What the package applies (VERSIONS.md). Everything is in its own
// namespace, so removing the package deletes the namespace, the model
// cache with it.
const (
	Namespace = "serendip-llm"
	Service   = "llama-server"
	Port      = 8080
	// Model is the model the fitsUseful tier runs (plan decision 14,
	// T001): Gemma 4 E4B at Q4_K_M, about 5.4 GB.
	Model = "bartowski/google_gemma-4-E4B-it-GGUF:Q4_K_M"
	// Alias is the model's name on the endpoint, the connection's model.
	Alias = "gemma-4-e4b"
	// ContextTokens is -c, which also sizes the KV cache's memory.
	ContextTokens = 16384
	// IdleSeconds is --sleep-idle-seconds: the model unloads after ten
	// idle minutes.
	IdleSeconds = 600

	secretName   = "llama-server-key"
	secretKey    = "api-key"
	pvcName      = "llama-models"
	modelCache   = "10Gi"
	keyMount     = "/etc/llama"
	cacheMount   = "/models"
	managedLabel = "app.kubernetes.io/managed-by"
	appLabel     = "app.kubernetes.io/name"
)

// The images, llama.cpp v1.1.0 (2026-11-26), pinned by digest: the CPU
// build (only reached when the tier check is overridden for a test), and
// the CUDA 12 and ROCm builds for a node's GPU.
const (
	imageCPU  = "ghcr.io/ggml-org/llama.cpp:server-v1.1.0@sha256:ce3817b50dae557848c3a5b7df6264f25b08792c9fc39d35b4e67e1d19b15b20"
	imageCUDA = "ghcr.io/ggml-org/llama.cpp:server-cuda-v1.1.0@sha256:207146b5b2f008987416fe51ea6e16a1cefb3d5385742ed03223f0f25fec09a2"
	imageROCm = "ghcr.io/ggml-org/llama.cpp:server-rocm-v1.1.0@sha256:b862538f0923dc2cff829fe906be6a3dd28ecab3c92a057e7d3891aea89d678e"
)

// BaseURL is the endpoint inside the cluster; serendipd reaches it
// through the port-forward (ServiceDialer), so the connection names it.
// The port is Port's (a test checks).
const BaseURL = "http://" + Service + "." + Namespace + ".svc:8080/v1"

const (
	namespacesPath     = "/api/v1/namespaces"
	nsPath             = namespacesPath + "/" + Namespace
	secretsPath        = nsPath + "/secrets"
	pvcsPath           = nsPath + "/persistentvolumeclaims"
	servicesPath       = nsPath + "/services"
	deploymentPath     = "/apis/apps/v1/namespaces/" + Namespace + "/deployments"
	runtimeClassesPath = "/apis/node.k8s.io/v1/runtimeclasses"
)

var managedBy = map[string]string{managedLabel: "serendip", appLabel: Service}

// Installer installs and removes the package.
type Installer struct {
	client *kubernetes.Client
	// vendor picks the image; nil reads the nodes.
	vendor func(ctx context.Context) (Vendor, error)
}

// NewInstaller returns the package's installer.
func NewInstaller(c *kubernetes.Client) *Installer {
	i := &Installer{client: c}
	i.vendor = func(ctx context.Context) (Vendor, error) {
		nodes, err := ReadNodes(ctx, c)
		if err != nil {
			return VendorNone, err
		}
		return Best(nodes).Vendor, nil
	}
	return i
}

// Install applies the namespace, the key (generated once), the model
// cache, the Deployment and its Service, and reports Ready when the
// server answers its health check (the model loaded).
func (i *Installer) Install(ctx context.Context, _ resource.ProviderInstance) (reconcile.PackageState, error) {
	if terminating, err := i.terminating(ctx); err != nil || terminating {
		return reconcile.PackageState{Message: "the previous removal is still deleting the namespace"}, err
	}
	vendor, err := i.chosenVendor(ctx)
	if err != nil {
		return reconcile.PackageState{}, err
	}
	runtimeClass, err := i.nvidiaRuntimeClass(ctx, vendor)
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if err := i.apply(ctx, namespacesPath, namespace()); err != nil {
		return reconcile.PackageState{}, err
	}
	if err := i.ensureKey(ctx); err != nil {
		return reconcile.PackageState{}, err
	}
	for _, o := range []struct {
		path string
		obj  kubernetes.Object
	}{{pvcsPath, pvc()}, {servicesPath, service()}, {deploymentPath, deployment(vendor, runtimeClass)}} {
		if err := i.apply(ctx, o.path, o.obj); err != nil {
			return reconcile.PackageState{}, err
		}
	}
	d, err := i.client.Get(ctx, deploymentPath+"/"+Service)
	if err != nil {
		return reconcile.PackageState{}, fmt.Errorf("llamacpp: read the deployment: %w", err)
	}
	if !available(d) {
		return reconcile.PackageState{Message: "starting llama-server; the first start downloads the model (about 5.4 GB)"}, nil
	}
	return reconcile.PackageState{Ready: true, Message: "llama-server is serving " + Alias + "; it unloads the model after " + strconv.Itoa(IdleSeconds/60) + " idle minutes"}, nil
}

// Uninstall deletes the namespace: the server, its key and the model
// cache.
func (i *Installer) Uninstall(ctx context.Context, _ string) error {
	if err := i.client.Delete(ctx, nsPath); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("llamacpp: delete namespace %s: %w", Namespace, err)
	}
	return nil
}

// APIKey reads the key serendipd sends to the server.
func APIKey(ctx context.Context, c *kubernetes.Client) (string, error) {
	o, err := c.Get(ctx, secretsPath+"/"+secretName)
	if err != nil {
		return "", fmt.Errorf("llamacpp: read the key: %w", err)
	}
	var data map[string]string
	if err := json.Unmarshal(o.Data, &data); err != nil {
		return "", fmt.Errorf("llamacpp: read the key: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(data[secretKey])
	if err != nil || len(b) == 0 {
		return "", errors.New("llamacpp: the key Secret holds no key")
	}
	return string(b), nil
}

// chosenVendor is the GPU vendor the image is built for: the running
// Deployment's, once there is one, so a GPU label or device plugin that
// drops out for a moment never swaps the image (and restarts the server);
// on the first install, the best node's. The pod isn't pinned to that
// node: its GPU limit (nvidia.com/gpu or amd.com/gpu) keeps it on a node
// of that vendor.
func (i *Installer) chosenVendor(ctx context.Context) (Vendor, error) {
	d, err := i.client.Get(ctx, deploymentPath+"/"+Service)
	switch {
	case err == nil:
		if v, ok := vendorOf(d); ok {
			return v, nil
		}
	case !errors.Is(err, kubernetes.ErrNotFound):
		return VendorNone, fmt.Errorf("llamacpp: read the deployment: %w", err)
	}
	return i.vendor(ctx)
}

// vendorOf reads the vendor from a Deployment's image; false when the
// image isn't one of the package's.
func vendorOf(d kubernetes.Object) (Vendor, bool) {
	var spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Image string `json:"image"`
				} `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	}
	if json.Unmarshal(d.Spec, &spec) != nil || len(spec.Template.Spec.Containers) == 0 {
		return VendorNone, false
	}
	switch spec.Template.Spec.Containers[0].Image {
	case imageCPU:
		return VendorNone, true
	case imageCUDA:
		return VendorNVIDIA, true
	case imageROCm:
		return VendorAMD, true
	}
	return VendorNone, false
}

// terminating says whether the namespace is still being deleted by an
// earlier removal; applying into it would fail until it's gone.
func (i *Installer) terminating(ctx context.Context) (bool, error) {
	ns, err := i.client.Get(ctx, nsPath)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("llamacpp: read namespace %s: %w", Namespace, err)
	}
	var st struct {
		Phase string `json:"phase"`
	}
	if len(ns.Status) > 0 {
		if err := json.Unmarshal(ns.Status, &st); err != nil {
			return false, fmt.Errorf("llamacpp: read namespace %s's status: %w", Namespace, err)
		}
	}
	return st.Phase == "Terminating", nil
}

// nvidiaRuntimeClass is "nvidia" for the CUDA build when that
// RuntimeClass exists: on K3s and some GPU Operator set-ups the NVIDIA
// runtime isn't containerd's default, and a pod without it doesn't see
// the GPU. Naming a RuntimeClass that doesn't exist would refuse the pod,
// so it's named only when present.
func (i *Installer) nvidiaRuntimeClass(ctx context.Context, v Vendor) (string, error) {
	if v != VendorNVIDIA {
		return "", nil
	}
	_, err := i.client.Get(ctx, runtimeClassesPath+"/nvidia")
	switch {
	case errors.Is(err, kubernetes.ErrNotFound):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("llamacpp: read RuntimeClass nvidia: %w", err)
	}
	return "nvidia", nil
}

// ensureKey creates the key Secret when it's missing; an existing key is
// kept, so a reinstall doesn't break a running server's clients.
func (i *Installer) ensureKey(ctx context.Context) error {
	if _, err := i.client.Get(ctx, secretsPath+"/"+secretName); err == nil {
		return nil
	} else if !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("llamacpp: read the key: %w", err)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Errorf("llamacpp: generate the key: %w", err)
	}
	key := hex.EncodeToString(b)
	s := kubernetes.Object{APIVersion: "v1", Kind: "Secret",
		Metadata: kubernetes.ObjectMeta{Name: secretName, Namespace: Namespace, Labels: managedBy},
		Data:     mustJSON(map[string]string{secretKey: base64.StdEncoding.EncodeToString([]byte(key))})}
	if _, err := i.client.Create(ctx, secretsPath, s); err != nil {
		// Another install created it first: keep theirs.
		if _, gerr := i.client.Get(ctx, secretsPath+"/"+secretName); gerr == nil {
			return nil
		}
		return fmt.Errorf("llamacpp: create the key: %w", err)
	}
	return nil
}

func (i *Installer) apply(ctx context.Context, collection string, obj kubernetes.Object) error {
	if _, err := i.client.Apply(ctx, collection+"/"+obj.Metadata.Name, obj, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("llamacpp: apply %s %s: %w", obj.Kind, obj.Metadata.Name, err)
	}
	return nil
}

func available(d kubernetes.Object) bool {
	var st struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		AvailableReplicas  int   `json:"availableReplicas"`
		UpdatedReplicas    int   `json:"updatedReplicas"`
	}
	_ = json.Unmarshal(d.Status, &st)
	return st.ObservedGeneration >= d.Metadata.Generation && st.AvailableReplicas >= 1 && st.UpdatedReplicas >= 1
}

func namespace() kubernetes.Object {
	return kubernetes.Object{APIVersion: "v1", Kind: "Namespace", Metadata: kubernetes.ObjectMeta{Name: Namespace, Labels: managedBy}}
}

func pvc() kubernetes.Object {
	return kubernetes.Object{APIVersion: "v1", Kind: "PersistentVolumeClaim",
		Metadata: kubernetes.ObjectMeta{Name: pvcName, Namespace: Namespace, Labels: managedBy},
		Spec: mustJSON(map[string]any{
			"accessModes": []string{"ReadWriteOnce"},
			"resources":   map[string]any{"requests": map[string]string{"storage": modelCache}},
		})}
}

func service() kubernetes.Object {
	return kubernetes.Object{APIVersion: "v1", Kind: "Service",
		Metadata: kubernetes.ObjectMeta{Name: Service, Namespace: Namespace, Labels: managedBy},
		Spec: mustJSON(map[string]any{
			"selector": map[string]string{appLabel: Service},
			"ports":    []map[string]any{{"name": "http", "port": Port, "targetPort": Port}},
		})}
}

// Args are llama-server's flags (VERSIONS.md).
func Args() []string {
	return []string{
		"-hf", Model, "--no-mmproj", "--alias", Alias,
		"-c", strconv.Itoa(ContextTokens), "-np", "1",
		"--sleep-idle-seconds", strconv.Itoa(IdleSeconds),
		"--api-key-file", keyMount + "/" + secretKey,
		"--host", "0.0.0.0", "--port", strconv.Itoa(Port),
	}
}

func deployment(v Vendor, runtimeClass string) kubernetes.Object {
	// 6 GiB of host memory covers Gemma 4 E4B on the CPU build (5.1 GiB
	// at peak, T001); a GPU build keeps the weights in GPU memory and
	// needs less, under the same limit.
	image, limits := imageCPU, map[string]string{"memory": "6Gi"}
	switch v {
	case VendorNVIDIA:
		image, limits[nvidiaResource] = imageCUDA, "1"
	case VendorAMD:
		image, limits[amdResource] = imageROCm, "1"
	}
	container := map[string]any{
		"name":  "llama-server",
		"image": image,
		"args":  Args(),
		"env":   []map[string]string{{"name": "LLAMA_CACHE", "value": cacheMount}},
		"ports": []map[string]any{{"name": "http", "containerPort": Port}},
		"resources": map[string]any{
			"requests": map[string]string{"memory": "512Mi", "cpu": "100m"},
			"limits":   limits,
		},
		// Health needs no key and doesn't wake a sleeping server; the
		// first start's download can take long, so the probe is patient.
		"readinessProbe": map[string]any{
			"httpGet":          map[string]any{"path": "/health", "port": Port},
			"periodSeconds":    10,
			"failureThreshold": 3,
		},
		// The image runs as root (VERSIONS.md); it keeps no capability and
		// can't gain any.
		"securityContext": map[string]any{
			"allowPrivilegeEscalation": false,
			"capabilities":             map[string]any{"drop": []string{"ALL"}},
			"seccompProfile":           map[string]string{"type": "RuntimeDefault"},
		},
		"volumeMounts": []map[string]any{
			{"name": "models", "mountPath": cacheMount},
			{"name": "key", "mountPath": keyMount, "readOnly": true},
		},
	}
	podSpec := map[string]any{
		"containers":                   []any{container},
		"automountServiceAccountToken": false,
		"volumes": []map[string]any{
			{"name": "models", "persistentVolumeClaim": map[string]string{"claimName": pvcName}},
			{"name": "key", "secret": map[string]any{"secretName": secretName, "defaultMode": 0o400}},
		},
	}
	if runtimeClass != "" {
		podSpec["runtimeClassName"] = runtimeClass
	}
	return kubernetes.Object{APIVersion: "apps/v1", Kind: "Deployment",
		Metadata: kubernetes.ObjectMeta{Name: Service, Namespace: Namespace, Labels: managedBy},
		Spec: mustJSON(map[string]any{
			"replicas": 1,
			// One volume, one server: never two at once.
			"strategy": map[string]string{"type": "Recreate"},
			"selector": map[string]any{"matchLabels": map[string]string{appLabel: Service}},
			"template": map[string]any{
				"metadata": map[string]any{"labels": managedBy},
				"spec":     podSpec,
			},
		})}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("llamacpp: marshal static object: %v", err))
	}
	return b
}

// Waiting says what holds the install up (reconcile.PackageWaiter).
func (i *Installer) Waiting(ctx context.Context) (string, error) {
	return kubernetes.WaitingFor(ctx, i.client, Namespace)
}
