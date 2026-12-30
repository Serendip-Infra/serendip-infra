package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Packages are optional capabilities installed on demand (specs/020 plan
// decision 5): a ProviderInstance names one, and its reconciler installs
// it. Removing the ProviderInstance is a delete, so it goes through an
// Approval, and the approval's clean-up uninstalls it.

// Package readiness reasons, as GET /v1/readiness reports them.
const (
	ReasonNotInstalled  = "NotInstalled"
	ReasonInstalling    = "Installing"
	ReasonInstalled     = "Ready"
	ReasonInstallFailed = "InstallFailed"
	// ReasonRemoving: the package's ProviderInstance is deleted and its
	// uninstall is running (spec 023 T013).
	ReasonRemoving = "Removing"
	// ReasonUnavailable: the package isn't available in this build yet.
	ReasonUnavailable = "Unavailable"
	// ReasonDuplicate: another ProviderInstance already provides the
	// capability; only the oldest installs.
	ReasonDuplicate = "Duplicate"
)

// PackageState is what an install observed. Message is shown to people,
// so it's the installer's own wording, never raw error text. Applied
// fingerprints what a full install applied (specs/022-builds plan
// decision 8); it's kept in the instance's status.applied.
type PackageState struct {
	Ready   bool
	Message string
	Applied string
}

// PackageInstaller installs and removes one package. Install is
// idempotent: it brings the package towards installed and reports how
// far it is. It may skip a full install when inst.Status.Applied matches
// what it would apply, and its quick checks pass. Uninstall removes what
// instanceID installed, and is idempotent too.
type PackageInstaller interface {
	Install(ctx context.Context, inst resource.ProviderInstance) (PackageState, error)
	Uninstall(ctx context.Context, instanceID string) error
}

// DiskUsage is how much of its volumes an installed package uses now
// (specs/023-observability plan decision 8). CapacityMiB zero means the
// capacity isn't known; UsedMiB can exceed it on volumes that don't
// enforce their size.
type DiskUsage struct {
	UsedMiB     int       `json:"usedMiB"`
	CapacityMiB int       `json:"capacityMiB"`
	ReadAt      time.Time `json:"readAt"`
}

// PackageUsage is optional on a PackageInstaller whose package keeps
// data: it reads the package's current disk use.
type PackageUsage interface {
	Usage(ctx context.Context) (DiskUsage, error)
}

// StorageSpace is what a package that keeps apps' volumes can hold, always
// after replication and never raw (constitution 6).
type StorageSpace struct {
	// Copies of each volume, on different nodes.
	Copies int `json:"copies"`
	// UsableBytes is how much data fits in all, and FreeBytes how much more
	// fits now. LargestVolumeBytes is the largest volume that can be made.
	UsableBytes        int64 `json:"usableBytes"`
	FreeBytes          int64 `json:"freeBytes"`
	LargestVolumeBytes int64 `json:"largestVolumeBytes"`
	// Estimate: the package isn't installed, so this is what it would get.
	Estimate bool `json:"estimate,omitempty"`
	// Warnings say what about the nodes is below the recommended hardware.
	Warnings []string  `json:"warnings,omitempty"`
	ReadAt   time.Time `json:"readAt"`
}

// PackageSpace is optional on a PackageInstaller whose package keeps apps'
// volumes (spec 032): its space, installed or not.
type PackageSpace interface {
	Space(ctx context.Context) (StorageSpace, error)
}

// PackageSettings is optional on a PackageInstaller whose package takes
// settings (specs/036 plan decision 6: the secret-files package's
// refresh). Settings checks raw, a ProviderInstance's spec.settings (empty
// means none set), and returns the settings in effect: raw with its
// defaults filled in. An error says what's wrong, for a 422. Install reads
// its settings from the instance it's given, and changing them changes
// what it applies, so the next reconcile applies them again.
type PackageSettings interface {
	Settings(raw json.RawMessage) (json.RawMessage, error)
}

// PackageUser is a resource that uses a package, so the package can't be
// removed while it exists (specs/036 plan decision 6: the Deployments
// with secret files). Name is how a person knows it.
type PackageUser struct {
	Kind resource.Kind `json:"kind"`
	ID   string        `json:"id"`
	Name string        `json:"name"`
}

// Package is one installable package: the provider that offers an
// optional capability.
type Package struct {
	Provider    string `json:"provider"`
	Capability  string `json:"capability"`
	Description string `json:"description"`
	// Installer is nil while the package isn't available in this build.
	Installer PackageInstaller `json:"-"`
	// Requirements is the package's measured cost, nil until it's
	// measured. A package can't be installed without it (plan 022
	// decision 4): its cost is stated before anyone installs it.
	Requirements *provider.Requirements `json:"requirements"`
	// Removal says plainly what removing the package loses, shown before
	// the request to remove it.
	Removal string `json:"removal,omitempty"`
	// AlertRules are the rules the package keeps for itself while it's
	// installed (specs/024-alerts plan decision 4).
	AlertRules []BuiltInAlertRule `json:"-"`
	// Fits, when set, says why the cluster's hardware can't take the
	// package, or nil when it can (the local-model package needs a GPU,
	// specs/029-ai-diagnosis plan decision 14). A package that doesn't fit
	// isn't offered: it can't be installed, and the list says why. An
	// installed package isn't removed when it stops fitting.
	Fits func(ctx context.Context) error `json:"-"`
	// Users, when set, lists what uses the package now, read through q.
	// The package's removal is refused while any exist: RemovalGuard reads
	// them in the delete's own transaction. The after-GA on-demand mode
	// reads the same list. nil: nothing depends on the package.
	Users func(ctx context.Context, q graph.Queryer) ([]PackageUser, error) `json:"-"`
}

// maxUsersNamed bounds how many users a refusal names.
const maxUsersNamed = 5

// RemovalGuard refuses deleting a ProviderInstance whose package has
// users, naming them, with an error wrapping store.ErrInUse (409). The
// store runs it in the delete's own transaction, given that transaction
// and the instance's spec as stored, so a use written meanwhile can't slip
// past it (specs/036 plan decision 6). A spec it can't read is let
// through: which package it installed is unknown, and the uninstall still
// waits for pods that mount what it serves.
func (c Catalogue) RemovalGuard() func(ctx context.Context, q graph.Queryer, id string, spec json.RawMessage) error {
	return func(ctx context.Context, q graph.Queryer, _ string, raw json.RawMessage) error {
		var spec resource.ProviderInstanceSpec
		if json.Unmarshal(raw, &spec) != nil {
			return nil
		}
		p, ok := c[spec.ProviderID]
		if !ok || p.Users == nil {
			return nil
		}
		users, err := p.Users(ctx, q)
		if err != nil {
			return fmt.Errorf("list package %s's users: %w", p.Provider, err)
		}
		if len(users) == 0 {
			return nil
		}
		return fmt.Errorf("%w: package %s is used by %s; remove that use first", store.ErrInUse, p.Provider, describeUsers(users))
	}
}

// describeUsers names up to maxUsersNamed users, and counts the rest.
func describeUsers(users []PackageUser) string {
	names := make([]string, 0, maxUsersNamed)
	for i, u := range users {
		if i == maxUsersNamed {
			break
		}
		names = append(names, fmt.Sprintf("%s %s (%s)", u.Kind, u.Name, u.ID))
	}
	out := strings.Join(names, ", ")
	if more := len(users) - len(names); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}

// EffectiveSettings is the settings spec gives p, with p's defaults
// filled in, or nil for a package that takes none. A package that takes
// none refuses any.
func (p Package) EffectiveSettings(raw json.RawMessage) (json.RawMessage, error) {
	s, ok := p.Installer.(PackageSettings)
	if !ok {
		if len(raw) > 0 && string(raw) != "null" {
			return nil, fmt.Errorf("package %s takes no settings", p.Provider)
		}
		return nil, nil
	}
	return s.Settings(raw)
}

// BuiltInAlertRule is a rule a package keeps: created, owned by its
// ProviderInstance, when the package first reads Ready, and removed with
// it. People can change, silence or disable it, never delete it alone,
// so it's created only when missing and never rewritten.
type BuiltInAlertRule struct {
	Name string
	// Spec is the rule as first created; BuiltIn is set on it. A
	// package declares at most one rule per condition type.
	Spec resource.AlertRuleSpec
}

// Installable reports why the package can't be installed in this build,
// or nil if it can.
func (p Package) Installable() error {
	switch {
	case p.Installer == nil:
		return fmt.Errorf("package %s isn't available in this build yet", p.Provider)
	case p.Requirements == nil:
		return fmt.Errorf("package %s can't be installed until its resource cost is measured", p.Provider)
	}
	if err := p.Requirements.Validate(); err != nil {
		return fmt.Errorf("package %s can't be installed: %v", p.Provider, err)
	}
	return nil
}

// Offered reports why the package can't be installed here, now: not
// installable in this build, or not fitting the hardware; nil if it can.
func (p Package) Offered(ctx context.Context) error {
	if err := p.Installable(); err != nil {
		return err
	}
	if p.Fits != nil {
		if err := p.Fits(ctx); err != nil {
			return fmt.Errorf("package %s isn't offered here: %w", p.Provider, err)
		}
	}
	return nil
}

// Catalogue is the packages this build knows, by provider name.
type Catalogue map[string]Package

// ReadinessFunc reports a capability's state, for GET /v1/readiness.
type ReadinessFunc func(capability string, ready bool, reason, message string)

// sorted lists the catalogue's packages by provider name, so anything
// done for each is done in the same order every time.
func (c Catalogue) sorted() []Package {
	out := make([]Package, 0, len(c))
	for _, p := range c {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Package) int { return strings.Compare(a.Provider, b.Provider) })
	return out
}

