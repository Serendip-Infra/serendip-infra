package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// The wizard's options and its review (spec 033 plan decisions 6 and 7):
// the machine as the Compute provider reports it, the profile it's suited
// to, each required capability's providers from the registry, and the
// optional packages with whether each fits. Review checks a draft of the
// choices and writes nothing; confirm (T010) runs the same checks.

// SetupProfile is a deployment profile as setup shows it, from serendipd's
// install data.
type SetupProfile struct {
	Name     string `json:"name"`
	MinNodes int    `json:"minNodes"`
	// MinControlPlanes is how many machines must run the control plane
	// for Summary to hold; zero is any.
	MinControlPlanes int      `json:"minControlPlanes,omitempty"`
	Summary          string   `json:"summary"`
	Lacks            []string `json:"lacks"`
	// RecommendedPackages start ticked when they fit.
	RecommendedPackages []string `json:"recommendedPackages,omitempty"`
}

// SetupSources is what the setup routes read from serendipd. Each func is
// optional: a nil one is named in the answer as unknown, never guessed.
type SetupSources struct {
	// Nodes are the cluster's machines, through the Compute provider.
	Nodes func(ctx context.Context) ([]reconcile.ClusterNode, error)
	// Found names, for each capability chosen before Serendip started
	// (CapabilitySpec.ChosenAt "bootstrap"), the provider found.
	Found func(ctx context.Context) (map[string]string, error)
	// Profiles, fewest machines first; the first starts at one.
	Profiles []SetupProfile
	// PlatformMiB is the always-on platform's measured idle memory on its
	// first machine; PerNodeMiB what each further machine adds.
	PlatformMiB int
	PerNodeMiB  int
}

// WithSetupSources gives the setup routes the machine and the install data.
func WithSetupSources(s SetupSources) ServerOption {
	return func(o *serverOptions) { o.setupSources = s }
}

// SetupNode is one machine as the wizard shows it. Zero is unknown.
type SetupNode struct {
	Name              string `json:"name"`
	Ready             bool   `json:"ready"`
	ControlPlane      bool   `json:"controlPlane"`
	CPUMillicores     int64  `json:"cpuMillicores"`
	MemoryMiB         int64  `json:"memoryMiB"`
	AllocatableMiB    int64  `json:"allocatableMiB"`
	DiskGiB           int64  `json:"diskGiB"`
	OS                string `json:"os,omitempty"`
	Kernel            string `json:"kernel,omitempty"`
	Arch              string `json:"arch,omitempty"`
	KubernetesVersion string `json:"kubernetesVersion,omitempty"`
}

// SetupMachine is what Serendip found.
type SetupMachine struct {
	Nodes []SetupNode `json:"nodes"`
	// NodesError says the machines couldn't be read.
	NodesError string `json:"nodesError,omitempty"`
	// Profile is the one recommended for this many machines.
	Profile *SetupProfile `json:"profile,omitempty"`
	// Notes say where these machines fall short of the profile's summary,
	// such as too few of them running the control plane.
	Notes []string `json:"notes,omitempty"`
}

// SetupProviderOption is one provider a capability can have.
type SetupProviderOption struct {
	Name         string `json:"name"`
	Summary      string `json:"summary,omitempty"`
	Availability string `json:"availability"`
	// Reason, for a rejected provider, says why.
	Reason      string `json:"reason,omitempty"`
	Choosable   bool   `json:"choosable"`
	Recommended bool   `json:"recommended"`
}

// SetupCapabilityOption is a required capability and its choices.
type SetupCapabilityOption struct {
	Name           string `json:"name"`
	Title          string `json:"title,omitempty"`
	ChosenAt       string `json:"chosenAt"`
	Default        string `json:"default"`
	Recommendation string `json:"recommendation,omitempty"`
	// Found, for a capability chosen at bootstrap, is the provider in use,
	// and FoundError why it couldn't be told; Change says how to change it.
	Found      string                `json:"found,omitempty"`
	FoundError string                `json:"foundError,omitempty"`
	Change     string                `json:"change,omitempty"`
	Providers  []SetupProviderOption `json:"providers"`
}

// SetupPackageOption is an optional package and its fit.
type SetupPackageOption struct {
	Name         string              `json:"name"`
	Capability   string              `json:"capability"`
	Description  string              `json:"description,omitempty"`
	Requirements any                 `json:"requirements"`
	Recommended  bool                `json:"recommended"`
	Fit          topology.PackageFit `json:"fit"`
}

