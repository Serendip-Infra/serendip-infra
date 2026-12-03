package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/providers/ai/llamacpp"
	"github.com/serendip-infra/serendip-infra/providers/ai/openaicompat"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// capInference is the local-model package's capability (spec 029).
const capInference = "inference"

// tierOverrideEnv makes the local-model package fit any hardware. It is
// for testing the install path on a node without a GPU (T014's check on
// the desktop's kind), never for use: the CPU build is too slow to be
// worth running (T001).
const tierOverrideEnv = "SERENDIP_TEST_AI_TIER_FITS"

// localModelRemoval is what removing the local-model package loses.
const localModelRemoval = "The model server and its downloaded model (about 5.4 GB) are deleted. " +
	"The AI connection it set is cleared, so the built-in runner stops until another endpoint is connected; a connection set by hand is kept."

// hardwareCache keeps the nodes' hardware for a minute: readiness and the
// package list both ask often. A failed read isn't kept, so an install
// sees a GPU at most a minute after its device plugin reports it.
type hardwareCache struct {
	client *kubernetes.Client
	mu     sync.Mutex
	at     time.Time
	best   llamacpp.Node
}

func (h *hardwareCache) read(ctx context.Context) (llamacpp.Node, error) {
	h.mu.Lock()
	best, fresh := h.best, !h.at.IsZero() && time.Since(h.at) < time.Minute
	h.mu.Unlock()
	if fresh {
		return best, nil
	}
	nodes, err := llamacpp.ReadNodes(ctx, h.client)
	if err != nil {
		return llamacpp.Node{}, err
	}
	best = llamacpp.Best(nodes)
	h.mu.Lock()
	h.best, h.at = best, time.Now()
	h.mu.Unlock()
	return best, nil
}

// hardware is the API's tier reader (api.WithAIHardware).
func (h *hardwareCache) hardware(ctx context.Context) (ai.Hardware, error) {
	n, err := h.read(ctx)
	return n.Hardware, err
}

// tierOverridden says whether the test override is set.
func tierOverridden() bool { return os.Getenv(tierOverrideEnv) == "1" }

// warnTierOverride logs, at start, that the override is set.
func warnTierOverride() {
	if tierOverridden() {
		log.Printf("serendipd: WARNING: %s=1: the local-model package is offered on any hardware, CPU-only included; for testing its install only (RP-142)", tierOverrideEnv)
	}
}

// fits is the package's hardware check: a node at the fitsUseful tier.
func (h *hardwareCache) fits(ctx context.Context) error {
	if tierOverridden() {
		return nil
	}
	n, err := h.read(ctx)
	if err != nil {
		return fmt.Errorf("the nodes' hardware can't be read: %w", err)
	}
	return fitsTier(n)
}

// fitsTier says why n can't take the package, or nil.
func fitsTier(n llamacpp.Node) error {
	switch {
	case ai.TierFor(n.Hardware) == ai.TierFitsUseful:
		return nil
	case n.GPUs > 0 && n.GPUMemoryBytes == 0:
		return errors.New("a node has a GPU, but its memory isn't labelled (NVIDIA GPU Feature Discovery or AMD's node labeller), so a model can't be sized for it")
	}
	return fmt.Errorf("no node has a GPU with %d GiB free; use the Claude Code plugin or connect an endpoint on the AI page", ai.MinUsefulGPUMemory>>30)
}

// localModelPackage is the package's installer, setting the AI
// connection once the server is Ready, and clearing it on removal (plan
// decision 14).
type localModelPackage struct {
	*llamacpp.Installer
	conns store.Store[resource.AIConnectionSpec, resource.AIConnectionStatus]
}

func systemCtx(ctx context.Context) context.Context {
	return audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName)
}

// packageConnection is the connection the package sets.
func packageConnection() resource.AIConnectionSpec {
	return resource.AIConnectionSpec{Enabled: true, BaseURL: llamacpp.BaseURL, Model: llamacpp.Alias,
		ContextTokens: llamacpp.ContextTokens, Source: resource.AISourcePackage}
}

// clearedConnection is what a removal leaves: disabled, with no source.
// A person's PUT always has a source (manual by default), so this shape
// is only ever the package's own.
func clearedConnection() resource.AIConnectionSpec { return resource.AIConnectionSpec{} }

