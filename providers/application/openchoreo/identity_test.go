package openchoreo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const testCA = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"

func testSignIn() reconcile.SignIn {
	return reconcile.SignIn{
		Address:       "https://secrets.example.svc:8200",
		AuthPath:      "auth/kubernetes/login",
		Role:          "wl-role",
		Audience:      "serendip-secrets",
		CACert:        testCA,
		Env:           map[string]string{"STORE_ADDR": "https://secrets.example.svc:8200"},
		CACertFileEnv: []string{"STORE_CACERT"},
		PodLabels:     map[string]string{"serendip.dev/identity": "true"},
	}
}

func testIdentitySA() string { return identityServiceAccountNameOf(componentName(testCompID)) }

func saPath(ns, name string) string { return serviceAccountsPath(ns) + "/" + name }

func caPath(ns string) string { return configMapsPath(ns) + "/" + identityCAConfigMap }

func spcPath(ns, name string) string { return secretProviderClassesPath(ns) + "/" + name }

// The pod template with the identity property unset is the one rendered
// before spec 036. OpenChoreo renders the template, so this pins its shape:
// every identity field must render nothing (oc_omit()) or add nothing when
// the property is unset, and with those taken back out the template is the
// golden copy of the pre-036 one, byte for byte. The live render is T001's
// and T007's check.
func TestComponentType_IdentityUnsetRendersTodaysPod(t *testing.T) {
	tpl := deploymentTemplate()
	podTpl := tpl["spec"].(map[string]any)["template"].(map[string]any)
	pod := podTpl["spec"].(map[string]any)
	container := pod["containers"].([]any)[0].(map[string]any)

	omitted := func(where map[string]any, key string) {
		t.Helper()
		v, _ := where[key].(string)
		if !strings.HasPrefix(v, "${"+idOn+" ? ") || !strings.HasSuffix(v, " : oc_omit()}") {
			t.Errorf("%s = %q, want it omitted without an identity", key, v)
		}
		delete(where, key)
	}
	replaced := func(where map[string]any, key, want, before string) {
		t.Helper()
		if where[key] != want {
			t.Errorf("%s = %q, want %q", key, where[key], want)
		}
		where[key] = before
	}
	// Both ServiceAccount fields, so turning an identity off clears both.
	for _, k := range []string{"serviceAccountName", "serviceAccount"} {
		if want := "${" + idOn + " ? " + idConfig + ".serviceAccount : oc_omit()}"; pod[k] != want {
			t.Errorf("%s = %q, want %q", k, pod[k], want)
		}
		omitted(pod, k)
	}
	omitted(pod, "automountServiceAccountToken")
	// Spec 032 wraps these two and adds the strategy: with neither an
	// identity nor a volume they render nothing too.
	for where, key := range map[*map[string]any]string{&pod: "volumes", &container: "volumeMounts"} {
		v, _ := (*where)[key].(string)
		if !strings.HasPrefix(v, "${("+idOn+" || "+volOn+") ? ("+idOn+" ? (") || !strings.HasSuffix(v, " : oc_omit()}") {
			t.Errorf("%s = %q, want it omitted without an identity or a volume", key, v)
		}
		delete(*where, key)
	}
	depl := tpl["spec"].(map[string]any)
	if want := `${size(environmentConfigs.serendipVolumes) > 0 ? dyn({"type": "Recreate"}) : oc_omit()}`; depl["strategy"] != want {
		t.Errorf("strategy = %q, want %q", depl["strategy"], want)
	}
	delete(depl, "strategy")
	// Spec 035 T039: a version that crashes as it starts mustn't take the
	// working one down. It's beside the pod's template, not in it.
	if depl["minReadySeconds"] != 10 {
		t.Errorf("minReadySeconds = %v, want 10", depl["minReadySeconds"])
	}
	delete(depl, "minReadySeconds")
	if want := `${environmentConfigs.serendipVolumeGroup > 0 ? dyn({"fsGroup": environmentConfigs.serendipVolumeGroup, "fsGroupChangePolicy": "OnRootMismatch"}) : oc_omit()}`; pod["securityContext"] != want {
		t.Errorf("securityContext = %q, want %q", pod["securityContext"], want)
	}
	delete(pod, "securityContext")
	replaced(container, "env", "${dyn(dependencies.toContainerEnvs()) + ("+idOn+" ? "+idConfig+".env : [])}", "${dependencies.toContainerEnvs()}")
	// The selector labels win over the capability's.
	replaced(podTpl["metadata"].(map[string]any), "labels", "${"+idOn+" ? oc_merge("+idConfig+".labels, metadata.podSelectors) : metadata.podSelectors}", "${metadata.podSelectors}")

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(tpl); err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/deployment-template-pre036.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := buf.String(); got != strings.ReplaceAll(string(golden), "\r\n", "\n") {
		t.Errorf("with the identity unset the template is\n%s\nwant\n%s", got, golden)
	}
}

