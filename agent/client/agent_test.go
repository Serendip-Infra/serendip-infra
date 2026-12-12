package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgent_Answers(t *testing.T) {
	status := http.StatusConflict
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"x","detail":"a Node named \"w1\" is already enrolled"}`))
	}))
	defer srv.Close()
	a := NewAgent(srv.URL+"/", "snode_c")
	ctx := context.Background()

	if _, err := a.Join(ctx, "sjoin_code", "w1", Hardware{}, Report{}); !errors.Is(err, ErrNameInUse) || !strings.Contains(err.Error(), "already enrolled") {
		t.Errorf("Join 409 = %v, want ErrNameInUse with the detail", err)
	}
	if auth != "" {
		t.Errorf("the redemption sent a credential: %q", auth)
	}
	err := a.Finish(ctx, "n", "op", Result{Phase: PhaseSucceeded})
	if c, ok := errors.AsType[*ConflictError](err); !ok || !strings.Contains(c.Detail, "already enrolled") {
		t.Errorf("Finish 409 = %v, want a ConflictError", err)
	}
	if auth != "Bearer snode_c" {
		t.Errorf("auth = %q", auth)
	}

	status = http.StatusUnauthorized
	if err := a.Heartbeat(ctx, "n", Heartbeat{}); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("Heartbeat 401 = %v", err)
	}
	status = http.StatusBadRequest
	err = a.Progress(ctx, "n", "op", "line")
	if se, ok := errors.AsType[*StatusError](err); !ok || se.Code != 400 {
		t.Errorf("Progress 400 = %v, want a StatusError", err)
	}
}
