package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/application/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	"github.com/serendip-infra/serendip-infra/providers/gateway/kgateway"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// TestHTTPSGatewayAndApps_Live drives spec 034 T010's two steps, the
// gateway's EnsureHTTPS and the DataPlane's EnsureAppsHTTPS, against a
// real cluster, the way the HTTPS reconciler will once the console's TLS
// listener exists (T011), and checks the traffic through the host's
// mapped ports. Only on the throwaway kind cluster serendip-t034
// (host 80 and 443 to node ports 30080 and 30443; serendipd on the host,
// reached from the cluster at Docker Desktop's 192.168.65.254):
//
//	SERENDIP_HTTPS_LIVE=on|check|off SERENDIP_KUBECONFIG=... go test ./cmd/serendipd -run Live -v
//
// on applies the HTTPS shape for t034.test (the certificates
// serendip-wildcard and serendip-console must be served) and checks it;
// check only checks; off goes back to plain HTTP and checks that. A
// stand-in for the console's TLS listener serves serendip-console's key
// pair on 127.0.0.1:8443 while it runs, so the passthrough is seen to
// reach the host unopened. An app must be exposed (a ReleaseBinding with
// an external URL).
func TestHTTPSGatewayAndApps_Live(t *testing.T) {
	phase := os.Getenv("SERENDIP_HTTPS_LIVE")
	if phase == "" {
		t.Skip("SERENDIP_HTTPS_LIVE isn't set")
	}
	const domain = "t034.test"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	certs := certmanager.NewProvider(client)
	gw := kgateway.NewProvider(client, "localhost", kgateway.DefaultNodePort, openchoreo.GatewayProxyLabels()).
		WithHTTPSExposure(kgateway.HTTPSExposure{ServiceType: kgateway.ServiceNodePort})
	dp := openchoreo.NewDataPlane(client)
	ep := reconcile.GatewayEndpoint{Name: kgateway.GatewayName, Namespace: kgateway.Namespace, Host: "localhost", Port: kgateway.DefaultNodePort}

	caPEM, err := certs.CACertificate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("the internal CA isn't PEM")
	}
	consoleRef := certs.SecretRef(resource.CertificateConsole)
	stop := standInConsole(ctx, t, client, consoleRef)
	defer stop()

	on := phase != "off"
	shape := reconcile.GatewayTLS{}
	appsDomain := ""
	if on {
		shape = reconcile.GatewayTLS{Domain: domain, Wildcard: certs.SecretRef(resource.CertificateWildcard),
			Console: reconcile.ConsoleBackend{Address: "192.168.65.254", Port: 8443}}
		appsDomain = domain
	}
	if phase != "check" {
		start := time.Now()
		eventually(ctx, t, "the gateway's shape", func() (bool, string, string, error) { return gw.EnsureHTTPS(ctx, shape) })
		t.Logf("gateway: EnsureHTTPS(%q) ready after %s", shape.Domain, time.Since(start).Round(time.Second))
		if err := dp.Ensure(ctx, ep); err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		eventually(ctx, t, "the DataPlane", func() (bool, string, string, error) { return dp.EnsureAppsHTTPS(ctx, appsDomain) })
		t.Logf("apps: EnsureAppsHTTPS(%q) ready after %s", appsDomain, time.Since(start).Round(time.Second))
	}

	start := time.Now()
	app := appURL(ctx, t, client, on)
	t.Logf("the app's URL, as the platform reports it (after %s): %s", time.Since(start).Round(time.Second), app)

	c := hostClient(roots)
	if on {
		// The app over HTTPS, under the wildcard Envoy holds, once the
		// switch's rolls are done: the DataPlane's change rolls every app
		// (OpenChoreo's dp-resource-hash), and the Service's ports roll
		// the gateway's proxy.
		r := settled(t, c, app)
		t.Logf("GET %s: %d, served for %v, %q", app, r.status, r.names, r.body)
		if r.status != http.StatusOK || !contains(r.names, "*."+domain) {
			t.Errorf("the app over https: %d for %v, want 200 under *.%s", r.status, r.names, domain)
		}
		// The console: passed through, so the key is the console's own.
		r = get(t, c, "https://"+domain+"/")
		t.Logf("GET https://%s/: %d, served for %v, %q", domain, r.status, r.names, r.body)
		if r.status != http.StatusOK || !contains(r.names, domain) || contains(r.names, "*."+domain) || !strings.Contains(r.body, "console stand-in") {
			t.Errorf("the console: %d for %v %q, want the stand-in's answer under %s alone", r.status, r.names, r.body, domain)
		}
		// Port 80: a permanent redirect for D and the app; the app's route
		// isn't served in clear.
		for _, u := range []string{strings.Replace(app, "https://", "http://", 1), "http://" + domain + "/x?y=1"} {
			r = get(t, c, u)
			t.Logf("GET %s: %d, Location %q", u, r.status, r.location)
			if want := strings.Replace(u, "http://", "https://", 1); r.status != http.StatusMovedPermanently || r.location != want {
				t.Errorf("GET %s: %d to %q, want 301 to %s", u, r.status, r.location, want)
			}
		}
		// What only port 80 served before: sign-in's route, until T012
		// moves it to https.
		r = get(t, c, "http://identity.localhost/.well-known/openid-configuration")
		t.Logf("GET http://identity.localhost/.well-known/openid-configuration: %d (sign-in's route waits for T012)", r.status)
		return
	}
	r := settled(t, c, app)
	t.Logf("GET %s: %d, %q", app, r.status, r.body)
	if r.status != http.StatusOK {
		t.Errorf("the app over http: %d, want 200", r.status)
	}
	_, err = c.Get("https://" + domain + "/")
	t.Logf("GET https://%s/: %v", domain, err)
	if err == nil {
		t.Error("443 still answers")
	}
}