// With the property set, the pod gets the ServiceAccount, the token, the
// CA, the variables and the label, and the files' volume only with files.
func TestComponentType_IdentityPodFields(t *testing.T) {
	for _, want := range []string{
		`"audience": ` + idConfig + `.audience`, `"expirationSeconds": 3600`, `"path": "token"`,
		`"configMap": {"name": ` + idConfig + `.caConfigMap}`,
		`"mountPath": "/var/run/secrets/serendip/identity"`, `"mountPath": "/var/run/secrets/serendip/ca"`,
		`"driver": "secrets-store.csi.k8s.io", "readOnly": true`,
		`"secretProviderClass": ` + idConfig + `.files.secretProviderClass`,
		`"mountPath": ` + idConfig + `.files.mountPath`,
		idFilesOn + ` ? [`,
	} {
		if !strings.Contains(idVolumes+idVolumeMounts, want) {
			t.Errorf("the identity's volumes and mounts lack %s", want)
		}
	}
	if identityTokenFile != "/var/run/secrets/serendip/identity/token" || identityCAFile != "/var/run/secrets/serendip/ca/ca.crt" {
		t.Errorf("files = %s, %s", identityTokenFile, identityCAFile)
	}
	// The property is in the type, with empty defaults (no identity), and
	// reserved: the schema a user's config is checked against lacks it.
	schema := componentTypeSpec()["environmentConfigs"].(map[string]any)["openAPIV3Schema"].(map[string]any)
	prop, ok := schema["properties"].(map[string]any)[identityProperty].(map[string]any)
	if !ok {
		t.Fatal("no identity property in the component type")
	}
	for _, k := range []string{"serviceAccount", "audience", "caConfigMap", "labels", "env", "files"} {
		if _, ok := prop["properties"].(map[string]any)[k]; !ok {
			t.Errorf("the identity property lacks %s", k)
		}
	}
	stripped, err := withoutReserved(mustJSON(schema))
	if err != nil || strings.Contains(string(stripped), identityProperty) || strings.Contains(string(stripped), secretEnvProperty) {
		t.Errorf("withoutReserved = %s, %v; want both reserved properties gone", stripped, err)
	}
}

func TestEnsureIdentity_PendingUntilTheNamespaceExists(t *testing.T) {
	api := newFakeAPI()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx, comp, d := context.Background(), testComp(webSpec), testDeployment(resource.DeploymentSpec{})
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); !errors.Is(err, reconcile.ErrIdentityPending) {
		t.Errorf("no project binding: EnsureIdentity = %v, want pending", err)
	}
	api.put(prbPath(), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: "prb"}})
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); !errors.Is(err, reconcile.ErrIdentityPending) {
		t.Errorf("namespace not reported: EnsureIdentity = %v, want pending", err)
	}
	// Named, but going.
	api.withDataPlaneNamespace()
	api.missingPath = "/api/v1/namespaces/" + testDataPlaneNS
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); !errors.Is(err, reconcile.ErrIdentityPending) {
		t.Errorf("namespace going: EnsureIdentity = %v, want pending", err)
	}
	if api.writes != 0 {
		t.Errorf("%d writes while pending", api.writes)
	}
}

