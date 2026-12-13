package openchoreo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Workload identity (specs/036-workload-identity plan decisions 3, 5, 8
// and 13). A Deployment with an identity runs as its own ServiceAccount,
// <component>-identity, in its data-plane namespace; Serendip applies it
// directly, as it does the secret variables' Secret, so OpenChoreo needs
// no new RBAC and Serendip owns its clean-up. The pods get a projected
// token for the Secrets capability's audience, its CA from the
// serendip-secrets-ca ConfigMap, the variables that say how to sign in,
// and, with secret files, a CSI volume over <component>-secret-files.
// What the pod needs reaches the component type only through the
// ReleaseBinding's serendipIdentity property; with it unset the type
// renders the pod it rendered before (T001).

var _ reconcile.IdentityProvider = (*Provider)(nil)

// identityProperty is the component type's reserved environment-config
// property carrying the pod identity. Like secretEnvProperty, it's
// stripped from the schema ConfigSchemas reports, so a user's config can't
// set it.
const identityProperty = "serendipIdentity"

// Where the pods find their identity. The paths are the platform's own: the
// Secrets capability learns them only through the variables.
const (
	identityTokenDir = "/var/run/secrets/serendip/identity"
	// identityTokenPath is the projected token's file name in its volume.
	identityTokenPath   = "token"
	identityTokenFile   = identityTokenDir + "/" + identityTokenPath
	identityCADir       = "/var/run/secrets/serendip/ca"
	identityCAKey       = "ca.crt"
	identityCAFile      = identityCADir + "/" + identityCAKey
	identityCAConfigMap = "serendip-secrets-ca"
	// identityTokenExpiry is the projected token's lifetime in seconds, as
	// CEL: the kubelet renews it before it ends.
	identityTokenExpiry = "3600"
	// secretFilesDriver is the Secrets Store CSI driver's name.
	secretFilesDriver = "secrets-store.csi.k8s.io"
	// secretFilesVolume names the secret-files volume in the pod; a
	// failed mount's event names it (mountFailure).
	secretFilesVolume = "serendip-secret-files"
)

// labelIdentityObject marks the objects an identity is made of, by what
// they are, so a clean-up finds them by label alone.
const (
	labelIdentityObject   = "serendip.dev/identity-object"
	identityServiceAcct   = "serviceaccount"
	identityCA            = "ca"
	identitySecretFiles   = "secret-files"
	secretProviderClasses = "/apis/secrets-store.csi.x-k8s.io/v1"
)

// The variables every pod with an identity gets (plan decision 3), beside
// the capability's own (SignIn.Env and SignIn.CACertFileEnv).
const (
	envTokenFile = "SERENDIP_IDENTITY_TOKEN_FILE"
	envAddr      = "SERENDIP_SECRETS_ADDR"
	envCACert    = "SERENDIP_SECRETS_CACERT"
	envAuthPath  = "SERENDIP_SECRETS_AUTH_PATH"
	envRole      = "SERENDIP_SECRETS_ROLE"
)

// releaseNeedsNewIdentityMessage and typeNeedsUpdateIdentityMessage are
// releaseNeedsNewMessage and typeNeedsUpdateMessage for an identity.
const (
	releaseNeedsNewIdentityMessage = "this release predates workload identities: deploy a newer release"
	typeNeedsUpdateIdentityMessage = "the platform's component type predates workload identities: waiting for it to be updated"
)

func identityServiceAccountNameOf(component string) string { return component + "-identity" }

func secretFilesClassNameOf(component string) string { return component + "-secret-files" }

func serviceAccountsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/serviceaccounts"
}

func configMapsPath(namespace string) string {
	return "/api/v1/namespaces/" + namespace + "/configmaps"
}

func secretProviderClassesPath(namespace string) string {
	return secretProviderClasses + "/namespaces/" + namespace + "/secretproviderclasses"
}

// identityLabels are the labels of an object of what kind the identity of
// Deployment d is made of.
func identityLabels(d resource.Deployment, what string) map[string]string {
	labels := serendipLabels(d.Metadata.ID, d.Metadata.Name)
	labels[labelIdentityObject] = what
	return labels
}