// Validate checks a ProviderInstance names a package of this catalogue
// for its capability, and that the package is installable: it has an
// installer and its measured Requirements. Packages are platform-wide,
// so no Environment.
func (c Catalogue) Validate(spec resource.ProviderInstanceSpec) error {
	p, ok := c[spec.ProviderID]
	switch {
	case !ok:
		return fmt.Errorf("%w: providerId: %q isn't a package this server offers", resource.ErrValidation, spec.ProviderID)
	case spec.CapabilityID != p.Capability:
		return fmt.Errorf("%w: capabilityId: package %s provides %s", resource.ErrValidation, p.Provider, p.Capability)
	case spec.EnvironmentID != "":
		return fmt.Errorf("%w: environmentId: packages are installed platform-wide", resource.ErrValidation)
	}
	if err := p.Installable(); err != nil {
		return fmt.Errorf("%w: providerId: %v", resource.ErrValidation, err)
	}
	if _, err := p.EffectiveSettings(spec.Settings); err != nil {
		return fmt.Errorf("%w: settings: %v", resource.ErrValidation, err)
	}
	return nil
}

// isCapability reports whether some package of the catalogue provides
// capability.
func (c Catalogue) isCapability(capability string) bool {
	for _, p := range c {
		if p.Capability == capability {
			return true
		}
	}
	return false
}