func TestEnsureIdentity_ServiceAccountAndCA(t *testing.T) {
	api := newFakeAPI().withDataPlaneNamespace()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx, comp, d := context.Background(), testComp(webSpec), testDeployment(resource.DeploymentSpec{})
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, ""); err == nil {
		t.Error("an identity with no CA to trust was made")
	}
	got, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA)
	if err != nil {
		t.Fatal(err)
	}
	if got != (reconcile.PlatformIdentity{Partition: testDataPlaneNS, Subject: testIdentitySA()}) {
		t.Errorf("EnsureIdentity = %+v", got)
	}
	if testIdentitySA() != componentName(testCompID)+"-identity" {
		t.Errorf("ServiceAccount %s", testIdentitySA())
	}

	// The ServiceAccount, applied first, mounts no API server token.
	if api.applies[0].path != saPath(testDataPlaneNS, testIdentitySA()) {
		t.Errorf("first apply = %s, want the ServiceAccount", api.applies[0].path)
	}
	var sa struct {
		Automount *bool `json:"automountServiceAccountToken"`
	}
	json.Unmarshal(api.applies[0].raw, &sa)
	if sa.Automount == nil || *sa.Automount {
		t.Errorf("ServiceAccount = %s, want automountServiceAccountToken false", api.applies[0].raw)
	}
	saObj := api.objects[saPath(testDataPlaneNS, testIdentitySA())]
	if l := saObj.Metadata.Labels; l[labelSerendipID] != d.Metadata.ID || l[labelIdentityObject] != identityServiceAcct {
		t.Errorf("ServiceAccount labels = %v", l)
	}
	ca := api.objects[caPath(testDataPlaneNS)]
	var data map[string]string
	json.Unmarshal(ca.Data, &data)
	if data["ca.crt"] != testCA || ca.Metadata.Labels[labelIdentityObject] != identityCA {
		t.Errorf("CA ConfigMap = %s %v", ca.Data, ca.Metadata.Labels)
	}

	// Unchanged: nothing stored again (criterion 11).
	before := api.writes
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); err != nil {
		t.Fatal(err)
	}
	if api.writes != before {
		t.Errorf("an unchanged pass stored %d objects", api.writes-before)
	}
	// A renewed CA reaches the ConfigMap.
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA+"x"); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(api.objects[caPath(testDataPlaneNS)].Data, &data)
	if data["ca.crt"] != testCA+"x" {
		t.Error("the new CA wasn't applied")
	}

	api.failPath = serviceAccountsPath(testDataPlaneNS)
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); err == nil || errors.Is(err, reconcile.ErrIdentityPending) {
		t.Errorf("failing apply = %v, want an error", err)
	}
}

func TestIdentityEnv(t *testing.T) {
	s := testSignIn()
	// A capability's variable can't replace one of Serendip's.
	s.Env[envRole] = "someone-elses"
	got := identityEnv(s)
	want := []podEnvVar{
		{"SERENDIP_IDENTITY_TOKEN_FILE", "/var/run/secrets/serendip/identity/token"},
		{"SERENDIP_SECRETS_ADDR", s.Address},
		{"SERENDIP_SECRETS_CACERT", "/var/run/secrets/serendip/ca/ca.crt"},
		{"SERENDIP_SECRETS_AUTH_PATH", "auth/kubernetes/login"},
		{"SERENDIP_SECRETS_ROLE", "wl-role"},
		{"STORE_ADDR", s.Address},
		{"STORE_CACERT", "/var/run/secrets/serendip/ca/ca.crt"},
	}
	if !jsonEqual(mustJSON(got), mustJSON(want)) {
		t.Errorf("identityEnv =\n%v\nwant\n%v", got, want)
	}
	// The same sign-in renders the same list, whatever the map order.
	for range 20 {
		if !jsonEqual(mustJSON(identityEnv(s)), mustJSON(got)) {
			t.Fatal("the order changed")
		}
	}
}

