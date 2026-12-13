package openbao

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// OpenBao serves TLS only (spec 036 plan decision 13). cert-manager, which
// the application platform's setup installs, issues its certificate from a
// cluster-internal CA:
//
//	Issuer serendip-selfsigned  -> Certificate serendip-internal-ca (the CA)
//	Issuer serendip-internal-ca -> Certificate openbao-tls (OpenBao's)
//
// All four live in Namespace, with OpenBao.
const (
	// SelfSignedIssuerName issues only the CA's own certificate.
	SelfSignedIssuerName = "serendip-selfsigned"
	// CAName names the CA's Certificate, its Secret and the Issuer that
	// signs with it.
	CAName = "serendip-internal-ca"
	// TLSSecretName names OpenBao's Certificate and its Secret, which holds
	// tls.crt, tls.key and the CA as ca.crt.
	TLSSecretName = "openbao-tls"
	// CAConfigMapName is the ConfigMap that gives OpenBao's clients in
	// other namespaces the CA, as ca.crt. The CA isn't secret.
	CAConfigMapName = "serendip-secrets-ca"

	// tlsMountPath is where OpenBao's container mounts TLSSecretName.
	tlsMountPath = "/openbao/tls"
	// podName is the StatefulSet's one Pod.
	podName = StatefulSetName + "-0"
	// containerName is OpenBao's container in podName.
	containerName = "openbao"

	// CertCheckInterval is how often CertReloader compares the issued
	// certificate with the one OpenBao serves: one Secret GET a minute.
	CertCheckInterval = time.Minute
)

// tlsDNSNames are the names OpenBao is reached by. 127.0.0.1 is in the
// certificate too, for commands run inside its pod (T001).
var tlsDNSNames = []string{
	ServiceName,
	ServiceName + "." + Namespace,
	ServiceName + "." + Namespace + ".svc",
	ServiceName + "." + Namespace + ".svc.cluster.local",
}

const (
	certManagerAPIVersion = "cert-manager.io/v1"
	// defaultCertManagerPollInterval is how often the setup retries while
	// cert-manager isn't answering yet.
	defaultCertManagerPollInterval = 5 * time.Second
	// defaultIssueTimeout bounds the wait for cert-manager to issue
	// TLSSecretName once its objects are applied: seconds when it works.
	defaultIssueTimeout = 2 * time.Minute
)

func certManagerPath(resource, name string) string {
	return fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/%s/%s", Namespace, resource, name)
}

func issuerRef(name string) map[string]string {
	return map[string]string{"name": name, "kind": "Issuer", "group": "cert-manager.io"}
}

// tlsObject is one cert-manager object the deployer applies.
type tlsObject struct {
	path string
	obj  kubernetes.Object
}

func certManagerObject(kind, resource, name string, spec map[string]any) (tlsObject, error) {
	specBytes, err := json.Marshal(spec)
	if err != nil {
		return tlsObject{}, fmt.Errorf("marshal %s spec: %w", kind, err)
	}
	return tlsObject{
		path: certManagerPath(resource, name),
		obj: kubernetes.Object{
			APIVersion: certManagerAPIVersion,
			Kind:       kind,
			Metadata:   kubernetes.ObjectMeta{Name: name, Namespace: Namespace},
			Spec:       specBytes,
		},
	}, nil
}

// selfSignedIssuer is applied first: it's how the setup learns that
// cert-manager's API and webhook answer (waitCertManager).
func selfSignedIssuer() (tlsObject, error) {
	return certManagerObject("Issuer", "issuers", SelfSignedIssuerName, map[string]any{"selfSigned": map[string]any{}})
}

// tlsObjects are the CA and OpenBao's certificate, in dependency order.
//
// The CA keeps its key when it renews (rotationPolicy Never), so
// certificates it signed before still chain to the renewed CA certificate.
// OpenBao's certificate gets a new key at each renewal.
func tlsObjects() ([]tlsObject, error) {
	ca, err := certManagerObject("Certificate", "certificates", CAName, map[string]any{
		"isCA":       true,
		"commonName": "Serendip internal CA",
		"secretName": CAName,
		"duration":   "87600h", // 10 years
		"privateKey": map[string]any{"algorithm": "ECDSA", "size": 256, "rotationPolicy": "Never"},
		"issuerRef":  issuerRef(SelfSignedIssuerName),
	})
	if err != nil {
		return nil, err
	}
	caIssuer, err := certManagerObject("Issuer", "issuers", CAName, map[string]any{
		"ca": map[string]any{"secretName": CAName},
	})
	if err != nil {
		return nil, err
	}
	leaf, err := certManagerObject("Certificate", "certificates", TLSSecretName, map[string]any{
		"secretName":  TLSSecretName,
		"duration":    "8760h", // 1 year
		"renewBefore": "720h",  // 30 days
		"dnsNames":    tlsDNSNames,
		"ipAddresses": []string{"127.0.0.1"},
		"usages":      []string{"digital signature", "server auth"},
		"privateKey":  map[string]any{"algorithm": "ECDSA", "size": 256, "rotationPolicy": "Always"},
		"issuerRef":   issuerRef(CAName),
	})
	if err != nil {
		return nil, err
	}
	return []tlsObject{ca, caIssuer, leaf}, nil
}

