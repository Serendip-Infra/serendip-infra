package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestIdentityPublic_Live asks a throwaway cluster's gateway, as anyone on the
// network can, for ThunderID's console and management API (spec 040 criterion
// 15, RP-370). It installs kgateway if it isn't there.
//
//	SERENDIP_IDENTITY_PUBLIC_LIVE=1 SERENDIP_KUBECONFIG=... go test ./cmd/serendipd -run TestIdentityPublic_Live -v
func TestIdentityPublic_Live(t *testing.T) {
	kubeconfig := os.Getenv("SERENDIP_KUBECONFIG")
	if os.Getenv("SERENDIP_IDENTITY_PUBLIC_LIVE") == "" || kubeconfig == "" {
		t.Skip("SERENDIP_IDENTITY_PUBLIC_LIVE or SERENDIP_KUBECONFIG isn't set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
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
	d, err := kgateway.NewDeployer(client, kubeconfig)
	must("gateway deployer", err)
	must("install the gateway", d.Ensure(ctx))
	ep, ready, reason, message, err := kgateway.NewProvider(client, "localhost", kgateway.DefaultNodePort, nil).EnsureGateway(ctx)
	must("gateway", err)
	if !ready {
		t.Fatalf("the gateway isn't ready: %s %s", reason, message)
	}
	issuer, err := thunderid.Issuer(ep, "", "")
	must("issuer", err)
	must("route", thunderid.EnsureRoute(ctx, client, ep, issuer))

	dial := client.ServiceDialer(kgateway.Namespace, kgateway.GatewayName, 80)
	for { // its pod starts after the Gateway is there
		conn, err := dial(ctx, "", "")
		if err == nil {
			conn.Close()
			break
		}
		if !errors.Is(err, kubernetes.ErrNoReadyPod) || ctx.Err() != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
	host := fmt.Sprintf("identity.localhost:%d", ep.Port)
	// With Serendip's own token, which may do everything there: without one,
	// ThunderID answers 401 whatever the path.
	obj, err := client.Get(ctx, "/api/v1/namespaces/"+thunderid.Namespace+"/secrets/"+thunderid.CredentialSecretName)
	must("read the credential", err)
	var secret map[string][]byte
	must("read the credential", json.Unmarshal(obj.Data, &secret))
	req, err := http.NewRequestWithContext(ctx, "POST", "http://"+host+"/oauth2/token", strings.NewReader(url.Values{
		"grant_type": {"client_credentials"}, "scope": {"system"}, "resource": {"https://localhost:8090/mcp"}}.Encode()))
	must("token request", err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("serendipd", string(secret[thunderid.CredentialSecretKey]))
	hc := &http.Client{Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}
	var token struct {
		Access string `json:"access_token"`
	}
	for i := 0; token.Access == ""; i++ { // the route takes a moment
		resp, err := hc.Do(req.Clone(ctx))
		if err == nil {
			json.NewDecoder(resp.Body).Decode(&token)
			resp.Body.Close()
		}
		if i == 30 {
			t.Fatalf("no token through the gateway: %v", err)
		}
		if token.Access == "" {
			req.Body, _ = req.GetBody()
			time.Sleep(time.Second)
		}
	}

	// Privately, that token does list people.
	private := &http.Client{Transport: &http.Transport{DialContext: client.ServiceDialer(thunderid.Namespace, thunderid.ServiceName, thunderid.ServicePort), DisableKeepAlives: true}}
	req, err = http.NewRequestWithContext(ctx, "GET", "http://thunderid/users", nil)
	must("private request", err)
	req.Header.Set("Authorization", "Bearer "+token.Access)
	resp, err := private.Do(req)
	must("ask privately", err)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the token can't list people privately either (%d), so this shows nothing", resp.StatusCode)
	}

	// ask sends path as it's written, which net/http would tidy up first.
	ask := func(method, path string) (status int, kind string) {
		t.Helper()
		conn, err := dial(ctx, "", "")
		must("reach the gateway", err)
		defer conn.Close()
		_, err = fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", method, path, host, token.Access)
		must("ask", err)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		must("answer to "+path, err)
		resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Content-Type")
	}
	for _, path := range []string{"/.well-known/openid-configuration", "/.well-known/oauth-authorization-server", "/gate/signin", "/oauth2/jwks"} {
		if status, _ := ask("GET", path); status != http.StatusOK {
			t.Errorf("%s isn't public: %d", path, status)
		}
	}
	for _, path := range []string{"/console", "/console/", "/console/config.js", "/users", "/users/me", "/groups", "/roles", "/applications", "/flows",
		"/user-types", "/organization-units", "/server-config/flow", "/resource-servers", "/connections", "/import/managed", "/export", "/mcp",
		"/health/readiness", "/oauth2/introspect", "/oauth2/dcr/register", "/oauth2/par", "/oauth2/bc-authorize", "/", "//users", "/USERS",
		// Through what is public, by a detour.
		"/gate/../users", "/gate/..%2fusers", "/gate/%2e%2e/users", "/gate//../users", "/gate/%2e%2e%2fusers", "/gate/..;/users", "/gate/..%5cusers",
		"/.well-known/../users", "/.well-known/%2e%2e/users", "/.well-known/..%2fusers", "/.well-known/%2e%2e%2fusers", "/.well-known/x/../../users",
		"/.well-known/../console/", "/.well-known/..%2fconsole/", "/.well-known//../users", "/.well-known/./../users", "/.well-known/..%2fapplications",
		"/oauth2/token/..%2f..%2fusers", "/oauth2/jwks%2f..%2f..%2fusers"} {
		for _, method := range []string{"GET", "POST"} {
			status, kind := ask(method, path)
			// The sign-in page is what /gate answers for a page it doesn't have.
			page := strings.HasPrefix(path, "/gate/") && status == http.StatusOK && strings.HasPrefix(kind, "text/html")
			if status != http.StatusNotFound && status != http.StatusTemporaryRedirect && !page {
				t.Errorf("%s %s is public: %d %s", method, path, status, kind)
			}
		}
	}
}