// installPoll is how soon an installing package is checked again.
const installPoll = 15 * time.Second

// installFailed is what people see when an install fails; the cause is
// in the server log (it can name platform internals).
const installFailed = "the install failed; the server log has the cause, and it's retried"

// ProviderInstanceReconciler installs the package each ProviderInstance
// names, writes its Ready condition, and reports its capability's
// readiness.
type ProviderInstanceReconciler struct {
	store     store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]
	catalogue Catalogue
	report    ReadinessFunc
	// jobs runs installs and removals in the background (packagejob.go),
	// shared with UninstallCleanup.
	jobs *packageJobs
	// rules is where packages' built-in alert rules are kept; nil keeps
	// none.
	rules store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus]
}

func NewProviderInstanceReconciler(s store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus], c Catalogue, report ReadinessFunc) *ProviderInstanceReconciler {
	return &ProviderInstanceReconciler{store: s, catalogue: c, report: report, jobs: newPackageJobs()}
}

// WithAlertRules keeps packages' built-in alert rules in s.
func (r *ProviderInstanceReconciler) WithAlertRules(s store.Store[resource.AlertRuleSpec, resource.AlertRuleStatus]) *ProviderInstanceReconciler {
	r.rules = s
	return r
}

// ensureAlertRules creates each of p's built-in rules that inst doesn't
// own yet, matched by condition type (a person may rename one, never
// change its type to another built-in's, nor clear builtIn). One List
// when they all exist, so a resync writes nothing; an existing rule is
// left as people have changed it.
func (r *ProviderInstanceReconciler) ensureAlertRules(ctx context.Context, inst resource.ProviderInstance, p Package) error {
	if r.rules == nil || len(p.AlertRules) == 0 {
		return nil
	}
	owned, err := r.rules.List(ctx, store.ListOptions{OwnerID: inst.Metadata.ID})
	if err != nil {
		return fmt.Errorf("list built-in alert rules: %w", err)
	}
	have := map[string]bool{}
	for _, rule := range owned {
		if rule.Spec.BuiltIn {
			have[rule.Spec.Condition.Type] = true
		}
	}
	for _, b := range p.AlertRules {
		if have[b.Spec.Condition.Type] {
			continue
		}
		spec := b.Spec
		spec.BuiltIn = true
		_, err := r.rules.Create(ctx, resource.AlertRule{
			Metadata: resource.Metadata{Name: b.Name, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProviderInstance, ID: inst.Metadata.ID}}},
			Spec:     spec,
		})
		if err != nil && !errors.Is(err, store.ErrDuplicate) {
			return fmt.Errorf("create built-in alert rule %s: %w", b.Name, err)
		}
	}
	return nil
}

