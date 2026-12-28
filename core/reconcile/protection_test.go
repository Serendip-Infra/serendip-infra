package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const selfInCluster = "serendip:control-plane"

// protectionWorld is the setting's store and the cluster, both in memory.
type protectionWorld struct {
	setting resource.ProtectionSetting
	// inCluster is the value of each status write, in order.
	inCluster []resource.ProtectionInCluster
	cluster   resource.ProtectionInCluster
	who       string
	// whoErr, readErr and writeErr make the cluster fail.
	whoErr, readErr, writeErr error
	protects                  int
	api                       resource.PlatformAPI
	apiErr                    error
}

func (w *protectionWorld) PlatformAPI(context.Context) (resource.PlatformAPI, error) {
	return w.api, w.apiErr
}

func (w *protectionWorld) GetProtection(context.Context) (resource.ProtectionSetting, error) {
	s := w.setting
	s.Status.Conditions = slices.Clone(s.Status.Conditions)
	return s, nil
}

func (w *protectionWorld) PutProtection(context.Context, resource.ProtectionMode, *int64) (resource.ProtectionSetting, error) {
	return resource.ProtectionSetting{}, errors.New("a reconciler never changes the setting")
}

func (w *protectionWorld) SetProtectionStatus(_ context.Context, st resource.ProtectionStatus) error {
	w.setting.Status = st
	w.inCluster = append(w.inCluster, st.InCluster)
	return nil
}

func (w *protectionWorld) Protection(context.Context, string) (resource.ProtectionInCluster, error) {
	return w.cluster, w.readErr
}

func (w *protectionWorld) Protect(_ context.Context, mode resource.ProtectionMode, user string) error {
	w.protects++
	if user != selfInCluster {
		return fmt.Errorf("protected for %q", user)
	}
	if w.writeErr == nil {
		w.cluster = resource.ProtectionInCluster(mode)
	}
	return w.writeErr
}

func (w *protectionWorld) whoAmI(context.Context) (string, error) { return w.who, w.whoErr }

func (w *protectionWorld) pass(t *testing.T) error {
	t.Helper()
	return reconcile.NewProtectionReconciler(w, w, w.whoAmI, selfInCluster).Reconcile(t.Context(), reconcile.ProtectionRef)
}

func (w *protectionWorld) condition(typ string) string {
	for _, c := range w.setting.Status.Conditions {
		if c.Type == typ {
			return string(c.Status) + " " + c.Reason
		}
	}
	return ""
}

func newProtectionWorld(mode resource.ProtectionMode) *protectionWorld {
	return &protectionWorld{setting: resource.ProtectionSetting{Mode: mode, Generation: 1}, cluster: resource.InClusterMissing, who: selfInCluster}
}

func TestProtectionReconciler(t *testing.T) {
	down := errors.New("connection refused")
	tests := []struct {
		name     string
		mode     resource.ProtectionMode
		set      func(*protectionWorld)
		protects int
		requeue  bool
		cluster  resource.ProtectionInCluster
		// protected and identity are "<status> <reason>".
		protected, identity string
	}{
		{"new install", resource.ProtectionEnforce, nil, 1, false, "enforce", "True Enforced", "True OwnName"},
		{"upgraded install", resource.ProtectionReport, nil, 1, false, "report", "False ReportOnly", "True OwnName"},
		{"already there", resource.ProtectionEnforce, func(w *protectionWorld) { w.cluster = "enforce" }, 0, false, "enforce", "True Enforced", "True OwnName"},
		{"under another name", resource.ProtectionEnforce, func(w *protectionWorld) { w.who = "kubernetes-admin" }, 0, false, "missing", "False Missing", "False NotItsOwn"},
		{"under another name, enforced before", resource.ProtectionEnforce, func(w *protectionWorld) { w.who, w.cluster = "kubernetes-admin", "enforce" }, 0, false, "enforce", "True Enforced", "False NotItsOwn"},
		{"under another name, relaxed", resource.ProtectionReport, func(w *protectionWorld) { w.who, w.cluster = "kubernetes-admin", "enforce" }, 1, false, "report", "False ReportOnly", "False NotItsOwn"},
		{"under another name, nothing to relax", resource.ProtectionReport, func(w *protectionWorld) { w.who = "kubernetes-admin" }, 0, false, "missing", "False Missing", "False NotItsOwn"},
		{"who isn't answered", resource.ProtectionEnforce, func(w *protectionWorld) { w.whoErr = down }, 0, false, "missing", "False Missing", "Unknown ClusterUnreachable"},
		{"not available", resource.ProtectionEnforce, func(w *protectionWorld) { w.cluster = resource.InClusterNotAvailable }, 0, false, "notAvailable", "False NotAvailable", "True OwnName"},
		{"cluster down", resource.ProtectionEnforce, func(w *protectionWorld) { w.whoErr, w.readErr = down, down }, 0, true, "", "Unknown ClusterUnreachable", "Unknown ClusterUnreachable"},
		{"not allowed to look", resource.ProtectionEnforce, func(w *protectionWorld) { w.readErr = reconcile.ErrProtectionNotAllowed }, 0, true, "", "False NotAllowed", "True OwnName"},
		{"not allowed to write", resource.ProtectionEnforce, func(w *protectionWorld) { w.writeErr = reconcile.ErrProtectionNotAllowed }, 1, true, "missing", "False NotAllowed", "True OwnName"},
		{"write fails", resource.ProtectionEnforce, func(w *protectionWorld) { w.writeErr = down }, 1, true, "missing", "False ApplyFailed", "True OwnName"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newProtectionWorld(tt.mode)
			if tt.set != nil {
				tt.set(w)
			}
			err := w.pass(t)
			var again reconcile.RequeueAfter
			if errors.As(err, &again) != tt.requeue || (err != nil && !tt.requeue) {
				t.Errorf("err = %v, want a requeue: %v", err, tt.requeue)
			}
			if w.protects != tt.protects {
				t.Errorf("applied %d times, want %d", w.protects, tt.protects)
			}
			if st := w.setting.Status; st.InCluster != tt.cluster || st.ObservedGeneration != 1 {
				t.Errorf("status = %+v, want %q in the cluster", st, tt.cluster)
			}
			if p, i := w.condition(resource.ProtectionProtected), w.condition(resource.ProtectionIdentity); p != tt.protected || i != tt.identity {
				t.Errorf("Protected %q, Identity %q; want %q, %q", p, i, tt.protected, tt.identity)
			}
		})
	}
}

