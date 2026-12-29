package policy

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Principal is the caller a decision is about.
type Principal struct {
	Type resource.PrincipalType
	ID   string
	// Groups are the IDs of the groups the caller belongs to
	// (identity.Memberships). Assignments to any of them apply to the caller.
	Groups []string
	// GroupsUnknown is set when the identity provider couldn't say which
	// groups they are, so Groups is empty: what depends on the caller not
	// being in a group is refused.
	GroupsUnknown bool
	// Via is set when a person acts through an AI assistant (spec 021): the
	// person's own assignments apply, and so do an agent's guardrails.
	Via string
	// Run is set when the caller acts through an investigation run session
	// (spec 029): reads only, the run action only at its own
	// Investigation, never a data action.
	Run *Run
}

// guarded reports whether p meets the agent guardrails: an agent, or a
// person acting through an AI assistant. Either way access management is
// denied and every delete needs an approval (constitution 5).
func (p Principal) guarded() bool {
	return p.Type == resource.PrincipalAgent || p.Via != ""
}

// Guarded is guarded, for a handler's own check.
func (p Principal) Guarded() bool { return p.guarded() }

// Action is what the caller wants to do. Data marks a data-plane action
// (a Secret's value), checked only against dataActions.
type Action struct {
	Name string
	Data bool
}

// Effect is a decision's outcome.
type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
	// NeedsApproval means a role allows the action, but it may only happen
	// through an approval. Today only an agent's delete gets it (spec 018);
	// spec 019 adds approvals themselves.
	NeedsApproval Effect = "needsApproval"
)

// Evidence names the assignment that granted an allowed action (Azure's
// "evidence"), recorded in the audit log's policy decision.
type Evidence struct {
	AssignmentID     string
	RoleDefinitionID string
	RoleName         string
	Scope            resource.Scope
}

// Decision is the answer to "may this principal do this here?". Evidence
// names the allowing assignment for Allow, and for NeedsApproval the one
// that would have allowed it. Reason, when set, says why a role's answer
// was overridden.
type Decision struct {
	Effect   Effect
	Evidence *Evidence
	Reason   string
}

// String renders the decision for the audit log: "allow: Owner (<id>) at
// <scope>" or "deny: missing <action> at <target>".
func (d Decision) String() string { return d.describe("", resource.RootScope) }

func (d Decision) describe(action string, target resource.Scope) string {
	switch {
	case d.Effect == Allow && d.Evidence != nil:
		return fmt.Sprintf("allow: %s (%s) at %s", d.Evidence.RoleName, d.Evidence.AssignmentID, d.Evidence.Scope)
	case d.Effect == NeedsApproval && d.Evidence != nil:
		return fmt.Sprintf("needsApproval: %s at %s, allowed by %s (%s) at %s: %s",
			action, target, d.Evidence.RoleName, d.Evidence.AssignmentID, d.Evidence.Scope, d.Reason)
	case action == "":
		return string(d.Effect)
	case d.Reason != "":
		return fmt.Sprintf("%s: %s at %s: %s", d.Effect, action, target, d.Reason)
	}
	return fmt.Sprintf("%s: missing %s at %s", d.Effect, action, target)
}

// Reasons recorded with the agent guardrails' decisions.
const (
	reasonAgentManagesAccess = "an agent can't change role assignments or role definitions"
	reasonAgentDelete        = "an agent's delete needs an approval"
	reasonAgentNodeVerb      = "an agent's join, drain, remove, plan apply or restore needs a person's approval"
	reasonPersonOnly         = "only a person acting directly, not an agent or an assistant, can do this"
	reasonTerminal           = "only a person who signed in themselves, not an agent, an assistant or an API key, can open a terminal"
)

// Describe renders the decision with the action and target, for audit rows
// and 403 responses.
func (d Decision) Describe(a Action, target resource.Scope) string { return d.describe(a.Name, target) }

// Errors from the assignment checks. Each wraps ErrForbidden or
// resource.ErrValidation so the API can map it to 403 or 400.
var (
	ErrForbidden     = errors.New("policy: forbidden")
	ErrLastOwner     = fmt.Errorf("%w: the last Owner at \"/\" can't be removed", ErrForbidden)
	ErrUnknownRole   = fmt.Errorf("%w: no such role definition", resource.ErrValidation)
	ErrNotAssignable = fmt.Errorf("%w: the role can't be assigned at this scope", resource.ErrValidation)
)