func eventually(ctx context.Context, t *testing.T, what string, try func() (bool, string, string, error)) {
	t.Helper()
	last := ""
	for {
		ready, reason, message, err := try()
		if err != nil && !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Fatalf("%s: %v", what, err)
		}
		if ready {
			return
		}
		if now := fmt.Sprintf("%s: %s %v", reason, message, err); now != last {
			t.Logf("%s: not ready: %s", what, now)
			last = now
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s: never ready: %s", what, last)
		case <-time.After(2 * time.Second):
		}
	}
}

// appURL waits for a ReleaseBinding to report an external URL of the
// scheme the phase wants.
func appURL(ctx context.Context, t *testing.T, client *kubernetes.Client, https bool) string {
	t.Helper()
	for {
		items, err := client.List(ctx, "/apis/openchoreo.dev/v1alpha1/releasebindings")
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range items {
			var st struct {
				Endpoints []struct {
					ExternalURLs map[string]struct {
						Scheme string `json:"scheme"`
						Host   string `json:"host"`
						Port   int    `json:"port"`
						Path   string `json:"path"`
					} `json:"externalURLs"`
				} `json:"endpoints"`
			}
			_ = json.Unmarshal(b.Status, &st)
			for _, e := range st.Endpoints {
				if u, ok := e.ExternalURLs["https"]; ok && https {
					return "https://" + u.Host + u.Path
				}
				if u, ok := e.ExternalURLs["http"]; ok && !https {
					// Through the host's 80, not the node port it reports.
					return "http://" + u.Host + u.Path
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("no ReleaseBinding reports the URL")
		case <-time.After(3 * time.Second):
		}
	}
}

// hostClient reaches every name through the host's 80 and 443 (kind's
// port mappings), trusts the internal CA only, and follows no redirect.
func hostClient(roots *x509.CertPool) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(addr)
				return d.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
			},
			TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type answer struct {
	status   int
	names    []string
	location string
	body     string
}

func get(t *testing.T, c *http.Client, u string) answer {
	t.Helper()
	a, err := try(c, u)
	if err != nil {
		t.Errorf("GET %s: %v", u, err)
	}
	return a
}

// settled asks u until it answers 200, for up to two minutes, and logs
// each other answer.
func settled(t *testing.T, c *http.Client, u string) answer {
	t.Helper()
	start := time.Now()
	for {
		r, err := try(c, u)
		if err == nil && r.status == http.StatusOK {
			if waited := time.Since(start); waited > time.Second {
				t.Logf("GET %s: 200 after %s", u, waited.Round(time.Second))
			}
			return r
		}
		if time.Since(start) > 2*time.Minute {
			return get(t, c, u)
		}
		t.Logf("GET %s after %s: %d %v %.80q", u, time.Since(start).Round(time.Second), r.status, err, r.body)
		time.Sleep(3 * time.Second)
	}
}

func try(c *http.Client, u string) (answer, error) {
	resp, err := c.Get(u)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	a := answer{status: resp.StatusCode, location: resp.Header.Get("Location"), body: strings.TrimSpace(string(b))}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		a.names = resp.TLS.PeerCertificates[0].DNSNames
	}
	return a, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// standInConsole serves ref's key pair over TLS on 127.0.0.1:8443 (where
// Docker Desktop's 192.168.65.254:8443 arrives) until stop: what
// serendipd's console listener will do from T011.
func standInConsole(ctx context.Context, t *testing.T, client *kubernetes.Client, ref reconcile.SecretRef) (stop func()) {
	t.Helper()
	sec, err := client.Get(ctx, "/api/v1/namespaces/"+ref.Namespace+"/secrets/"+ref.Name)
	if err != nil {
		t.Fatalf("the console's key pair: %v", err)
	}
	var data map[string]string
	if err := json.Unmarshal(sec.Data, &data); err != nil {
		t.Fatal(err)
	}
	crt, _ := base64.StdEncoding.DecodeString(data["tls.crt"])
	key, _ := base64.StdEncoding.DecodeString(data["tls.key"])
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:8443", &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatalf("the stand-in console: %v", err)
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("the stand-in console: %s %s from %s", r.Method, r.URL, r.RemoteAddr)
		fmt.Fprintln(w, "serendip console stand-in (T010)")
	})}
	go srv.Serve(ln)
	return func() { srv.Close() }
}

