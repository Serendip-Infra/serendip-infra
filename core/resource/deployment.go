package resource

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// KindDeployment is one Component, running in one Environment
// (specs/020-openchoreo-console-features plan.md decision 2). It's owned by
// the Environment, so that Environment's scope governs who may deploy
// there, and it depends on the Component it runs. Deploying, promoting and
// rolling back are writes of a Deployment; undeploying is its delete, and
// so goes through an Approval (spec 019).
const KindDeployment Kind = "Deployment"

// DeploymentSpec is what should run in the owning Environment.
type DeploymentSpec struct {
	// Component is the ID of the Component to run.
	Component string `json:"component"`
	// Release is the release to run, as the platform names it. Empty means
	// the Component's latest release.
	Release string `json:"release,omitempty"`
	// Overrides are this Environment's own settings. Promoting a release
	// into another Environment never carries them over.
	Overrides DeploymentOverrides `json:"overrides,omitzero"`
	// Identity gives the Deployment an identity of its own (spec 036): a
	// workload principal that role assignments can name, and credentials
	// its pods use with the Secrets capability. nil or None means none.
	// Azure: a system-assigned managed identity, one per app and slot.
	Identity *DeploymentIdentity `json:"identity,omitempty"`
}

// IdentityType is the kind of identity a Deployment has. Azure's values:
// a user-assigned identity is a later spec (spec 036, Out).
type IdentityType string

const (
	IdentityNone           IdentityType = "None"
	IdentitySystemAssigned IdentityType = "SystemAssigned"
)

// DeploymentIdentity is the identity setting.
type DeploymentIdentity struct {
	Type IdentityType `json:"type"`
}

// IdentityOn reports whether s asks for an identity.
func (s DeploymentSpec) IdentityOn() bool {
	return s.Identity != nil && s.Identity.Type == IdentitySystemAssigned
}

// DeploymentIdentityStatus is the identity Serendip made. PrincipalID is
// the workload principal's ID, set by the server in the same write that
// turns the identity on, and kept after it's turned off until the
// reconciler has removed everything the identity had (spec 036 plan
// decisions 1 and 8). Turning it on again makes a new ID.
type DeploymentIdentityStatus struct {
	PrincipalID string `json:"principalId,omitempty"`
	// PlatformIdentity is the platform's name for who the pods run as
	// (for example a service account), shown for operators. Opaque.
	PlatformIdentity string `json:"platformIdentity,omitempty"`
	// AccessVersion is a hash of the grants the Secrets capability was
	// last given: metadata only.
	AccessVersion string `json:"accessVersion,omitempty"`
}

// SecretFilesStatus is about the Deployment's secret files.
type SecretFilesStatus struct {
	// ValueChangedAt is when a value of a Secret the files name last
	// changed; files refresh within the secret-files package's bound.
	ValueChangedAt *time.Time `json:"valueChangedAt,omitempty"`
}

// DeploymentOverrides is what differs in one Environment for the same
// release.
type DeploymentOverrides struct {
	// Env sets or replaces environment variables.
	Env map[string]string `json:"env,omitempty"`
	// Config is the per-environment configuration the Component's type
	// allows, such as replicas or resource limits. The platform's schema
	// for it decides what's valid.
	Config map[string]any `json:"config,omitempty"`
	// Traits holds per-environment settings of the Component's traits, by
	// trait instance name, each validated against its trait's schema.
	Traits map[string]map[string]any `json:"traits,omitempty"`
	// SecretEnv sets or replaces secret variables for this Environment
	// (spec 026), by variable name.
	SecretEnv []ComponentSecretEnv `json:"secretEnv,omitempty"`
	// SecretFiles replaces or adds secret files for this Environment, by
	// name, and may move their directory (spec 036).
	SecretFiles *SecretFiles `json:"secretFiles,omitempty"`
	// Volumes sets this Environment's own size for volumes the Component
	// declares, by name (spec 032).
	Volumes []VolumeOverride `json:"volumes,omitempty"`
}

