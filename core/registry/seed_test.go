package registry_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/registry"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func testCatalogue() registry.Catalogue {
	return registry.Catalogue{Capabilities: []registry.CatalogueCapability{{
		Name: "identity", Title: "Sign-in", Default: "a", Recommendation: "light", ChosenAt: resource.ChosenAtSetup, Required: true,
		Providers: []registry.CatalogueProvider{
			{Name: "a", Summary: "A", Availability: resource.AvailabilityBuilt},
			{Name: "b", Summary: "B", Availability: resource.AvailabilityPlanned},
			{Name: "c", Summary: "C", Availability: resource.AvailabilityRejected, Reason: "too heavy"},
		},
	}}}
}

func TestCatalogue_Validate(t *testing.T) {
	tests := []struct {
		name string
		edit func(*registry.Catalogue)
	}{
		{"a default that is planned", func(c *registry.Catalogue) { c.Capabilities[0].Default = "b" }},
		{"a default that isn't listed", func(c *registry.Catalogue) { c.Capabilities[0].Default = "z" }},
		{"a provider twice", func(c *registry.Catalogue) {
			c.Capabilities[0].Providers = append(c.Capabilities[0].Providers, c.Capabilities[0].Providers[0])
		}},
		{"a capability twice", func(c *registry.Catalogue) { c.Capabilities = append(c.Capabilities, c.Capabilities[0]) }},
		{"rejected without a reason", func(c *registry.Catalogue) { c.Capabilities[0].Providers[2].Reason = "" }},
		{"an unknown availability", func(c *registry.Catalogue) { c.Capabilities[0].Providers[1].Availability = "soon" }},
		{"an unknown chosenAt", func(c *registry.Catalogue) { c.Capabilities[0].ChosenAt = "later" }},
	}
	if err := testCatalogue().Validate(); err != nil {
		t.Fatalf("the good catalogue: %v", err)
	}
	for _, tt := range tests {
		c := testCatalogue()
		tt.edit(&c)
		if err := c.Validate(); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%s: Validate() = %v, want ErrValidation", tt.name, err)
		}
	}
}

func TestSeed_IdempotentAndKeepsChoices(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider)
	if err := registry.Seed(ctx, caps, provs, testCatalogue()); err != nil {
		t.Fatal(err)
	}
	// A provider registered through the API, chosen as the default.
	if _, err := newProviderRegistry(t, db).Register(ctx, "test", []string{"identity"}, resource.ResourceRequirements{}, resource.HealthCheckContract{}); err != nil {
		t.Fatal(err)
	}
	all, _ := caps.List(ctx, store.ListOptions{})
	all[0].Spec.Providers = append(all[0].Spec.Providers, "test")
	if _, err := caps.Update(ctx, all[0]); err != nil {
		t.Fatal(err)
	}
	reg := registry.NewCapabilityRegistry(caps).WithProviders(provs)
	if err := reg.SetDefault(ctx, "identity", "test"); err != nil {
		t.Fatalf("choosing a provider registered through the API: %v", err)
	}
	before, _ := caps.List(ctx, store.ListOptions{})
	// Seeding again keeps the choice and the API's provider, and writes nothing.
	if err := registry.Seed(ctx, caps, provs, testCatalogue()); err != nil {
		t.Fatal(err)
	}
	after, _ := caps.List(ctx, store.ListOptions{})
	if len(after) != 1 || after[0].Spec.Default != "test" || !slices.Contains(after[0].Spec.Providers, "test") {
		t.Fatalf("after a second seed: %+v", after[0].Spec)
	}
	if after[0].Metadata.ResourceVersion != before[0].Metadata.ResourceVersion {
		t.Errorf("a second seed wrote the capability (version %d to %d)", before[0].Metadata.ResourceVersion, after[0].Metadata.ResourceVersion)
	}
	// New data reaches an old store.
	c := testCatalogue()
	c.Capabilities[0].Recommendation = "lighter"
	c.Capabilities[0].Providers[1].Summary = "B, now described"
	if err := registry.Seed(ctx, caps, provs, c); err != nil {
		t.Fatal(err)
	}
	after, _ = caps.List(ctx, store.ListOptions{})
	b, _ := newProviderRegistry(t, db).ByName(ctx, "b")
	if after[0].Spec.Recommendation != "lighter" || b.Spec.Summary != "B, now described" {
		t.Errorf("updated data not seeded: %q, %q", after[0].Spec.Recommendation, b.Spec.Summary)
	}
}

func TestSetDefault_RefusesWhatIsNotBuilt(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider)
	if err := registry.Seed(ctx, caps, provs, testCatalogue()); err != nil {
		t.Fatal(err)
	}
	reg := registry.NewCapabilityRegistry(caps).WithProviders(provs)
	for _, p := range []string{"b", "c"} {
		if err := reg.SetDefault(ctx, "identity", p); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("SetDefault(%s) = %v, want ErrValidation", p, err)
		}
	}
	if err := reg.SetDefault(ctx, "identity", "a"); err != nil {
		t.Errorf("SetDefault(a) = %v", err)
	}
}

// The cluster was made with it, so another choice would record what isn't so.
func TestSetDefault_RefusesWhatBootstrapChose(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](db, resource.KindCapability)
	provs := sqlite.NewStore[resource.ProviderSpec, resource.ProviderStatus](db, resource.KindProvider)
	c := testCatalogue()
	c.Capabilities[0].ChosenAt = resource.ChosenAtBootstrap
	c.Capabilities[0].Providers[1].Availability = resource.AvailabilityBuilt
	if err := registry.Seed(ctx, caps, provs, c); err != nil {
		t.Fatal(err)
	}
	reg := registry.NewCapabilityRegistry(caps).WithProviders(provs)
	if err := reg.SetDefault(ctx, "identity", "b"); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("SetDefault(b) = %v, want ErrValidation", err)
	}
	if err := reg.SetDefault(ctx, "identity", "a"); err != nil {
		t.Errorf("SetDefault(a), the one it has = %v", err)
	}
}