func TestDeploy_GivesThePodsTheirIdentity(t *testing.T) {
	api := newFakeAPI().withComponentType()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	// A user's own value for the reserved property is never sent.
	d := testDeployment(resource.DeploymentSpec{Overrides: resource.DeploymentOverrides{
		Config: map[string]any{"replicas": 2, identityProperty: map[string]any{"serviceAccount": "default"}}}})
	id := &reconcile.PodIdentity{Subject: testIdentitySA(), SignIn: testSignIn()}
	if _, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), d, reconcile.DeployExtras{Identity: id}); err != nil {
		t.Fatal(err)
	}
	cfg := bindingOf(t, api).ComponentTypeEnvironmentConfigs
	want := map[string]any{
		"serviceAccount": testIdentitySA(),
		"audience":       "serendip-secrets",
		"caConfigMap":    "serendip-secrets-ca",
		"labels":         map[string]string{"serendip.dev/identity": "true"},
		"env":            identityEnv(testSignIn()),
		"files":          map[string]string{"secretProviderClass": "", "mountPath": ""},
	}
	if !jsonEqual(mustJSON(cfg[identityProperty]), mustJSON(want)) || cfg["replicas"] != float64(2) {
		t.Errorf("config = %s, want replicas and %s", mustJSON(cfg), mustJSON(want))
	}

	// With files, the volume's source and path.
	id.Files = &reconcile.PodSecretFiles{MountPath: "/etc/serendip/secrets"}
	if _, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), d, reconcile.DeployExtras{Identity: id}); err != nil {
		t.Fatal(err)
	}
	var got identityConfig
	json.Unmarshal(mustJSON(bindingOf(t, api).ComponentTypeEnvironmentConfigs[identityProperty]), &got)
	if got.Files != (identityFiles{SecretProviderClass: componentName(testCompID) + "-secret-files", MountPath: "/etc/serendip/secrets"}) {
		t.Errorf("files = %+v", got.Files)
	}

	// Turned off: the property isn't sent, so the binding is the one it was
	// before spec 036.
	deploy(t, p, d)
	if _, ok := bindingOf(t, api).ComponentTypeEnvironmentConfigs[identityProperty]; ok {
		t.Error("the property was sent with no identity")
	}
}

// oldRelease stores a release of the Component whose type snapshot lacks
// props.
func oldRelease(api *fakeAPI, name string, props ...string) {
	old := componentTypeSpec()
	for _, prop := range props {
		delete(old["environmentConfigs"].(map[string]any)["openAPIV3Schema"].(map[string]any)["properties"].(map[string]any), prop)
	}
	api.put(nsItem("componentreleases", name), kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: name},
		Spec: mustJSON(map[string]any{"owner": ownerRef{ComponentName: componentName(testCompID)},
			"componentType": map[string]any{"kind": "ClusterComponentType", "name": "x", "spec": old}})})
}

// A release from before identities would ignore the property: reported,
// and the binding keeps what it runs (plan decision 3).
func TestDeploy_ReleaseBeforeIdentities(t *testing.T) {
	api := newFakeAPI().withComponentType()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	deploy(t, p, testDeployment(resource.DeploymentSpec{}))
	before := bindingOf(t, api)
	oldRelease(api, "cmp-026", identityProperty)
	oldRelease(api, "cmp-020", identityProperty, secretEnvProperty)
	id := &reconcile.PodIdentity{Subject: testIdentitySA(), SignIn: testSignIn()}

	for _, tc := range []struct {
		name, release, secretEnv string
		wantMsg                  string
		onlyIdentity             bool
	}{
		{"after secret variables", "cmp-026", "", releaseNeedsNewIdentityMessage, true},
		{"after secret variables, with them", "cmp-026", "v1", releaseNeedsNewIdentityMessage, true},
		{"before secret variables", "cmp-020", "", releaseNeedsNewIdentityMessage, false},
		{"before secret variables, with them", "cmp-020", "v1", releaseNeedsNewMessage, false},
	} {
		d := testDeployment(resource.DeploymentSpec{Release: tc.release})
		obs, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), d, reconcile.DeployExtras{SecretEnvVersion: tc.secretEnv, Identity: id})
		if err != nil {
			t.Fatal(err)
		}
		if obs.Ready || obs.Reason != reconcile.ReasonNeedsNewRelease || obs.Message != tc.wantMsg || obs.ReleaseLacksOnlyIdentity != tc.onlyIdentity {
			t.Errorf("%s: Deploy = %+v", tc.name, obs)
		}
		if after := bindingOf(t, api); after.ReleaseName != before.ReleaseName {
			t.Errorf("%s: binding moved to %q", tc.name, after.ReleaseName)
		}
	}
	// Without an identity the release deploys as before.
	deploy(t, p, testDeployment(resource.DeploymentSpec{Release: "cmp-026"}))
	if b := bindingOf(t, api); b.ReleaseName != "cmp-026" {
		t.Errorf("rollback bound %q", b.ReleaseName)
	}
	// The Component's current release takes it.
	if obs, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{}), reconcile.DeployExtras{Identity: id}); err != nil || obs.Reason == reconcile.ReasonNeedsNewRelease {
		t.Errorf("current release = %+v, %v", obs, err)
	}
	// An installed type from before identities: waiting for its update.
	stale := componentTypeSpec()
	delete(stale["environmentConfigs"].(map[string]any)["openAPIV3Schema"].(map[string]any)["properties"].(map[string]any), identityProperty)
	api.put(clusterPath("clustercomponenttypes")+"/"+componentTypeName, kubernetes.Object{Metadata: kubernetes.ObjectMeta{Name: componentTypeName}, Spec: mustJSON(stale)})
	obs, err := p.Deploy(context.Background(), testApp(), testComp(webSpec), testEnv(), testDeployment(resource.DeploymentSpec{}), reconcile.DeployExtras{Identity: id})
	if err != nil || obs.Reason != reconcile.ReasonNeedsNewRelease || obs.Message != typeNeedsUpdateIdentityMessage || !obs.ReleaseLacksOnlyIdentity {
		t.Errorf("stale type = %+v, %v", obs, err)
	}
}

