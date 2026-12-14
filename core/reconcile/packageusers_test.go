package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// settingsPackage takes one setting, size: "small" by default, or "big".
type settingsPackage struct{ testPackage }

func (*settingsPackage) Settings(raw json.RawMessage) (json.RawMessage, error) {
	s := struct {
		Size string `json:"size"`
	}{Size: "small"}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
	}
	if s.Size != "small" && s.Size != "big" {
		return nil, fmt.Errorf("size: %q isn't small or big", s.Size)
	}
	return json.Marshal(s)
}

// Spec 036 plan decision 6: a package's settings are checked with its
// spec, a package that takes none refuses any, and the settings in effect
// have the defaults filled in.
func TestCatalogueValidate_Settings(t *testing.T) {
	cat := reconcile.Catalogue{
		"sized": {Provider: "sized", Capability: "files", Installer: &settingsPackage{}, Requirements: measured},
		"plain": {Provider: "plain", Capability: "build", Installer: &testPackage{}, Requirements: measured},
	}
	for _, tc := range []struct {
		name, provider, capability, settings string
		says                                 string // "" means valid
	}{
		{"none", "sized", "files", "", ""},
		{"null", "plain", "build", "null", ""},
		{"set", "sized", "files", `{"size":"big"}`, ""},
		{"bad", "sized", "files", `{"size":"huge"}`, `settings: size: "huge"`},
		{"on a package that takes none", "plain", "build", `{"size":"big"}`, "settings: package plain takes no settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := resource.ProviderInstanceSpec{CapabilityID: tc.capability, ProviderID: tc.provider}
			if tc.settings != "" {
				spec.Settings = json.RawMessage(tc.settings)
			}
			err := cat.Validate(spec)
			if tc.says == "" && err != nil || tc.says != "" && (!errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), tc.says)) {
				t.Errorf("Validate() = %v, want %q", err, tc.says)
			}
		})
	}
	if got, err := cat["sized"].EffectiveSettings(nil); err != nil || string(got) != `{"size":"small"}` {
		t.Errorf("sized's defaults = %s, %v", got, err)
	}
	if got, err := cat["plain"].EffectiveSettings(nil); err != nil || got != nil {
		t.Errorf("plain's settings = %s, %v; want none", got, err)
	}
}

// RemovalGuard refuses removing a package with users, naming a few and
// counting the rest; one without users, another package, or a spec it
// can't read goes ahead.
func TestCatalogue_RemovalGuard(t *testing.T) {
	var users []reconcile.PackageUser
	var readErr error
	cat := reconcile.Catalogue{
		"files": {Provider: "files", Capability: "files", Installer: &testPackage{}, Requirements: measured,
			Users: func(context.Context, graph.Queryer) ([]reconcile.PackageUser, error) { return users, readErr }},
		"plain": {Provider: "plain", Capability: "build", Installer: &testPackage{}, Requirements: measured},
	}
	guard := cat.RemovalGuard()
	ctx := context.Background()
	spec := func(p string) json.RawMessage {
		b, _ := json.Marshal(resource.ProviderInstanceSpec{CapabilityID: "x", ProviderID: p})
		return b
	}
	if err := guard(ctx, nil, "id", spec("files")); err != nil {
		t.Errorf("no users: %v", err)
	}
	for i := range 7 {
		users = append(users, reconcile.PackageUser{Kind: resource.KindDeployment, ID: fmt.Sprintf("d%d", i), Name: fmt.Sprintf("web in env%d", i)})
	}
	err := guard(ctx, nil, "id", spec("files"))
	if !errors.Is(err, store.ErrInUse) || !strings.Contains(err.Error(), "package files is used by Deployment web in env0 (d0), ") ||
		!strings.Contains(err.Error(), "Deployment web in env4 (d4) and 2 more") || strings.Contains(err.Error(), "env5") {
		t.Errorf("seven users: %v", err)
	}
	for name, s := range map[string]json.RawMessage{"another package": spec("plain"), "unknown": spec("gone"), "unreadable": json.RawMessage(`[`)} {
		if err := guard(ctx, nil, "id", s); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	readErr = errors.New("disk on fire")
	if err := guard(ctx, nil, "id", spec("files")); err == nil || errors.Is(err, store.ErrInUse) || !strings.Contains(err.Error(), "disk on fire") {
		t.Errorf("users unreadable: %v", err)
	}
}
