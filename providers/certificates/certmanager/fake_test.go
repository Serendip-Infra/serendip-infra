package certmanager

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// fakeAPI keeps objects as decoded JSON by item path, so fixtures keep
// every field. A server-side apply replaces what Serendip sends (spec,
// data, type, labels) and keeps the status; generation moves only when the
// spec changes. A GET of …/orders or …/challenges lists what's under it.
type fakeAPI struct {
	mu      sync.Mutex
	objects map[string]map[string]any
	calls   []string
	// writes counts applies that changed an object, and creations.
	writes int
	// applied is every apply body, by path, in order.
	applied map[string][]map[string]any
	// fail answers a call whose "METHOD path" starts with a key with that
	// status, as a Kubernetes Status.
	fail map[string]int
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{objects: map[string]map[string]any{}, applied: map[string][]map[string]any{}}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	for prefix, code := range f.fail {
		if strings.HasPrefix(r.Method+" "+r.URL.Path, prefix) {
			w.WriteHeader(code)
			w.Write([]byte(`{"kind":"Status","status":"Failure","message":"injected"}`))
			return
		}
	}
	switch r.Method {
	case http.MethodGet:
		if strings.HasSuffix(r.URL.Path, "/orders") || strings.HasSuffix(r.URL.Path, "/challenges") {
			items := []any{}
			for p, o := range f.objects {
				if strings.HasPrefix(p, r.URL.Path+"/") {
					items = append(items, o)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/secrets") || strings.HasSuffix(r.URL.Path, "/issuers") { // a list, by one label
			key, value, _ := strings.Cut(r.URL.Query().Get("labelSelector"), "=")
			items := []any{}
			for p, o := range f.objects {
				labels, _ := meta(o)["labels"].(map[string]any)
				if strings.HasPrefix(p, r.URL.Path+"/") && (key == "" || labels[key] == value) {
					items = append(items, o)
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		obj, ok := f.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(obj)
	case http.MethodPatch:
		if path, ok := strings.CutSuffix(r.URL.Path, "/status"); ok && r.Header.Get("Content-Type") == "application/merge-patch+json" {
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			obj := f.objects[path]
			if meta(in)["resourceVersion"] != meta(obj)["resourceVersion"] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			for k, v := range in["status"].(map[string]any) {
				obj["status"].(map[string]any)[k] = v
			}
			json.NewEncoder(w).Encode(obj)
			return
		}
		if r.Header.Get("Content-Type") != "application/apply-patch+yaml" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.applied[r.URL.Path] = append(f.applied[r.URL.Path], in)
		obj, ok := f.objects[r.URL.Path]
		if !ok {
			obj = in
			meta(obj)["generation"] = float64(1)
			f.writes++
		} else {
			changed := false
			for _, k := range []string{"spec", "data", "type"} {
				if !reflect.DeepEqual(obj[k], in[k]) {
					changed = true
					if k == "spec" {
						meta(obj)["generation"] = meta(obj)["generation"].(float64) + 1
					}
					if in[k] == nil {
						delete(obj, k)
					} else {
						obj[k] = in[k]
					}
				}
			}
			if labels := meta(in)["labels"]; !reflect.DeepEqual(meta(obj)["labels"], labels) {
				meta(obj)["labels"], changed = labels, true
			}
			if changed {
				f.writes++
			}
		}
		f.objects[r.URL.Path] = obj
		json.NewEncoder(w).Encode(obj)
	case http.MethodDelete:
		if _, ok := f.objects[r.URL.Path]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, r.URL.Path)
		w.Write([]byte(`{"kind":"Status","status":"Success"}`))
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func meta(obj map[string]any) map[string]any {
	m, ok := obj["metadata"].(map[string]any)
	if !ok {
		m = map[string]any{}
		obj["metadata"] = m
	}
	return m
}

func (f *fakeAPI) put(path string, obj map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path] = obj
}

func (f *fakeAPI) get(path string) (map[string]any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.objects[path]
	return o, ok
}

func (f *fakeAPI) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// newTestProvider is a Provider over a fake API.
func newTestProvider(t *testing.T) (*Provider, *fakeAPI) {
	t.Helper()
	api := newFakeAPI()
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatal(err)
	}
	return NewProvider(client), api
}

// fixture reads testdata/<name>.json, captured from cert-manager 1.21.2
// on the kind test bed (T003's Issuer and certificates, T007's).
func fixture(t *testing.T, name string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

// renamed is a fixture with every mention of from (names, annotations,
// owner names) read as to, so a captured test certificate stands in for
// one of the platform's.
func renamed(t *testing.T, obj map[string]any, from, to string) map[string]any {
	t.Helper()
	b, _ := json.Marshal(obj)
	var out map[string]any
	if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), `"`+from, `"`+to)), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// objectOf is a fixture as the client decodes it.
func objectOf(t *testing.T, obj map[string]any) kubernetes.Object {
	t.Helper()
	b, _ := json.Marshal(obj)
	var o kubernetes.Object
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatal(err)
	}
	return o
}

// fromACME is a captured Certificate pointed at the ACME Issuer: only an
// ACME issue has challenges to read.
func fromACME(obj map[string]any) map[string]any {
	obj["spec"].(map[string]any)["issuerRef"] = map[string]any{"name": ACMEIssuer(acmeSettings.Directory), "kind": "Issuer"}
	return obj
}

// putList puts each item of a List fixture at its own path under base.
func (f *fakeAPI) putList(t *testing.T, base string, list map[string]any) {
	t.Helper()
	for _, it := range list["items"].([]any) {
		obj := it.(map[string]any)
		f.put(base+"/"+meta(obj)["name"].(string), obj)
	}
}