// installingMessage is shown while an install runs in the background.
const installingMessage = "installing; this can take several minutes"

// PackageWaiter is an installer that can say what holds its install up,
// while it runs: "machine stage-2 is off or can't be reached", or "" when
// nothing does.
type PackageWaiter interface {
	Waiting(ctx context.Context) (string, error)
}

// installing says how p's running install goes.
func installing(ctx context.Context, p Package) string {
	w, ok := p.Installer.(PackageWaiter)
	if !ok {
		return installingMessage
	}
	why, err := w.Waiting(ctx)
	if err != nil {
		log.Printf("reconcile: what the install of %s waits for: %v", p.Provider, err)
	}
	if err != nil || why == "" {
		return installingMessage
	}
	return "still installing, but held up: " + why
}

// ReportStart reports each optional capability at start-up, before any
// instance is reconciled: "starting" where an instance exists (so an
// installed package isn't shown as missing while the platform comes up),
// else not installed, or unavailable in this build.
func (r *ProviderInstanceReconciler) ReportStart(ctx context.Context) error {
	insts, err := r.store.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	reported := map[string]bool{}
	for _, p := range r.catalogue.sorted() {
		if reported[p.Capability] {
			continue
		}
		reported[p.Capability] = true
		switch {
		case slices.ContainsFunc(insts, func(i resource.ProviderInstance) bool { return i.Spec.CapabilityID == p.Capability }):
			r.report(p.Capability, false, ReasonInstalling, "starting")
		case p.Installer == nil:
			r.report(p.Capability, false, ReasonUnavailable, "not available in this build yet")
		case p.Installable() != nil:
			r.report(p.Capability, false, ReasonUnavailable, "not installable until its resource cost is measured")
		default:
			r.report(p.Capability, false, ReasonNotInstalled, "install the "+p.Provider+" package to use it")
		}
	}
	return nil
}

// oldestFor is the first-created instance providing capability, besides
// except; the zero value when there's none.
func oldestFor(ctx context.Context, s store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus], capability, except string) (resource.ProviderInstance, error) {
	insts, err := s.List(ctx, store.ListOptions{})
	if err != nil {
		return resource.ProviderInstance{}, err
	}
	var out resource.ProviderInstance
	for _, i := range insts {
		if i.Metadata.ID == except || i.Spec.CapabilityID != capability {
			continue
		}
		if out.Metadata.ID == "" || i.Metadata.CreatedAt.Before(out.Metadata.CreatedAt) ||
			(i.Metadata.CreatedAt.Equal(out.Metadata.CreatedAt) && i.Metadata.ID < out.Metadata.ID) {
			out = i
		}
	}
	return out, nil
}