// EnsureIdentity applies d's ServiceAccount, then the CA ConfigMap its pods
// mount, in comp's data-plane namespace in env, and says who the pods run
// as: the namespace and the ServiceAccount. ErrIdentityPending until the
// namespace exists. The ServiceAccount goes first, so the CA sweep in
// DeleteIdentity never finds a namespace's CA unneeded while an identity
// is being made there. An unchanged apply stores nothing.
func (p *Provider) EnsureIdentity(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, caCert string) (reconcile.PlatformIdentity, error) {
	if caCert == "" {
		return reconcile.PlatformIdentity{}, fmt.Errorf("Deployment %s's identity: no CA to trust", d.Metadata.ID)
	}
	ns, err := p.secretEnvNamespace(ctx, comp, env)
	if err != nil {
		return reconcile.PlatformIdentity{}, err
	}
	if ns == "" {
		return reconcile.PlatformIdentity{}, reconcile.ErrIdentityPending
	}
	sa := identityServiceAccountNameOf(componentName(comp.Metadata.ID))
	err = p.client.ApplyRaw(ctx, serviceAccountsPath(ns)+"/"+sa, map[string]any{
		"apiVersion": "v1", "kind": "ServiceAccount",
		"metadata": kubernetes.ObjectMeta{Name: sa, Namespace: ns, Labels: identityLabels(d, identityServiceAcct)},
		// The pods mount only the projected token for the Secrets
		// capability: no API server token they didn't have before.
		"automountServiceAccountToken": false,
	}, kubernetes.FieldManager)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.PlatformIdentity{}, reconcile.ErrIdentityPending // the namespace is going
	}
	if err != nil {
		return reconcile.PlatformIdentity{}, fmt.Errorf("apply ServiceAccount %s/%s: %w", ns, sa, err)
	}
	data, _ := json.Marshal(map[string]string{identityCAKey: caCert}) // a string map always encodes
	_, err = p.client.Apply(ctx, configMapsPath(ns)+"/"+identityCAConfigMap, kubernetes.Object{
		APIVersion: "v1", Kind: "ConfigMap",
		Metadata: kubernetes.ObjectMeta{Name: identityCAConfigMap, Namespace: ns,
			Labels: map[string]string{labelIdentityObject: identityCA}},
		Data: data,
	}, kubernetes.FieldManager)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return reconcile.PlatformIdentity{}, reconcile.ErrIdentityPending
	}
	if err != nil {
		return reconcile.PlatformIdentity{}, fmt.Errorf("apply ConfigMap %s/%s: %w", ns, identityCAConfigMap, err)
	}
	return reconcile.PlatformIdentity{Partition: ns, Subject: sa}, nil
}

// EnsureSecretFiles applies d's SecretProviderClass, the source its pods'
// secret-files volume mounts, from files.Source; nil files deletes it. It
// never sets syncSecret: no value reaches a cluster Secret (plan decision
// 5). ErrIdentityPending until the namespace exists.
func (p *Provider) EnsureSecretFiles(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, files *reconcile.PodSecretFiles) error {
	ns, err := p.secretEnvNamespace(ctx, comp, env)
	if err != nil {
		return err
	}
	name := secretFilesClassNameOf(componentName(comp.Metadata.ID))
	if files == nil {
		if ns == "" {
			return nil // no namespace, so no class
		}
		return p.deleteIgnoringNotFound(ctx, secretProviderClassesPath(ns)+"/"+name)
	}
	if ns == "" {
		return reconcile.ErrIdentityPending
	}
	if files.Source.Provider == "" {
		return fmt.Errorf("Deployment %s's secret files: the source names no provider", d.Metadata.ID)
	}
	params := files.Source.Parameters
	if params == nil {
		params = map[string]string{}
	}
	_, err = p.client.Apply(ctx, secretProviderClassesPath(ns)+"/"+name, kubernetes.Object{
		APIVersion: "secrets-store.csi.x-k8s.io/v1", Kind: "SecretProviderClass",
		Metadata: kubernetes.ObjectMeta{Name: name, Namespace: ns, Labels: identityLabels(d, identitySecretFiles)},
		Spec:     mustJSON(map[string]any{"provider": files.Source.Provider, "parameters": params}),
	}, kubernetes.FieldManager)
	if errors.Is(err, kubernetes.ErrNotFound) {
		return fmt.Errorf("apply SecretProviderClass %s/%s: the secret-files driver isn't installed, or the namespace is going: %w", ns, name, err)
	}
	if err != nil {
		return fmt.Errorf("apply SecretProviderClass %s/%s: %w", ns, name, err)
	}
	return nil
}

// DeleteIdentity removes d's ServiceAccount and SecretProviderClass,
// wherever they are, then each CA ConfigMap no identity needs any more.
// They're found by d's ID label, so neither d's Component nor its binding
// is needed: after a delete both can be gone. Not found counts as done.
func (p *Provider) DeleteIdentity(ctx context.Context, _ resource.Component, d resource.Deployment) error {
	return p.deleteIdentityObjects(ctx, d.Metadata.ID)
}

