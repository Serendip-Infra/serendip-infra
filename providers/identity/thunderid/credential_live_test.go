package thunderid

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestCredential_Live installs ThunderID on a throwaway cluster and takes
// serendipd's credential through what an install goes through (spec 040
// T003). It changes the administrator's password, so never run it on a
// cluster that's in use:
//
//	SERENDIP_CREDENTIAL_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/identity/thunderid -run TestCredential_Live -v
//
// The cluster needs the Gateway API's CRDs, for the change of domain.
func TestCredential_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_CREDENTIAL_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_CREDENTIAL_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("ok: %s", what)
	}
	cfg, err := kubernetes.LoadConfig(kubeconfig)
	must("kubeconfig", err)
	client, err := kubernetes.NewClient(cfg)
	must("client", err)
	ep := reconcile.GatewayEndpoint{Name: "gateway-default", Namespace: "openchoreo-data-plane", Host: "localhost", Port: 30080}
	issuer, err := Issuer(ep, "", "")
	must("issuer", err)
	newDeployer := func() (*Deployer, *int) {
		d, err := NewDeployer(client, kubeconfig)
		must("deployer", err)
		made := new(int)
		d.RecordCredential(func(_ context.Context, done bool) error {
			if done {
				*made++
			}
			return nil
		})
		return d, made
	}
	groups := func(d *Deployer) error {
		_, err := NewDirectory(client, d.Credential(), issuer).Groups(ctx, "")
		return err
	}
	hc := managementClient(client)

	// A fresh install.
	d, made := newDeployer()
	must("install", d.Ensure(ctx, issuer))
	must("the directory, on a fresh install", groups(d))
	if *made != 1 {
		t.Fatalf("made %d times", *made)
	}

	// One from before the credential: the same release, without any of it.
	token, _, err := d.Credential().token(ctx, tunnelBase, hc, nil)
	must("sign in", err)
	app, err := findApplication(ctx, tunnelBase, hc, token, credentialClientID)
	must("find the application", err)
	role, err := findRole(ctx, tunnelBase, hc, token, credentialClientID)
	must("find the role", err)
	must("remove the role's assignment", callJSON(ctx, hc, http.MethodPost, tunnelBase+"/roles/"+role+"/assignments/remove", token,
		map[string]any{"assignments": []any{map[string]string{"id": app, "type": "app"}}}, nil))
	must("remove the role", callJSON(ctx, hc, http.MethodDelete, tunnelBase+"/roles/"+role, token, nil, nil))
	must("remove the application", callJSON(ctx, hc, http.MethodDelete, tunnelBase+"/applications/"+app, token, nil, nil))
	must("remove the Secret", client.Delete(ctx, credentialSecretPath))
	d, made = newDeployer()
	must("an upgrade", d.Ensure(ctx, issuer))
	must("the directory, on an older install", groups(d))
	must("again", groups(d))
	if *made != 1 {
		t.Fatalf("made %d times", *made)
	}

	// The administrator changes their password: nothing notices.
	const changed = "Changed-for-T003-only"
	old, err := AdminPassword(ctx, client)
	must("the install's password", err)
	token, _, err = d.Credential().token(ctx, tunnelBase, hc, nil)
	must("sign in", err)
	var users struct {
		Users []struct {
			ID         string         `json:"id"`
			Attributes map[string]any `json:"attributes"`
		} `json:"users"`
	}
	must("list people", callJSON(ctx, hc, http.MethodGet, tunnelBase+"/users?limit=100", token, nil, &users))
	id := ""
	for _, u := range users.Users {
		if u.Attributes["username"] == AdminUsername {
			id = u.ID
		}
	}
	must("change the password", callJSON(ctx, hc, http.MethodPost, tunnelBase+"/users/"+id+"/update-credentials", token,
		map[string]any{"credentials": map[string]string{"password": changed}}, nil))
	if _, _, err := managementToken(ctx, tunnelBase, noRedirects(hc), issuer, AdminUsername, string(old)); !errors.Is(err, errNotAccepted) {
		t.Fatalf("the old password: %v", err)
	}
	d, made = newDeployer()
	must("the directory, after the password changed", groups(d))
	must("an upgrade, after the password changed", d.Ensure(ctx, issuer))

	// A change of domain, there and back.
	h := NewHTTPS(d, HTTPSOptions{Console: func(domain string) ConsoleRedirects {
		return ConsoleRedirects{Callback: "https://" + domain + "/auth/callback", PostLogout: "https://" + domain + "/"}
	}, Use: func(context.Context, string, string) error { return nil }})
	h.SetUp(ctx, ep, issuer, "")
	move := func(domain, previous, want string) {
		t.Helper()
		for ctx.Err() == nil {
			got, ready, reason, message, err := h.EnsureIdentityHTTPS(ctx, domain, previous)
			if err == nil && ready && got == want {
				t.Logf("ok: sign-in is at %s", got)
				return
			}
			if err != nil || reason == ReasonSwitchFailed {
				t.Fatalf("move to %s: %s %s %v", want, reason, message, err)
			}
			time.Sleep(2 * time.Second)
		}
		t.Fatalf("never moved to %s", want)
	}
	move("t040.example.com", issuer, "https://identity.t040.example.com")
	must("the directory, under the domain", groups(d))
	move("", "https://identity.t040.example.com", issuer)
	_, err = h.EnsureDesign(ctx, issuer)
	must("the sign-in page's design", err)
	_, err = h.EnsureConfirm(ctx, issuer, "http://localhost:8080/auth/callback")
	must("the confirm client", err)
	if *made != 0 {
		t.Errorf("the credential was made again")
	}

	// The Secret is lost, with the password changed: the error says what to do.
	must("lose the Secret", client.Delete(ctx, credentialSecretPath))
	d, _ = newDeployer()
	if err := groups(d); !errors.Is(err, ErrAdminPassword) {
		t.Fatalf("err = %v", err)
	}
	t.Logf("ok: serendipd names the command. The administrator's password is now %q", changed)
}