// ensureTLS waits for cert-manager, applies the CA and OpenBao's
// certificate, and waits until TLSSecretName is issued, so the StatefulSet
// never mounts a Secret that isn't there.
func (d *Deployer) ensureTLS(ctx context.Context) error {
	if err := d.waitCertManager(ctx); err != nil {
		return err
	}
	objs, err := tlsObjects()
	if err != nil {
		return err
	}
	for _, o := range objs {
		if err := d.apply(ctx, o.path, o.obj); err != nil {
			return fmt.Errorf("ensure %s %s: %w", o.obj.Kind, o.obj.Metadata.Name, err)
		}
	}
	return d.waitTLSSecret(ctx)
}

// waitCertManager applies the self-signed Issuer until cert-manager
// accepts it. While its API isn't installed (404) or its webhook doesn't
// answer (5xx), the setup reports it's waiting, through d.waiting, and
// tries again: the Secrets setup starts at once, and the application
// platform's setup installs cert-manager later (T001). Any other answer is
// an error. It waits as long as ctx allows: without cert-manager there's no
// TLS, and OpenBao doesn't fall back to plain HTTP.
func (d *Deployer) waitCertManager(ctx context.Context) error {
	issuer, err := selfSignedIssuer()
	if err != nil {
		return err
	}
	waitingFor := "" // the last reason reported
	for {
		err := d.apply(ctx, issuer.path, issuer.obj)
		if err == nil {
			if waitingFor != "" {
				d.report("")
			}
			return nil
		}
		if ctx.Err() != nil && waitingFor != "" {
			return fmt.Errorf("stopped waiting for cert-manager (%s): %w", waitingFor, ctx.Err())
		}
		reason, ok := certManagerNotYet(err)
		if !ok {
			return fmt.Errorf("ensure Issuer %s: %w", SelfSignedIssuerName, err)
		}
		waitingFor = reason
		d.report("waiting for cert-manager: " + reason)
		select {
		case <-ctx.Done():
			return fmt.Errorf("stopped waiting for cert-manager (%s): %w", reason, ctx.Err())
		case <-time.After(d.certManagerPollInterval):
		}
	}
}

// certManagerNotYet says whether err means cert-manager isn't there or
// ready yet, and why.
func certManagerNotYet(err error) (string, bool) {
	if errors.Is(err, kubernetes.ErrNotFound) {
		return "its API isn't installed yet (the application platform's setup installs it)", true
	}
	var se *kubernetes.StatusError
	if errors.As(err, &se) && se.Code >= 500 {
		return "its webhook isn't answering yet: " + statusMessage(se.Body), true
	}
	return "", false
}

// statusMessage is a Kubernetes Status body's message, cut short.
func statusMessage(body string) string {
	var st struct {
		Message string `json:"message"`
	}
	msg := body
	if json.Unmarshal([]byte(body), &st) == nil && st.Message != "" {
		msg = st.Message
	}
	const max = 200
	if len(msg) > max {
		msg = msg[:max] + "..."
	}
	return msg
}

func (d *Deployer) report(message string) {
	if d.waiting != nil {
		d.waiting(message)
	}
}

// tlsSecret is TLSSecretName's content.
type tlsSecret struct {
	cert, key, ca []byte
}

func (s tlsSecret) issued() bool {
	return len(s.cert) > 0 && len(s.key) > 0 && len(s.ca) > 0
}

// readTLSSecret reads TLSSecretName. The key is read only to know it's
// there; nothing keeps it.
func readTLSSecret(ctx context.Context, client *kubernetes.Client) (tlsSecret, error) {
	obj, err := client.Get(ctx, namespacedPath("secrets", TLSSecretName))
	if err != nil {
		return tlsSecret{}, err
	}
	var data map[string][]byte
	if len(obj.Data) > 0 {
		if err := json.Unmarshal(obj.Data, &data); err != nil {
			return tlsSecret{}, fmt.Errorf("decode Secret %s: %w", TLSSecretName, err)
		}
	}
	return tlsSecret{cert: data["tls.crt"], key: data["tls.key"], ca: data["ca.crt"]}, nil
}