// SetupOptions is GET /v1/setup/options' answer.
type SetupOptions struct {
	Machine      SetupMachine            `json:"machine"`
	Capabilities []SetupCapabilityOption `json:"capabilities"`
	Packages     []SetupPackageOption    `json:"packages"`
	// Fit is the platform with the packages that start ticked: an estimate
	// from costs measured on reference hardware.
	Fit topology.Fit `json:"fit"`
	// HTTPS is the domain and certificates page's choices (spec 034).
	HTTPS SetupHTTPSOptions `json:"https"`
}

// changeAtBootstrap is how to change a capability chosen before Serendip.
const changeAtBootstrap = "chosen when the machine was installed (serendip-agent bootstrap); changing it is a reinstall"

// setupFacts is what options and review both read.
type setupFacts struct {
	machine  SetupMachine
	machines topology.Machines
	caps     []SetupCapabilityOption
	packages []SetupPackageOption
	costs    []topology.PackageCost
	// https checks the HTTPS choice (spec 034), as of now.
	https *reconcile.HTTPSSettings
	now   time.Time
}

func (h *setupHandler) facts(ctx context.Context) (setupFacts, error) {
	f := setupFacts{https: h.https.o.Settings, now: h.now().UTC()}
	src := h.sources
	nodes, err := []reconcile.ClusterNode(nil), errors.New("the Compute provider isn't set up")
	if src.Nodes != nil {
		nodes, err = src.Nodes(ctx)
	}
	f.machine.Nodes = []SetupNode{}
	var allocatable, largest int64
	unknown := len(nodes) == 0
	if err != nil {
		// The provider's error can name the API server: logged, not answered.
		log.Printf("api: setup: read the machines: %v", err)
		f.machine.NodesError = "the cluster didn't answer; serendipd's log has why"
	}
	for _, n := range nodes {
		f.machine.Nodes = append(f.machine.Nodes, SetupNode{Name: n.Name, Ready: n.Ready, ControlPlane: n.ControlPlane,
			CPUMillicores: n.CPUMillicores, MemoryMiB: n.MemoryCapacity >> 20, AllocatableMiB: n.AllocatableMemory >> 20,
			DiskGiB: n.DiskCapacity >> 30, OS: n.OS, Kernel: n.Kernel, Arch: n.Arch, KubernetesVersion: n.Version})
		// One machine's memory unknown: the total isn't known.
		unknown = unknown || n.AllocatableMemory <= 0
		allocatable += n.AllocatableMemory
		largest = max(largest, n.AllocatableMemory)
	}
	if unknown {
		allocatable, largest = 0, 0
	}
	f.machines = topology.Machines{Nodes: len(nodes), AllocatableMiB: int(allocatable >> 20), LargestMiB: int(largest >> 20),
		PlatformMiB: src.PlatformMiB, PerNodeMiB: src.PerNodeMiB}
	var recommended []string
	if p, ok := profileFor(src.Profiles, len(nodes)); ok {
		f.machine.Profile = &p
		recommended = p.RecommendedPackages
		if note := controlPlaneNote(p, f.machine.Nodes); note != "" {
			f.machine.Notes = append(f.machine.Notes, note)
		}
	}

	if f.caps, err = h.capabilityOptions(ctx); err != nil {
		return f, err
	}

	names := make([]string, 0, len(h.packages))
	for name := range h.packages {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		p := h.packages[name]
		c := topology.PackageCost{Name: name, Measured: p.Requirements != nil, Recommended: slices.Contains(recommended, name)}
		if p.Requirements != nil {
			c.IdleMiB = p.Requirements.IdleMemoryMiB
		}
		if err := p.Offered(ctx); err != nil {
			c.Refused = err.Error()
		}
		f.costs = append(f.costs, c)
		var req any
		if p.Requirements != nil {
			req = p.Requirements
		}
		f.packages = append(f.packages, SetupPackageOption{Name: name, Capability: p.Capability, Description: p.Description,
			Requirements: req, Recommended: c.Recommended})
	}
	for i, fit := range topology.PackageFits(f.machines, f.costs) {
		f.packages[i].Fit = fit
	}
	return f, nil
}

// controlPlaneNote says when fewer machines run the control plane than the
// profile's summary needs (T017: one K3s server and two agents read as
// small-3, whose control plane survives a machine's loss only with three
// servers). Empty when there are enough, or the profile names no minimum.
func controlPlaneNote(p SetupProfile, nodes []SetupNode) string {
	if p.MinControlPlanes == 0 {
		return ""
	}
	n := 0
	for _, x := range nodes {
		if x.ControlPlane {
			n++
		}
	}
	if n >= p.MinControlPlanes {
		return ""
	}
	runs := "run"
	if n == 1 {
		runs = "runs"
	}
	return fmt.Sprintf("Only %d of these machines %s the Kubernetes control plane, so it doesn't survive a machine's loss yet: %s needs %d.",
		n, runs, p.Name, p.MinControlPlanes)
}