// DeploymentStatus is what the platform reports for the Deployment.
type DeploymentStatus struct {
	Status
	// Release is the release actually running, or the last one that did
	// while another is being rolled out.
	Release string `json:"release,omitempty"`
	// RollingOut is the release the platform was given that hasn't run here
	// yet (spec 035): on its way, or failing to start. Empty once Release
	// is what was asked for.
	RollingOut string `json:"rollingOut,omitempty"`
	// ReleasedAt is when it started running here (spec 035); nil for one
	// that ran before this was recorded.
	ReleasedAt *time.Time                `json:"releasedAt,omitempty"`
	Endpoints  []ComponentEndpointStatus `json:"endpoints,omitempty"`
	// History is the releases this Deployment ran before, newest first, at
	// most MaxDeploymentHistory: what it may roll back to.
	History []string `json:"history,omitempty"`
	// SecretEnvVersion is the version of the secret variables the
	// workload was last given (resource.SecretEnvVersion): metadata only,
	// never a value. Empty without secret variables.
	SecretEnvVersion string `json:"secretEnvVersion,omitempty"`
	// Identity is the identity Serendip made (spec 036); nil without one.
	Identity    *DeploymentIdentityStatus `json:"identity,omitempty"`
	SecretFiles *SecretFilesStatus        `json:"secretFiles,omitempty"`
	// Stop is set while a backup has the app stopped (spec 032).
	Stop *DeploymentStop `json:"stop,omitempty"`
	// StartingSince is set from the app's start after a backup until it
	// serves again, or has taken too long to.
	StartingSince *time.Time `json:"startingSince,omitempty"`
}

// MaxDeploymentHistory bounds DeploymentStatus.History.
const MaxDeploymentHistory = 10

// RecordRelease returns history with previous added in front (when it's a
// real change), deduplicated and bounded.
func RecordRelease(history []string, previous, current string) []string {
	if previous == "" || previous == current {
		return history
	}
	out := []string{previous}
	for _, r := range history {
		if r != previous && r != current && len(out) < MaxDeploymentHistory {
			out = append(out, r)
		}
	}
	return out
}

// ErrPipeline is a release that may not run in an Environment: it hasn't
// come along the Project's pipeline.
var ErrPipeline = fmt.Errorf("%w: pipeline", ErrValidation)

