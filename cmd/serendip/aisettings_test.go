package main

import (
	"context"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 029 T022: ai settings set's flags edit the masking classes as they
// are now: the first set reads the defaults, a later one keeps what an
// earlier one turned off.
func TestAISettingsFlags(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment).Create(ctx,
		resource.RoleAssignment{Metadata: resource.Metadata{Name: "ops-owner"}, Spec: resource.RoleAssignmentSpec{
			Principal: resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: "ops"}, RoleDefinitionID: policy.OwnerRoleID, Scope: resource.RootScope,
		}}); err != nil {
		t.Fatal(err)
	}
	settings := func() resource.AIMaskClasses {
		t.Helper()
		list, err := sqlite.NewStore[resource.AISettingsSpec, resource.AISettingsStatus](w.db, resource.KindAISettings).List(ctx, store.ListOptions{})
		if err != nil || len(list) != 1 {
			t.Fatalf("settings: %v, %d stored", err, len(list))
		}
		return list[0].Spec.Mask
	}
	if r := w.cli(ops, "", "ai", "settings", "set", "--emails=false"); r.code != exitOK {
		t.Fatalf("emails off: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if got, want := settings(), (resource.AIMaskClasses{PublicIPs: true, Tokens: true}); got != want {
		t.Errorf("after --emails=false: %+v, want %+v", got, want)
	}
	if r := w.cli(ops, "", "ai", "settings", "set", "--tokens=false", "--public-ips"); r.code != exitOK {
		t.Fatalf("tokens off: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if got, want := settings(), (resource.AIMaskClasses{PublicIPs: true}); got != want {
		t.Errorf("after --tokens=false: %+v, want %+v (emails stays off)", got, want)
	}
	r := w.cli(ops, "", "ai", "settings", "get")
	if r.code != exitOK || !strings.Contains(r.stdout, `"publicIPs": true`) {
		t.Errorf("get: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := w.cli(ops, "", "ai", "settings", "set", "--emails=maybe"); r.code != exitUsage {
		t.Errorf("--emails=maybe: %d, want a usage error", r.code)
	}
}
