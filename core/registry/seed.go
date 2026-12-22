package registry

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Catalogue is the capabilities and providers an install knows of: data
// kept outside core (profiles/), seeded into the registry at every start
// (spec 033 plan decision 6).
type Catalogue struct {
	Capabilities []CatalogueCapability
}

// CatalogueCapability is one capability, its recommended provider and the
// providers it can have.
type CatalogueCapability struct {
	Name, Title, Default, Recommendation, ChosenAt string
	Required                                       bool
	Providers                                      []CatalogueProvider
}

// CatalogueProvider is one provider for a capability.
type CatalogueProvider struct {
	Name, Summary, Availability, Reason string
}

// Validate checks the data on its own: names given and unique, each
// default a provider of its capability that can be chosen, and known
// availabilities and chosenAt values.
func (c Catalogue) Validate() error {
	seen := map[string]bool{}
	for _, capability := range c.Capabilities {
		if capability.Name == "" || seen[capability.Name] {
			return fmt.Errorf("%w: catalogue: capability %q is empty or listed twice", resource.ErrValidation, capability.Name)
		}
		seen[capability.Name] = true
		if capability.ChosenAt != resource.ChosenAtSetup && capability.ChosenAt != resource.ChosenAtBootstrap {
			return fmt.Errorf("%w: catalogue: capability %s: chosenAt %q", resource.ErrValidation, capability.Name, capability.ChosenAt)
		}
		def := false
		names := map[string]bool{}
		for _, p := range capability.Providers {
			if p.Name == "" || names[p.Name] {
				return fmt.Errorf("%w: catalogue: capability %s: provider %q is empty or listed twice", resource.ErrValidation, capability.Name, p.Name)
			}
			names[p.Name] = true
			switch p.Availability {
			case resource.AvailabilityBuilt, resource.AvailabilityPlanned:
			case resource.AvailabilityRejected:
				if p.Reason == "" {
					return fmt.Errorf("%w: catalogue: provider %s is rejected with no reason", resource.ErrValidation, p.Name)
				}
			default:
				return fmt.Errorf("%w: catalogue: provider %s: availability %q", resource.ErrValidation, p.Name, p.Availability)
			}
			def = def || (p.Name == capability.Default && p.Availability == resource.AvailabilityBuilt)
		}
		if !def {
			return fmt.Errorf("%w: catalogue: capability %s: its default %q isn't one of its built providers", resource.ErrValidation, capability.Name, capability.Default)
		}
	}
	return nil
}

// Seed writes the catalogue into the registry's stores, creating what's
// missing and bringing the rest up to date. It's idempotent: seeding the
// same catalogue twice changes nothing. A capability's default is the
// catalogue's only while none is set, since it's the install's choice.
// Providers registered for a capability through the API stay registered;
// one registered under a catalogue provider's name takes the catalogue's
// summary and availability, since the catalogue describes that name.
func Seed(ctx context.Context, caps store.Store[resource.CapabilitySpec, resource.CapabilityStatus],
	provs store.Store[resource.ProviderSpec, resource.ProviderStatus], c Catalogue) error {
	if err := c.Validate(); err != nil {
		return err
	}
	capReg, provReg := NewCapabilityRegistry(caps), NewProviderRegistry(provs)
	for _, cc := range c.Capabilities {
		for _, cp := range cc.Providers {
			if err := seedProvider(ctx, provs, provReg, cc.Name, cp); err != nil {
				return err
			}
		}
		existing, err := capReg.findByName(ctx, cc.Name)
		if errors.Is(err, store.ErrNotFound) {
			names := make([]string, len(cc.Providers))
			for i, p := range cc.Providers {
				names[i] = p.Name
			}
			_, err = caps.Create(ctx, resource.Capability{
				Metadata: resource.Metadata{Name: cc.Name, Kind: resource.KindCapability},
				Spec: resource.CapabilitySpec{Required: cc.Required, Providers: names, Default: cc.Default,
					Title: cc.Title, Recommendation: cc.Recommendation, ChosenAt: cc.ChosenAt},
			})
			if err != nil {
				return fmt.Errorf("registry: seed capability %s: %w", cc.Name, err)
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("registry: seed capability %s: %w", cc.Name, err)
		}
		want := existing.Spec
		want.Required, want.Title, want.Recommendation, want.ChosenAt = cc.Required, cc.Title, cc.Recommendation, cc.ChosenAt
		want.Providers = slices.Clone(existing.Spec.Providers)
		for _, p := range cc.Providers {
			if !slices.Contains(want.Providers, p.Name) {
				want.Providers = append(want.Providers, p.Name)
			}
		}
		if want.Default == "" {
			want.Default = cc.Default
		}
		if specEqual(want, existing.Spec) {
			continue
		}
		existing.Spec = want
		if _, err := caps.Update(ctx, existing); err != nil {
			return fmt.Errorf("registry: seed capability %s: %w", cc.Name, err)
		}
	}
	return nil
}

func seedProvider(ctx context.Context, provs store.Store[resource.ProviderSpec, resource.ProviderStatus], reg *ProviderRegistry, capability string, cp CatalogueProvider) error {
	existing, err := reg.ByName(ctx, cp.Name)
	if errors.Is(err, store.ErrNotFound) {
		_, err = provs.Create(ctx, resource.Provider{
			Metadata: resource.Metadata{Name: cp.Name, Kind: resource.KindProvider},
			Spec:     resource.ProviderSpec{Capabilities: []string{capability}, Summary: cp.Summary, Availability: cp.Availability, Reason: cp.Reason},
		})
		if err != nil {
			return fmt.Errorf("registry: seed provider %s: %w", cp.Name, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("registry: seed provider %s: %w", cp.Name, err)
	}
	want := existing.Spec
	want.Summary, want.Availability, want.Reason = cp.Summary, cp.Availability, cp.Reason
	want.Capabilities = slices.Clone(existing.Spec.Capabilities)
	if !slices.Contains(want.Capabilities, capability) {
		want.Capabilities = append(want.Capabilities, capability)
	}
	if want.Summary == existing.Spec.Summary && want.Availability == existing.Spec.Availability &&
		want.Reason == existing.Spec.Reason && slices.Equal(want.Capabilities, existing.Spec.Capabilities) {
		return nil
	}
	existing.Spec = want
	if _, err := provs.Update(ctx, existing); err != nil {
		return fmt.Errorf("registry: seed provider %s: %w", cp.Name, err)
	}
	return nil
}

func specEqual(a, b resource.CapabilitySpec) bool {
	return a.Required == b.Required && a.Default == b.Default && a.Title == b.Title && a.Recommendation == b.Recommendation &&
		a.ChosenAt == b.ChosenAt && slices.Equal(a.Providers, b.Providers)
}
