package certmanager

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// testPair is a certificate and its key, PEM.
type testPair struct {
	cert, key []byte
	parsed    *x509.Certificate
	signer    *ecdsa.PrivateKey
}

// newTestPair makes a certificate for name, signed by parent (nil: by
// itself), as cert-manager's CA and CA issuers make them.
func newTestPair(t *testing.T, name string, isCA bool, parent *testPair) testPair {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: isCA, BasicConstraintsValid: true}
	if !isCA {
		tmpl.DNSNames = []string{name}
	}
	issuer, signer := tmpl, key
	if parent != nil {
		issuer, signer = parent.parsed, parent.signer
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	return testPair{cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key: pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), parsed: parsed, signer: key}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// caSecret is the internal CA's Secret as cert-manager 1.21.2 writes it
// (the bed's metadata), with a label of someone else's.
func caSecret(ca testPair) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Secret", "type": secretTypeTLS,
		"metadata": map[string]any{"name": InternalCAIssuer, "namespace": Namespace, "resourceVersion": "41", "uid": "u-1",
			"labels": map[string]any{issuedLabel: "true", "example.com/other": "x"},
			"annotations": map[string]any{"cert-manager.io/certificate-name": InternalCAIssuer, "cert-manager.io/common-name": "Serendip internal CA",
				issuerNameAnnotation: "serendip-selfsigned", issuerKindAnnotation: "Issuer", "cert-manager.io/issuer-group": "cert-manager.io",
				"kubectl.kubernetes.io/last-applied-configuration": "{}"}},
		"data": map[string]any{"tls.crt": b64(ca.cert), "tls.key": b64(ca.key), "ca.crt": b64(ca.cert)}}
}

// issuedSecret is a certificate the internal CA Issuer issued, signed by
// ca.
func issuedSecret(t *testing.T, name string, ca testPair) map[string]any {
	leaf := newTestPair(t, name+".test", false, &ca)
	return map[string]any{"apiVersion": "v1", "kind": "Secret", "type": secretTypeTLS,
		"metadata": map[string]any{"name": name, "namespace": Namespace, "labels": map[string]any{issuedLabel: "true"},
			"annotations": map[string]any{"cert-manager.io/certificate-name": name, issuerNameAnnotation: InternalCAIssuer, issuerKindAnnotation: "Issuer"}},
		"data": map[string]any{"tls.crt": b64(leaf.cert), "tls.key": b64(leaf.key), "ca.crt": b64(ca.cert)}}
}

func opaqueSecret(name string, labels map[string]any, data map[string]any) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Secret", "type": secretTypeOpaque,
		"metadata": map[string]any{"name": name, "namespace": Namespace, "labels": labels}, "data": data}
}

// savedBed is a cluster with every saved Secret, the uploaded pair not
// stored by Serendip.
func savedBed(t *testing.T, api *fakeAPI, ca testPair) {
	api.put(secretPath(InternalCAIssuer), caSecret(ca))
	api.put(secretPath(ACMEAccountSecret), opaqueSecret(ACMEAccountSecret, map[string]any{managedBy: "cert-manager"}, map[string]any{"tls.key": b64([]byte("account-key"))}))
	api.put(secretPath(resource.CertificateDNSCredentials), opaqueSecret(resource.CertificateDNSCredentials,
		map[string]any{materialLabel: "true", managedBy: "serendip"}, map[string]any{"apiToken": b64([]byte("dns-token"))}))
	pair := newTestPair(t, "t034.test", false, nil)
	api.put(secretPath(resource.CertificateImportedKeyPair), map[string]any{"apiVersion": "v1", "kind": "Secret", "type": secretTypeTLS,
		"metadata": map[string]any{"name": resource.CertificateImportedKeyPair, "namespace": Namespace},
		"data":     map[string]any{"tls.crt": b64(pair.cert), "tls.key": b64(pair.key)}})
	api.put(secretPath("openbao-tls"), issuedSecret(t, "openbao-tls", ca))
}

