package kubernetes

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestListMetadata_ReadsPageByPage(t *testing.T) {
	client, _ := newTestServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadataList") || r.URL.Query().Get("limit") == "" {
			t.Errorf("Accept %q, query %q", r.Header.Get("Accept"), r.URL.RawQuery)
		}
		// The API server refuses a resourceVersion other than 0 beside a page's token.
		if q := r.URL.Query(); q.Has("resourceVersion") == q.Has("continue") {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		switch r.URL.Query().Get("continue") {
		case "":
			fmt.Fprint(w, `{"metadata":{"continue":"a b"},"items":[{"metadata":{"name":"one","managedFields":[{"manager":"kubectl-edit","operation":"Update","time":"2026-11-24T08:21:38Z","fieldsV1":{"f:spec":{}}}]}}]}`)
		case "a b":
			fmt.Fprint(w, `{"metadata":{},"items":[{"metadata":{"name":"two"}}]}`)
		default:
			t.Errorf("query %q", r.URL.RawQuery)
		}
	})
	var names []string
	if err := client.ListMetadata(t.Context(), "/apis/x/v1/things", func(m ObjectMetadata) error {
		names = append(names, m.Name)
		if m.Name == "one" && (len(m.ManagedFields) != 1 || m.ManagedFields[0].Manager != "kubectl-edit" || m.ManagedFields[0].Time.IsZero()) {
			t.Errorf("managed fields = %+v", m.ManagedFields)
		}
		return nil
	}); err != nil || !slices.Equal(names, []string{"one", "two"}) {
		t.Errorf("names = %v, %v", names, err)
	}

	client, _ = newTestServerClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	if err := client.ListMetadata(t.Context(), "/apis/x/v1/things", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