// OwnersFunc returns a resource's direct owners.
type OwnersFunc func(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)

// Engine evaluates authorization decisions. Safe for concurrent use.
type Engine struct {
	assignments store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	definitions store.Store[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus]
	owners      OwnersFunc

	// ownerCache holds each resource's direct owners, so a decision walks
	// its scope chain from memory: chains share their upper levels, and
	// a list of siblings costs one lookup each. A change event drops only
	// the changed resource's entry (Watch): only its own owner list can
	// have changed. ownerGen keeps a lookup that raced a change from
	// storing what it read before it.
	ownerMu    sync.RWMutex
	ownerCache map[graph.ResourceRef][]graph.ResourceRef
	ownerGen   uint64

	// gen counts the changes that make the index stale (an event, Run's
	// tick, Invalidate); loaded is the count the index was read after. A
	// decision that saw gen above loaded reloads, or waits for the reload
	// running, so it never decides on an index older than a change made
	// before it began.
	gen    atomic.Uint64
	loaded atomic.Uint64

	// load holds one token while a reload runs, serialising reloads; the
	// store reads happen under it, outside mu. A decision waiting for it
	// gives up with its context. Decisions that need nothing newer than
	// the index keep reading it meanwhile.
	load chan struct{}

	mu        sync.RWMutex
	byID      map[string]resource.RoleAssignment
	customDef map[string]resource.RoleDefinition
	// sponsors maps each agent to the sponsor of its assignment with the
	// lowest ID; CheckAssign keeps them all the same (spec 018).
	sponsors map[string]resource.PrincipalRef

	// mutateMu serialises "check, then write" for role assignments, so two
	// concurrent removals of different root Owners can't both pass the
	// last-Owner check (LockAssignments).
	mutateMu sync.Mutex
}

// NewEngine returns an engine reading assignments and custom roles from
// the given stores, and resources' direct owners through owners. It loads
// lazily, on the first decision. Call Watch with the bus the stores
// publish to: the caches it keeps are only invalidated by events, Run's
// periodic tick and Invalidate.
func NewEngine(assignments store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus],
	definitions store.Store[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus], owners OwnersFunc) *Engine {
	e := &Engine{assignments: assignments, definitions: definitions, owners: owners, ownerCache: map[graph.ResourceRef][]graph.ResourceRef{},
		load: make(chan struct{}, 1)}
	e.gen.Store(1) // loaded is 0: the first decision loads
	return e
}

// Watch marks the index stale whenever an assignment or a custom role
// changes, and forgets cached ownership whenever any resource changes, so
// the next decision sees the change. It returns a function that stops
// watching.
func (e *Engine) Watch(bus event.Bus) (stop func()) {
	invalidate := func(event.Event) { e.gen.Add(1) }
	stopA := bus.Subscribe(resource.KindRoleAssignment, invalidate)
	stopD := bus.Subscribe(resource.KindRoleDefinition, invalidate)
	stopO := bus.Subscribe("", func(ev event.Event) { e.forgetOwnersOf(graph.ResourceRef{Kind: ev.Kind, ID: ev.ID}) })
	return func() { stopA(); stopD(); stopO() }
}

// Run marks the index stale every interval until ctx ends, so changes made
// outside this process (the break-glass command) are picked up. Each tick
// costs one reload of a few small tables; an interval under a second is
// raised to one.
func (e *Engine) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(max(interval, time.Second))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.gen.Add(1)
			e.forgetOwners()
		}
	}
}

// Invalidate marks the index stale and forgets cached ownership.
func (e *Engine) Invalidate() {
	e.gen.Add(1)
	e.forgetOwners()
}

// forgetOwnersOf drops one resource's cached owners after it changed.
func (e *Engine) forgetOwnersOf(ref graph.ResourceRef) {
	e.ownerMu.Lock()
	e.ownerGen++
	delete(e.ownerCache, ref)
	e.ownerMu.Unlock()
}

func (e *Engine) forgetOwners() {
	e.ownerMu.Lock()
	e.ownerGen++
	clear(e.ownerCache)
	e.ownerMu.Unlock()
}

