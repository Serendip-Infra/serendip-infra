package thunderid

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/providers/internal/helm"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Deployer installs ThunderID with its Helm chart.
type Deployer struct {
	run     helm.Runner
	client  *kubernetes.Client
	console ConsoleRedirects

	mu       sync.Mutex
	username string // the first administrator; AdminUsername when empty
	cred     *Credential

	// firstMu makes SetFirstAdmin's check and write one step for its callers.
	firstMu sync.Mutex
}

var _ identity.FirstAdmin = (*Deployer)(nil)

// SetAdminUsername makes a fresh install create its first administrator as
// name, and is the name AdminUsername returns. serendipd calls it at start
// with the name setup stored (spec 033 plan decision 8); an install from
// before setup existed never calls it and keeps AdminUsername. An existing
// install's administrator isn't renamed: the chart creates it only once.
func (d *Deployer) SetAdminUsername(name string) error {
	if err := identity.ValidateAdminUsername(name); err != nil {
		return err
	}
	d.mu.Lock()
	d.username = name
	d.mu.Unlock()
	return nil
}

// AdminUsername is the first administrator's username: the one set, or
// AdminUsername.
func (d *Deployer) AdminUsername() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.username == "" {
		return AdminUsername
	}
	return d.username
}

// Credential is serendipd's own sign-in to this ThunderID: one, however
// often it's asked for.
func (d *Deployer) Credential() *Credential {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cred == nil {
		d.cred = newCredential(d.client, d.AdminUsername)
	}
	return d.cred
}

// RecordCredential has record note each time the credential is made. It's
// called once, before anything signs in.
func (d *Deployer) RecordCredential(record CredentialRecorder) { d.Credential().record = record }

// SetFirstAdmin implements identity.FirstAdmin: it checks username and
// password against the rules, writes the password to the admin Secret the
// chart's setup job reads, and uses username from then on. It refuses, with
// identity.ErrFirstAdminExists, once the chart has installed (its certs
// volume exists), since the setup job has already stored an administrator
// and a new Secret would only make it lie (EnsureAdminSecret's rule). Until
// then it may be called again, replacing the Secret. Calls run one at a
// time. Nothing installs ThunderID until setup opens its gate after confirm,
// so no install can start between the check and the write.
func (d *Deployer) SetFirstAdmin(ctx context.Context, username string, password []byte) error {
	if err := identity.ValidateAdminUsername(username); err != nil {
		return err
	}
	if err := identity.ValidateAdminPassword(password); err != nil {
		return err
	}
	d.firstMu.Lock()
	defer d.firstMu.Unlock()
	switch _, err := d.client.Get(ctx, certsPVCPath); {
	case err == nil:
		return fmt.Errorf("thunderid: %w: it is already installed", identity.ErrFirstAdminExists)
	case !errors.Is(err, kubernetes.ErrNotFound):
		return fmt.Errorf("thunderid: check for an existing install: %w", err)
	}
	if err := WriteAdminPassword(ctx, d.client, password); err != nil {
		return err
	}
	return d.SetAdminUsername(username)
}

// SetConsoleRedirects makes a fresh install's bootstrap client accept the
// web console's URIs from the start. Bootstrap files are only imported on
// first install; on an existing install EnsureClientRedirects detects
// missing URIs and an operator adds them with UpdateClient.
func (d *Deployer) SetConsoleRedirects(c ConsoleRedirects) { d.console = c }

// NewDeployer checks helm is available and targets kubeconfigPath's
// cluster.
func NewDeployer(client *kubernetes.Client, kubeconfigPath string) (*Deployer, error) {
	if err := helm.CheckAvailable(); err != nil {
		return nil, fmt.Errorf("thunderid: %w", err)
	}
	return &Deployer{run: helm.WithKubeconfig(helm.Run, kubeconfigPath), client: client}, nil
}

