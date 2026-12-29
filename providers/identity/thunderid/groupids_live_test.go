package thunderid

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestGroupIDs_Live has a person's groups come from a throwaway ThunderID by
// ID (spec 040 T006), and stops ThunderID for a moment, so never run it on a
// cluster that's in use:
//
//	SERENDIP_GROUPIDS_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run TestGroupIDs_Live -v
func TestGroupIDs_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_GROUPIDS_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_GROUPIDS_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	must("kubeconfig", err)
	client, err := kubernetes.NewClient(cfg)
	must("client", err)
	dep, err := NewDeployer(client, kubeconfig)
	must("deployer", err)
	issuer, err := dep.InstalledIssuer(ctx)
	must("issuer", err)
	d := NewDirectory(client, dep.Credential(), issuer)
	members := identity.NewMemberships(d.GroupsOf)
	members.ByID()
	groups := members.Managing(d)

	name := "t006-" + strings.ToLower(rand.Text()[:6])
	ann, err := d.AddPerson(ctx, identity.NewPerson{Username: name, Email: name + "@example.com"})
	must("add a person", err)
	defer func() { must("clean up the person", d.RemovePerson(context.WithoutCancel(ctx), ann.ID)) }()
	g, err := d.AddGroup(ctx, "R & D "+name, "")
	must("add a group", err)
	id := g.ID
	defer func() { must("clean up the group", d.RemoveGroup(context.WithoutCancel(ctx), id)) }()

	who := identity.Principal{Subject: ann.ID, Groups: []string{"R &amp; D " + name}}
	expect := func(what, want string, wantKnown bool) {
		t.Helper()
		began := time.Now()
		got, known := members.Of(ctx, who)
		in := ""
		for _, e := range got {
			in += e.ID + " " + e.Name
		}
		if in != want || known != wantKnown {
			t.Errorf("%s: %q, %v; want %q, %v", what, in, known, want, wantKnown)
			return
		}
		t.Logf("ok: %s (%s)", what, time.Since(began).Round(time.Microsecond))
	}
	expect("in no group, whatever the token says", "", true)
	must("add them", groups.AddMember(ctx, id, ann.ID))
	expect("added: counts at once", id+" "+g.Name, true)
	expect("kept", id+" "+g.Name, true)
	must("take them out", groups.RemoveMember(ctx, id, ann.ID))
	expect("taken out: counts at once", "", true)

	// The name of a deleted group, used again.
	must("add them again", groups.AddMember(ctx, id, ann.ID))
	must("remove the group", d.RemoveGroup(ctx, id))
	again, err := d.AddGroup(ctx, g.Name, "")
	must("make another of the same name", err)
	was := id
	id = again.ID
	members.Forget(ann.ID)
	expect("in neither", "", true)
	if id == was {
		t.Error("the new group has the old one's ID")
	}
	must("into the new one", groups.AddMember(ctx, id, ann.ID))
	expect("the new one's ID", id+" "+g.Name, true)

	// Stopped.
	kubectl := func(args ...string) {
		t.Helper()
		out, err := exec.CommandContext(context.WithoutCancel(ctx), "kubectl", append([]string{"--kubeconfig", kubeconfig, "-n", Namespace}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("kubectl %v: %v: %s", args, err, out)
		}
	}
	deployment := os.Getenv("SERENDIP_THUNDERID_DEPLOYMENT")
	if deployment == "" {
		return
	}
	start := func() {
		kubectl("scale", "deployment", deployment, "--replicas=1")
		kubectl("rollout", "status", "deployment", deployment, "--timeout=120s")
	}
	kubectl("scale", "deployment", deployment, "--replicas=0")
	defer start() // before the clean-ups above
	kubectl("wait", "--for=delete", "pod", "--all", "--timeout=60s")
	expect("stopped: the last reading counts", id+" "+g.Name, true)
	if _, err := d.GroupsOf(ctx, ann.ID); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("stopped: the directory answers %v", err)
	}
	members.Forget(ann.ID)
	expect("stopped, with nothing read since a change: not known", "", false)
}
