package run

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInstanceAt(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		want       string
	}{
		{"serendipd", `{"status":"ok","instance":"01HZX-abc_1"}`, 200, "01HZX-abc_1"},
		{"no instance", `{"status":"ok"}`, 200, ""},
		{"not an ID", `{"instance":"a b; c"}`, 200, ""},
		{"not JSON", `hello`, 200, ""},
		{"an error", `{"instance":"x"}`, 500, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			if got := instanceAt(context.Background(), srv.URL); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := instanceAt(context.Background(), "http://127.0.0.1:1/healthz"); got != "" {
		t.Errorf("nothing listening: %q", got)
	}
}

func TestReportCarriesInstance(t *testing.T) {
	m := Machine{Root: t.TempDir(), Interfaces: func() []string { return nil }, FreeDisk: func() int64 { return 0 },
		Instance: func(context.Context) string { return "inst-7" }}
	if got := m.Report(context.Background()).ControlPlaneInstance; got != "inst-7" {
		t.Errorf("instance: %q", got)
	}
}