// refresh rebuilds the index from the stores if a change came since it
// was read. A caller that finds a reload running waits for it, then
// reloads again only if that reload began before the caller's change.
func (e *Engine) refresh(ctx context.Context) error {
	want := e.gen.Load()
	if e.loaded.Load() >= want {
		return nil
	}
	select {
	case e.load <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("policy: waiting for the index to reload: %w", ctx.Err())
	}
	defer func() { <-e.load }()
	if e.loaded.Load() >= want {
		return nil // a reload that began after the change finished meanwhile
	}
	// Read the count first: a change landing during the reload leaves gen
	// above what's stored, so the next decision reloads again.
	at := e.gen.Load()
	as, err := e.assignments.List(ctx, store.ListOptions{})
	if err != nil {
		return fmt.Errorf("policy: load role assignments: %w", err)
	}
	ds, err := e.definitions.List(ctx, store.ListOptions{})
	if err != nil {
		return fmt.Errorf("policy: load role definitions: %w", err)
	}
	byID := make(map[string]resource.RoleAssignment, len(as))
	sponsors := map[string]resource.PrincipalRef{}
	sponsorFrom := map[string]string{} // agent -> assignment ID it came from
	for _, a := range as {
		byID[a.Metadata.ID] = a
		p := a.Spec.Principal
		if p.Type != resource.PrincipalAgent || p.Sponsor == nil {
			continue
		}
		if from, seen := sponsorFrom[p.ID]; !seen || a.Metadata.ID < from {
			sponsors[p.ID], sponsorFrom[p.ID] = *p.Sponsor, a.Metadata.ID
		}
	}
	defs := make(map[string]resource.RoleDefinition, len(ds))
	for _, d := range ds {
		defs[d.Metadata.ID] = d
	}
	e.mu.Lock()
	e.byID, e.customDef, e.sponsors = byID, defs, sponsors
	e.mu.Unlock()
	e.loaded.Store(at)
	return nil
}

// LockAssignments serialises a role-assignment mutation with its check:
// the caller holds it across CheckAssign or CheckUnassign and the store
// write, then calls the returned unlock. Without it, two concurrent
// removals of different root Owners could each see the other still in
// place and both succeed.
func (e *Engine) LockAssignments() (unlock func()) {
	e.mutateMu.Lock()
	return e.mutateMu.Unlock
}

