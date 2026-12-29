package api_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
)

// BenchmarkPersonAccess is a person's request without and with the check that
// they're neither blocked nor signed out, among 1000 who were (spec 040 T008).
// The token's own verification, the larger part of a real one, isn't in it.
func BenchmarkPersonAccess(b *testing.B) {
	access := identity.NewAccess(true)
	for i := range 1000 {
		access.Set(fmt.Sprintf("sub-%d", i+2), identity.AccessState{Blocked: true, Version: 1})
	}
	access.Set("sub-1", identity.AccessState{Version: 1})
	for name, opts := range map[string][]api.ServerOption{"without": nil, "with": {api.WithPersonAccess(access)}} {
		srv := api.NewServer(newTestDB(b), event.NewInProcessBus(), nil, consoleAuthn{}, nil, nil, nil, opts...)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r := req("GET", "/v1/session", nil)
				r.Header.Set("Authorization", "Bearer at-1")
				if w := serve(srv.Handler, r); w.Code != http.StatusOK {
					b.Fatalf("status %d", w.Code)
				}
			}
		})
	}
}
