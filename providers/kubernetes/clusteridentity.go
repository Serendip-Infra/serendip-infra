package kubernetes

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Serendip's own name in the cluster (spec 035 plan decision 11): a client
// certificate for ClusterUser, signed by the cluster's CA through a
// CertificateSigningRequest. The certificate names no group, so its rights
// come only from the binding identityBinding, and end with it.

const (
	// ClusterUser is the user the cluster knows Serendip as.
	ClusterUser = "serendip:control-plane"
	// identityBinding binds ClusterUser to cluster-admin.
	identityBinding = "serendip-control-plane"
	// IdentityLifetime is how long a certificate is asked for. The cluster
	// may give less.
	IdentityLifetime = 365 * 24 * time.Hour
	// MinIdentityLifetime is the shortest the cluster takes a request for.
	MinIdentityLifetime = 10 * time.Minute

	csrPath     = "/apis/certificates.k8s.io/v1/certificatesigningrequests"
	bindingPath = "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/" + identityBinding
)

var (
	// signWait bounds the wait for the cluster to sign a request, and
	// rightsWait for a new binding to count; both take well under a second.
	signWait, rightsWait = 30 * time.Second, 15 * time.Second
	identityPoll         = 250 * time.Millisecond
)

// ClusterIdentity is the credential a Client runs with, kept in the
// kubeconfig file it was read from.
type ClusterIdentity struct {
	client   *Client
	path     string
	lifetime time.Duration

	renewing sync.Mutex // one renewal at a time
	mu       sync.Mutex // guards cfg
	cfg      Config
}

var _ reconcile.ClusterIdentity = (*ClusterIdentity)(nil)

// NewClusterIdentity is client's identity, read as cfg from the kubeconfig
// at path. Renew writes that file and changes client's credential.
func NewClusterIdentity(client *Client, cfg Config, path string) *ClusterIdentity {
	return &ClusterIdentity{client: client, cfg: cfg, path: path, lifetime: IdentityLifetime}
}

// Credential describes the certificate in use.
func (i *ClusterIdentity) Credential() reconcile.ClusterCredential {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.cfg.credential()
}

// credential reads cfg's certificate; the zero value for a token or a
// certificate that can't be read.
func (cfg Config) credential() reconcile.ClusterCredential {
	block, _ := pem.Decode(cfg.ClientCertData)
	if block == nil {
		return reconcile.ClusterCredential{}
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return reconcile.ClusterCredential{}
	}
	sum := sha256.Sum256(cert.Raw)
	return reconcile.ClusterCredential{Own: cert.Subject.CommonName == ClusterUser, NotBefore: cert.NotBefore, NotAfter: cert.NotAfter, Fingerprint: hex.EncodeToString(sum[:])}
}

// WhoAmI asks the cluster who the Client is.
func (i *ClusterIdentity) WhoAmI(ctx context.Context) (string, error) { return i.client.WhoAmI(ctx) }

// Renew gets a new certificate with the one in use, stores it, and then
// uses it for every request that starts after.
func (i *ClusterIdentity) Renew(ctx context.Context) error {
	i.renewing.Lock()
	defer i.renewing.Unlock()
	i.mu.Lock()
	old := i.cfg
	i.mu.Unlock()
	if !old.credential().Own {
		return errors.New("kubernetes: the credential in use isn't Serendip's own, so it isn't renewed")
	}
	next, err := i.client.issueIdentity(ctx, old, i.lifetime)
	if err != nil {
		return err
	}
	// Stored first: Helm reads the file on each run, and a restart does too.
	if err := writeKubeconfig(i.path, next, nil); err != nil {
		return err
	}
	if err := i.client.useCredential(next); err != nil {
		return err
	}
	i.mu.Lock()
	i.cfg = next
	i.mu.Unlock()
	return nil
}

// useCredential makes every request that starts from here on use cfg's
// certificate. The cluster stays the same.
func (c *Client) useCredential(cfg Config) error {
	if c.live == nil || c.token != "" {
		return errors.New("kubernetes: this client's credential can't be replaced")
	}
	tlsConfig, err := buildTLSConfig(cfg)
	if err != nil {
		return err
	}
	c.live.use(tlsConfig)
	return nil
}