// profileFor is the profile for n machines: the largest whose minimum n
// meets. None when there are no profiles or no machines.
func profileFor(ps []SetupProfile, n int) (SetupProfile, bool) {
	var out SetupProfile
	found := false
	for _, p := range ps {
		if n >= p.MinNodes {
			out, found = p, true
		}
	}
	return out, found
}

// capabilityOptions are the required capabilities and their providers, from
// the registry: a provider registered later is an option with no change
// here (criterion 6).
func (h *setupHandler) capabilityOptions(ctx context.Context) ([]SetupCapabilityOption, error) {
	caps, err := h.caps.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	provs, err := h.provs.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	byName := make(map[string]resource.ProviderSpec, len(provs))
	for _, p := range provs {
		byName[p.Metadata.Name] = p.Spec
	}
	var found map[string]string
	var foundErr error
	if h.sources.Found != nil {
		found, foundErr = h.sources.Found(ctx)
		if foundErr != nil {
			log.Printf("api: setup: read what bootstrap chose: %v", foundErr)
		}
	} else {
		foundErr = errors.New("it can't be read here")
	}
	out := []SetupCapabilityOption{}
	for _, c := range caps {
		if !c.Spec.Required {
			continue
		}
		o := SetupCapabilityOption{Name: c.Metadata.Name, Title: c.Spec.Title, ChosenAt: c.Spec.ChosenAt,
			Default: c.Spec.Default, Recommendation: c.Spec.Recommendation, Providers: []SetupProviderOption{}}
		if o.ChosenAt == "" {
			o.ChosenAt = resource.ChosenAtSetup
		}
		if o.ChosenAt == resource.ChosenAtBootstrap {
			o.Change = changeAtBootstrap
			switch {
			case foundErr != nil:
				o.FoundError = "it couldn't be read; serendipd's log has why"
			case found[o.Name] == "":
				o.FoundError = "it couldn't be told"
			default:
				o.Found = found[o.Name]
			}
		}
		for _, name := range c.Spec.Providers {
			spec, ok := byName[name]
			av := spec.Availability
			if !ok || av == "" {
				av = resource.AvailabilityBuilt
			}
			o.Providers = append(o.Providers, SetupProviderOption{Name: name, Summary: spec.Summary, Availability: av,
				Reason: spec.Reason, Choosable: spec.Choosable(), Recommended: name == c.Spec.Default})
		}
		out = append(out, o)
	}
	return out, nil
}

