package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/backup/restic"
	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
)

// restoreDeps are a restore's ties to the new cluster.
type restoreDeps struct {
	vault    restoreVault
	services []restoreService
}

// wireRestore reaches the new cluster through kubeconfigPath. It writes
// nothing to it.
func wireRestore(ctx context.Context, kubeconfigPath, credentialsPath, dbPath string, out io.Writer) (restoreDeps, error) {
	cfg, err := kubernetes.LoadConfig(kubeconfigPath)
	if err != nil {
		return restoreDeps{}, fmt.Errorf("load kubeconfig %s: %w", kubeconfigPath, err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		return restoreDeps{}, fmt.Errorf("build client: %w", err)
	}
	identity, err := thunderid.NewDeployer(client, kubeconfigPath)
	if err != nil {
		return restoreDeps{}, fmt.Errorf("identity: %w", err)
	}
	// The issuer and the console's addresses as serendipd will start with.
	// Its first start installs the chart again with them, so these only
	// need to be well formed. The install's issuer, even if the restored
	// store has HTTPS on: the HTTPS reconciler moves sign-in to https once
	// the redirects it needs are registered (spec 034 plan decision 10).
	origin, err := consoleOrigin(envOr("SERENDIP_ADDR", ":8080"))
	if err != nil {
		return restoreDeps{}, err
	}
	identity.SetConsoleRedirects(thunderid.ConsoleRedirects{Callback: origin.String() + "/auth/callback", PostLogout: origin.String() + "/"})
	port, err := parseNodePort(os.Getenv("SERENDIP_GATEWAY_NODE_PORT"))
	if err != nil {
		return restoreDeps{}, err
	}
	issuer, err := thunderid.Issuer(reconcile.GatewayEndpoint{Host: envOr("SERENDIP_GATEWAY_HOST", "localhost"), Port: port}, os.Getenv("SERENDIP_IDENTITY_ISSUER"), "")
	if err != nil {
		return restoreDeps{}, err
	}
	bao := openbao.NewProvider(openbao.NewClient(client.HTTPSProxyURL(openbao.Namespace, openbao.ServiceName, openbao.ListenPort), client.HTTPClient())).WithCluster(client)
	baoDeployer := openbao.NewDeployer(client)
	certs := certmanager.NewProvider(client)
	services := []restoreService{
		{
			step: stepSecrets, part: resource.PartSecrets, keeper: notFoundStopped{bao},
			prepare: func(ctx context.Context, host hostFiles) error {
				if err := baoDeployer.EnsureStateVolume(ctx); err != nil {
					return err
				}
				// An empty Serendip that ran here has one running.
				if err := bao.StopState(ctx); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
					return err
				}
				return restoreCertificates(ctx, certs, host, out)
			},
			filled: func(_ context.Context, host hostFiles) error {
				keys, err := host(secretsKeysFile)
				if err != nil {
					return err
				}
				movedTo, err := writeCredentials(credentialsPath, keys, credentialsPath+".before-restore")
				if movedTo != "" {
					fmt.Fprintf(out, "   moved the keys that were at %s aside to %s\n", credentialsPath, movedTo)
				}
				if err == nil {
					fmt.Fprintf(out, "   the Secrets service's keys are at %s\n", credentialsPath)
				}
				return err
			},
		},
		{
			step: stepIdentity, part: resource.PartIdentity, keeper: notFoundStopped{thunderid.NewState(client)},
			prepare: func(ctx context.Context, host hostFiles) error {
				if err := restoreIdentityCredential(ctx, client, host, out); err != nil {
					return err
				}
				return identity.InstallStopped(ctx, issuer)
			},
		},
	}
	// The vault is reached from this machine only once the cluster's own
	// addresses are known, as for serendipd's alerts (spec 024 T006): a
	// vault on the cluster must not be taken for one outside it.
	ranges, err := client.ClusterRanges(ctx)
	if err != nil {
		return restoreDeps{}, fmt.Errorf("the new cluster's address ranges: %w", err)
	}
	sender := notify.NewClient(notify.Options{})
	sender.Check.SetClusterRanges(ranges)
	return restoreDeps{vault: restic.NewProvider(sender).WithCluster(client), services: services}, nil
}

// restoreIdentityCredential puts back what serendipd signs in to the
// identity provider with (spec 040 plan decision 13): its own credential, or
// from an older backup the administrator's password, which serendipd makes
// one with at its first start.
func restoreIdentityCredential(ctx context.Context, client *kubernetes.Client, host hostFiles, out io.Writer) error {
	credential, err := host(identityCredentialFile)
	if err == nil {
		return thunderid.RestoreCredential(ctx, client, credential)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	password, err := host(adminPasswordFile)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "   the backup has no sign-in credential of Serendip's own: serendipd makes one at its start, with the administrator's password from the install")
	fmt.Fprintln(out, "   if that password was changed since, serendipd's log says so: then run `serendipd break-glass identity-credential`")
	return thunderid.WriteAdminPassword(ctx, client, password)
}

// restoreCertificates writes the certificates' Secrets back (spec 034 plan
// decision 15), with the Secrets service's data: OpenBao's certificate is
// one the internal CA signs. serendipd isn't running yet, so they're there
// before the HTTPS reconciler's first pass, and before its setup applies
// the internal CA's Certificate, which then takes the restored CA for its
// own. A backup made before spec 034 has none, and the new cluster's CA is
// used.
func restoreCertificates(ctx context.Context, certs *certmanager.Provider, host hostFiles, out io.Writer) error {
	saved, err := host(httpsSecretsFile)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintln(out, "   the backup has no certificates' Secrets (it was made before HTTPS): the new cluster's internal CA is used")
		return nil
	}
	if err != nil {
		return err
	}
	// What was done is said even when a later write fails: the restore is
	// run again from this step.
	done, err := certs.RestoreSecrets(ctx, saved)
	if len(done.Written) > 0 {
		fmt.Fprintf(out, "   the certificates' Secrets are back: %s\n", strings.Join(done.Written, ", "))
	}
	if len(done.Unchanged) > 0 {
		fmt.Fprintf(out, "   already here as in the backup: %s\n", strings.Join(done.Unchanged, ", "))
	}
	if len(done.Reissued) > 0 {
		fmt.Fprintf(out, "   removed %d certificates another internal CA signed here (%s), for cert-manager to issue again from the restored one\n",
			len(done.Reissued), strings.Join(done.Reissued, ", "))
	}
	if err != nil {
		return err
	}
	if len(done.Written)+len(done.Unchanged) == 0 {
		fmt.Fprintln(out, "   the backup has no certificates' Secrets: the new cluster's internal CA is used")
	}
	return nil
}

// notFoundStopped takes a service that isn't there for a stopped one.
type notFoundStopped struct{ reconcile.StateKeeper }

func (k notFoundStopped) State(ctx context.Context) (reconcile.StateService, error) {
	s, err := k.StateKeeper.State(ctx)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.StateService{Stopped: true}, nil
	}
	return s, err
}
