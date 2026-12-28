package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// PlatformProtector is the application platform capability's part of
// protection (spec 035 plan decision 10): rules inside the cluster that
// refuse, or only report, a change to the platform's objects by anyone but
// user and the platform's own controllers. The rules hold while Serendip is
// stopped.
type PlatformProtector interface {
	// Protection answers what the cluster holds now. It changes nothing.
	Protection(ctx context.Context, user string) (resource.ProtectionInCluster, error)
	// Protect makes the cluster hold mode. user must be who the cluster
	// takes Serendip to be, or Serendip locks itself out.
	Protect(ctx context.Context, mode resource.ProtectionMode, user string) error
	// PlatformAPI answers whether other pods can reach the platform's own
	// API. It changes nothing.
	PlatformAPI(ctx context.Context) (resource.PlatformAPI, error)
}

// DirectChangeReader reports the changes to the platform's objects that went
// around Serendip, newest first (spec 035 plan decision 13). It's as complete
// as the cluster's own record: a deletion, of an object or a field, leaves
// nothing there, nor does a change that was written over since.
type DirectChangeReader interface {
	DirectChanges(ctx context.Context) ([]resource.DirectChange, error)
}

// ErrProtectionNotAllowed is wrapped when the cluster has such rules and
// doesn't let Serendip read or write them.
var ErrProtectionNotAllowed = errors.New("the cluster doesn't let Serendip manage its admission rules")

// ProtectionRef is the one protection setting, for the engine.
var ProtectionRef = graph.ResourceRef{Kind: resource.KindProtection, ID: "platform"}

// Reasons on the protection setting's conditions.
const (
	ReasonProtectionEnforced     = "Enforced"
	ReasonProtectionReportOnly   = "ReportOnly"
	ReasonProtectionMissing      = "Missing"
	ReasonProtectionChanged      = "Changed"
	ReasonProtectionNotAvailable = "NotAvailable"
	ReasonProtectionNotAllowed   = "NotAllowed"
	ReasonProtectionFailed       = "ApplyFailed"
	ReasonProtectionUnreachable  = "ClusterUnreachable"
	ReasonIdentityOwn            = "OwnName"
	ReasonIdentityForeign        = "NotItsOwn"
	ReasonPlatformAPIClosed      = "Closed"
	ReasonPlatformAPIOpen        = "Open"
	ReasonPlatformAPINoPods      = "MatchesNothing"
	ReasonPlatformAPINone        = "NotInstalled"
	ReasonPlatformAPIUnread      = "NotRead"
)

// ProtectionReconciler keeps the cluster at the protection setting. It reads
// what's there on every pass, so protection that somebody removed is put back
// at the next one, and Activity has an entry for both.
type ProtectionReconciler struct {
	store     store.ProtectionStore
	protector PlatformProtector
	whoAmI    func(context.Context) (string, error)
	self      string
	now       func() time.Time
}

// NewProtectionReconciler returns the setting's reconciler. self is
// Serendip's own name in the cluster, and whoAmI asks the cluster for the one
// it goes by. A nil protector is a Serendip without a cluster.
func NewProtectionReconciler(s store.ProtectionStore, protector PlatformProtector, whoAmI func(context.Context) (string, error), self string) *ProtectionReconciler {
	return &ProtectionReconciler{store: s, protector: protector, whoAmI: whoAmI, self: self, now: time.Now}
}