// Ensure installs or upgrades the release for issuer and waits for it to be
// Ready. Safe to call on every start: the chart's setup job (admin user,
// client, signing keys) and its PVCs are pre-install hooks, so an upgrade
// re-renders configuration without re-seeding (decision 2; T001 finding
// 8). The namespace and admin Secret are ensured first because the setup
// job reads the password from that Secret.
func (d *Deployer) Ensure(ctx context.Context, issuer string) error {
	if err := ensureNamespace(ctx, d.client); err != nil {
		return fmt.Errorf("thunderid: namespace: %w", err)
	}
	if err := EnsureAdminSecret(ctx, d.client); err != nil {
		return fmt.Errorf("thunderid: %w", err)
	}
	// A platform backup that was cut short may have left it stopped
	// (state.go), and people locked out.
	if err := NewState(d.client).StartState(ctx); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return err
	}
	vals, err := values(issuer, d.console, d.AdminUsername())
	if err != nil {
		return fmt.Errorf("thunderid: %w", err)
	}
	f, err := os.CreateTemp("", "serendip-thunderid-values-*.json")
	if err != nil {
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(vals); err != nil {
		f.Close()
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	if err := d.install(ctx,
		"upgrade", "--install", Release, Chart,
		"--version", ChartVersion,
		"--namespace", Namespace,
		"-f", f.Name(),
		"--wait", "--timeout", helmTimeout,
	); err != nil {
		return fmt.Errorf("thunderid: install: %w", err)
	}
	return nil
}

// InstalledIssuer is the issuer the installed release was given (its
// configuration.server.publicUrl), or "" with no release. HTTPS moves it
// (spec 034 plan decision 10), so a start reads it rather than assume
// the install's.
func (d *Deployer) InstalledIssuer(ctx context.Context) (string, error) {
	out, err := d.run(ctx, "get", "values", Release, "--namespace", Namespace, "-o", "json")
	if err != nil {
		if strings.Contains(string(out)+err.Error(), "release: not found") {
			return "", nil
		}
		return "", fmt.Errorf("thunderid: read the release's values: %w", err)
	}
	var v struct {
		Configuration struct {
			Server struct {
				PublicURL string `json:"publicUrl"`
			} `json:"server"`
		} `json:"configuration"`
	}
	start := bytes.IndexByte(out, '{')
	if start < 0 || json.Unmarshal(out[start:], &v) != nil {
		return "", fmt.Errorf("thunderid: read the release's values: %.200s", out)
	}
	return v.Configuration.Server.PublicURL, nil
}

const (
	helmTimeout = "5m"
	// setupJobPath is the chart's one-time seeding job, a pre-install hook
	// that Helm deletes only once it has succeeded.
	setupJobPath = "/apis/batch/v1/namespaces/" + Namespace + "/jobs/" + Release + "-setup"
	podsPath     = "/api/v1/namespaces/" + Namespace + "/pods"
)

// podsGonePoll and podsGoneTimeout bound the wait after an uninstall.
// Variables for the tests.
var (
	podsGonePoll    = time.Second
	podsGoneTimeout = 2 * time.Minute
)

// install runs the chart's install. A release left locked mid-operation (a
// process stopped half-way) is recovered once, then installed again.
//
// A first install starts over from nothing, and two leftovers would break
// that: the setup job, which Helm can't create twice, and a pod still
// holding the volumes, which the new install deletes and makes again. An
// install that fails there is never seeded, as Helm's next run is an
// upgrade, which runs no pre-install hook. So both go first.
func (d *Deployer) install(ctx context.Context, args ...string) error {
	if err := d.settle(ctx); err != nil {
		return err
	}
	out, err := d.run(ctx, args...)
	if !helm.IsBusy(out, err) {
		return err
	}
	// Before the uninstall: if this process stops in between, the release is
	// still locked, so the next try comes here again.
	if derr := d.client.Delete(ctx, setupJobPath+"?propagationPolicy=Background"); derr != nil && !errors.Is(derr, kubernetes.ErrNotFound) {
		return fmt.Errorf("%w; removing the setup job left mid-operation: %v", err, derr)
	}
	did, rerr := helm.RecoverPending(ctx, d.run, Release, Namespace, helmTimeout)
	if rerr != nil {
		return fmt.Errorf("%w; recovering the release left mid-operation: %v", err, rerr)
	}
	log.Printf("thunderid: the release was left mid-operation: %s", did)
	if did == helm.Uninstalled {
		if err := d.waitPodsGone(ctx); err != nil {
			return err
		}
	}
	_, err = d.run(ctx, args...)
	return err
}

// settle covers a process that stopped right after the uninstall below: with
// no release, pods still leaving would hold the volumes of a new install. An
// installed release never waits here, even for a pod stuck on a dead node.
func (d *Deployer) settle(ctx context.Context) error {
	pods, err := d.client.List(ctx, podsPath)
	if err != nil {
		return fmt.Errorf("list pods: %w", err)
	}
	if len(pods) == 0 {
		return nil
	}
	missing, err := helm.Missing(ctx, d.run, Release, Namespace)
	if err != nil || !missing {
		return err
	}
	return d.waitPodsGone(ctx)
}

// waitPodsGone waits until no pod is left in ThunderID's namespace, which
// holds nothing else.
func (d *Deployer) waitPodsGone(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, podsGoneTimeout)
	defer cancel()
	for {
		pods, err := d.client.List(ctx, podsPath)
		if err == nil && len(pods) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the unfinished install's pods are still there (%d seen): %w", len(pods), errors.Join(ctx.Err(), err))
		case <-time.After(podsGonePoll):
		}
	}
}