// Role returns a role definition by ID, built-in or custom.
func (e *Engine) Role(ctx context.Context, id string) (resource.RoleDefinitionSpec, bool, error) {
	if r, ok := builtInRoles[id]; ok {
		return r, true, nil
	}
	if err := e.refresh(ctx); err != nil {
		return resource.RoleDefinitionSpec{}, false, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	d, ok := e.customDef[id]
	return d.Spec, ok, nil
}

// ScopeChain is the target, its ancestors nearest first, then "/": every
// scope whose assignments apply at target.
func (e *Engine) ScopeChain(ctx context.Context, target resource.Scope) ([]resource.Scope, error) {
	chain := []resource.Scope{}
	if !target.IsRoot() {
		chain = append(chain, target)
		up, err := e.Ancestors(ctx, graph.ResourceRef{Kind: target.Kind, ID: target.ID})
		if err != nil {
			return nil, err
		}
		for _, r := range up {
			chain = append(chain, resource.Scope{Kind: r.Kind, ID: r.ID})
		}
	}
	return append(chain, resource.RootScope), nil
}

// appliesTo reports whether an assignment's principal is p or one of p's
// groups.
func appliesTo(a resource.RoleAssignmentSpec, p Principal) bool {
	if a.Principal.Type == resource.PrincipalGroup {
		return slices.Contains(p.Groups, a.Principal.ID)
	}
	return a.Principal.Type == p.Type && a.Principal.ID == p.ID
}

// candidate is one assignment that applies to the caller at some level of
// the scope chain.
type candidate struct {
	id    string
	spec  resource.RoleAssignmentSpec
	role  resource.RoleDefinitionSpec
	depth int // 0 = the target itself
}

// applicable returns the assignments that apply to p anywhere on target's
// scope chain, nearest scope first, then by assignment ID, so evidence is
// deterministic.
func (e *Engine) applicable(ctx context.Context, p Principal, target resource.Scope) ([]candidate, error) {
	if err := e.refresh(ctx); err != nil {
		return nil, err
	}
	chain, err := e.ScopeChain(ctx, target)
	if err != nil {
		return nil, err
	}
	depth := make(map[resource.Scope]int, len(chain))
	for i, s := range chain {
		if _, seen := depth[s]; !seen {
			depth[s] = i
		}
	}
	if p.Run != nil && len(p.Run.Grants) > 0 {
		return grantCandidates(p.Run.Grants, depth)
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []candidate
	for id, a := range e.byID {
		d, onChain := depth[a.Spec.Scope]
		if !onChain || !appliesTo(a.Spec, p) {
			continue
		}
		role, ok := builtInRoles[a.Spec.RoleDefinitionID]
		if !ok {
			def, found := e.customDef[a.Spec.RoleDefinitionID]
			if !found {
				continue // a dangling assignment grants nothing
			}
			role = def.Spec
		}
		out = append(out, candidate{id: id, spec: a.Spec, role: role, depth: d})
	}
	sortCandidates(out)
	return out, nil
}

// grantCandidates are a run's grants that apply on the scope chain (depth),
// in place of stored assignments. Each grant is checked first: only a
// read-only built-in role counts.
func grantCandidates(gs []Grant, depth map[resource.Scope]int) ([]candidate, error) {
	if err := CheckRunGrants(gs); err != nil {
		return nil, err
	}
	var out []candidate
	for i, g := range gs {
		d, onChain := depth[g.Scope]
		if !onChain {
			continue
		}
		out = append(out, candidate{
			id:    fmt.Sprintf("%s%d", runGrantIDPrefix, i),
			spec:  resource.RoleAssignmentSpec{RoleDefinitionID: g.RoleDefinitionID, Scope: g.Scope},
			role:  builtInRoles[g.RoleDefinitionID],
			depth: d,
		})
	}
	sortCandidates(out)
	return out, nil
}

// sortCandidates orders candidates nearest scope first, then by ID.
func sortCandidates(out []candidate) {
	slices.SortFunc(out, func(x, y candidate) int {
		if x.depth != y.depth {
			return x.depth - y.depth
		}
		if x.id < y.id {
			return -1
		}
		if x.id > y.id {
			return 1
		}
		return 0
	})
}

// Decide answers whether p may perform a on target. It is Azure's
// evaluation: allowed when any applicable role's permission block grants
// the action; the evidence is the nearest such assignment. An agent then
// meets the guardrails: access-management actions are denied whatever its
// roles say, and a delete its roles allow needs an approval. A run (p.Run)
// is read-only before any role is consulted (decideRun).
func (e *Engine) Decide(ctx context.Context, p Principal, a Action, target resource.Scope) (Decision, error) {
	if p.guarded() && managesAccess(a) {
		return Decision{Effect: Deny, Reason: reasonAgentManagesAccess}, nil
	}
	if p.guarded() && isPersonOnly(a) {
		return Decision{Effect: Deny, Reason: reasonPersonOnly}, nil
	}
	if terminalRefused(p, a) {
		return Decision{Effect: Deny, Reason: reasonTerminal}, nil
	}
	if p.Run != nil {
		// A bad grant fails every decision alike, the run action included.
		if err := CheckRunGrants(p.Run.Grants); err != nil {
			return Decision{Effect: Deny}, err
		}
		if d, done := decideRun(p.Run, a, target); done {
			return d, nil
		}
	}
	cands, err := e.applicable(ctx, p, target)
	if err != nil {
		return Decision{Effect: Deny}, err
	}
	for _, c := range cands {
		for _, perm := range c.role.Permissions {
			if grants(perm, a) {
				ev := &Evidence{
					AssignmentID: c.id, RoleDefinitionID: c.spec.RoleDefinitionID, RoleName: c.role.RoleName, Scope: c.spec.Scope,
				}
				if p.guarded() && needsPersonForAgent(a) {
					return Decision{Effect: NeedsApproval, Evidence: ev, Reason: reasonAgentNeedsPerson(a)}, nil
				}
				return Decision{Effect: Allow, Evidence: ev}, nil
			}
		}
	}
	return Decision{Effect: Deny}, nil
}

func reasonAgentNeedsPerson(a Action) string {
	if isDelete(a) {
		return reasonAgentDelete
	}
	return reasonAgentNodeVerb
}

// EffectivePermissions returns the permission blocks that apply to p at
// target (Azure's permissions API). A client decides what to offer from
// them; the server still decides every request.
func (e *Engine) EffectivePermissions(ctx context.Context, p Principal, target resource.Scope) ([]resource.Permission, error) {
	cands, err := e.applicable(ctx, p, target)
	if err != nil {
		return nil, err
	}
	var out []resource.Permission
	for _, c := range cands {
		for _, perm := range c.role.Permissions {
			if p.guarded() {
				// What Decide will answer: an agent never manages access,
				// nor does what only a person may.
				// (Its deletes still need an approval, which the refusal's
				// problem type tells a client.)
				perm.NotActions = slices.Concat(perm.NotActions, accessManagementActions, personOnly)
			}
			if terminalRefused(p, Action{Name: ActionDeploymentTerminal}) {
				perm.NotActions = append(slices.Clone(perm.NotActions), ActionDeploymentTerminal)
			}
			if p.Run != nil {
				// A run reads only. Its run action at its own
				// Investigation isn't shown: Decide allows it there alone.
				perm.NotActions = append(slices.Clone(perm.NotActions), runNotActions...)
				perm.DataActions, perm.NotDataActions = nil, nil
			}
			out = append(out, perm)
		}
	}
	return out, nil
}

// Allows reports whether a set of effective permissions grants a.
func Allows(perms []resource.Permission, a Action) bool {
	for _, p := range perms {
		if grants(p, a) {
			return true
		}
	}
	return false
}

// CheckAssign decides whether caller may create assignment spec
// (specs/017-authorization plan.md decision 10). The caller needs roleAssignments/write at the assignment's
// scope. If every assignment granting that carries a delegation, the role
// and principal type must be on one of those delegations' allow-lists, and
// the caller may not assign to themselves. The role must exist and, for a
// custom role, be assignable at that scope or one of its ancestors.
func (e *Engine) CheckAssign(ctx context.Context, caller Principal, spec resource.RoleAssignmentSpec) error {
	role, ok, err := e.Role(ctx, spec.RoleDefinitionID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUnknownRole
	}
	if !IsBuiltIn(spec.RoleDefinitionID) {
		if err := e.checkAssignable(ctx, role, spec.Scope); err != nil {
			return err
		}
	}
	// Node Agent is a machine's own role at its own Node, and a machine
	// holds nothing else (spec 031 plan decision 3): never wider, never a
	// person's, never another machine's.
	if spec.RoleDefinitionID == NodeAgentRoleID &&
		(spec.Scope.Kind != resource.KindNode || spec.Principal.Type != resource.PrincipalNode || spec.Principal.ID != spec.Scope.ID) {
		return fmt.Errorf("%w: Node Agent is assignable only to a node, at its own Node", ErrNotAssignable)
	}
	if spec.Principal.Type == resource.PrincipalNode && spec.RoleDefinitionID != NodeAgentRoleID {
		return fmt.Errorf("%w: a node holds only Node Agent, at its own Node", ErrNotAssignable)
	}
	if slices.Contains(rootOnlyRoles, spec.RoleDefinitionID) && !spec.Scope.IsRoot() {
		return fmt.Errorf("%w: %s is assignable only at \"/\"", ErrNotAssignable, role.RoleName)
	}
	// A workload holds only the data roles its capabilities read through
	// its identity (spec 036 plan decision 2). Which Deployment it is, and
	// whether the scope is in its Project's reach, need the store: the
	// API checks them.
	if spec.Principal.Type == resource.PrincipalWorkload && !slices.Contains(WorkloadAssignableRoles, spec.RoleDefinitionID) {
		return fmt.Errorf("%w: a workload holds only Secrets User or Secrets Officer", ErrNotAssignable)
	}
	// Authority first: a caller who may not make this assignment learns
	// nothing about the agent it names.
	if err := e.checkDelegated(ctx, caller, Action{Name: ActionRoleAssignmentsWrite}, spec, &role); err != nil {
		return err
	}
	return e.checkAgentAssignment(ctx, spec, role)
}

// CheckUnassign decides whether caller may delete the assignment with id:
// first whether they may remove it at all, then the last-Owner guard.
// Hold LockAssignments across this check and the delete.
func (e *Engine) CheckUnassign(ctx context.Context, caller Principal, id string) error {
	if err := e.refresh(ctx); err != nil {
		return err
	}
	e.mu.RLock()
	a, ok := e.byID[id]
	e.mu.RUnlock()
	if !ok {
		return fmt.Errorf("%w: no role assignment %s", store.ErrNotFound, id)
	}
	if err := e.checkDelegated(ctx, caller, Action{Name: ActionRoleAssignmentsDelete}, a.Spec, nil); err != nil {
		return err
	}
	last, err := e.IsLastRootOwner(ctx, id)
	if err != nil {
		return err
	}
	if last {
		return ErrLastOwner
	}
	return nil
}

// CheckRedefine decides whether caller may give the custom role id the
// permissions and assignable scopes in spec (specs/035 T035). Changing a
// role regrants it to everyone who holds it, so wherever it's assigned, or
// named in someone's delegation, the caller must be able to assign roles
// there without a delegation of their own: otherwise they could widen a role
// they hold, or one they may hand out, past what they were given. The new
// role must still be assignable where it's assigned, and stay one an agent
// may hold while an agent holds it. Whether the caller may write the
// definition itself is the caller's own check. Hold LockAssignments across
// this check and the write.
func (e *Engine) CheckRedefine(ctx context.Context, caller Principal, id string, spec resource.RoleDefinitionSpec) error {
	if caller.guarded() {
		return fmt.Errorf("%w: %s", ErrForbidden, reasonAgentManagesAccess)
	}
	all, err := e.Assignments(ctx)
	if err != nil {
		return err
	}
	free := map[resource.Scope]bool{}
	for _, a := range all {
		holds := a.Spec.RoleDefinitionID == id
		if !holds && (a.Spec.Delegation == nil || !slices.Contains(a.Spec.Delegation.RoleDefinitionIDs, id)) {
			continue
		}
		ok, seen := free[a.Spec.Scope]
		if !seen {
			if ok, err = e.assignsFreely(ctx, caller, a.Spec.Scope); err != nil {
				return err
			}
			free[a.Spec.Scope] = ok
		}
		if !ok {
			return fmt.Errorf("%w: the role is in use, so changing it takes assigning roles without a delegation everywhere it's used", ErrForbidden)
		}
		if !holds {
			continue
		}
		if err := e.checkAssignable(ctx, spec, a.Spec.Scope); errors.Is(err, ErrNotAssignable) {
			return fmt.Errorf("%w: it's still assigned at %s, which the new assignable scopes leave out; remove that assignment first", ErrNotAssignable, a.Spec.Scope)
		} else if err != nil {
			return err
		}
		if a.Spec.Principal.Type == resource.PrincipalAgent && !AgentMayHold(spec) {
			return fmt.Errorf("%w: agent %s holds this role, and an agent can't hold one that can change role assignments or role definitions",
				ErrAgentGuardrail, a.Spec.Principal.ID)
		}
	}
	return nil
}

// assignsFreely reports whether caller may assign any role at the scope: a
// grant of roleAssignments/write there that carries no delegation.
func (e *Engine) assignsFreely(ctx context.Context, caller Principal, at resource.Scope) (bool, error) {
	cands, err := e.applicable(ctx, caller, at)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(cands, func(c candidate) bool {
		return c.spec.Delegation == nil && Allows(c.role.Permissions, Action{Name: ActionRoleAssignmentsWrite})
	}), nil
}

// isSelf reports whether an assignment's principal is the caller or one of
// the caller's groups: through a constrained delegation, a caller may not
// grant to either, or they could raise their own access via a group. Any
// group may be the caller's while theirs aren't known.
func isSelf(p resource.PrincipalRef, caller Principal) bool {
	if p.Type == resource.PrincipalGroup {
		return caller.GroupsUnknown || slices.Contains(caller.Groups, p.ID)
	}
	return p.Type == caller.Type && p.ID == caller.ID
}

// checkDelegated checks caller's right to perform a on spec. newRole is the
// role being granted when creating an assignment, nil when removing one.
func (e *Engine) checkDelegated(ctx context.Context, caller Principal, a Action, spec resource.RoleAssignmentSpec, newRole *resource.RoleDefinitionSpec) error {
	if caller.guarded() {
		return fmt.Errorf("%w: %s", ErrForbidden, reasonAgentManagesAccess)
	}
	creating := newRole != nil
	// A role that can itself assign roles, granted through a delegation,
	// must carry a delegation no wider than the granter's own. Otherwise a
	// constrained delegate could mint an unconstrained administrator.
	grantsAssigning := creating && (Allows(newRole.Permissions, Action{Name: ActionRoleAssignmentsWrite}) ||
		Allows(newRole.Permissions, Action{Name: ActionRoleAssignmentsDelete}))
	cands, err := e.applicable(ctx, caller, spec.Scope)
	if err != nil {
		return err
	}
	granted, constrainedOK := false, false
	for _, c := range cands {
		if !slices.ContainsFunc(c.role.Permissions, func(p resource.Permission) bool { return grants(p, a) }) {
			continue
		}
		granted = true
		d := c.spec.Delegation
		if d == nil {
			return nil // unconstrained, as an Owner or User Access Administrator is in Azure
		}
		if slices.Contains(d.RoleDefinitionIDs, spec.RoleDefinitionID) && slices.Contains(d.PrincipalTypes, spec.Principal.Type) &&
			!(creating && isSelf(spec.Principal, caller)) &&
			(!grantsAssigning || within(spec.Delegation, d)) {
			constrainedOK = true
		}
	}
	switch {
	case !granted:
		return fmt.Errorf("%w: missing %s at %s", ErrForbidden, a.Name, spec.Scope)
	case !constrainedOK && creating:
		return fmt.Errorf("%w: your delegation doesn't allow this role or principal type, granting to yourself or your own groups, "+
			"or granting role assignment rights without a delegation within yours", ErrForbidden)
	case !constrainedOK:
		return fmt.Errorf("%w: your delegation doesn't cover this role or principal type", ErrForbidden)
	}
	return nil
}

// within reports whether inner is set and allows nothing outer doesn't.
func within(inner, outer *resource.Delegation) bool {
	if inner == nil {
		return false
	}
	for _, r := range inner.RoleDefinitionIDs {
		if !slices.Contains(outer.RoleDefinitionIDs, r) {
			return false
		}
	}
	for _, t := range inner.PrincipalTypes {
		if !slices.Contains(outer.PrincipalTypes, t) {
			return false
		}
	}
	return true
}

func (e *Engine) checkAssignable(ctx context.Context, role resource.RoleDefinitionSpec, at resource.Scope) error {
	chain, err := e.ScopeChain(ctx, at)
	if err != nil {
		return err
	}
	for _, s := range chain {
		if slices.Contains(role.AssignableScopes, s) {
			return nil
		}
	}
	return ErrNotAssignable
}

// ownsRoot reports whether a makes someone Owner at "/". One whose group was
// never found names nobody, so it can't stand in for a real Owner.
func ownsRoot(a resource.RoleAssignment) bool {
	return a.Spec.RoleDefinitionID == OwnerRoleID && a.Spec.Scope.IsRoot() &&
		!slices.ContainsFunc(a.Status.Conditions, func(c resource.Condition) bool {
			return c.Type == resource.ConditionPrincipalFound && c.Status == resource.ConditionFalse
		})
}

// IsLastRootOwner reports whether the assignment with id is the only Owner
// assignment at "/" that names someone. When the index can't be loaded it returns true with
// the error, so a caller that ignores the error still refuses rather than
// risk a lockout.
func (e *Engine) IsLastRootOwner(ctx context.Context, id string) (bool, error) {
	if err := e.refresh(ctx); err != nil {
		return true, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	a, ok := e.byID[id]
	if !ok || !ownsRoot(a) {
		return false, nil
	}
	owners := 0
	for _, x := range e.byID {
		if ownsRoot(x) {
			owners++
		}
	}
	return owners <= 1, nil
}

// RoleInUse reports whether any assignment references the role, so a custom
// role can't be deleted while assigned (Azure's rule).
func (e *Engine) RoleInUse(ctx context.Context, roleID string) (bool, error) {
	if err := e.refresh(ctx); err != nil {
		return false, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, a := range e.byID {
		if a.Spec.RoleDefinitionID == roleID {
			return true, nil
		}
	}
	return false, nil
}

// GrantedAnywhere reports whether some assignment that applies to p, at any
// scope, grants a: whether p can do it somewhere, such as assign roles.
func (e *Engine) GrantedAnywhere(ctx context.Context, p Principal, a Action) (bool, error) {
	if p.guarded() && (managesAccess(a) || isPersonOnly(a)) || terminalRefused(p, a) {
		return false, nil
	}
	if p.Run != nil {
		// Its own target is somewhere, so the run action counts.
		if d, done := decideRun(p.Run, a, p.Run.Own()); done {
			return d.Effect == Allow, nil
		}
		if len(p.Run.Grants) > 0 {
			if err := CheckRunGrants(p.Run.Grants); err != nil {
				return false, err
			}
			for _, g := range p.Run.Grants {
				if Allows(builtInRoles[g.RoleDefinitionID].Permissions, a) {
					return true, nil
				}
			}
			return false, nil
		}
	}
	if err := e.refresh(ctx); err != nil {
		return false, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, x := range e.byID {
		if !appliesTo(x.Spec, p) {
			continue
		}
		role, ok := builtInRoles[x.Spec.RoleDefinitionID]
		if !ok {
			def, found := e.customDef[x.Spec.RoleDefinitionID]
			if !found {
				continue
			}
			role = def.Spec
		}
		if Allows(role.Permissions, a) {
			return true, nil
		}
	}
	return false, nil
}

// AssignedScopes are the scopes p holds a role at, whatever the role: nothing
// outside them, and what's under them, is p's to read. A run with grants has
// theirs.
func (e *Engine) AssignedScopes(ctx context.Context, p Principal) ([]resource.Scope, error) {
	seen := map[resource.Scope]bool{}
	if p.Run != nil && len(p.Run.Grants) > 0 {
		if err := CheckRunGrants(p.Run.Grants); err != nil {
			return nil, err
		}
		for _, g := range p.Run.Grants {
			seen[g.Scope] = true
		}
	} else {
		if err := e.refresh(ctx); err != nil {
			return nil, err
		}
		e.mu.RLock()
		for _, a := range e.byID {
			if appliesTo(a.Spec, p) {
				seen[a.Spec.Scope] = true
			}
		}
		e.mu.RUnlock()
	}
	return slices.SortedFunc(maps.Keys(seen), func(a, b resource.Scope) int { return strings.Compare(a.String(), b.String()) }), nil
}

// SponsorOf returns the person accountable for agentID: the sponsor its
// role assignments name (every one names the same sponsor, CheckAssign;
// were they ever to differ, the lowest assignment ID's wins). ok is false
// when the agent has no assignment.
func (e *Engine) SponsorOf(ctx context.Context, agentID string) (sponsor resource.PrincipalRef, ok bool, err error) {
	if err := e.refresh(ctx); err != nil {
		return resource.PrincipalRef{}, false, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	sponsor, ok = e.sponsors[agentID]
	return sponsor, ok, nil
}

// HasAssignment reports whether any assignment names p as its principal.
func (e *Engine) HasAssignment(ctx context.Context, p resource.PrincipalRef) (bool, error) {
	if err := e.refresh(ctx); err != nil {
		return false, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, a := range e.byID {
		if a.Spec.Principal.Type == p.Type && a.Spec.Principal.ID == p.ID {
			return true, nil
		}
	}
	return false, nil
}

// Assignments returns every assignment sorted by ID, for listing and
// filtering by callers that already decided read access. The values share
// slices with the index: callers must not modify them.
func (e *Engine) Assignments(ctx context.Context) ([]resource.RoleAssignment, error) {
	if err := e.refresh(ctx); err != nil {
		return nil, err
	}
	e.mu.RLock()
	out := slices.Collect(maps.Values(e.byID))
	e.mu.RUnlock()
	slices.SortFunc(out, func(a, b resource.RoleAssignment) int { return strings.Compare(a.Metadata.ID, b.Metadata.ID) })
	return out, nil
}

// maxOwnerCache bounds the ownership cache: far above edge-1's resource
// count, small in memory (a few MiB at most).
const maxOwnerCache = 50_000

// directOwners returns ref's direct owners, from the cache when it can.
func (e *Engine) directOwners(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error) {
	e.ownerMu.RLock()
	got, ok := e.ownerCache[ref]
	gen := e.ownerGen
	e.ownerMu.RUnlock()
	if ok {
		return got, nil
	}
	got, err := e.owners(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("policy: resolve scope of %s %s: %w", ref.Kind, ref.ID, err)
	}
	e.ownerMu.Lock()
	if e.ownerGen == gen { // nothing changed since the read began
		if len(e.ownerCache) >= maxOwnerCache {
			// Probing made-up IDs caches empty lists; never let that grow
			// past a bound on a small machine.
			clear(e.ownerCache)
		}
		e.ownerCache[ref] = got
	}
	e.ownerMu.Unlock()
	return got, nil
}

// Ancestors returns ref's owners transitively, nearest first (breadth
// first), from the ownership cache. A cycle ends the walk.
func (e *Engine) Ancestors(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error) {
	visited := map[graph.ResourceRef]bool{ref: true}
	frontier := []graph.ResourceRef{ref}
	var out []graph.ResourceRef
	for len(frontier) > 0 {
		var next []graph.ResourceRef
		for _, n := range frontier {
			owners, err := e.directOwners(ctx, n)
			if err != nil {
				return nil, err
			}
			for _, o := range owners {
				if !visited[o] {
					visited[o] = true
					out = append(out, o)
					next = append(next, o)
				}
			}
		}
		frontier = next
	}
	return out, nil
}