func TestProtectionReconciler_PutsBackAndSaysSo(t *testing.T) {
	w := newProtectionWorld(resource.ProtectionEnforce)
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	w.cluster = resource.InClusterMissing // somebody deleted a binding
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	if want := []resource.ProtectionInCluster{"enforce", "missing", "enforce"}; !slices.Equal(w.inCluster, want) {
		t.Errorf("status writes = %v, want %v", w.inCluster, want)
	}
	// A change of the setting isn't a gap.
	w.setting.Mode, w.setting.Generation, w.inCluster = resource.ProtectionReport, 2, nil
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	if want := []resource.ProtectionInCluster{"report"}; !slices.Equal(w.inCluster, want) {
		t.Errorf("status writes = %v, want %v", w.inCluster, want)
	}
	// While the cluster is down the last thing seen stays, and an error that
	// reads differently each time isn't news.
	w.readErr = errors.New("dial from :50001")
	_ = w.pass(t)
	w.readErr = errors.New("dial from :50002")
	_ = w.pass(t)
	c := w.setting.Status.Conditions[0]
	if w.setting.Status.InCluster != "report" || !strings.HasSuffix(c.Message, ":50001") {
		t.Errorf("status = %+v", w.setting.Status)
	}
}

// The platform's own API is looked at on every pass, whatever the rest is.
func TestProtectionReconciler_PlatformAPI(t *testing.T) {
	w := newProtectionWorld(resource.ProtectionEnforce)
	for _, tt := range []struct {
		api  resource.PlatformAPI
		err  error
		want string
	}{
		{resource.PlatformAPI{State: resource.PlatformAPINotInstalled}, nil, "Unknown NotInstalled"},
		{resource.PlatformAPI{State: resource.PlatformAPIClosed}, nil, "True Closed"},
		{resource.PlatformAPI{State: resource.PlatformAPIOpen, Detail: "pod x: no policy"}, nil, "False Open"},
		{resource.PlatformAPI{State: resource.PlatformAPINoPods}, nil, "False MatchesNothing"},
		{resource.PlatformAPI{}, errors.New("connection refused"), "Unknown NotRead"},
	} {
		w.api, w.apiErr = tt.api, tt.err
		if err := w.pass(t); err != nil {
			t.Fatal(err)
		}
		if got := w.condition(resource.ProtectionPlatformAPI); got != tt.want {
			t.Errorf("%+v, %v: %q, want %q", tt.api, tt.err, got, tt.want)
		}
		if got := w.condition(resource.ProtectionProtected); got != "True Enforced" {
			t.Errorf("Protected = %q", got)
		}
	}
}

func TestProtectionReconciler_WithoutACluster(t *testing.T) {
	w := newProtectionWorld(resource.ProtectionEnforce)
	if err := reconcile.NewProtectionReconciler(w, nil, nil, selfInCluster).Reconcile(t.Context(), reconcile.ProtectionRef); err != nil {
		t.Fatal(err)
	}
	if got := w.condition(resource.ProtectionProtected); got != "False NotAvailable" {
		t.Errorf("Protected = %q", got)
	}
}