// TestHTTPSLoadBalancer_Live checks the gateway's HTTPS shape with its
// default exposure, a LoadBalancer Service, under K3s's ServiceLB, which
// kind lacks (T001 left it to T010). On a throwaway K3s (ServiceLB on,
// Traefik off, as Serendip's bootstrap leaves it) whose node's 80 and 443
// are the host's 18080 and 18443:
//
//	SERENDIP_HTTPS_LIVE_K3S=1 SERENDIP_KUBECONFIG=... go test ./cmd/serendipd -run LoadBalancer_Live -v
//
// It installs kgateway with Serendip's deployer, stores a test CA's
// wildcard key pair in serendip-system, applies the HTTPS shape for
// t010.test and checks 80 and 443 through ServiceLB, then goes back.
func TestHTTPSLoadBalancer_Live(t *testing.T) {
	if os.Getenv("SERENDIP_HTTPS_LIVE_K3S") == "" {
		t.Skip("SERENDIP_HTTPS_LIVE_K3S isn't set")
	}
	const domain = "t010.test"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	path := os.Getenv("SERENDIP_KUBECONFIG")
	cfg, err := kubernetes.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d, err := kgateway.NewDeployer(client, path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := d.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("kgateway %s installed in %s", kgateway.Version, time.Since(start).Round(time.Second))

	roots, wildcard := testWildcard(ctx, t, client, domain)
	gw := kgateway.NewProvider(client, "localhost", kgateway.DefaultNodePort, nil)
	if _, ready, reason, message, err := gw.EnsureGateway(ctx); err != nil || !ready {
		t.Fatalf("EnsureGateway() = %v %s %s %v", ready, reason, message, err)
	}
	shape := reconcile.GatewayTLS{Domain: domain, Wildcard: wildcard, Console: reconcile.ConsoleBackend{Address: "10.0.0.1", Port: 8443}}
	start = time.Now()
	eventually(ctx, t, "the gateway's shape", func() (bool, string, string, error) { return gw.EnsureHTTPS(ctx, shape) })
	t.Logf("EnsureHTTPS(%q) with a LoadBalancer ready after %s", domain, time.Since(start).Round(time.Second))
	svc, err := client.Get(ctx, "/api/v1/namespaces/"+kgateway.Namespace+"/services/"+kgateway.GatewayName)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the gateway's Service: spec %s status %s", svc.Spec, svc.Status)
	gwObj, _ := client.Get(ctx, "/apis/gateway.networking.k8s.io/v1/namespaces/"+kgateway.Namespace+"/gateways/"+kgateway.GatewayName)
	var gst struct {
		Addresses []any `json:"addresses"`
	}
	_ = json.Unmarshal(gwObj.Status, &gst)
	t.Logf("the Gateway's addresses: %v", gst.Addresses)

	c := portsClient(roots, map[string]string{"80": "18080", "443": "18443"})
	r := settledStatus(t, c, "http://app."+domain+"/x", http.StatusMovedPermanently)
	t.Logf("GET http://app.%s/x through ServiceLB's 80: %d, Location %q", domain, r.status, r.location)
	if r.status != http.StatusMovedPermanently || r.location != "https://app."+domain+"/x" {
		t.Errorf("80: %d %q, want 301 to https", r.status, r.location)
	}
	r = settledStatus(t, c, "https://app."+domain+"/x", http.StatusNotFound)
	t.Logf("GET https://app.%s/x through ServiceLB's 443: %d, served for %v (no app route here)", domain, r.status, r.names)
	if r.status != http.StatusNotFound || !contains(r.names, "*."+domain) {
		t.Errorf("443: %d for %v, want Envoy's 404 under *.%s", r.status, r.names, domain)
	}

	eventually(ctx, t, "plain HTTP again", func() (bool, string, string, error) { return gw.EnsureHTTPS(ctx, reconcile.GatewayTLS{}) })
	svc, _ = client.Get(ctx, "/api/v1/namespaces/"+kgateway.Namespace+"/services/"+kgateway.GatewayName)
	t.Logf("back to plain HTTP: the gateway's Service: spec %s", svc.Spec)
	if !strings.Contains(string(svc.Spec), `"type":"NodePort"`) {
		t.Errorf("the Service isn't a NodePort again: %s", svc.Spec)
	}
}

// settledStatus asks u until it answers want, for up to two minutes
// (ServiceLB's pods start after the Service changes), logging the rest.
func settledStatus(t *testing.T, c *http.Client, u string, want int) answer {
	t.Helper()
	start := time.Now()
	for {
		r, err := try(c, u)
		if err == nil && r.status == want {
			t.Logf("GET %s: %d after %s", u, want, time.Since(start).Round(time.Second))
			return r
		}
		if time.Since(start) > 2*time.Minute {
			return get(t, c, u)
		}
		t.Logf("GET %s after %s: %d %v", u, time.Since(start).Round(time.Second), r.status, err)
		time.Sleep(3 * time.Second)
	}
}

// portsClient reaches every name at 127.0.0.1 on the host port mapped
// for its port, trusting roots only, following no redirect.
func portsClient(roots *x509.CertPool, ports map[string]string) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, _ := net.SplitHostPort(addr)
				return d.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", ports[port]))
			},
			TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// testWildcard makes a test CA and a key pair for *.domain under it,
// stored as the TLS Secret serendip-wildcard in serendip-system (where the
// Certificates provider keeps it, so the gateway needs its grant).
func testWildcard(ctx context.Context, t *testing.T, client *kubernetes.Client, domain string) (*x509.CertPool, reconcile.SecretRef) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t010 test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "*." + domain}, DNSNames: []string{"*." + domain},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if _, err := client.Apply(ctx, "/api/v1/namespaces/serendip-system", kubernetes.Object{APIVersion: "v1", Kind: "Namespace",
		Metadata: kubernetes.ObjectMeta{Name: "serendip-system"}}, kubernetes.FieldManager); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{"tls.crt": base64.StdEncoding.EncodeToString(crtPEM), "tls.key": base64.StdEncoding.EncodeToString(keyPEM)})
	if err := client.ApplyRaw(ctx, "/api/v1/namespaces/serendip-system/secrets/serendip-wildcard", map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/tls",
		"metadata": map[string]any{"name": "serendip-wildcard", "namespace": "serendip-system"}, "data": json.RawMessage(data),
	}, kubernetes.FieldManager); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return roots, reconcile.SecretRef{Namespace: "serendip-system", Name: "serendip-wildcard"}
}
