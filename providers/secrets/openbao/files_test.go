package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The secret files' source (spec 036 plan decision 5): the provider signs
// in for the identity's role over TLS with the package's CA, and reads
// each file from the path the identity's policy grants.
func TestSecretFilesSource(t *testing.T) {
	p := NewProvider(nil)
	db := resource.Secret{Metadata: resource.Metadata{ID: "0194f1a2-0000-7000-8000-000000000001"}, Spec: resource.SecretSpec{Path: "shop/db"}}
	tls := resource.Secret{Metadata: resource.Metadata{ID: "0194f1a2-0000-7000-8000-000000000002"}, Spec: resource.SecretSpec{Path: "shop/tls <&>"}}
	src, err := p.SecretFilesSource(context.Background(), testAccess(), []reconcile.SecretFileRef{
		{Name: "db-password", Secret: db, Key: "password"},
		{Name: "tls.key", Secret: tls, Key: "key"},
		{Name: "tls.crt", Secret: tls, Key: "crt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if src.Provider != "openbao" {
		t.Errorf("provider %q", src.Provider)
	}
	want := map[string]string{
		"roleName":      "serendip-wl-" + testPrincipal,
		"baoAddress":    "https://openbao.serendip-system.svc:8200",
		"baoCACertPath": "/serendip/ca/ca.crt",
		"audience":      "serendip-secrets",
	}
	objects := src.Parameters["objects"]
	got := maps.Clone(src.Parameters)
	delete(got, "objects")
	if !maps.Equal(got, want) {
		t.Errorf("parameters %v, want %v", got, want)
	}
	var objs []fileObject
	if err := json.Unmarshal([]byte(objects), &objs); err != nil {
		t.Fatalf("objects %q: %v", objects, err)
	}
	wantObjs := []fileObject{
		{"db-password", "secret/data/" + db.Metadata.ID + "/shop/db", "password"},
		{"tls.key", "secret/data/" + tls.Metadata.ID + "/shop/tls <&>", "key"},
		{"tls.crt", "secret/data/" + tls.Metadata.ID + "/shop/tls <&>", "crt"},
	}
	if !slices.Equal(objs, wantObjs) {
		t.Errorf("objects %+v, want %+v", objs, wantObjs)
	}
	// The same path the policy grants, so the file is readable exactly when
	// the identity holds a role on the Secret.
	if objs[0].SecretPath != valuePath(db) {
		t.Errorf("secretPath %q, policy path %q", objs[0].SecretPath, valuePath(db))
	}
	// Unescaped, and one line: no "<" for the provider's YAML to keep.
	if want := `"secretPath":"secret/data/` + tls.Metadata.ID + `/shop/tls <&>"`; !strings.Contains(objects, want) {
		t.Errorf("objects %q lack %q", objects, want)
	}

	for _, tc := range []struct {
		name  string
		a     reconcile.WorkloadAccess
		files []reconcile.SecretFileRef
	}{
		{"no principal", reconcile.WorkloadAccess{}, []reconcile.SecretFileRef{{Name: "a", Secret: db, Key: "k"}}},
		{"a principal that can't be a name", reconcile.WorkloadAccess{PrincipalID: "../x"}, []reconcile.SecretFileRef{{Name: "a", Secret: db, Key: "k"}}},
		{"no files", testAccess(), nil},
		{"a file without a key", testAccess(), []reconcile.SecretFileRef{{Name: "a", Secret: db}}},
		{"a file without a Secret", testAccess(), []reconcile.SecretFileRef{{Name: "a", Key: "k"}}},
	} {
		if _, err := p.SecretFilesSource(context.Background(), tc.a, tc.files); !errors.Is(err, errBadWorkloadAccess) {
			t.Errorf("%s: err = %v, want errBadWorkloadAccess", tc.name, err)
		}
	}
}

// The refresh a condition names follows the package's settings.
func TestFileRefresh(t *testing.T) {
	for _, tc := range []struct{ settings, want string }{
		{``, "files refresh within about 3m30s of a change"},
		{`{"rotation":{"pollInterval":"5m"}}`, "files refresh within about 6m30s of a change"},
		{`{"rotation":{"pollInterval":"1m"}}`, "files refresh within about 2m30s of a change"},
		{`{"rotation":{"enabled":false}}`, "file refresh is off: a file keeps its value until its pod restarts"},
		{`not json`, "files refresh within about 3m30s of a change"},
	} {
		if got := FileRefresh(json.RawMessage(tc.settings)); got != tc.want {
			t.Errorf("FileRefresh(%s) = %q, want %q", tc.settings, got, tc.want)
		}
	}
}