func TestEnsureSecretFiles(t *testing.T) {
	api := newFakeAPI()
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx, comp, d := context.Background(), testComp(webSpec), testDeployment(resource.DeploymentSpec{})
	files := &reconcile.PodSecretFiles{MountPath: "/etc/serendip/secrets",
		Source: reconcile.MountSource{Provider: "store", Parameters: map[string]string{"roleName": "wl-role", "objects": "- objectName: a\n"}}}
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, nil); err != nil {
		t.Errorf("removing with no namespace = %v", err)
	}
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, files); !errors.Is(err, reconcile.ErrIdentityPending) {
		t.Errorf("no namespace = %v, want pending", err)
	}
	api.withDataPlaneNamespace()
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, &reconcile.PodSecretFiles{}); err == nil {
		t.Error("a source with no provider was applied")
	}
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, files); err != nil {
		t.Fatal(err)
	}
	name := componentName(testCompID) + "-secret-files"
	spc, ok := api.objects[spcPath(testDataPlaneNS, name)]
	if !ok {
		t.Fatalf("no SecretProviderClass (calls %v)", api.calls)
	}
	want := `{"provider":"store","parameters":{"roleName":"wl-role","objects":"- objectName: a\n"}}`
	if !jsonEqual(spc.Spec, json.RawMessage(want)) || spc.Metadata.Labels[labelSerendipID] != d.Metadata.ID || spc.Metadata.Labels[labelIdentityObject] != identitySecretFiles {
		t.Errorf("SecretProviderClass = %s %v", spc.Spec, spc.Metadata.Labels)
	}
	if strings.Contains(string(spc.Spec), "secretObjects") {
		t.Error("the class syncs a cluster Secret")
	}
	before := api.writes
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, files); err != nil || api.writes != before {
		t.Errorf("unchanged = %v, %d writes", err, api.writes-before)
	}
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.objects[spcPath(testDataPlaneNS, name)]; ok {
		t.Error("nil files left the class")
	}
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, nil); err != nil {
		t.Errorf("removing again = %v", err)
	}
	// The driver isn't installed: its kind isn't served.
	api.missingPath = secretProviderClasses
	if err := p.EnsureSecretFiles(ctx, comp, testEnv(), d, files); err == nil || !strings.Contains(err.Error(), "isn't installed") {
		t.Errorf("no driver = %v", err)
	}
}