func ensureNamespace(ctx context.Context, client *kubernetes.Client) error {
	_, err := client.Apply(ctx, "/api/v1/namespaces/"+Namespace, kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Namespace",
		Metadata:   kubernetes.ObjectMeta{Name: Namespace},
	}, kubernetes.FieldManager)
	return err
}

const (
	adminSecretPath = "/api/v1/namespaces/" + Namespace + "/secrets/" + AdminSecretName
	// certsPVCPath is the chart's certs volume: a pre-install hook that
	// outlives the release, so its presence means this cluster already
	// holds a seeded install (T001 finding 1).
	certsPVCPath = "/api/v1/namespaces/" + Namespace + "/persistentvolumeclaims/" + Release + "-certs-pvc"
)

// AdminSecretExists says whether the cluster already holds the first
// administrator's password Secret: an install that predates spec 033's
// setup state (spec 033 plan decision 2). Any error but not-found is
// returned, so the caller can tell "no" from "couldn't ask".
func AdminSecretExists(ctx context.Context, client *kubernetes.Client) (bool, error) {
	_, err := client.Get(ctx, adminSecretPath)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, kubernetes.ErrNotFound):
		return false, nil
	}
	return false, fmt.Errorf("thunderid: read the admin secret: %w", err)
}

var errNoPassword = errors.New("thunderid: the admin secret has no password")

// AdminPassword reads the first administrator's password.
func AdminPassword(ctx context.Context, client *kubernetes.Client) ([]byte, error) {
	obj, err := client.Get(ctx, adminSecretPath)
	if err != nil {
		return nil, fmt.Errorf("thunderid: read the admin secret: %w", err)
	}
	var data map[string][]byte
	if len(obj.Data) > 0 {
		if err := json.Unmarshal(obj.Data, &data); err != nil {
			return nil, errors.New("thunderid: the admin secret can't be read")
		}
	}
	if len(data[AdminSecretKey]) == 0 {
		return nil, errNoPassword
	}
	return data[AdminSecretKey], nil
}