func (h *setupHandler) options(w http.ResponseWriter, r *http.Request) {
	f, err := h.facts(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	var ticked []string
	for _, p := range f.packages {
		if p.Fit.Ticked {
			ticked = append(ticked, p.Name)
		}
	}
	writeJSON(w, http.StatusOK, SetupOptions{Machine: f.machine, Capabilities: f.caps, Packages: f.packages,
		Fit: topology.Check(f.machines, f.costs, ticked), HTTPS: h.httpsOptions(r)})
}

// SetupDraft is the wizard's choices, as review and confirm take them.
type SetupDraft struct {
	// Providers maps a capability to its chosen provider; one left out
	// keeps its default (or, chosen at bootstrap, what was found).
	Providers map[string]string `json:"providers"`
	// Packages are the optional packages chosen, by name.
	Packages []string   `json:"packages"`
	Admin    SetupAdmin `json:"admin"`
	// HTTPS is the domain and certificate source (spec 034); nil keeps
	// localhost.
	HTTPS *SetupHTTPS `json:"https,omitempty"`
}

// SetupAdmin is the first administrator: a username ("" is admin) and
// either a password or Generate.
type SetupAdmin struct {
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	Generate bool   `json:"generate,omitempty"`
}

// SetupFailure is one check a draft fails: the field and why.
type SetupFailure struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// SetupReview is POST /v1/setup/review's answer. It never holds a password.
type SetupReview struct {
	OK      bool                  `json:"ok"`
	Choices resource.SetupChoices `json:"choices"`
	// Password is "chosen" or "generated": never the password.
	Password string         `json:"password,omitempty"`
	Fit      topology.Fit   `json:"fit"`
	Failures []SetupFailure `json:"failures"`
}

// review checks a draft against the facts: every capability's provider is
// registered and built (and, chosen at bootstrap, the one found), every
// package exists and can be installed here, together they fit, and the
// first administrator follows the rules (criteria 5, 7, 9).
func review(f setupFacts, d SetupDraft) SetupReview {
	out := SetupReview{Failures: []SetupFailure{}, Choices: resource.SetupChoices{Providers: map[string]string{}}}
	fail := func(field, format string, args ...any) {
		out.Failures = append(out.Failures, SetupFailure{Field: field, Reason: fmt.Sprintf(format, args...)})
	}
	if f.machine.Profile != nil {
		out.Choices.Profile = f.machine.Profile.Name
	}
	if f.machine.NodesError != "" {
		fail("machine", "%s", f.machine.NodesError)
	}

	known := map[string]SetupCapabilityOption{}
	for _, c := range f.caps {
		known[c.Name] = c
	}
	for _, name := range sortedKeys(d.Providers) {
		if _, ok := known[name]; !ok {
			fail("providers."+name, "there's no required capability %q", name)
		}
	}
	for _, c := range f.caps {
		field := "providers." + c.Name
		chosen, set := d.Providers[c.Name]
		if c.ChosenAt == resource.ChosenAtBootstrap {
			// Only what was found is recorded: one that can't be told is
			// left out, never guessed as the default.
			switch {
			case set && c.Found == "":
				fail(field, "it's %s, and what's in use can't be told", c.Change)
			case set && chosen != c.Found:
				fail(field, "%s is in use: %s", c.Found, c.Change)
			case c.Found != "":
				out.Choices.Providers[c.Name] = c.Found
			}
			continue
		}
		if !set {
			chosen = c.Default
		}
		i := slices.IndexFunc(c.Providers, func(p SetupProviderOption) bool { return p.Name == chosen })
		switch {
		case i < 0:
			fail(field, "%q isn't a provider of %s", chosen, c.Name)
		case !c.Providers[i].Choosable:
			fail(field, "%s is %s, not built: it isn't available in this version", chosen, c.Providers[i].Availability)
		default:
			out.Choices.Providers[c.Name] = chosen
		}
	}

	var chosen []string
	for i, name := range d.Packages {
		field := fmt.Sprintf("packages[%d]", i)
		j := slices.IndexFunc(f.packages, func(p SetupPackageOption) bool { return p.Name == name })
		switch {
		case j < 0:
			fail(field, "there's no package %q", name)
		case slices.Contains(chosen, name):
			fail(field, "%s is chosen twice", name)
		case !f.packages[j].Fit.Tickable:
			fail(field, "%s can't be installed here: %s", name, f.packages[j].Fit.Reason)
			chosen = append(chosen, name)
		default:
			chosen = append(chosen, name)
		}
	}
	out.Choices.Packages = chosen
	out.Fit = topology.Check(f.machines, f.costs, chosen)
	if !out.Fit.Fits && f.machine.NodesError == "" {
		fail("packages", "what's chosen leaves %d MiB for apps, %d MiB less than the %d MiB kept for them: untick a package",
			out.Fit.AppsMiB, out.Fit.ShortMiB, out.Fit.HeadroomMiB)
	}

	out.Choices.AdminUsername = d.Admin.Username
	if out.Choices.AdminUsername == "" {
		out.Choices.AdminUsername = identity.DefaultAdminUsername
	}
	if err := identity.ValidateAdminUsername(out.Choices.AdminUsername); err != nil {
		fail("admin.username", "%s", firstAdminReason(err))
	}
	switch {
	case d.Admin.Generate && d.Admin.Password != "":
		fail("admin.password", "give a password or ask for one to be generated, not both")
	case d.Admin.Generate:
		out.Password = "generated"
	case d.Admin.Password == "":
		fail("admin.password", "give a password of at least %d characters, or ask for one to be generated", identity.AdminPasswordMin)
	default:
		if err := identity.ValidateAdminPassword([]byte(d.Admin.Password)); err != nil {
			fail("admin.password", "%s", firstAdminReason(err))
		} else {
			out.Password = "chosen"
		}
	}
	reviewHTTPS(f, d.HTTPS, &out)
	out.OK = len(out.Failures) == 0
	return out
}

// firstAdminReason is a rule's error without its sentinel's prefix.
func firstAdminReason(err error) string {
	return strings.TrimPrefix(err.Error(), identity.ErrInvalidFirstAdmin.Error()+": ")
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (h *setupHandler) review(w http.ResponseWriter, r *http.Request) {
	var d SetupDraft
	if !decodeBody(w, r, &d) {
		return
	}
	f, err := h.facts(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, review(f, d))
}