func TestSaveSecrets_KeepsWhatARestoreNeeds(t *testing.T) {
	p, api := newTestProvider(t)
	ca := newTestPair(t, "Serendip internal CA", true, nil)
	savedBed(t, api, ca)
	raw, err := p.SaveSecrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got savedSecrets
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range got.Secrets {
		names = append(names, s.Name)
	}
	// The uploaded pair without the material label isn't Serendip's; a
	// certificate the CA issued is issued again.
	if want := []string{InternalCAIssuer, ACMEAccountSecret, resource.CertificateDNSCredentials}; got.Format != savedFormat || !slices.Equal(names, want) {
		t.Fatalf("saved = %d %v, want %v", got.Format, names, want)
	}
	s := got.Secrets[0]
	if s.Type != secretTypeTLS || string(s.Data["tls.key"]) != string(ca.key) || string(s.Data["tls.crt"]) != string(ca.cert) || len(s.Data) != 3 {
		t.Errorf("the CA = %s %v", s.Type, s.Data)
	}
	if !reflect.DeepEqual(s.Labels, map[string]string{issuedLabel: "true"}) {
		t.Errorf("labels = %v", s.Labels)
	}
	if _, ok := s.Annotations["kubectl.kubernetes.io/last-applied-configuration"]; ok || s.Annotations[issuerNameAnnotation] != "serendip-selfsigned" || len(s.Annotations) != 5 {
		t.Errorf("annotations = %v", s.Annotations)
	}
	if strings.Contains(string(raw), "resourceVersion") || strings.Contains(string(raw), "u-1") {
		t.Errorf("the server's fields are saved: %s", raw)
	}
	if got.Secrets[2].Labels[materialLabel] != "true" || string(got.Secrets[2].Data["apiToken"]) != "dns-token" {
		t.Errorf("the DNS credentials = %+v", got.Secrets[2])
	}
}

func TestSaveSecrets_NothingThere(t *testing.T) {
	p, _ := newTestProvider(t)
	raw, err := p.SaveSecrets(context.Background())
	if err != nil || string(raw) != `{"format":1,"secrets":[]}` {
		t.Fatalf("saved = %s, %v", raw, err)
	}
}

// A CA whose key doesn't match fails the backup: its restore would fail.
func TestSaveSecrets_BrokenCARefused(t *testing.T) {
	p, api := newTestProvider(t)
	ca, other := newTestPair(t, "Serendip internal CA", true, nil), newTestPair(t, "other", true, nil)
	s := caSecret(ca)
	s["data"].(map[string]any)["tls.key"] = b64(other.key)
	api.put(secretPath(InternalCAIssuer), s)
	if _, err := p.SaveSecrets(context.Background()); err == nil || !strings.Contains(err.Error(), "key pair doesn't load") {
		t.Fatalf("err = %v", err)
	}
	api.fail = map[string]int{"GET " + secretPath(ACMEAccountSecret): 500}
	api.put(secretPath(InternalCAIssuer), caSecret(ca))
	if _, err := p.SaveSecrets(context.Background()); err == nil || !strings.Contains(err.Error(), ACMEAccountSecret) {
		t.Fatalf("err = %v", err)
	}
}