func (p *localModelPackage) Install(ctx context.Context, inst resource.ProviderInstance) (reconcile.PackageState, error) {
	st, err := p.Installer.Install(ctx, inst)
	if err != nil || !st.Ready {
		return st, err
	}
	kept, err := p.connect(systemCtx(ctx))
	if err != nil {
		return reconcile.PackageState{}, err
	}
	if kept {
		st.Message += ". The AI connection was set by hand and is kept; to use this server, set its base URL to " + llamacpp.BaseURL + " and model " + llamacpp.Alias
	}
	return st, nil
}

// connect sets the package's connection when there's none, or only the
// one a removal cleared. Any other is left as it is: one set by hand
// (kept reports that), or the package's own as a person has since
// changed or disabled it, so a reconcile never undoes their change.
func (p *localModelPackage) connect(ctx context.Context) (kept bool, err error) {
	list, err := p.conns.List(ctx, store.ListOptions{})
	if err != nil {
		return false, err
	}
	if len(list) == 0 {
		_, err := p.conns.Create(ctx, resource.AIConnection{Metadata: resource.Metadata{Name: "ai"}, Spec: packageConnection()})
		return false, err
	}
	cur := list[0]
	switch {
	case cur.Spec == clearedConnection():
		cur.Spec = packageConnection()
		_, err := p.conns.Update(ctx, cur)
		return false, err
	case cur.Spec.Source == resource.AISourcePackage:
		return false, nil
	}
	return true, nil
}

func (p *localModelPackage) Uninstall(ctx context.Context, instanceID string) error {
	if err := p.Installer.Uninstall(ctx, instanceID); err != nil {
		return err
	}
	return p.disconnect(systemCtx(ctx))
}

// disconnect clears the package's own connection; one set by hand stays.
func (p *localModelPackage) disconnect(ctx context.Context) error {
	list, err := p.conns.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	if len(list) == 0 || list[0].Spec.Source != resource.AISourcePackage {
		return nil
	}
	// Cleared, not deleted: a delete needs an Approval, and the record
	// holds nothing but the package's endpoint.
	cur := list[0]
	cur.Spec = clearedConnection()
	cur.Status.LastTest = nil
	_, err = p.conns.Update(ctx, cur)
	return err
}

// keyTTL is how long the package's key is kept between reads: a
// reinstall after a removal makes a new one.
const keyTTL = 5 * time.Minute

// chatModels is the inference provider's factory: the OpenAI-compatible
// provider, reaching the local-model package's endpoint through the
// port-forward (one transport, shared) with the package's key, read from
// its Kubernetes Secret and kept a few minutes. Without a cluster it's
// openAICompatible.
func chatModels(client *kubernetes.Client) func(baseURL, apiKey string) ai.ChatModel {
	if client == nil {
		return openAICompatible
	}
	hc := &http.Client{Transport: &http.Transport{DialContext: client.ServiceDialer(llamacpp.Namespace, llamacpp.Service, llamacpp.Port)}}
	var (
		mu    sync.Mutex
		key   string
		keyAt time.Time
	)
	packageKey := func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if key != "" && time.Since(keyAt) < keyTTL {
			return key, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		k, err := llamacpp.APIKey(ctx, client)
		if err != nil {
			return "", err
		}
		key, keyAt = k, time.Now()
		return k, nil
	}
	return func(baseURL, apiKey string) ai.ChatModel {
		if baseURL != llamacpp.BaseURL {
			return openAICompatible(baseURL, apiKey)
		}
		if apiKey == "" {
			k, err := packageKey()
			if err != nil {
				return failedModel{fmt.Errorf("the local-model package's key can't be read: %w", err)}
			}
			apiKey = k
		}
		return openaicompat.New(openaicompat.Options{BaseURL: baseURL, APIKey: apiKey, HTTPClient: hc})
	}
}

// failedModel answers every request with err, so a run fails with the
// reason rather than a 401 from the server.
type failedModel struct{ err error }

func (m failedModel) Chat(context.Context, ai.ChatRequest) (ai.ChatStream, error) { return nil, m.err }