func (r *ProviderInstanceReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	inst, err := r.store.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // removed: the approval's clean-up uninstalls it
	}
	if err != nil {
		return err
	}
	capability := inst.Spec.CapabilityID
	if err := r.catalogue.Validate(inst.Spec); err != nil {
		// Reported for the capability only when nothing else provides it:
		// an invalid record mustn't make an installed package look gone.
		if r.catalogue.isCapability(capability) {
			other, oerr := oldestFor(ctx, r.store, capability, inst.Metadata.ID)
			if oerr != nil {
				return oerr
			}
			if other.Metadata.ID == "" {
				r.report(capability, false, ReasonInvalidSpec, err.Error())
			}
		}
		return r.setReady(ctx, inst, resource.ConditionFalse, ReasonInvalidSpec, err.Error())
	}
	// One package per capability: should two exist (written past the
	// API, or created at the same moment, RP-033), only the oldest
	// installs, and this one doesn't touch the capability's readiness.
	first, err := oldestFor(ctx, r.store, capability, "")
	if err != nil {
		return err
	}
	if first.Metadata.ID != inst.Metadata.ID {
		return r.setReady(ctx, inst, resource.ConditionFalse, ReasonDuplicate,
			fmt.Sprintf("ProviderInstance %s already provides %s; remove this one", first.Metadata.ID, capability))
	}
	p := r.catalogue[inst.Spec.ProviderID]
	job, done, busy := r.jobs.run(ctx, p.Provider, opInstall, inst.Metadata.ID, inst.Spec,
		func(ctx context.Context) (PackageState, error) { return p.Installer.Install(ctx, inst) })
	if !done {
		// Still running, or a removal is. An installed package keeps
		// reading Ready while a slow resync check finishes.
		if !busy && readyReason(inst) == ReasonInstalled {
			return RequeueAfter{Delay: installPoll}
		}
		msg := "waiting for the package's removal to finish"
		if !busy {
			msg = installing(ctx, p)
		}
		r.report(capability, false, ReasonInstalling, msg)
		if err := r.setReady(ctx, inst, resource.ConditionFalse, ReasonInstalling, msg); err != nil {
			return err
		}
		return RequeueAfter{Delay: installPoll}
	}
	state, err := job.state, job.err
	if errors.Is(err, ErrProviderNotReady) {
		r.report(capability, false, ReasonInstalling, "waiting for the platform")
		if err := r.setReady(ctx, inst, resource.ConditionFalse, ReasonProviderNotReady, "waiting for the platform"); err != nil {
			return err
		}
		return RequeueAfter{Delay: installPoll}
	}
	if err != nil {
		log.Printf("reconcile: install %s for ProviderInstance %s: %v", p.Provider, inst.Metadata.ID, err)
		r.report(capability, false, ReasonInstallFailed, installFailed)
		if serr := r.setReady(ctx, inst, resource.ConditionFalse, ReasonInstallFailed, installFailed); serr != nil {
			return serr
		}
		return err // retried with back-off
	}
	// What a full install applied is kept even while the package
	// settles, so the next poll checks it rather than applying it again.
	applied := inst.Status.Applied
	if state.Applied != "" {
		applied = state.Applied
	}
	if !state.Ready {
		r.report(capability, false, ReasonInstalling, state.Message)
		if err := r.setStatus(ctx, inst, applied, resource.ConditionFalse, ReasonInstalling, state.Message); err != nil {
			return err
		}
		return RequeueAfter{Delay: installPoll}
	}
	r.report(capability, true, ReasonInstalled, state.Message)
	if err := r.setStatus(ctx, inst, applied, resource.ConditionTrue, ReasonInstalled, state.Message); err != nil {
		return err
	}
	// After Ready is stored: a failure here is retried without holding
	// the package back.
	return r.ensureAlertRules(ctx, inst, p)
}

