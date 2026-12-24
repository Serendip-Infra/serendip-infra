// Package profiles holds Serendip's install data: the required
// capabilities, their providers and the deployment profiles
// (catalogue.json, spec 033). It's data, so products are named here and
// never in core/ (constitution 1); cmd/serendipd seeds it into the
// provider registry at every start.
package profiles

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/serendip-infra/serendip-infra/core/registry"
)

//go:embed catalogue.json
var catalogueJSON []byte

// Profile is a deployment profile as setup shows it.
type Profile struct {
	Name     string `json:"name"`
	MinNodes int    `json:"minNodes"`
	// MinControlPlanes is how many of the machines must run the
	// Kubernetes control plane for the summary to hold; zero is any.
	MinControlPlanes int    `json:"minControlPlanes,omitempty"`
	Summary          string `json:"summary"`
	// Lacks is what an install on this profile doesn't have, in plain
	// words (constitution 6).
	Lacks []string `json:"lacks"`
	// RecommendedPackages are the optional packages setup ticks when
	// they fit the machines.
	RecommendedPackages []string `json:"recommendedPackages"`
}

type data struct {
	Capabilities []struct {
		Name           string `json:"name"`
		Title          string `json:"title"`
		ChosenAt       string `json:"chosenAt"`
		Default        string `json:"default"`
		Recommendation string `json:"recommendation"`
		Providers      []struct {
			Name         string `json:"name"`
			Summary      string `json:"summary"`
			Availability string `json:"availability"`
			Reason       string `json:"reason"`
		} `json:"providers"`
	} `json:"capabilities"`
	Profiles []Profile `json:"profiles"`
}

// Catalogue is the required capabilities and their providers, checked.
// Every capability in the data is required: optional ones are packages
// (GET /v1/packages).
func Catalogue() (registry.Catalogue, error) {
	d, err := load()
	if err != nil {
		return registry.Catalogue{}, err
	}
	var c registry.Catalogue
	for _, dc := range d.Capabilities {
		cc := registry.CatalogueCapability{Name: dc.Name, Title: dc.Title, Default: dc.Default,
			Recommendation: dc.Recommendation, ChosenAt: dc.ChosenAt, Required: true}
		for _, p := range dc.Providers {
			cc.Providers = append(cc.Providers, registry.CatalogueProvider{Name: p.Name, Summary: p.Summary, Availability: p.Availability, Reason: p.Reason})
		}
		c.Capabilities = append(c.Capabilities, cc)
	}
	if err := c.Validate(); err != nil {
		return registry.Catalogue{}, fmt.Errorf("profiles: %w", err)
	}
	return c, nil
}

// Profiles are the deployment profiles, fewest machines first.
func Profiles() ([]Profile, error) {
	d, err := load()
	if err != nil {
		return nil, err
	}
	for i, p := range d.Profiles {
		if p.Name == "" || p.MinNodes < 1 || (i > 0 && p.MinNodes <= d.Profiles[i-1].MinNodes) {
			return nil, fmt.Errorf("profiles: profile %q: names are needed and minNodes must grow", p.Name)
		}
	}
	if len(d.Profiles) == 0 || d.Profiles[0].MinNodes != 1 {
		return nil, fmt.Errorf("profiles: the first profile must start at one machine")
	}
	return d.Profiles, nil
}

// ForNodes is the profile for n machines: the largest whose minimum n
// meets.
func ForNodes(ps []Profile, n int) Profile {
	out := ps[0]
	for _, p := range ps {
		if n >= p.MinNodes {
			out = p
		}
	}
	return out
}

func load() (data, error) {
	var d data
	if err := json.Unmarshal(catalogueJSON, &d); err != nil {
		return d, fmt.Errorf("profiles: catalogue.json: %w", err)
	}
	return d, nil
}