// waitTLSSecret polls until cert-manager has issued TLSSecretName.
func (d *Deployer) waitTLSSecret(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, d.issueTimeout)
	defer cancel()
	notIssued := func() error {
		return fmt.Errorf("cert-manager hasn't issued Secret %s/%s (see Certificate %s): %w", Namespace, TLSSecretName, TLSSecretName, ctx.Err())
	}
	for {
		sec, err := readTLSSecret(ctx, d.client)
		if err != nil && ctx.Err() != nil {
			return notIssued()
		}
		if err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
			return fmt.Errorf("wait for Secret %s: %w", TLSSecretName, err)
		}
		if err == nil && sec.issued() {
			return nil
		}
		select {
		case <-ctx.Done():
			return notIssued()
		case <-time.After(d.waitReadyPollInterval):
		}
	}
}

// CACert is the PEM CA OpenBao's certificate chains to, from its issued
// Secret: what OpenBao's clients trust.
func (d *Deployer) CACert(ctx context.Context) (string, error) {
	sec, err := readTLSSecret(ctx, d.client)
	if err != nil {
		return "", fmt.Errorf("openbao: read Secret %s: %w", TLSSecretName, err)
	}
	if !sec.issued() {
		return "", fmt.Errorf("openbao: Secret %s isn't issued yet", TLSSecretName)
	}
	return string(sec.ca), nil
}

// EnsureCAConfigMap applies CAConfigMapName, holding the current CA, in
// namespace: how a client there that mounts files (the secret-files
// package's provider) gets it.
func (d *Deployer) EnsureCAConfigMap(ctx context.Context, namespace string) error {
	ca, err := d.CACert(ctx)
	if err != nil {
		return err
	}
	return applyCAConfigMap(ctx, d.client, namespace, ca)
}

// applyCAConfigMap applies CAConfigMapName in namespace, holding ca.
func applyCAConfigMap(ctx context.Context, client *kubernetes.Client, namespace, ca string) error {
	data, err := json.Marshal(map[string]string{"ca.crt": ca})
	if err != nil {
		return fmt.Errorf("openbao: marshal ConfigMap data: %w", err)
	}
	_, err = client.Apply(ctx, fmt.Sprintf("/api/v1/namespaces/%s/configmaps/%s", namespace, CAConfigMapName), kubernetes.Object{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   kubernetes.ObjectMeta{Name: CAConfigMapName, Namespace: namespace},
		Data:       data,
	}, kubernetes.FieldManager)
	if err != nil {
		return fmt.Errorf("openbao: ensure ConfigMap %s/%s: %w", namespace, CAConfigMapName, err)
	}
	return nil
}

// podTLS is what CertReloader does in OpenBao's pod.
type podTLS interface {
	// served is the DER of the certificate OpenBao serves now.
	served(ctx context.Context) ([]byte, error)
	// mounted is the content of the tls.crt file OpenBao loads.
	mounted(ctx context.Context) ([]byte, error)
	// reload makes OpenBao load its certificate files again.
	reload(ctx context.Context) error
}

// CertReloader makes OpenBao serve the certificate cert-manager last
// issued. OpenBao doesn't load a renewed certificate by itself, but does
// at once on SIGHUP, without sealing (T001). So when the issued certificate
// differs from the one served, CertReloader waits until the kubelet has
// updated the mounted file (about 40 s), then sends SIGHUP to OpenBao's
// process: no roll and no outage. The certificate it replaces is still
// valid, for the 30 days before it ends.
//
// It also hands a changed CA to onCA, so new sign-ins get it.
type CertReloader struct {
	client *kubernetes.Client
	pod    podTLS
	onCA   func(caPEM string)
	// report, when set (WithReport), hears each check's outcome.
	report func(err error)

	// confirmed is the DER of the certificate last seen served; ca is the
	// CA last given to onCA. Only Run's goroutine touches them.
	confirmed []byte
	ca        string
	// reloadWait bounds the wait for OpenBao to serve the new certificate
	// after SIGHUP.
	reloadWait time.Duration
}

// NewCertReloader builds a CertReloader over client. onCA may be nil.
func NewCertReloader(client *kubernetes.Client, onCA func(caPEM string)) *CertReloader {
	return &CertReloader{client: client, pod: openBaoPod{client: client}, onCA: onCA, reloadWait: 5 * time.Second}
}

// WithReport makes Run hand each check's outcome to report: nil when
// OpenBao serves the issued certificate (or will once the kubelet updates
// its file), the error otherwise, so a failing reload can be shown where
// the capability's state is.
func (r *CertReloader) WithReport(report func(err error)) *CertReloader {
	r.report = report
	return r
}