// readyReason is the reason of inst's Ready condition, or "".
func readyReason(inst resource.ProviderInstance) string {
	for _, c := range inst.Status.Conditions {
		if c.Type == "Ready" {
			return c.Reason
		}
	}
	return ""
}

// setReady writes the Ready condition, keeping what was applied.
func (r *ProviderInstanceReconciler) setReady(ctx context.Context, inst resource.ProviderInstance, status resource.ConditionStatus, reason, message string) error {
	return r.setStatus(ctx, inst, inst.Status.Applied, status, reason, message)
}

// setStatus writes the Ready condition and what the last full install
// applied, only when either changes. An install can take a while; if the
// instance was edited meanwhile, the write conflicts, and the edit's own
// reconcile writes the condition instead.
func (r *ProviderInstanceReconciler) setStatus(ctx context.Context, inst resource.ProviderInstance, applied string, status resource.ConditionStatus, reason, message string) error {
	if inst.Status.Applied == applied {
		for _, c := range inst.Status.Conditions {
			if c.Type == "Ready" && c.Status == status && c.Reason == reason && c.Message == message {
				return nil
			}
		}
	}
	inst.Status.Applied = applied
	ready := resource.Condition{Type: "Ready", Status: status, Reason: reason, Message: message, LastTransitionTime: time.Now()}
	inst.Status.Conditions = upsertCondition(inst.Status.Conditions, keepTransitionTime(inst.Status.Conditions, ready))
	_, err := r.store.Update(ctx, inst)
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// UninstallCleanup removes a removed ProviderInstance's package once its
// Approval is executed, and reports the capability not installed. When
// another instance still provides the capability (re-created straight
// away, or this one was a duplicate), the package stays: a package is
// platform-wide, so uninstalling it would take it from the instance that
// remains, whose own reconcile reports it. A damaged LastSpec can't
// strand it: Uninstall is idempotent, so every package nothing else
// provides is asked to remove what this instance might have installed.
// The removal runs in the background like an install, and the clean-up
// answers ErrPackageBusy, to be retried, until it has finished.
func (r *ProviderInstanceReconciler) UninstallCleanup() CleanupFunc {
	s, c, report := r.store, r.catalogue, r.report
	uninstall := func(ctx context.Context, p Package, id string) error {
		other, err := oldestFor(ctx, s, p.Capability, id)
		if err != nil {
			return err
		}
		if other.Metadata.ID != "" {
			return nil
		}
		job, done, busy := r.jobs.run(ctx, p.Provider, opUninstall, id, resource.ProviderInstanceSpec{},
			func(ctx context.Context) (PackageState, error) { return PackageState{}, p.Installer.Uninstall(ctx, id) })
		switch {
		case busy:
			return fmt.Errorf("%w: removing %s waits for its install to finish", ErrPackageBusy, p.Provider)
		case !done:
			// Not ready from the moment it's removed, so nothing queries a
			// package being torn down (spec 023 T013).
			report(p.Capability, false, ReasonRemoving, "the "+p.Provider+" package is being removed")
			return fmt.Errorf("%w: removing %s", ErrPackageBusy, p.Provider)
		case job.err != nil:
			return job.err
		}
		report(p.Capability, false, ReasonNotInstalled, "install the "+p.Provider+" package to use it")
		return nil
	}
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		var spec resource.ProviderInstanceSpec
		if len(ref.LastSpec) == 0 || json.Unmarshal(ref.LastSpec, &spec) != nil {
			// Which capability it provided is unknown.
			for _, p := range c.sorted() {
				if p.Installer != nil {
					if err := uninstall(ctx, p, ref.ID); err != nil {
						return err
					}
				}
			}
			return nil
		}
		p, ok := c[spec.ProviderID]
		if !ok || p.Installer == nil {
			return nil // nothing this build installed
		}
		return uninstall(ctx, p, ref.ID)
	}
}
