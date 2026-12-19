package reconcile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// ReasonStoppedForBackup: a backup has the app stopped, and it starts
// again by itself.
const ReasonStoppedForBackup = "StoppedForBackup"

// ReasonStartingAfterBackup: the app was started again and isn't serving
// yet.
const ReasonStartingAfterBackup = "StartingAfterBackup"

// startingFor is how long an app may take to serve again before whatever
// the platform says of it is shown.
const startingFor = 2 * time.Minute

// AppState is what runs of a Component in an Environment.
type AppState struct {
	// Stopped is true when none of its pods is left and none will be made.
	Stopped bool
	// Ready is true when a pod of it is serving.
	Ready bool
}

// AppStopper is the optional part of the application platform that stops
// an app for a backup (spec 032 plan decision 10). Each call may be
// repeated, and an app that isn't there is no error.
type AppStopper interface {
	StopApp(ctx context.Context, comp resource.Component, env resource.Environment) error
	StartApp(ctx context.Context, comp resource.Component, env resource.Environment) error
	AppState(ctx context.Context, comp resource.Component, env resource.Environment) (AppState, error)
}

// UseBackups lets the reconciler start an app again after the backup that
// stopped it.
func (r *DeploymentReconciler) UseBackups(points store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus], now func() time.Time) *DeploymentReconciler {
	r.points, r.now = points, now
	return r
}

// settleStop keeps d's app stopped while a backup needs it, and otherwise
// starts it and forgets the stop. held means d isn't deployed this pass: a
// deploy would start the app under the copy, so edits wait. Starting comes
// first and needs nothing but the platform: a Secret that can't be read
// must not keep an app down.
func (r *DeploymentReconciler) settleStop(ctx context.Context, d resource.Deployment) (_ resource.Deployment, held bool, err error) {
	stop := d.Status.Stop
	if stop == nil {
		return d, false, nil
	}
	var phase resource.RecoveryPointPhase
	if r.points != nil {
		p, err := r.points.Get(ctx, stop.RecoveryPoint)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return d, false, fmt.Errorf("read the backup that stopped the app: %w", err)
		}
		phase = p.Status.Phase
		if stop.Holds(phase, r.now()) {
			c := resource.Condition{Type: conditionReady, Status: resource.ConditionFalse, Reason: ReasonStoppedForBackup,
				Message:            "a backup has the app stopped so its files agree; it starts again by itself, at the latest at " + stop.Deadline.UTC().Format(time.RFC3339),
				LastTransitionTime: r.now()}
			if conditionUnchanged(d.Status.Conditions, c) {
				return d, true, nil
			}
			d.Status.Conditions = upsertCondition(d.Status.Conditions, keepTransitionTime(d.Status.Conditions, c))
			d, err = r.deployments.Update(ctx, d)
			return d, true, err
		}
	}
	stopper, ok := r.provider.(AppStopper)
	if !ok {
		return d, false, fmt.Errorf("start Deployment %s again: this platform can't", d.Metadata.ID)
	}
	comp := resource.Component{Metadata: resource.Metadata{ID: d.Spec.Component}}
	env := resource.Environment{Metadata: resource.Metadata{ID: ownerOf(d.Metadata, resource.KindEnvironment)}}
	if err := stopper.StartApp(ctx, comp, env); errors.Is(err, ErrProviderNotReady) {
		return d, false, RequeueAfter{} // soon after a restart
	} else if err != nil {
		return d, false, fmt.Errorf("start the app again after its backup: %w", err)
	}
	now := r.now()
	d.Status.Stop, d.Status.StartingSince = nil, &now
	d.Status.Conditions = upsertCondition(d.Status.Conditions, resource.Condition{Type: conditionReady, Status: resource.ConditionFalse,
		Reason: ReasonStartingAfterBackup, Message: startingMessage, LastTransitionTime: now})
	d, err = r.deployments.Update(ctx, d)
	return d, false, err
}

const startingMessage = "the backup is over and the app is starting again"

// starting replaces what the platform says of an app that was just started
// after a backup: for half a minute it can call it failed, or ready from
// before the stop (seen on kind, T009), and neither is so. d.Status's
// StartingSince, and not the condition, remembers it: a pass that can't
// reach the platform yet, after a restart, says that instead.
func (r *DeploymentReconciler) starting(ctx context.Context, d resource.Deployment, obs *DeploymentObservation) (bool, error) {
	since := d.Status.StartingSince
	if since == nil {
		return false, nil
	}
	if r.now == nil || r.now().Sub(*since) >= startingFor {
		obs.started = true
		return false, nil
	}
	if !obs.Ready && obs.Reason != ReasonDeployFailed && obs.Reason != ReasonProgressing {
		return true, nil // something else is wrong, and says what
	}
	if obs.Ready {
		serving, err := r.serving(ctx, d)
		if err != nil {
			return false, err
		}
		if serving {
			obs.started = true
			return false, nil
		}
	}
	obs.Ready, obs.Reason, obs.Message = false, ReasonStartingAfterBackup, startingMessage
	return true, nil
}

// serving reports whether a pod of d's app serves. The platform's own Ready
// is also True with no pods at all.
func (r *DeploymentReconciler) serving(ctx context.Context, d resource.Deployment) (bool, error) {
	stopper, ok := r.provider.(AppStopper)
	if !ok {
		return true, nil
	}
	comp, err := r.comps.Get(ctx, d.Spec.Component)
	if err != nil {
		return false, fmt.Errorf("read the started app's Component: %w", err)
	}
	env, err := r.envs.Get(ctx, ownerOf(d.Metadata, resource.KindEnvironment))
	if err != nil {
		return false, fmt.Errorf("read the started app's Environment: %w", err)
	}
	st, err := stopper.AppState(ctx, comp, env)
	return st.Ready, err
}