// deleteIdentityObjects is DeleteIdentity by the Deployment's ID. The CA
// sweep runs on every call, so a CA left by a clean-up that failed
// half-way goes on a later one.
func (p *Provider) deleteIdentityObjects(ctx context.Context, deploymentID string) error {
	byID := labelSerendipID + "=" + deploymentID
	sas, err := p.listSelected(ctx, "/api/v1/serviceaccounts", byID+","+labelIdentityObject+"="+identityServiceAcct)
	if err != nil {
		return fmt.Errorf("find Deployment %s's ServiceAccount: %w", deploymentID, err)
	}
	for _, sa := range sas {
		if err := p.deleteIgnoringNotFound(ctx, serviceAccountsPath(sa.Metadata.Namespace)+"/"+sa.Metadata.Name); err != nil {
			return err
		}
	}
	classes, err := p.listSelected(ctx, secretProviderClasses+"/secretproviderclasses", byID+","+labelIdentityObject+"="+identitySecretFiles)
	if err != nil {
		return fmt.Errorf("find Deployment %s's SecretProviderClass: %w", deploymentID, err)
	}
	for _, c := range classes {
		if err := p.deleteIgnoringNotFound(ctx, secretProviderClassesPath(c.Metadata.Namespace)+"/"+c.Metadata.Name); err != nil {
			return err
		}
	}
	return p.sweepIdentityCAs(ctx)
}

// sweepIdentityCAs deletes the CA ConfigMap of each namespace where no
// identity's ServiceAccount is left. Reconciles and clean-ups run one at a
// time, and EnsureIdentity applies the ServiceAccount first, so a CA being
// made isn't swept; were one swept anyway, EnsureIdentity's next pass
// applies it again.
func (p *Provider) sweepIdentityCAs(ctx context.Context) error {
	cas, err := p.listSelected(ctx, "/api/v1/configmaps", labelIdentityObject+"="+identityCA)
	if err != nil {
		return fmt.Errorf("find identity CA ConfigMaps: %w", err)
	}
	for _, ca := range cas {
		ns := ca.Metadata.Namespace
		left, err := p.listSelected(ctx, serviceAccountsPath(ns), labelIdentityObject+"="+identityServiceAcct)
		if err != nil {
			return fmt.Errorf("find identity ServiceAccounts in %s: %w", ns, err)
		}
		if len(left) > 0 {
			continue
		}
		if err := p.deleteIgnoringNotFound(ctx, configMapsPath(ns)+"/"+ca.Metadata.Name); err != nil {
			return err
		}
	}
	return nil
}

// listSelected lists collection's objects with selector. A kind the
// cluster doesn't serve (404: the secret-files driver isn't installed)
// has none.
func (p *Provider) listSelected(ctx context.Context, collection, selector string) ([]kubernetes.Object, error) {
	items, err := p.client.List(ctx, collection+"?labelSelector="+url.QueryEscape(selector))
	var se *kubernetes.StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return nil, nil
	}
	return items, err
}

// releaseTakesIdentity reports whether a release's component type snapshot
// has the identity property. A release pins its type, and one cut before
// the property existed silently ignores it (T001).
func releaseTakesIdentity(release kubernetes.Object) bool {
	return releaseHasProperty(release, identityProperty)
}

// podEnvVar is one variable in a pod's container.
type podEnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// identityConfig is the identity property's value in a ReleaseBinding.
type identityConfig struct {
	ServiceAccount string            `json:"serviceAccount"`
	Audience       string            `json:"audience"`
	CAConfigMap    string            `json:"caConfigMap"`
	Labels         map[string]string `json:"labels"`
	Env            []podEnvVar       `json:"env"`
	Files          identityFiles     `json:"files"`
}

type identityFiles struct {
	SecretProviderClass string `json:"secretProviderClass"`
	MountPath           string `json:"mountPath"`
}

// identityBindingConfig is what the component type is given for id: the
// pods' ServiceAccount, token audience, CA, labels and variables, and the
// secret-files volume when id has files.
func identityBindingConfig(compID string, id *reconcile.PodIdentity) identityConfig {
	c := identityConfig{
		ServiceAccount: id.Subject,
		Audience:       id.SignIn.Audience,
		CAConfigMap:    identityCAConfigMap,
		Labels:         id.SignIn.PodLabels,
		Env:            identityEnv(id.SignIn),
	}
	if c.Labels == nil {
		c.Labels = map[string]string{}
	}
	if id.Files != nil {
		c.Files = identityFiles{SecretProviderClass: secretFilesClassNameOf(componentName(compID)), MountPath: id.Files.MountPath}
	}
	return c
}

// identityEnv is the pods' variables for s: Serendip's own, in a fixed
// order, then the capability's, in name order, so an unchanged identity
// renders the same list. A capability variable can't replace one of
// Serendip's.
func identityEnv(s reconcile.SignIn) []podEnvVar {
	env := []podEnvVar{
		{envTokenFile, identityTokenFile},
		{envAddr, s.Address},
		{envCACert, identityCAFile},
		{envAuthPath, s.AuthPath},
		{envRole, s.Role},
	}
	own := func(name string) bool {
		return slices.ContainsFunc(env, func(v podEnvVar) bool { return v.Name == name })
	}
	extra := map[string]string{}
	for k, v := range s.Env {
		extra[k] = v
	}
	for _, k := range s.CACertFileEnv {
		extra[k] = identityCAFile
	}
	for _, k := range sortedKeys(extra) {
		if !own(k) {
			env = append(env, podEnvVar{k, extra[k]})
		}
	}
	return env
}