// Reconcile looks, applies what differs once Serendip goes by its own name,
// looks again, and writes the status when it changed.
func (r *ProtectionReconciler) Reconcile(ctx context.Context, _ graph.ResourceRef) error {
	s, err := r.store.GetProtection(ctx)
	if err != nil {
		return fmt.Errorf("protection: read the setting: %w", err)
	}
	if r.protector == nil {
		const none = "Serendip runs without a cluster"
		return r.write(ctx, s, resource.InClusterNotAvailable,
			stepFalse(ReasonProtectionNotAvailable, none), stepFalse(ReasonProtectionNotAvailable, none), stepFalse(ReasonProtectionNotAvailable, none))
	}

	who, whoErr := r.whoAmI(ctx)
	identity := r.identity(who, whoErr)
	closed := r.platformAPI(ctx)
	found, err := r.protector.Protection(ctx, r.self)
	if err != nil {
		return r.retry(r.write(ctx, s, s.Status.InCluster, protectionUnknown(err), identity, closed))
	}
	want := resource.ProtectionInCluster(s.Mode)
	// Under another name only refusing is lifted: Serendip may be what the
	// cluster refuses then, and an Owner's change to report is the way out.
	lifts := whoErr == nil && s.Mode == resource.ProtectionReport && (found == resource.InClusterEnforce || found == resource.InClusterChanged)
	if found == want || found == resource.InClusterNotAvailable || !identity.ready() && !lifts {
		return r.write(ctx, s, found, r.seen(found, want, identity.ready()), identity, closed)
	}

	// It was as set, and isn't any more: that's written before it's put
	// back, so the gap has an entry even when putting it back fails.
	if s.Status.ObservedGeneration == s.Generation && s.Status.InCluster == want {
		log.Printf("serendipd: protection: the cluster's rules are %s, and were %s; putting them back", found, want)
		if err := r.write(ctx, s, found, protectionSeen(found, identity.ready()), identity, closed); err != nil {
			return err
		}
		if s, err = r.store.GetProtection(ctx); err != nil {
			return fmt.Errorf("protection: read the setting: %w", err)
		}
		want = resource.ProtectionInCluster(s.Mode)
	}
	applyErr := r.protector.Protect(ctx, s.Mode, r.self)
	if now, err := r.protector.Protection(ctx, r.self); err == nil {
		found = now
	} else if applyErr == nil {
		applyErr = err
	}
	protected := r.seen(found, want, identity.ready())
	if applyErr != nil {
		protected = protectionFailed(applyErr)
		if errors.Is(applyErr, ErrProtectionNotAllowed) {
			log.Printf("serendipd: protection: %v", applyErr)
		}
	}
	err = r.write(ctx, s, found, protected, identity, closed)
	if applyErr != nil || found != want {
		return r.retry(err)
	}
	return err
}

// retry asks for an early next pass, unless err is already one.
func (r *ProtectionReconciler) retry(err error) error {
	if err != nil {
		return err
	}
	return RequeueAfter{}
}

func (r *ProtectionReconciler) identity(who string, err error) stepResult {
	switch {
	case err != nil:
		return stepResult{status: resource.ConditionUnknown, reason: ReasonProtectionUnreachable, message: err.Error()}
	case who != r.self:
		return stepFalse(ReasonIdentityForeign, fmt.Sprintf("the cluster knows Serendip as %s, which it can't tell from an administrator: "+
			"make Serendip's own with `serendipd cluster-identity ensure`, then restart it", who))
	}
	return stepTrue(ReasonIdentityOwn, "the cluster knows Serendip as "+who)
}

// platformAPI is the PlatformAPIClosed condition.
func (r *ProtectionReconciler) platformAPI(ctx context.Context) stepResult {
	api, err := r.protector.PlatformAPI(ctx)
	if err != nil {
		return stepResult{status: resource.ConditionUnknown, reason: ReasonPlatformAPIUnread, message: "can't tell whether pods reach the platform's own API: " + err.Error()}
	}
	switch api.State {
	case resource.PlatformAPIClosed:
		return stepTrue(ReasonPlatformAPIClosed, "the cluster's network policies let no other pod reach the platform's own API. Whether its network enforces them isn't checked")
	case resource.PlatformAPIOpen:
		return stepFalse(ReasonPlatformAPIOpen, "other pods may reach the platform's own API, which asks for no sign-in. "+api.Detail)
	case resource.PlatformAPINoPods:
		return stepFalse(ReasonPlatformAPINoPods, "the network rule that closes the platform's own API matches nothing: no pod of that API was found")
	case resource.PlatformAPINotInstalled:
		return stepResult{status: resource.ConditionUnknown, reason: ReasonPlatformAPINone, message: "neither a pod of the platform's own API nor the rule that closes it was found: the platform isn't installed, or not completely"}
	}
	return stepResult{status: resource.ConditionUnknown, reason: ReasonProtectionFailed, message: fmt.Sprintf("unknown answer %q", api.State)}
}

