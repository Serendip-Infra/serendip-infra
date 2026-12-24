package topology

import (
	"fmt"
	"slices"
)

// The fit (spec 033 plan decision 7): what a new install will use of its
// machines' memory, and which optional packages it can take. The machines'
// memory left for pods, less the platform's measured idle cost and the
// ticked packages' idle costs, must leave AppHeadroomMiB for apps. Costs
// are idle costs measured on reference hardware (core/provider's
// Requirements), so the fit is an estimate, and says so.

// AppHeadroomMiB is the memory a new install keeps free for apps.
const AppHeadroomMiB = 1024

// Machines is the memory a fit is decided against.
type Machines struct {
	// Nodes is how many machines there are.
	Nodes int
	// AllocatableMiB is the memory left for pods on every machine, added
	// up. Zero means it couldn't be read: nothing fits.
	AllocatableMiB int
	// LargestMiB is the most memory left for pods on one machine: a
	// package's pods run on one, so it must fit there too.
	LargestMiB int
	// PlatformMiB is the always-on platform's idle cost, once;
	// PerNodeMiB is what each machine past the first adds (its own
	// cluster software).
	PlatformMiB int
	PerNodeMiB  int
}

// Platform is the always-on platform's idle cost on these machines.
func (m Machines) Platform() int { return m.PlatformMiB + max(m.Nodes-1, 0)*m.PerNodeMiB }

// FreeMiB is what's left for packages once the platform and the apps'
// headroom are kept: negative when the platform alone doesn't fit.
func (m Machines) FreeMiB() int { return m.AllocatableMiB - m.Platform() - AppHeadroomMiB }

// PackageCost is an optional package as the fit sees it.
type PackageCost struct {
	Name string
	// IdleMiB is its measured idle cost; Measured false when it has none.
	IdleMiB  int
	Measured bool
	// Refused, when set, is why it can't be installed whatever the memory:
	// not in this build, or the machines lack what it needs (three nodes
	// for replicated storage, a GPU).
	Refused string
	// Recommended: ticked by default when it fits.
	Recommended bool
}

// PackageFit is one package's fit, alone, after the platform.
type PackageFit struct {
	Name string `json:"name"`
	// Tickable is whether it can be chosen; Reason says why not.
	Tickable bool   `json:"tickable"`
	Reason   string `json:"reason,omitempty"`
	// ShortMiB is how much memory it lacks, when that's why.
	ShortMiB int `json:"shortMiB,omitempty"`
	// Ticked is whether setup ticks it to start with.
	Ticked bool `json:"ticked"`
}

// Fit is a set of choices against the machines.
type Fit struct {
	// Estimate is always true: the costs are idle figures measured on
	// reference hardware, not a promise.
	Estimate       bool `json:"estimate"`
	AllocatableMiB int  `json:"allocatableMiB"`
	PlatformMiB    int  `json:"platformMiB"`
	PackagesMiB    int  `json:"packagesMiB"`
	// AppsMiB is what's left for apps; HeadroomMiB what must be.
	AppsMiB     int `json:"appsMiB"`
	HeadroomMiB int `json:"headroomMiB"`
	// Fits is AppsMiB >= HeadroomMiB; ShortMiB is by how much it misses.
	Fits     bool `json:"fits"`
	ShortMiB int  `json:"shortMiB,omitempty"`
}

// PackageFits is each package's fit taken alone, and which start ticked:
// the recommended ones, in the order given, while together they fit.
func PackageFits(m Machines, cs []PackageCost) []PackageFit {
	out := make([]PackageFit, 0, len(cs))
	used := 0
	for _, c := range cs {
		f := PackageFit{Name: c.Name}
		switch {
		case c.Refused != "":
			f.Reason = c.Refused
		case !c.Measured:
			f.Reason = "its cost isn't measured yet, so it can't be installed"
		case m.AllocatableMiB <= 0:
			f.Reason = "the machines' memory can't be read"
		default:
			if short := c.IdleMiB - m.FreeMiB(); short > 0 {
				f.ShortMiB = short
				f.Reason = fmt.Sprintf("it needs %d MiB more memory than the machines have free (it uses %d MiB idle; %d MiB is kept for apps)", short, c.IdleMiB, AppHeadroomMiB)
			} else if short := c.IdleMiB - (m.LargestMiB - AppHeadroomMiB); m.Nodes > 1 && short > 0 {
				f.ShortMiB = short
				f.Reason = fmt.Sprintf("it needs %d MiB more memory than the largest machine has (it uses %d MiB idle, on one machine; %d MiB is kept for apps)", short, c.IdleMiB, AppHeadroomMiB)
			} else {
				f.Tickable = true
				if c.Recommended && used+c.IdleMiB <= m.FreeMiB() {
					f.Ticked = true
					used += c.IdleMiB
				}
			}
		}
		out = append(out, f)
	}
	return out
}

// Check is the fit of the platform with the chosen packages, by name. An
// unknown name counts nothing: the caller refuses it.
func Check(m Machines, cs []PackageCost, chosen []string) Fit {
	f := Fit{Estimate: true, AllocatableMiB: m.AllocatableMiB, PlatformMiB: m.Platform(), HeadroomMiB: AppHeadroomMiB}
	for _, c := range cs {
		if slices.Contains(chosen, c.Name) {
			f.PackagesMiB += c.IdleMiB
		}
	}
	f.AppsMiB = f.AllocatableMiB - f.PlatformMiB - f.PackagesMiB
	f.Fits = m.AllocatableMiB > 0 && f.AppsMiB >= f.HeadroomMiB
	if !f.Fits {
		f.ShortMiB = max(f.HeadroomMiB-f.AppsMiB, 0)
	}
	return f
}
