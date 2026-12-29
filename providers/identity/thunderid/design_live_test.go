package thunderid

import (
	"os"
	"testing"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestEnsureDesign_Live gives a real ThunderID's sign-in page Serendip's
// look, as serendipd does at its start:
//
//	SERENDIP_IDENTITY_LIVE=http://identity.localhost:30080 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run EnsureDesign_Live -v
func TestEnsureDesign_Live(t *testing.T) {
	issuer := os.Getenv("SERENDIP_IDENTITY_LIVE")
	if issuer == "" {
		t.Skip("SERENDIP_IDENTITY_LIVE isn't set")
	}
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	deployer, err := NewDeployer(client, kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	before, err := designCurrent(t.Context(), client)
	if err != nil {
		t.Fatal(err)
	}
	wrote, err := NewHTTPS(deployer, HTTPSOptions{}).EnsureDesign(t.Context(), issuer)
	if err != nil {
		t.Fatal(err)
	}
	after, err := designCurrent(t.Context(), client)
	if err != nil || !after {
		t.Fatalf("current = %v, %v; want the design in use", after, err)
	}
	t.Logf("current before: %v, after: %v, wrote: %v", before, after, wrote)
}