// Run checks at once and then every interval until ctx ends. A failed check
// is logged when its error changes, reported, and tried again at the next
// interval.
func (r *CertReloader) Run(ctx context.Context, every time.Duration) {
	lastErr := ""
	for {
		reloaded, err := r.check(ctx)
		if ctx.Err() != nil {
			return
		}
		if r.report != nil {
			r.report(err)
		}
		switch {
		case err != nil:
			if err.Error() != lastErr {
				log.Printf("openbao: TLS certificate check failed (retrying every %s): %v", every, err)
				lastErr = err.Error()
			}
		case reloaded:
			log.Print("openbao: OpenBao now serves its renewed TLS certificate (reloaded by SIGHUP)")
			lastErr = ""
		case lastErr != "":
			log.Print("openbao: TLS certificate check passes again")
			lastErr = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// check is one comparison, and a reload when it's due. It reports whether
// OpenBao was reloaded.
func (r *CertReloader) check(ctx context.Context) (bool, error) {
	sec, err := readTLSSecret(ctx, r.client)
	if err != nil {
		return false, fmt.Errorf("read Secret %s: %w", TLSSecretName, err)
	}
	if !sec.issued() {
		return false, fmt.Errorf("Secret %s isn't issued", TLSSecretName)
	}
	if ca := string(sec.ca); ca != r.ca {
		if r.onCA != nil {
			r.onCA(ca)
		}
		r.ca = ca
	}
	want, err := leafDER(sec.cert)
	if err != nil {
		return false, fmt.Errorf("Secret %s: %w", TLSSecretName, err)
	}
	if bytes.Equal(want, r.confirmed) {
		return false, nil
	}
	served, err := r.pod.served(ctx)
	if err != nil {
		return false, fmt.Errorf("read the certificate OpenBao serves: %w", err)
	}
	if bytes.Equal(served, want) {
		r.confirmed = want
		return false, nil
	}
	mounted, err := r.pod.mounted(ctx)
	if err != nil {
		return false, fmt.Errorf("read OpenBao's mounted certificate: %w", err)
	}
	if !bytes.Equal(mounted, sec.cert) {
		return false, nil // the kubelet hasn't updated the file yet
	}
	if err := r.pod.reload(ctx); err != nil {
		return false, fmt.Errorf("send SIGHUP to OpenBao: %w", err)
	}
	// OpenBao reloads as it handles the signal, so the first handshake may
	// still see the old certificate.
	deadline := time.Now().Add(r.reloadWait)
	for {
		served, err = r.pod.served(ctx)
		if err == nil && bytes.Equal(served, want) {
			r.confirmed = want
			return true, nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return false, fmt.Errorf("read the certificate OpenBao serves after SIGHUP: %w", err)
			}
			return false, errors.New("OpenBao still serves the old certificate after SIGHUP")
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(r.reloadWait / 10):
		}
	}
}

// leafDER is the first certificate in a PEM chain: the leaf.
func leafDER(chain []byte) ([]byte, error) {
	block, _ := pem.Decode(chain)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("tls.crt holds no PEM certificate")
	}
	return block.Bytes, nil
}

// openBaoPod reaches OpenBao's pod through the API server: a port-forward
// for the TLS handshake, and exec for the file and the signal.
type openBaoPod struct {
	client *kubernetes.Client
}

func (p openBaoPod) served(ctx context.Context) ([]byte, error) {
	conn, err := p.client.DialPod(ctx, Namespace, podName, ListenPort)
	if err != nil {
		return nil, err
	}
	return servedCertificate(ctx, conn)
}

// servedCertificate completes a TLS handshake on conn, closes it, and
// returns the DER of the certificate the server presented. It sends
// nothing else.
//
// The chain isn't verified here: the certificate is compared byte for byte
// with the one cert-manager issued, which says more than a chain check, and
// still works when the CA itself was replaced.
func servedCertificate(ctx context.Context, conn net.Conn) ([]byte, error) {
	tc := tls.Client(conn, &tls.Config{
		ServerName:         ServiceName + "." + Namespace + ".svc",
		InsecureSkipVerify: true, // compared with the issued certificate instead
		MinVersion:         tls.VersionTLS12,
	})
	defer tc.Close()
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("TLS handshake: %w", err)
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil, errors.New("TLS handshake: no certificate presented")
	}
	return certs[0].Raw, nil
}

func (p openBaoPod) mounted(ctx context.Context) ([]byte, error) {
	return p.client.Exec(ctx, Namespace, podName, containerName, []string{"cat", tlsMountPath + "/tls.crt"})
}

// reload signals PID 1, which is OpenBao's server in its image (the
// entrypoint execs it).
func (p openBaoPod) reload(ctx context.Context) error {
	_, err := p.client.Exec(ctx, Namespace, podName, containerName, []string{"kill", "-HUP", "1"})
	return err
}
