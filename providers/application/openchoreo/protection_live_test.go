package openchoreo

import (
	"os"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// What a real cluster holds of direct changes, and whether its platform's API
// is closed (spec 035 T028). It only reads:
//
//	SERENDIP_PROTECTION_LIVE=<kubeconfig> go test ./providers/application/openchoreo -run Protection_Live -v
func TestProtection_Live(t *testing.T) {
	path := os.Getenv("SERENDIP_PROTECTION_LIVE")
	if path == "" {
		t.Skip("SERENDIP_PROTECTION_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProtector(client)
	start := time.Now()
	changes, err := p.DirectChanges(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d direct changes, read in %d ms", len(changes), time.Since(start).Milliseconds())
	for _, c := range changes {
		of := "no resource named"
		if c.Resource != nil {
			of = string(c.Resource.Kind) + " " + c.Resource.Name
		}
		t.Logf("%s %s %s (%s): %s %v +%d", c.At.Format(time.RFC3339), c.Object.Kind, c.Object.Name, of, c.Tool, c.Fields, c.MoreFields)
	}
	api, err := p.PlatformAPI(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the platform's API: %s %s", api.State, api.Detail)
}