// AdmitRelease decides whether release may run in env, for one Component,
// under the Project's pipeline (plan 020 decision 2; the platform doesn't
// enforce it). running is the release each Environment runs now (by
// Environment ID); history is what env itself ran before.
//   - Without a pipeline, anything goes.
//   - In the first Environment, anything goes: releases enter there.
//   - Elsewhere, "latest" (an empty release) is refused, and a release must
//     run now in an Environment that promotes to env, or be one env ran
//     before (a rollback).
func AdmitRelease(p Pipeline, env, release string, running map[string]string, history []string) error {
	if len(p.Paths) == 0 {
		return nil
	}
	if !slices.Contains(p.Environments(), env) {
		return fmt.Errorf("%w: this Environment isn't in the Project's pipeline", ErrPipeline)
	}
	if env == p.First() {
		return nil
	}
	if release == "" {
		return fmt.Errorf("%w: a new release enters at the pipeline's first Environment (%s); name the release to promote", ErrPipeline, p.First())
	}
	if slices.Contains(history, release) {
		return nil
	}
	var from []string
	for _, path := range p.Paths {
		if slices.Contains(path.To, env) {
			from = append(from, path.From)
			if running[path.From] == release {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: release %s isn't running in an Environment that promotes here (%s), and this Environment hasn't run it before", ErrPipeline, release, strings.Join(from, ", "))
}

type Deployment = Resource[DeploymentSpec, DeploymentStatus]

// DeploymentRelationships lists the depends-on edges a Deployment declares:
// to its Component, and to each Secret its overrides' secret variables
// name (spec 026). They're derived from its spec so the graph's dependents
// and blast radius include it.
func DeploymentRelationships(spec DeploymentSpec) []Relationship {
	return secretEdges([]Relationship{{Type: EdgeDependsOn, TargetKind: KindComponent, TargetID: spec.Component}}, spec.Overrides.SecretEnv, spec.Overrides.SecretFiles)
}

// GoesWithDependency lists the depends-on edges a delete follows as if
// they were owns edges: a Deployment is deleted with its Component (bug
// #402, RP-095). Without it a Component's delete left its Deployments
// behind, waiting for a Component that's gone, because they're owned by
// their Environment. A Component's Volumes go with it the same way
// (spec 032). It returns the kinds that go with a resource of kind
// target.
func GoesWithDependency(target Kind) []Kind {
	if target == KindComponent {
		return []Kind{KindDeployment, KindVolume}
	}
	return nil
}

// Limits on a Deployment's overrides.
const (
	maxReleaseNameLen  = 253
	maxEnvVars         = 128
	maxEnvValueLen     = 32 << 10
	maxOverridesJSON   = 64 << 10
	maxTraitInstanceLn = 63
)

var (
	// releaseNameRE is a DNS-subdomain-style name, which is how platforms
	// name releases.
	releaseNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	envNameRE     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	dnsLabelRE    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
)

// ValidateDeploymentSpec checks a Deployment's own fields. Whether the
// Component exists, may run in the Environment, and whether Config and
// Traits fit their schemas is decided where those are known.
func ValidateDeploymentSpec(s DeploymentSpec) error {
	if s.Component == "" || !idRE.MatchString(s.Component) || s.Component == "." || s.Component == ".." {
		return fmt.Errorf("%w: component: a Component ID is required", ErrValidation)
	}
	if s.Release != "" && (len(s.Release) > maxReleaseNameLen || !releaseNameRE.MatchString(s.Release)) {
		return fmt.Errorf("%w: release %q: lower-case letters, digits, '-' and '.', at most %d", ErrValidation, s.Release, maxReleaseNameLen)
	}
	o := s.Overrides
	if len(o.Env) > maxEnvVars {
		return fmt.Errorf("%w: overrides.env: at most %d variables", ErrValidation, maxEnvVars)
	}
	for k, v := range o.Env {
		if !envNameRE.MatchString(k) {
			return fmt.Errorf("%w: overrides.env: %q isn't a variable name", ErrValidation, k)
		}
		if len(v) > maxEnvValueLen {
			return fmt.Errorf("%w: overrides.env.%s: at most %d bytes", ErrValidation, k, maxEnvValueLen)
		}
	}
	if err := validateOverridesSecretEnv(o); err != nil {
		return err
	}
	if err := ValidateSecretFiles("overrides.secretFiles", o.SecretFiles); err != nil {
		return err
	}
	if err := validateVolumeOverrides(o.Volumes); err != nil {
		return err
	}
	if id := s.Identity; id != nil && id.Type != IdentityNone && id.Type != IdentitySystemAssigned {
		return fmt.Errorf("%w: identity.type %q: must be SystemAssigned or None", ErrValidation, id.Type)
	}
	for name := range o.Traits {
		if len(name) > maxTraitInstanceLn || !dnsLabelRE.MatchString(name) {
			return fmt.Errorf("%w: overrides.traits: %q isn't a trait instance name", ErrValidation, name)
		}
	}
	if b, err := json.Marshal(o); err != nil || len(b) > maxOverridesJSON {
		return fmt.Errorf("%w: overrides: at most %d bytes of JSON", ErrValidation, maxOverridesJSON)
	}
	return nil
}

// Pipeline is the order a Project's releases move through its
// Environments: each path promotes from one Environment to others. A
// Project without one has a single stage. The platform does no such check,
// so Serendip enforces it (plan.md decision 2).
type Pipeline struct {
	Paths []PromotionPath `json:"paths,omitempty"`
}

// PromotionPath allows promoting from one Environment to each of To, by
// Environment ID.
type PromotionPath struct {
	From string   `json:"from"`
	To   []string `json:"to"`
}

// Environments lists every Environment the pipeline names, in the order
// versions move: the first, then each with what it leads to right after it,
// and none before all that lead to it. Those in a loop, which
// ValidatePipeline refuses, come last.
func (p Pipeline) Environments() []string {
	var named, out []string
	add := func(id string) {
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	for _, path := range p.Paths {
		add(path.From)
		for _, t := range path.To {
			add(t)
		}
	}
	var visit func(id string)
	visit = func(id string) {
		if slices.Contains(out, id) {
			return
		}
		for _, path := range p.Paths {
			if slices.Contains(path.To, id) && !slices.Contains(out, path.From) {
				return // the last that leads to it comes back here
			}
		}
		out = append(out, id)
		for _, path := range p.Paths {
			if path.From == id {
				for _, t := range path.To {
					visit(t)
				}
			}
		}
	}
	for _, id := range named {
		if !p.targeted(id) {
			visit(id)
		}
	}
	for _, id := range named {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// First is the Environment a new release enters, the one no path promotes
// into; "" for an empty pipeline. ValidatePipeline ensures there's exactly
// one.
func (p Pipeline) First() string {
	for _, id := range p.Environments() {
		if !p.targeted(id) {
			return id
		}
	}
	return ""
}

// Last is the pipeline's last stage among existing: of the Environments
// that promote nowhere, the one the most promotions away from the first, and
// of several the last in Environments' order. It's the delivery
// insights' default Environment (spec 030 item 10). "" when none of the
// pipeline's final stages exists, or for an empty pipeline.
func (p Pipeline) Last(existing []string) string {
	promotes := map[string]bool{}
	for _, path := range p.Paths {
		if len(path.To) > 0 {
			promotes[path.From] = true
		}
	}
	last, steps := "", map[string]int{}
	for _, id := range p.Environments() {
		for _, path := range p.Paths {
			if path.From == id {
				for _, t := range path.To {
					steps[t] = max(steps[t], steps[id]+1)
				}
			}
		}
		if !promotes[id] && slices.Contains(existing, id) && (last == "" || steps[id] >= steps[last]) {
			last = id
		}
	}
	return last
}

// Without is p with the Environment id taken out: what promoted into it now
// promotes to what it promoted to. When SplitBy(id), the first of those left
// starts the order and leads to the others: valid, but nobody chose it, so a
// delete is refused before it comes to that.
func (p Pipeline) Without(id string) Pipeline {
	out, starts := p.without(id)
	if len(starts) > 1 {
		out.link(starts[0], starts[1:])
	}
	return out
}

// SplitBy reports whether taking id out would leave several Environments
// that could each be the first.
func (p Pipeline) SplitBy(id string) bool {
	_, starts := p.without(id)
	return len(starts) > 1
}

// link lets from promote to each of to as well.
func (p *Pipeline) link(from string, to []string) {
	i := slices.IndexFunc(p.Paths, func(x PromotionPath) bool { return x.From == from })
	if i < 0 {
		p.Paths = append(p.Paths, PromotionPath{From: from})
		i = len(p.Paths) - 1
	}
	for _, t := range to {
		if t != from && !slices.Contains(p.Paths[i].To, t) {
			p.Paths[i].To = append(p.Paths[i].To, t)
		}
	}
}

// without is p joined up around id, and, when id was the first, which of
// those it led to nothing else leads to.
func (p Pipeline) without(id string) (out Pipeline, starts []string) {
	var next []string
	for _, path := range p.Paths {
		if path.From == id {
			next = path.To
		}
	}
	for _, path := range p.Paths {
		if path.From == id {
			continue
		}
		var to []string
		for _, t := range path.To {
			if t == id {
				to = append(to, next...)
			} else {
				to = append(to, t)
			}
		}
		if len(to) > 0 {
			out.link(path.From, to)
		}
	}
	if !p.targeted(id) {
		for _, t := range next {
			if !out.targeted(t) {
				starts = append(starts, t)
			}
		}
	}
	return out, starts
}

func (p Pipeline) targeted(id string) bool {
	for _, path := range p.Paths {
		if slices.Contains(path.To, id) {
			return true
		}
	}
	return false
}

// Allows reports whether a release may be promoted from one Environment
// directly to another.
func (p Pipeline) Allows(from, to string) bool {
	for _, path := range p.Paths {
		if path.From == from && slices.Contains(path.To, to) {
			return true
		}
	}
	return false
}

// ValidatePipeline checks a pipeline's shape: valid IDs, no path from an
// Environment to itself, no duplicates, one first Environment, and no
// cycles. Whether the IDs are this Project's Environments is checked where
// the Project's children are known.
func ValidatePipeline(p Pipeline) error {
	if len(p.Paths) == 0 {
		return nil
	}
	froms := map[string]bool{}
	for i, path := range p.Paths {
		if !validRefID(path.From) {
			return fmt.Errorf("%w: pipeline.paths[%d].from: an Environment ID is required", ErrValidation, i)
		}
		if froms[path.From] {
			return fmt.Errorf("%w: pipeline: %s has more than one path; list every target in one", ErrValidation, path.From)
		}
		froms[path.From] = true
		if len(path.To) == 0 {
			return fmt.Errorf("%w: pipeline.paths[%d].to: at least one Environment", ErrValidation, i)
		}
		seen := map[string]bool{}
		for _, t := range path.To {
			switch {
			case !validRefID(t):
				return fmt.Errorf("%w: pipeline.paths[%d].to: %q isn't an Environment ID", ErrValidation, i, t)
			case t == path.From:
				return fmt.Errorf("%w: pipeline: %s promotes to itself", ErrValidation, t)
			case seen[t]:
				return fmt.Errorf("%w: pipeline.paths[%d].to: %s is listed twice", ErrValidation, i, t)
			}
			seen[t] = true
		}
	}
	var firsts []string
	for _, id := range p.Environments() {
		if !p.targeted(id) {
			firsts = append(firsts, id)
		}
	}
	if len(firsts) != 1 {
		return fmt.Errorf("%w: pipeline: exactly one Environment must start it (no path into it), found %d", ErrValidation, len(firsts))
	}
	// Every Environment is reachable from the first, or something loops.
	reached := map[string]bool{firsts[0]: true}
	queue := []string{firsts[0]}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, path := range p.Paths {
			if path.From != cur {
				continue
			}
			for _, t := range path.To {
				if !reached[t] {
					reached[t] = true
					queue = append(queue, t)
				}
			}
		}
	}
	if len(reached) != len(p.Environments()) {
		return fmt.Errorf("%w: pipeline: some Environments can't be reached from %s (a cycle)", ErrValidation, firsts[0])
	}
	// A path back to an Environment already passed is a cycle too.
	if cyclic(p, firsts[0]) {
		return fmt.Errorf("%w: pipeline: promotion paths form a cycle", ErrValidation)
	}
	return nil
}

func cyclic(p Pipeline, start string) bool {
	const (
		unseen = iota
		onPath
		done
	)
	state := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		state[id] = onPath
		for _, path := range p.Paths {
			if path.From != id {
				continue
			}
			for _, t := range path.To {
				switch state[t] {
				case onPath:
					return true
				case unseen:
					if visit(t) {
						return true
					}
				}
			}
		}
		state[id] = done
		return false
	}
	return visit(start)
}

func validRefID(id string) bool {
	return id != "" && idRE.MatchString(id) && id != "." && id != ".."
}