// saved is what SaveSecrets answered on a bed with ca.
func saved(t *testing.T, ca testPair) []byte {
	t.Helper()
	p, api := newTestProvider(t)
	savedBed(t, api, ca)
	raw, err := p.SaveSecrets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// On a new cluster each Secret is written back as it was, cert-manager's
// annotations included; run again, nothing is written.
func TestRestoreSecrets_NewCluster(t *testing.T) {
	ca := newTestPair(t, "Serendip internal CA", true, nil)
	raw := saved(t, ca)
	p, api := newTestProvider(t)
	done, err := p.RestoreSecrets(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{InternalCAIssuer, ACMEAccountSecret, resource.CertificateDNSCredentials}
	if !slices.Equal(done.Written, want) || len(done.Unchanged) != 0 || len(done.Reissued) != 0 {
		t.Fatalf("done = %+v", done)
	}
	got, _ := api.get(secretPath(InternalCAIssuer))
	if got["type"] != secretTypeTLS || got["data"].(map[string]any)["tls.key"] != b64(ca.key) ||
		meta(got)["annotations"].(map[string]any)["cert-manager.io/certificate-name"] != InternalCAIssuer ||
		meta(got)["labels"].(map[string]any)[issuedLabel] != "true" {
		t.Errorf("the CA written = %v", got)
	}
	if api.count("DELETE") != 0 {
		t.Errorf("calls = %v", api.calls)
	}
	writes := api.writes
	done, err = p.RestoreSecrets(context.Background(), raw)
	if err != nil || !slices.Equal(done.Unchanged, want) || len(done.Written) != 0 || api.writes != writes {
		t.Fatalf("again: %+v, %v; writes %d then %d", done, err, writes, api.writes)
	}
}

// Where an empty Serendip ran, its CA is replaced: its Certificate goes
// first, then what it signed, and what the restored CA or another issuer
// signed stays.
func TestRestoreSecrets_ReplacesAnotherCA(t *testing.T) {
	ca, theirs := newTestPair(t, "Serendip internal CA", true, nil), newTestPair(t, "Serendip internal CA", true, nil)
	raw := saved(t, ca)
	p, api := newTestProvider(t)
	api.put(secretPath(InternalCAIssuer), caSecret(theirs))
	api.put(certificatePath(InternalCAIssuer), map[string]any{"kind": "Certificate", "metadata": map[string]any{"name": InternalCAIssuer}})
	api.put(secretPath("openbao-tls"), issuedSecret(t, "openbao-tls", theirs))
	api.put(secretPath("serendip-agent-channel"), issuedSecret(t, "serendip-agent-channel", theirs))
	api.put(secretPath("serendip-console"), issuedSecret(t, "serendip-console", ca))
	acme := issuedSecret(t, "serendip-wildcard", theirs)
	meta(acme)["annotations"].(map[string]any)[issuerNameAnnotation] = ACMEIssuer(acmeSettings.Directory)
	api.put(secretPath("serendip-wildcard"), acme)
	noCA := issuedSecret(t, "half-issued", theirs)
	delete(noCA["data"].(map[string]any), "ca.crt")
	api.put(secretPath("half-issued"), noCA)
	clusterIssued := issuedSecret(t, "from-a-clusterissuer", theirs)
	meta(clusterIssued)["annotations"].(map[string]any)[issuerKindAnnotation] = "ClusterIssuer"
	api.put(secretPath("from-a-clusterissuer"), clusterIssued)

	done, err := p.RestoreSecrets(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"half-issued", "openbao-tls", "serendip-agent-channel"}; !slices.Equal(done.Reissued, want) {
		t.Errorf("reissued = %v, want %v", done.Reissued, want)
	}
	if _, ok := api.get(certificatePath(InternalCAIssuer)); ok {
		t.Error("the replaced CA's Certificate is still there")
	}
	got, _ := api.get(secretPath(InternalCAIssuer))
	if got["data"].(map[string]any)["tls.key"] != b64(ca.key) {
		t.Error("the CA isn't the restored one")
	}
	for _, kept := range []string{"serendip-console", "serendip-wildcard", "from-a-clusterissuer"} {
		if _, ok := api.get(secretPath(kept)); !ok {
			t.Errorf("%s was removed", kept)
		}
	}
	// The Certificate is removed, then the old Secret, before the restored
	// one is written whole: nothing of the old one's metadata stays.
	delCert, delSecret := slices.Index(api.calls, "DELETE "+certificatePath(InternalCAIssuer)), slices.Index(api.calls, "DELETE "+secretPath(InternalCAIssuer))
	put := slices.Index(api.calls, "PATCH "+secretPath(InternalCAIssuer))
	if delCert < 0 || delSecret < delCert || put < delSecret {
		t.Errorf("calls = %v", api.calls)
	}
	if _, ok := meta(got)["labels"].(map[string]any)["example.com/other"]; ok || meta(got)["uid"] != nil {
		t.Errorf("the old Secret's metadata stayed: %v", meta(got))
	}
	// A run cut short after the CA was written still removes what the
	// other CA signed.
	api.put(secretPath("openbao-tls"), issuedSecret(t, "openbao-tls", theirs))
	done, err = p.RestoreSecrets(context.Background(), raw)
	if err != nil || !slices.Equal(done.Reissued, []string{"openbao-tls"}) || slices.Contains(done.Written, InternalCAIssuer) {
		t.Fatalf("again: %+v, %v", done, err)
	}
}

// A run that fails part of the way through the CA's replacement says what it
// did, and the run after it finishes the job.
func TestRestoreSecrets_RunAgainAfterAFailure(t *testing.T) {
	ca, theirs := newTestPair(t, "Serendip internal CA", true, nil), newTestPair(t, "Serendip internal CA", true, nil)
	raw := saved(t, ca)
	p, api := newTestProvider(t)
	api.put(secretPath(InternalCAIssuer), caSecret(theirs))
	api.put(certificatePath(InternalCAIssuer), map[string]any{"kind": "Certificate", "metadata": map[string]any{"name": InternalCAIssuer}})
	api.put(secretPath("openbao-tls"), issuedSecret(t, "openbao-tls", theirs))
	api.fail = map[string]int{"PATCH " + secretPath(ACMEAccountSecret): 500}
	done, err := p.RestoreSecrets(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), ACMEAccountSecret) || !slices.Equal(done.Written, []string{InternalCAIssuer}) {
		t.Fatalf("first run: %+v, %v", done, err)
	}
	if _, ok := api.get(secretPath("openbao-tls")); !ok {
		t.Error("the leaves went before the Secrets were all back")
	}
	api.fail = nil
	done, err = p.RestoreSecrets(context.Background(), raw)
	if err != nil || !slices.Equal(done.Unchanged, []string{InternalCAIssuer}) || !slices.Equal(done.Reissued, []string{"openbao-tls"}) {
		t.Fatalf("again: %+v, %v", done, err)
	}
	if got, _ := api.get(secretPath(ACMEAccountSecret)); got == nil {
		t.Error("the account isn't back")
	}

	// Cut short between the Certificate's removal and the Secret's.
	p, api = newTestProvider(t)
	api.put(secretPath(InternalCAIssuer), caSecret(theirs))
	api.put(certificatePath(InternalCAIssuer), map[string]any{"kind": "Certificate", "metadata": map[string]any{"name": InternalCAIssuer}})
	api.fail = map[string]int{"DELETE " + secretPath(InternalCAIssuer): 500}
	if _, err := p.RestoreSecrets(context.Background(), raw); err == nil {
		t.Fatal("no error")
	}
	api.fail = nil
	if done, err := p.RestoreSecrets(context.Background(), raw); err != nil || !slices.Contains(done.Written, InternalCAIssuer) {
		t.Fatalf("again: %+v, %v", done, err)
	}
	if got, _ := api.get(secretPath(InternalCAIssuer)); got["data"].(map[string]any)["tls.key"] != b64(ca.key) {
		t.Error("the CA isn't the restored one")
	}
}

// The same data with cert-manager's annotations missing is written again,
// without removing anything: cert-manager needs them to take the Secret for
// its own. Keys cert-manager added beside the saved ones don't count.
func TestRestoreSecrets_MetadataCounts(t *testing.T) {
	ca := newTestPair(t, "Serendip internal CA", true, nil)
	raw := saved(t, ca)
	p, api := newTestProvider(t)
	bare := caSecret(ca)
	meta(bare)["annotations"] = map[string]any{"cert-manager.io/extra": "x"}
	api.put(secretPath(InternalCAIssuer), bare)
	done, err := p.RestoreSecrets(context.Background(), raw)
	if err != nil || !slices.Contains(done.Written, InternalCAIssuer) || api.count("DELETE") != 0 {
		t.Fatalf("%+v, %v; calls %v", done, err, api.calls)
	}
	p, api = newTestProvider(t)
	full := caSecret(ca)
	meta(full)["annotations"].(map[string]any)["cert-manager.io/extra"] = "x"
	api.put(secretPath(InternalCAIssuer), full)
	if done, err := p.RestoreSecrets(context.Background(), raw); err != nil || !slices.Contains(done.Unchanged, InternalCAIssuer) {
		t.Fatalf("%+v, %v", done, err)
	}
}

func TestRestoreSecrets_TypeChangeRecreates(t *testing.T) {
	raw := saved(t, newTestPair(t, "Serendip internal CA", true, nil))
	p, api := newTestProvider(t)
	api.put(secretPath(ACMEAccountSecret), map[string]any{"type": "example.com/other", "metadata": map[string]any{"name": ACMEAccountSecret}})
	if _, err := p.RestoreSecrets(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if got, _ := api.get(secretPath(ACMEAccountSecret)); got["type"] != secretTypeOpaque || api.count("DELETE "+secretPath(ACMEAccountSecret)) != 1 {
		t.Errorf("account = %v; calls %v", got, api.calls)
	}
}

func TestRestoreSecrets_Refused(t *testing.T) {
	ca := newTestPair(t, "Serendip internal CA", true, nil)
	good := saved(t, ca)
	var in savedSecrets
	if err := json.Unmarshal(good, &in); err != nil {
		t.Fatal(err)
	}
	change := func(f func(*savedSecrets)) []byte {
		var c savedSecrets
		json.Unmarshal(good, &c)
		f(&c)
		b, _ := json.Marshal(c)
		return b
	}
	leaf := newTestPair(t, "leaf.test", false, &ca)
	for name, tc := range map[string]struct {
		raw  []byte
		want string
	}{
		"not JSON":     {[]byte("nope"), "can't be read"},
		"newer format": {change(func(c *savedSecrets) { c.Format = 2 }), "format 2"},
		"twice":        {change(func(c *savedSecrets) { c.Secrets = append(c.Secrets, c.Secrets[1]) }), "twice"},
		"another Secret": {change(func(c *savedSecrets) {
			c.Secrets = append(c.Secrets, savedSecret{Name: "openbao-root", Type: secretTypeOpaque, Data: map[string][]byte{"k": []byte("v")}})
		}), "isn't one of"},
		"not a CA": {change(func(c *savedSecrets) {
			c.Secrets[0].Data["tls.crt"], c.Secrets[0].Data["tls.key"] = leaf.cert, leaf.key
		}), "isn't a CA's"},
		"no account key": {change(func(c *savedSecrets) { c.Secrets[1].Data = map[string][]byte{"other": []byte("x")} }), "no tls.key"},
		"another type":   {change(func(c *savedSecrets) { c.Secrets[2].Type = "kubernetes.io/basic-auth" }), "of type"},
	} {
		t.Run(name, func(t *testing.T) {
			p, api := newTestProvider(t)
			_, err := p.RestoreSecrets(context.Background(), tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if api.writes != 0 || api.count("DELETE") != 0 {
				t.Errorf("%d writes; calls %v", api.writes, api.calls)
			}
			if strings.Contains(err.Error(), "PRIVATE KEY") || strings.Contains(err.Error(), b64(ca.key)[:24]) || strings.Contains(err.Error(), "account-key") {
				t.Errorf("a key is in the error: %v", err)
			}
		})
	}

	// The DNS credentials' name, taken by a Secret Serendip didn't store.
	p, api := newTestProvider(t)
	api.put(secretPath(resource.CertificateDNSCredentials), opaqueSecret(resource.CertificateDNSCredentials, nil, map[string]any{"k": b64([]byte("theirs"))}))
	done, err := p.RestoreSecrets(context.Background(), good)
	if err == nil || !strings.Contains(err.Error(), "remove it, then restore again") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := api.get(secretPath(resource.CertificateDNSCredentials)); got["data"].(map[string]any)["k"] != b64([]byte("theirs")) {
		t.Error("it was written over")
	}
	if !slices.Equal(done.Written, []string{InternalCAIssuer, ACMEAccountSecret}) {
		t.Errorf("done = %+v", done)
	}
}
