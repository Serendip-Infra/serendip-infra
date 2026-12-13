package api_test

import (
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
)

// Spec 036 T011: through the authorizing mux, a Secret's access log needs
// the logs data action at the Secret: Log Reader has it, Reader doesn't.
// (This world serves no observability package, so a caller let through
// gets the 503 of the handler, never a 403.)
func TestSecretAccessLog_Authorization(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-contrib", policy.LogReaderRoleID, "projA")
		w.grant("tok-mixed", policy.LogReaderRoleID, "projB")
	})
	path := "/v1/secrets/" + w.id["secret"] + "/accesslog"
	tests := []struct {
		name  string
		token string
		want  int
	}{
		{"Reader at the Project is refused", "tok-reader", http.StatusForbidden},
		{"Log Reader at the Project is let through", "tok-contrib", http.StatusServiceUnavailable},
		{"Log Reader at another Project is refused", "tok-mixed", http.StatusForbidden},
		{"no role is refused", "tok-nobody", http.StatusForbidden},
		{"an Owner is let through", "key-ci", http.StatusServiceUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { w.expect(tc.token, http.MethodGet, path, nil, tc.want) })
	}
}
