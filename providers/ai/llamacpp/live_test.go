package llamacpp

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/ai/openaicompat"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The live tests run against a real cluster (spec 029 T014, the desktop's
// kind with no GPU, so the CPU build). They skip unless
// LLM_LIVE_KUBECONFIG names a kubeconfig. TestLiveInstall installs and
// waits for Ready (the first start downloads the model), then makes one
// completion through the port-forward with the package's key;
// TestLiveUninstall removes it. The memory is measured outside, at the
// node (profiles/edge-1/bench/results/...-llamacpp/).

func liveClient(t *testing.T) *kubernetes.Client {
	t.Helper()
	kc := os.Getenv("LLM_LIVE_KUBECONFIG")
	if kc == "" {
		t.Skip("LLM_LIVE_KUBECONFIG not set")
	}
	cfg, err := kubernetes.LoadConfig(kc)
	if err != nil {
		t.Fatal(err)
	}
	c, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLiveInstall(t *testing.T) {
	c := liveClient(t)
	i := NewInstaller(c)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	start := time.Now()
	for {
		st, err := i.Install(ctx, resource.ProviderInstance{})
		if err != nil {
			t.Fatal(err)
		}
		if st.Ready {
			t.Logf("ready after %s: %s", time.Since(start).Round(time.Second), st.Message)
			break
		}
		t.Logf("%s: %s", time.Since(start).Round(time.Second), st.Message)
		select {
		case <-ctx.Done():
			t.Fatal("not ready in time")
		case <-time.After(20 * time.Second):
		}
	}
	key, err := APIKey(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{DialContext: c.ServiceDialer(Namespace, Service, Port)}
	m := openaicompat.New(openaicompat.Options{BaseURL: BaseURL, APIKey: key, HTTPClient: &http.Client{Transport: tr}})
	t0 := time.Now()
	stream, err := m.Chat(ctx, ai.ChatRequest{Model: Alias, Messages: []ai.Message{{Role: ai.RoleUser, Content: "Reply with the single word: ready"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var text string
	for {
		d, err := stream.Recv()
		if err != nil {
			break
		}
		text += d.Content
	}
	t.Logf("completion in %s: %q", time.Since(t0).Round(time.Millisecond), text)
	if text == "" {
		t.Error("no text from the model")
	}
	bad := openaicompat.New(openaicompat.Options{BaseURL: BaseURL, APIKey: "wrong", HTTPClient: &http.Client{Transport: tr}})
	if s, err := bad.Chat(ctx, ai.ChatRequest{Model: Alias, Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}}); err == nil {
		if _, err := s.Recv(); err == nil {
			t.Error("a wrong key was served")
		}
		s.Close()
	}
}

func TestLiveUninstall(t *testing.T) {
	c := liveClient(t)
	if err := NewInstaller(c).Uninstall(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}