// DeleteIdentity finds the objects by the Deployment's ID alone, keeps a
// namespace's CA while another identity there needs it, and sweeps a CA
// left by an earlier clean-up.
func TestDeleteIdentity(t *testing.T) {
	api := newFakeAPI()
	api.selectLists = true
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx := context.Background()
	obj := func(kind, ns, name string, labels map[string]string) kubernetes.Object {
		return kubernetes.Object{APIVersion: "v1", Kind: kind, Metadata: kubernetes.ObjectMeta{Name: name, Namespace: ns, Labels: labels}}
	}
	d1 := resource.Deployment{Metadata: resource.Metadata{ID: "dep-1", Name: "web"}}
	d2 := resource.Deployment{Metadata: resource.Metadata{ID: "dep-2", Name: "api"}}
	api.put(saPath("dp-a", "cmp-1-identity"), obj("ServiceAccount", "dp-a", "cmp-1-identity", identityLabels(d1, identityServiceAcct)))
	api.put(saPath("dp-a", "cmp-2-identity"), obj("ServiceAccount", "dp-a", "cmp-2-identity", identityLabels(d2, identityServiceAcct)))
	api.put(saPath("dp-a", "default"), obj("ServiceAccount", "dp-a", "default", nil))
	api.put(spcPath("dp-a", "cmp-1-secret-files"), obj("SecretProviderClass", "dp-a", "cmp-1-secret-files", identityLabels(d1, identitySecretFiles)))
	caLabels := map[string]string{labelIdentityObject: identityCA}
	api.put(caPath("dp-a"), obj("ConfigMap", "dp-a", identityCAConfigMap, caLabels))
	api.put(caPath("dp-b"), obj("ConfigMap", "dp-b", identityCAConfigMap, caLabels)) // left behind

	if err := p.DeleteIdentity(ctx, resource.Component{}, d1); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		saPath("dp-a", "cmp-1-identity"):      false,
		spcPath("dp-a", "cmp-1-secret-files"): false,
		saPath("dp-a", "cmp-2-identity"):      true,
		saPath("dp-a", "default"):             true,
		caPath("dp-a"):                        true,
		caPath("dp-b"):                        false,
	} {
		if _, ok := api.objects[path]; ok != want {
			t.Errorf("after the first delete, %s present = %v, want %v", path, ok, want)
		}
	}
	if err := p.DeleteIdentity(ctx, resource.Component{}, d2); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{saPath("dp-a", "cmp-2-identity"), caPath("dp-a")} {
		if _, ok := api.objects[path]; ok {
			t.Errorf("after the last identity went, %s is left", path)
		}
	}
	// Again, and without the secret-files driver: nothing left is done.
	api.missingPath = secretProviderClasses
	if err := p.DeleteIdentity(ctx, resource.Component{}, d1); err != nil {
		t.Errorf("deleting again = %v", err)
	}
	api.failPath = "/api/v1/serviceaccounts"
	if err := p.DeleteIdentity(ctx, resource.Component{}, d1); err == nil {
		t.Error("a failing list wasn't reported")
	}
}

// Undeploy removes the identity with the workload, while the project
// binding still names the namespace, before the Deployment's binding goes.
func TestUndeploy_RemovesTheIdentity(t *testing.T) {
	api := newFakeAPI().withComponentType().withDataPlaneNamespace()
	api.selectLists = true
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx, comp, d := context.Background(), testComp(webSpec), testDeployment(resource.DeploymentSpec{})
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); err != nil {
		t.Fatal(err)
	}
	id := &reconcile.PodIdentity{Subject: testIdentitySA(), SignIn: testSignIn()}
	if _, err := p.Deploy(ctx, testApp(), comp, testEnv(), d, reconcile.DeployExtras{Identity: id}); err != nil {
		t.Fatal(err)
	}
	if err := p.Undeploy(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{saPath(testDataPlaneNS, testIdentitySA()), caPath(testDataPlaneNS), bindingPath()} {
		if _, ok := api.objects[path]; ok {
			t.Errorf("after Undeploy, %s is left", path)
		}
	}
}

// A failing binding delete leaves the identity with the running pods; the
// retry, with the binding gone, still removes it.
func TestUndeploy_IdentityGoesAfterTheBinding(t *testing.T) {
	api := newFakeAPI().withComponentType().withDataPlaneNamespace()
	api.selectLists = true
	p := NewProvider(newTestKubeClient(t, api.handler(t)), testGateway)
	ctx, comp, d := context.Background(), testComp(webSpec), testDeployment(resource.DeploymentSpec{})
	if _, err := p.EnsureIdentity(ctx, comp, testEnv(), d, testCA); err != nil {
		t.Fatal(err)
	}
	deploy(t, p, d)
	api.failPath = bindingPath()
	if err := p.Undeploy(ctx, d); err == nil {
		t.Fatal("a failing binding delete wasn't reported")
	}
	if _, ok := api.objects[saPath(testDataPlaneNS, testIdentitySA())]; !ok {
		t.Error("the identity went while the binding stayed")
	}
	api.failPath = ""
	delete(api.objects, bindingPath()) // gone by the retry
	if err := p.Undeploy(ctx, d); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.objects[saPath(testDataPlaneNS, testIdentitySA())]; ok {
		t.Error("the retry left the ServiceAccount")
	}
}
