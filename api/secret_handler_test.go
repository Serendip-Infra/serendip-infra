package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeSecretsProvider is an api_test-local double for
// reconcile.SecretsProvider -- this layer's job is routing/encoding,
// not wire protocol, so no httptest.Server is needed here (that's
// providers/secrets/openbao/provider_test.go's job).
type fakeSecretsProvider struct {
	values      map[string]map[string]any
	deleteCalls int
}

func newFakeSecretsProvider() *fakeSecretsProvider {
	return &fakeSecretsProvider{values: map[string]map[string]any{}}
}

// key follows reconcile.SecretsProvider's contract: a value belongs to
// one Secret, by its ID as well as its Path.
func key(sec resource.Secret) string { return sec.Metadata.ID + "/" + sec.Spec.Path }

func (f *fakeSecretsProvider) Exists(ctx context.Context, sec resource.Secret) (bool, error) {
	_, ok := f.values[key(sec)]
	return ok, nil
}

func (f *fakeSecretsProvider) WriteValue(ctx context.Context, sec resource.Secret, value map[string]any) error {
	f.values[key(sec)] = value
	return nil
}

func (f *fakeSecretsProvider) ReadValue(ctx context.Context, sec resource.Secret) (map[string]any, error) {
	return f.values[key(sec)], nil
}

func (f *fakeSecretsProvider) Delete(ctx context.Context, sec resource.Secret) error {
	f.deleteCalls++
	delete(f.values, key(sec))
	return nil
}

func newTestSecretMux(t *testing.T) (*http.ServeMux, *fakeSecretsProvider) {
	t.Helper()
	mux, provider, _ := newTestSecretMuxDB(t)
	return mux, provider
}

func newTestSecretMuxDB(t *testing.T) (*http.ServeMux, *fakeSecretsProvider, *sql.DB) {
	t.Helper()
	db := newTestDB(t)
	s := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).SetResourceUniqueKey(resource.SecretKey)
	provider := newFakeSecretsProvider()
	r := reconcile.NewSecretReconciler(s, provider)
	mux := http.NewServeMux()
	api.NewSecretHandler(s, r, func(ctx context.Context, id string) error {
		return sqlite.RecordRead(ctx, db, resource.KindSecret, id)
	}).Register(mux)
	return mux, provider, db
}

