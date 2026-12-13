package reconcile_test

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

func grant(id string, a reconcile.GrantAccess) reconcile.WorkloadGrant {
	return reconcile.WorkloadGrant{Capability: reconcile.CapabilitySecrets, Resource: resource.Secret{Metadata: resource.Metadata{ID: id}}, Access: a}
}

// The access version is metadata only, stable for the same grants in any
// order once sorted, and moves when anything the provider is given moves.
func TestWorkloadAccessVersion(t *testing.T) {
	base := reconcile.WorkloadAccess{PrincipalID: "p1", Partition: "ns", Subject: "sa",
		Grants: []reconcile.WorkloadGrant{grant("b", reconcile.AccessRead), grant("a", reconcile.AccessReadWrite)}}
	reconcile.SortGrants(base.Grants)
	if base.Grants[0].Resource.Metadata.ID != "a" {
		t.Fatalf("SortGrants: %v", base.Grants)
	}
	v := reconcile.WorkloadAccessVersion(base)
	if len(v) != 16 {
		t.Fatalf("version %q", v)
	}
	same := base
	same.Grants = []reconcile.WorkloadGrant{grant("b", reconcile.AccessRead), grant("a", reconcile.AccessReadWrite)}
	reconcile.SortGrants(same.Grants)
	if reconcile.WorkloadAccessVersion(same) != v {
		t.Error("same grants, different version")
	}
	for name, change := range map[string]func(*reconcile.WorkloadAccess){
		"access": func(a *reconcile.WorkloadAccess) {
			a.Grants = []reconcile.WorkloadGrant{grant("a", reconcile.AccessRead), grant("b", reconcile.AccessRead)}
		},
		"grant":     func(a *reconcile.WorkloadAccess) { a.Grants = a.Grants[:1] },
		"partition": func(a *reconcile.WorkloadAccess) { a.Partition = "other" },
		"subject":   func(a *reconcile.WorkloadAccess) { a.Subject = "other" },
		"principal": func(a *reconcile.WorkloadAccess) { a.PrincipalID = "p2" },
	} {
		c := base
		c.Grants = append([]reconcile.WorkloadGrant(nil), base.Grants...)
		change(&c)
		if reconcile.WorkloadAccessVersion(c) == v {
			t.Errorf("%s changed, version didn't", name)
		}
	}
}