// EnsureAdminSecret creates the administrator password Secret for a fresh
// install, and otherwise leaves things exactly as they are (decision 3, as
// amended in T005):
//   - present: never updated -- the chart's one-time setup job has already
//     stored whatever it held, so a new value would only make it lie;
//   - missing on a cluster that already holds an install (the chart's certs
//     PVC exists): not recreated, for the same reason -- a fresh random
//     password would not be the admin's. Logged, and login keeps working
//     for anyone who knows the password;
//   - missing on a fresh cluster: created with a random password.
//
// The namespace must exist.
func EnsureAdminSecret(ctx context.Context, client *kubernetes.Client) error {
	_, err := client.Get(ctx, adminSecretPath)
	if err == nil {
		return nil
	}
	if !errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("admin secret: %w", err)
	}
	switch _, err := client.Get(ctx, certsPVCPath); {
	case err == nil:
		log.Printf("thunderid: admin secret %s/%s is missing on an existing install; not recreating it, since a new password would not be the stored one", Namespace, AdminSecretName)
		return nil
	case !errors.Is(err, kubernetes.ErrNotFound):
		return fmt.Errorf("admin secret: check for an existing install: %w", err)
	}
	password, err := newPassword()
	if err != nil {
		return fmt.Errorf("admin secret: %w", err)
	}
	data, err := json.Marshal(map[string][]byte{AdminSecretKey: []byte(password)})
	if err != nil {
		return fmt.Errorf("admin secret: %w", err)
	}
	_, err = client.Create(ctx, "/api/v1/namespaces/"+Namespace+"/secrets", kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: kubernetes.ObjectMeta{
			Name:      AdminSecretName,
			Namespace: Namespace,
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "serendip"},
		},
		Data: data,
	})
	if err != nil {
		// Lost a race with another creator: the Secret exists, which is all
		// this function promises.
		_, getErr := client.Get(ctx, adminSecretPath)
		if getErr == nil {
			return nil
		}
		return fmt.Errorf("admin secret: create: %w", errors.Join(err, getErr))
	}
	return nil
}

// newPassword returns 32 random bytes as unpadded base64url.
func newPassword() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// InstallStopped installs or upgrades the release for issuer with no
// replicas, so its volumes exist with nothing running on them, and a
// restore can fill them (spec 038 plan decision 8, step 6). The chart's
// setup job seeds them first, and the restore replaces what it made. The
// next Ensure starts it: its values ask for one replica.
func (d *Deployer) InstallStopped(ctx context.Context, issuer string) error {
	if err := ensureNamespace(ctx, d.client); err != nil {
		return fmt.Errorf("thunderid: namespace: %w", err)
	}
	if _, err := d.client.Get(ctx, adminSecretPath); err != nil {
		// The setup job reads it: a restore writes the backup's first.
		return fmt.Errorf("thunderid: the admin secret must be there before an install: %w", err)
	}
	vals, err := values(issuer, d.console, d.AdminUsername())
	if err != nil {
		return fmt.Errorf("thunderid: %w", err)
	}
	f, err := os.CreateTemp("", "serendip-thunderid-values-*.json")
	if err != nil {
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(vals); err != nil {
		f.Close()
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("thunderid: values file: %w", err)
	}
	if err := d.install(ctx,
		"upgrade", "--install", Release, Chart,
		"--version", ChartVersion,
		"--namespace", Namespace,
		"-f", f.Name(),
		"--set", "deployment.replicaCount=0",
		"--wait", "--timeout", helmTimeout,
	); err != nil {
		return fmt.Errorf("thunderid: install with no replicas: %w", err)
	}
	return nil
}

// WriteAdminPassword makes the first administrator's password Secret hold
// password, creating or replacing it. A restore does this (of a backup from
// before spec 040 with the backup's, which makes Serendip's credential once
// more; otherwise see RestoreCredential), and so does SetFirstAdmin, before
// the first install (spec 033).
func WriteAdminPassword(ctx context.Context, client *kubernetes.Client, password []byte) error {
	if len(password) == 0 {
		return errors.New("thunderid: no admin password to write")
	}
	if err := ensureNamespace(ctx, client); err != nil {
		return fmt.Errorf("thunderid: namespace: %w", err)
	}
	data, err := json.Marshal(map[string][]byte{AdminSecretKey: password})
	if err != nil {
		return fmt.Errorf("thunderid: admin secret: %w", err)
	}
	if _, err := client.Apply(ctx, adminSecretPath, kubernetes.Object{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: kubernetes.ObjectMeta{
			Name:      AdminSecretName,
			Namespace: Namespace,
			Labels:    map[string]string{"app.kubernetes.io/managed-by": "serendip"},
		},
		Data: data,
	}, kubernetes.FieldManager); err != nil {
		return fmt.Errorf("thunderid: write the admin secret: %w", err)
	}
	return nil
}