func TestSecretHandler_Create_NoValueAnywhereInResponse(t *testing.T) {
	mux, _ := newTestSecretMux(t)

	w := doRequest(mux, http.MethodPost, "/v1/secrets", resource.Secret{
		Metadata: resource.Metadata{Name: "db-password"},
		Spec:     resource.SecretSpec{Path: "myapp/db-password"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("Create status = %d, want %d, body: %s", w.Code, http.StatusCreated, w.Body)
	}
	if strings.Contains(w.Body.String(), "s3cr3t") {
		t.Errorf("Create response unexpectedly contains a value-like string: %s", w.Body)
	}
}

func TestSecretHandler_WriteThenReadValue_RoundTrips(t *testing.T) {
	mux, _ := newTestSecretMux(t)

	created := doRequest(mux, http.MethodPost, "/v1/secrets", resource.Secret{
		Metadata: resource.Metadata{Name: "db-password"},
		Spec:     resource.SecretSpec{Path: "myapp/db-password"},
	})
	id := decodeID(t, created.Body.Bytes())

	write := doRequest(mux, http.MethodPost, "/v1/secrets/"+id+"/value", map[string]any{
		"data": map[string]any{"password": "s3cr3t-value"},
	})
	if write.Code != http.StatusOK {
		t.Fatalf("write value status = %d, want %d, body: %s", write.Code, http.StatusOK, write.Body)
	}

	read := doRequest(mux, http.MethodGet, "/v1/secrets/"+id+"/value", nil)
	if read.Code != http.StatusOK {
		t.Fatalf("read value status = %d, want %d, body: %s", read.Code, http.StatusOK, read.Body)
	}
	if !strings.Contains(read.Body.String(), "s3cr3t-value") {
		t.Errorf("read value response = %s, want it to contain the written value", read.Body)
	}
}

// The value isn't erased here: the delete's Approval records the Secret
// and the approval reconciler erases its value afterwards (spec 019).
func TestSecretHandler_Delete_RemovesTheRecordOnly(t *testing.T) {
	mux, provider := newTestSecretMux(t)

	created := doRequest(mux, http.MethodPost, "/v1/secrets", resource.Secret{
		Metadata: resource.Metadata{Name: "db-password"},
		Spec:     resource.SecretSpec{Path: "myapp/db-password"},
	})
	id := decodeID(t, created.Body.Bytes())

	doRequest(mux, http.MethodPost, "/v1/secrets/"+id+"/value", map[string]any{
		"data": map[string]any{"password": "s3cr3t-value"},
	})

	del := doApprovedDelete(mux, "/v1/secrets/"+id, resource.KindSecret, id)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d, body: %s", del.Code, http.StatusNoContent, del.Body)
	}
	if provider.deleteCalls != 0 {
		t.Errorf("provider delete calls = %d, want 0 (erasure is the approval reconciler's)", provider.deleteCalls)
	}

	get := doRequest(mux, http.MethodGet, "/v1/secrets/"+id, nil)
	if get.Code != http.StatusNotFound {
		t.Errorf("get after delete status = %d, want %d", get.Code, http.StatusNotFound)
	}
}

func decodeID(t *testing.T, body []byte) string {
	t.Helper()
	var sec resource.Secret
	if err := json.Unmarshal(body, &sec); err != nil {
		t.Fatalf("decode secret = %v, body: %s", err, body)
	}
	if sec.Metadata.ID == "" {
		t.Fatalf("decoded secret has empty ID, body: %s", body)
	}
	return sec.Metadata.ID
}

// One place can't hold two Secrets of a name, whoever asks: the console, the
// CLI and an assistant all come through here (RP-360).
func TestSecretHandler_NameTaken(t *testing.T) {
	mux, _, db := newTestSecretMuxDB(t)
	in := func(project, name string) resource.Secret {
		m := resource.Metadata{Name: name}
		if project != "" {
			m.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindProject, ID: project}}
		}
		return resource.Secret{Metadata: m, Spec: resource.SecretSpec{Path: "x"}}
	}
	var last resource.Secret
	for _, c := range []struct {
		project, name string
		want          int
	}{
		{"p1", "db", http.StatusCreated}, {"p1", "db", http.StatusConflict},
		{"p2", "db", http.StatusCreated}, {"", "db", http.StatusCreated},
		{"", "db", http.StatusConflict}, {"p1", "api", http.StatusCreated},
	} {
		w := doRequest(mux, http.MethodPost, "/v1/secrets", in(c.project, c.name))
		if w.Code != c.want {
			t.Fatalf("%q in %q: %d, want %d: %s", c.name, c.project, w.Code, c.want, w.Body)
		}
		if w.Code == http.StatusConflict {
			if !strings.Contains(w.Body.String(), "already a Secret named") {
				t.Errorf("the refusal doesn't say why: %s", w.Body)
			}
			continue
		}
		last = resource.Secret{}
		if err := json.Unmarshal(w.Body.Bytes(), &last); err != nil {
			t.Fatal(err)
		}
	}
	last.Metadata.Name = "db"
	if w := doRequest(mux, http.MethodPut, "/v1/secrets/"+last.Metadata.ID, last); w.Code != http.StatusConflict {
		t.Errorf("renaming api to db: %d, want 409: %s", w.Code, w.Body)
	}
	// So is one from before names were unique, which has no key.
	old, err := sqlite.NewStore[resource.SecretSpec, resource.SecretStatus](db, resource.KindSecret).Create(context.Background(), in("p1", "older"))
	if err != nil {
		t.Fatal(err)
	}
	old.Metadata.Name = "db"
	if w := doRequest(mux, http.MethodPut, "/v1/secrets/"+old.Metadata.ID, old); w.Code != http.StatusConflict {
		t.Errorf("renaming an unkeyed one to db: %d, want 409: %s", w.Code, w.Body)
	}
	two := in("p3", "db")
	two.Metadata.OwnerRefs = append(two.Metadata.OwnerRefs, resource.OwnerRef{Kind: resource.KindProject, ID: "p1"})
	if w := doRequest(mux, http.MethodPost, "/v1/secrets", two); w.Code != http.StatusBadRequest {
		t.Errorf("a Secret of two Projects: %d, want 400: %s", w.Code, w.Body)
	}
}