// seen is protectionSeen, which also says when the setting waits for
// Serendip's own name.
func (r *ProtectionReconciler) seen(found, want resource.ProtectionInCluster, own bool) stepResult {
	res := protectionSeen(found, own)
	if !own && found != want && found != resource.InClusterNotAvailable {
		res.message += ". The setting (" + string(want) + ") isn't applied: it waits until Serendip goes by its own name there"
	}
	return res
}

// protectionSeen is the Protected condition for what the cluster holds; own
// says Serendip goes by its own name.
func protectionSeen(found resource.ProtectionInCluster, own bool) stepResult {
	switch found {
	case resource.InClusterEnforce:
		if !own {
			return stepTrue(ReasonProtectionEnforced, "the cluster refuses changes to the platform's objects, Serendip's own too while it doesn't go by its own name")
		}
		return stepTrue(ReasonProtectionEnforced, "the cluster refuses changes to the platform's objects that aren't Serendip's. A cluster administrator can still remove this")
	case resource.InClusterReport:
		return stepFalse(ReasonProtectionReportOnly, "the cluster warns about changes that aren't Serendip's, and lets them through")
	case resource.InClusterNotAvailable:
		return stepFalse(ReasonProtectionNotAvailable, "this cluster has no admission rules of its own (Kubernetes 1.30 or later has them)")
	}
	reason, message := ReasonProtectionMissing, "the cluster doesn't hold all of the protection"
	if found == resource.InClusterChanged {
		reason, message = ReasonProtectionChanged, "the protection in the cluster isn't as Serendip writes it"
	}
	return stepFalse(reason, message)
}

// protectionUnknown is the Protected condition when looking failed.
func protectionUnknown(err error) stepResult {
	if errors.Is(err, ErrProtectionNotAllowed) {
		return stepFalse(ReasonProtectionNotAllowed, err.Error())
	}
	return stepResult{status: resource.ConditionUnknown, reason: ReasonProtectionUnreachable, message: "can't tell what the cluster holds: " + err.Error()}
}

// protectionFailed is the Protected condition when applying failed.
func protectionFailed(err error) stepResult {
	if errors.Is(err, ErrProtectionNotAllowed) {
		return stepFalse(ReasonProtectionNotAllowed, err.Error())
	}
	return stepFalse(ReasonProtectionFailed, err.Error())
}

// sameFailure keeps the stored message of a failure that goes on: an error's
// text can differ at every try (a port number), and that isn't news.
func sameFailure(was []resource.Condition, typ string, c stepResult) stepResult {
	if old := findCondition(was, typ); old != nil && old.Status == c.status && old.Reason == c.reason &&
		(c.reason == ReasonProtectionUnreachable || c.reason == ReasonProtectionFailed || c.reason == ReasonPlatformAPIUnread) {
		c.message = old.Message
	}
	return c
}

func (r *ProtectionReconciler) write(ctx context.Context, s resource.ProtectionSetting, in resource.ProtectionInCluster, protected, identity, closed stepResult) error {
	st := resource.ProtectionStatus{ObservedGeneration: s.Generation, InCluster: in, Conditions: slices.Clone(s.Status.Conditions)}
	protected = sameFailure(s.Status.Conditions, resource.ProtectionProtected, protected)
	identity = sameFailure(s.Status.Conditions, resource.ProtectionIdentity, identity)
	closed = sameFailure(s.Status.Conditions, resource.ProtectionPlatformAPI, closed)
	now := r.now()
	st.Conditions = setCondition(st.Conditions, resource.ProtectionProtected, protected.status, protected.reason, protected.message, now)
	st.Conditions = setCondition(st.Conditions, resource.ProtectionIdentity, identity.status, identity.reason, identity.message, now)
	st.Conditions = setCondition(st.Conditions, resource.ProtectionPlatformAPI, closed.status, closed.reason, closed.message, now)
	if err := r.store.SetProtectionStatus(ctx, st); err != nil {
		return fmt.Errorf("protection: write status: %w", err)
	}
	return nil
}