// WhoAmI asks the cluster whose requests it takes this client's to be.
func (c *Client) WhoAmI(ctx context.Context) (string, error) {
	got, err := c.Create(ctx, "/apis/authentication.k8s.io/v1/selfsubjectreviews",
		Object{APIVersion: "authentication.k8s.io/v1", Kind: "SelfSubjectReview"})
	if err != nil {
		return "", fmt.Errorf("ask the cluster who Serendip is: %w", err)
	}
	var st struct {
		UserInfo struct {
			Username string `json:"username"`
		} `json:"userInfo"`
	}
	if err := json.Unmarshal(got.Status, &st); err != nil || st.UserInfo.Username == "" {
		return "", errors.New("kubernetes: the cluster didn't say who Serendip is")
	}
	return st.UserInfo.Username, nil
}

// mayDoEverything asks the cluster whether this client has every right.
func (c *Client) mayDoEverything(ctx context.Context) (bool, error) {
	got, err := c.Create(ctx, "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", Object{
		APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview",
		Spec: json.RawMessage(`{"resourceAttributes":{"verb":"*","group":"*","resource":"*"}}`),
	})
	if err != nil {
		return false, err
	}
	var st struct {
		Allowed bool `json:"allowed"`
	}
	err = json.Unmarshal(got.Status, &st)
	return st.Allowed, err
}

// issueIdentity has the cluster sign a certificate for ClusterUser, asked
// for with c's rights, and returns base's cluster with it once the cluster
// knows it as Serendip's. The key is made here and never leaves the machine.
func (c *Client) issueIdentity(ctx context.Context, base Config, lifetime time.Duration) (Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Config{}, fmt.Errorf("kubernetes: make a key: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Config{}, fmt.Errorf("kubernetes: encode the key: %w", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: ClusterUser}}, key)
	if err != nil {
		return Config{}, fmt.Errorf("kubernetes: make a certificate request: %w", err)
	}
	spec, err := json.Marshal(map[string]any{
		"signerName":        "kubernetes.io/kube-apiserver-client",
		"expirationSeconds": int64(lifetime / time.Second),
		"usages":            []string{"client auth", "digital signature"},
		"request":           pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}),
	})
	if err != nil {
		return Config{}, err
	}
	suffix := make([]byte, 5)
	if _, err := rand.Read(suffix); err != nil {
		return Config{}, err
	}
	name := identityBinding + "-" + hex.EncodeToString(suffix)
	// The cluster deletes old requests by itself, an hour after signing.
	if _, err := c.Create(ctx, csrPath, Object{
		APIVersion: "certificates.k8s.io/v1", Kind: "CertificateSigningRequest", Metadata: ObjectMeta{Name: name}, Spec: spec,
	}); err != nil {
		return Config{}, fmt.Errorf("ask the cluster for a certificate: %w", err)
	}
	if _, err := c.Patch(ctx, csrPath+"/"+name+"/approval", map[string]any{"status": map[string]any{"conditions": []map[string]string{{
		"type": "Approved", "status": "True", "reason": "SerendipClusterIdentity", "message": "Serendip's own client certificate",
	}}}}); err != nil {
		return Config{}, fmt.Errorf("approve certificate request %s: %w", name, err)
	}
	cert, err := c.signedCertificate(ctx, name)
	if err != nil {
		return Config{}, err
	}

	next := Config{Host: base.Host, CAData: base.CAData, ClientCertData: cert,
		ClientKeyData: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})}
	if !next.credential().Own {
		return Config{}, fmt.Errorf("kubernetes: the cluster signed %s for another name", name)
	}
	fresh, err := NewClient(next)
	if err != nil {
		return Config{}, err
	}
	defer fresh.http.CloseIdleConnections()
	who, err := fresh.WhoAmI(ctx)
	if err != nil {
		return Config{}, fmt.Errorf("try the new certificate: %w", err)
	}
	if who != ClusterUser {
		return Config{}, fmt.Errorf("kubernetes: the cluster takes the new certificate for %q, not %q", who, ClusterUser)
	}
	return next, nil
}

