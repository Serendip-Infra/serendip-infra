package main

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestIdentitySetup_Live keeps a throwaway ThunderID's setup and names in
// Activity what it changed: run it after changing something there by hand
// (SERENDIP_SETUP_CHANGED is its name, "" for nothing). See TestSetup_Live.
func TestIdentitySetup_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_SETUP_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_SETUP_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d, err := thunderid.NewDeployer(client, kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := d.InstalledIssuer(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	db, _ := openStore(t)
	s := newIdentitySetup(db, thunderid.NewHTTPS(d, thunderid.HTTPSOptions{}).EnsureSetup)
	s.keep(t.Context(), issuer)
	if now := time.Now(); s.next.Before(now.Add(identitySetupRetry * 2)) {
		t.Fatal("it failed: see the log")
	}
	rows, err := sqlite.AuditRowsFor(t.Context(), db, string(audit.KindIdentitySetup), "platform", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, r := range rows {
		got = append(got, r.Actor+" "+string(r.After))
	}
	if c := os.Getenv("SERENDIP_SETUP_CHANGED"); c != "" {
		for _, state := range []string{"being changed", "changed"} {
			want = append(want, reconcile.ActorName+` {"state":"`+state+`","what":"`+c+`"}`)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Activity has %q, want %q", got, want)
	}
	t.Logf("Activity has %q", got)
}