// signedCertificate waits for the cluster to sign the request called name.
func (c *Client) signedCertificate(ctx context.Context, name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, signWait)
	defer cancel()
	for {
		got, err := c.Get(ctx, csrPath+"/"+name)
		if err != nil {
			return nil, fmt.Errorf("read certificate request %s: %w", name, err)
		}
		var st struct {
			Certificate []byte `json:"certificate"`
			Conditions  []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"conditions"`
		}
		if len(got.Status) > 0 {
			if err := json.Unmarshal(got.Status, &st); err != nil {
				return nil, fmt.Errorf("read certificate request %s: %w", name, err)
			}
		}
		if len(st.Certificate) > 0 {
			return st.Certificate, nil
		}
		for _, cond := range st.Conditions {
			if cond.Type == "Denied" || cond.Type == "Failed" {
				return nil, fmt.Errorf("kubernetes: certificate request %s: %s: %s", name, cond.Type, cond.Message)
			}
		}
		select {
		case <-time.After(identityPoll):
		case <-ctx.Done():
			return nil, fmt.Errorf("kubernetes: the cluster didn't sign certificate request %s: %w", name, ctx.Err())
		}
	}
}

// bindIdentity gives ClusterUser its rights. Applying it again changes
// nothing.
func (c *Client) bindIdentity(ctx context.Context) error {
	const group = "rbac.authorization.k8s.io"
	err := c.ApplyRaw(ctx, bindingPath, map[string]any{
		"apiVersion": group + "/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": identityBinding},
		"roleRef":  map[string]string{"apiGroup": group, "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []map[string]string{{"apiGroup": group, "kind": "User", "name": ClusterUser}},
	}, FieldManager)
	if err != nil {
		return fmt.Errorf("give %s its rights: %w", ClusterUser, err)
	}
	return nil
}

// FileOwner is who a kubeconfig belongs to.
type FileOwner struct{ UID, GID int }

// EnsureIdentity makes the kubeconfig at path Serendip's own, using admin,
// an administrator's credential for the same cluster, and reports whether it
// made a new certificate. One that is Serendip's, for this cluster, accepted
// by it and with more than a third of its life left is kept; so is an older
// one when the cluster doesn't sign another. The file is 0600 and owner's
// (nil: whoever runs this), and never holds admin. The error is
// ErrIdentityRefused's too when the cluster refused the one in the file.
func EnsureIdentity(ctx context.Context, admin Config, path string, owner *FileOwner, lifetime time.Duration) (made bool, cred reconcile.ClusterCredential, retErr error) {
	c, err := NewClient(admin)
	if err != nil {
		return false, cred, err
	}
	defer c.http.CloseIdleConnections()
	if err := c.bindIdentity(ctx); err != nil {
		return false, cred, err
	}
	cfg, kept := KeptIdentity(path, admin)
	if kept {
		accepted, err := acceptedAsSerendip(ctx, cfg)
		if err != nil {
			return false, cred, err
		}
		if !accepted {
			kept = false
			defer func() {
				if err := &retErr; *err != nil {
					*err = fmt.Errorf("%w: %w", ErrIdentityRefused, *err)
				}
			}()
		}
	}
	if !kept || !time.Now().Before(cfg.credential().RenewAt()) {
		next, err := c.issueIdentity(ctx, admin, lifetime)
		switch {
		case err == nil:
			cfg, kept = next, false
		case kept:
			log.Printf("cluster identity: not renewed, the one there ends %s: %v", cfg.credential().NotAfter.UTC().Format(time.RFC3339), err)
		default:
			return false, cred, err
		}
	}
	if err := waitForRights(ctx, cfg); err != nil {
		return false, cred, err
	}
	// Written again when kept too, for its mode and owner.
	if err := writeKubeconfig(path, cfg, owner); err != nil {
		return false, cred, err
	}
	return !kept, cfg.credential(), nil
}

// ErrIdentityRefused says the cluster refused the identity in the file.
var ErrIdentityRefused = errors.New("kubernetes: the cluster refuses the certificate there is")

// Unanswered says whether err is a cluster that's down or starting, rather
// than one that answered no.
func Unanswered(err error) bool {
	if se := (*StatusError)(nil); errors.As(err, &se) {
		return se.Code >= 500 || se.Code == 429
	}
	var sent *url.Error
	return errors.As(err, &sent)
}

// KeptIdentity reads the kubeconfig at path, and reports whether it is
// Serendip's own, not yet ended, for the cluster that admin is for.
func KeptIdentity(path string, admin Config) (Config, bool) {
	// Not through a link: the file's directory is Serendip's, and this may
	// run as root.
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return Config{}, false
	}
	cfg, err := LoadConfig(path)
	if err != nil || cfg.Host != admin.Host || !bytes.Equal(cfg.CAData, admin.CAData) {
		return Config{}, false
	}
	cred := cfg.credential()
	return cfg, cred.Own && time.Now().Before(cred.NotAfter)
}

// acceptedAsSerendip asks the cluster who cfg is. A refused credential is
// an answer, no; an error means the cluster couldn't be asked.
func acceptedAsSerendip(ctx context.Context, cfg Config) (bool, error) {
	c, err := NewClient(cfg)
	if err != nil {
		return false, nil // a certificate and key that don't match
	}
	defer c.http.CloseIdleConnections()
	who, err := c.WhoAmI(ctx)
	if se := (*StatusError)(nil); errors.As(err, &se) && (se.Code == 401 || se.Code == 403) {
		return false, nil
	}
	return who == ClusterUser, err
}

// waitForRights waits until the cluster gives cfg every right: a new
// binding counts a moment after it is written.
func waitForRights(ctx context.Context, cfg Config) error {
	c, err := NewClient(cfg)
	if err != nil {
		return err
	}
	defer c.http.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, rightsWait)
	defer cancel()
	for {
		ok, err := c.mayDoEverything(ctx)
		if ok {
			return nil
		}
		select {
		case <-time.After(identityPoll):
		case <-ctx.Done():
			if err == nil {
				err = fmt.Errorf("the binding %s doesn't count", identityBinding)
			}
			return fmt.Errorf("kubernetes: %s has no rights in the cluster: %w", ClusterUser, err)
		}
	}
}

// writeKubeconfig replaces the file at path whole with cfg, 0600.
func writeKubeconfig(path string, cfg Config, owner *FileOwner) (err error) {
	b64 := base64.StdEncoding.EncodeToString
	const cluster, user = "cluster", "serendip"
	data, err := yaml.Marshal(kubeconfigFile{
		APIVersion: "v1", Kind: "Config", CurrentContext: user,
		Clusters: []namedCluster{{Name: cluster, Cluster: clusterOf(cfg.Host, b64(cfg.CAData))}},
		Contexts: []namedContext{{Name: user, Context: kubeContext{Cluster: cluster, User: user}}},
		Users:    []namedAuthInfo{{Name: user, User: authInfo{ClientCertificateData: b64(cfg.ClientCertData), ClientKeyData: b64(cfg.ClientKeyData)}}},
	})
	if err != nil {
		return fmt.Errorf("kubernetes: encode kubeconfig: %w", err)
	}
	// CreateTemp makes the file 0600, and never opens one that's there.
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("kubernetes: write kubeconfig: %w", err)
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			err = fmt.Errorf("kubernetes: write kubeconfig: %w", err)
		}
	}()
	if owner != nil {
		if err = tmp.Chown(owner.UID, owner.GID); err != nil {
			return err
		}
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return replaceFile(tmp.Name(), path)
}

func clusterOf(host, ca string) cluster { return cluster{Server: host, CertificateAuthorityData: ca} }

// replaceFile renames from to to. Windows refuses that for the moment
// another program (Helm) has the file open, so it's tried for a second.
func replaceFile(from, to string) error {
	var err error
	for range 20 {
		if err = os.Rename(from, to); !errors.Is(err, fs.ErrPermission) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}
