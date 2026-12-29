package reconcile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// PersonAccessStore keeps PersonAccess resources.
type PersonAccessStore = store.Store[resource.PersonAccessSpec, resource.PersonAccessStatus]

const (
	// accessWriteTimeout bounds a change, which finishes even when whoever
	// asked for it goes away.
	accessWriteTimeout = 10 * time.Second
	// accessWriteTries is how often a change is tried again when the
	// reconciler wrote the status meanwhile.
	accessWriteTries = 5
	// stampRecheck is how often the provider is asked whether it still has a
	// person's stamp.
	stampRecheck = time.Hour
)

// PersonAccessWriter blocks people and signs them out everywhere. Each change
// counts from the person's next request, whether or not the identity provider
// can be reached. Callers have checked who may do it (policy's
// CheckManagePerson and CheckOwnersRemain) and hold its lock.
type PersonAccessWriter struct {
	store  PersonAccessStore
	access *identity.Access
	mu     sync.Mutex
}

// NewPersonAccessWriter returns the one writer of s, which tells access.
func NewPersonAccessWriter(s PersonAccessStore, access *identity.Access) *PersonAccessWriter {
	return &PersonAccessWriter{store: s, access: access}
}

// Block refuses the person until Unblock. Their sign-ins end with it, so one
// in the wrong hands doesn't come back when they're unblocked.
func (w *PersonAccessWriter) Block(ctx context.Context, person string) (resource.PersonAccess, error) {
	return w.change(ctx, person, func(s *resource.PersonAccessSpec) {
		if !s.Blocked {
			s.Blocked, s.SignInStamp = true, rand.Text()
		}
	})
}

// Unblock lets the person sign in again, with the roles and groups they have.
func (w *PersonAccessWriter) Unblock(ctx context.Context, person string) (resource.PersonAccess, error) {
	return w.change(ctx, person, func(s *resource.PersonAccessSpec) { s.Blocked, s.Removed = false, false })
}

// SignOut ends every sign-in the person has.
func (w *PersonAccessWriter) SignOut(ctx context.Context, person string) (resource.PersonAccess, error) {
	return w.change(ctx, person, func(s *resource.PersonAccessSpec) { s.SignInStamp = rand.Text() })
}

// Remove refuses the person from now on, in one transaction with record, which
// writes the rest of their removal. Access has it once this answers.
func (w *PersonAccessWriter) Remove(ctx context.Context, db store.Atomic, person string, record func(ctx context.Context, tx store.Tx) error) error {
	st, ok := w.store.(interface {
		store.TxCreator[resource.PersonAccessSpec, resource.PersonAccessStatus]
		store.TxUpdater[resource.PersonAccessSpec, resource.PersonAccessStatus]
	})
	if !ok {
		return errors.New("reconcile: the store of people's access has no transactions")
	}
	_, err := w.write(ctx, person, func(s *resource.PersonAccessSpec) {
		if !s.Blocked {
			s.SignInStamp = rand.Text()
		}
		s.Blocked, s.Removed = true, true
	}, func(ctx context.Context, pa resource.PersonAccess, isNew, changed bool) (saved resource.PersonAccess, err error) {
		err = db.Atomically(ctx, func(tx store.Tx) error {
			switch saved = pa; {
			case !changed:
			case isNew:
				saved, err = st.CreateIn(ctx, tx, pa)
			default:
				saved, err = st.UpdateIn(ctx, tx, pa)
			}
			if err != nil {
				return err
			}
			return record(ctx, tx)
		})
		return saved, err
	})
	return err
}

func (w *PersonAccessWriter) change(ctx context.Context, person string, edit func(*resource.PersonAccessSpec)) (resource.PersonAccess, error) {
	return w.write(ctx, person, edit, func(ctx context.Context, pa resource.PersonAccess, isNew, changed bool) (resource.PersonAccess, error) {
		switch {
		case !changed:
			return pa, nil
		case isNew:
			return w.store.Create(ctx, pa)
		}
		return w.store.Update(ctx, pa)
	})
}

// write has save store the person's access as edit leaves it, again when the
// reconciler was quicker.
func (w *PersonAccessWriter) write(ctx context.Context, person string, edit func(*resource.PersonAccessSpec),
	save func(ctx context.Context, pa resource.PersonAccess, isNew, changed bool) (resource.PersonAccess, error)) (resource.PersonAccess, error) {
	if person == "" {
		return resource.PersonAccess{}, fmt.Errorf("%w: a person's ID is needed", resource.ErrValidation)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accessWriteTimeout)
	defer cancel()
	w.mu.Lock()
	defer w.mu.Unlock()
	for try := 1; ; try++ {
		pa, err := w.store.Get(ctx, person)
		isNew := errors.Is(err, store.ErrNotFound)
		if err != nil && !isNew {
			return pa, fmt.Errorf("read the person's access: %w", err)
		}
		if isNew {
			pa = resource.PersonAccess{Metadata: resource.Metadata{ID: person, Name: person, Kind: resource.KindPersonAccess}}
		}
		was := pa.Spec
		edit(&pa.Spec)
		saved, err := save(ctx, pa, isNew, pa.Spec != was)
		if errors.Is(err, store.ErrConflict) && try < accessWriteTries {
			continue
		}
		if err != nil {
			return pa, fmt.Errorf("write the person's access: %w", err)
		}
		if pa.Spec != was {
			w.access.Set(person, AccessStateOf(saved))
		}
		return saved, nil
	}
}

// AccessStateOf is what a stored PersonAccess says to identity.Access.
func AccessStateOf(pa resource.PersonAccess) identity.AccessState {
	return identity.AccessState{Blocked: pa.Spec.Blocked, SignInStamp: pa.Spec.SignInStamp, Version: pa.Metadata.ResourceVersion}
}

// SignInEnder is the identity provider's part of signing a person out
// everywhere. Its errors are identity.PeopleManager's, or
// identity.ErrUnsupported for a provider that can't.
type SignInEnder interface {
	// EndSignIns ends the person's browser sign-ins at the provider.
	EndSignIns(ctx context.Context, person string) error
	// StampSignIns has every later sign-in's tokens carry stamp, and answers
	// whether that had to be changed. One that wasn't kept is an error.
	StampSignIns(ctx context.Context, person, stamp string) (changed bool, err error)
}

// Reasons on PersonAccessSignInsEnded.
const (
	ReasonSignInsEnded        = "Ended"
	ReasonSignInsPersonGone   = "PersonGone"
	ReasonSignInsNotSupported = "NotSupported"
)

// PersonAccessReconciler has the identity provider end the sign-ins that
// Serendip already refuses.
type PersonAccessReconciler struct {
	store   PersonAccessStore
	access  *identity.Access
	sign    SignInEnder
	now     func() time.Time
	checked map[string]time.Time // when the provider was last seen to have the stamp
}

// NewPersonAccessReconciler returns the reconciler. It also keeps access in
// step with the store.
func NewPersonAccessReconciler(s PersonAccessStore, access *identity.Access, sign SignInEnder) *PersonAccessReconciler {
	return &PersonAccessReconciler{store: s, access: access, sign: sign, now: time.Now, checked: map[string]time.Time{}}
}

// Reconcile ends the person's sign-ins at the provider, then gives it the new
// stamp: the other way round, a browser still signed in could get a token
// with the new one.
func (r *PersonAccessReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	pa, err := r.store.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		delete(r.checked, ref.ID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("person access: read %s: %w", ref.ID, err)
	}
	r.access.Set(ref.ID, AccessStateOf(pa))
	stamp := pa.Spec.SignInStamp
	if stamp == "" {
		return nil
	}
	old := findCondition(pa.Status.Conditions, resource.PersonAccessSignInsEnded)
	settled := pa.Status.ObservedStamp == stamp && old != nil && (old.Status == resource.ConditionTrue || old.Reason == ReasonSignInsNotSupported)
	if settled && (old.Reason != ReasonSignInsEnded || r.now().Sub(r.checked[ref.ID]) < stampRecheck) {
		return nil
	}

	if !settled {
		err = r.sign.EndSignIns(ctx, ref.ID)
	}
	changed := false
	if err == nil {
		changed, err = r.sign.StampSignIns(ctx, ref.ID, stamp)
	}
	res := stepTrue(ReasonSignInsEnded, "every earlier sign-in has ended, and they can sign in again unless they're blocked")
	retry := false
	switch {
	case err == nil:
		r.checked[ref.ID] = r.now()
	case errors.Is(err, identity.ErrUnknownSubject):
		res = stepTrue(ReasonSignInsPersonGone, "the identity provider doesn't have this person any more")
	case errors.Is(err, identity.ErrUnsupported):
		res = stepFalse(ReasonSignInsNotSupported, "the identity provider can't end sign-ins: those outside the console last until their tokens expire")
	default:
		retry = true
		if settled { // nothing was found wrong: ask again later
			log.Printf("person access: whether the identity provider has %s's stamp can't be read: %v", ref.ID, err)
			return RequeueAfter{}
		}
		res = stepFalse(ReasonProviderNotReady, "earlier sign-ins are refused already. The identity provider couldn't be told yet, so new ones wait until it is")
	}

	next := pa.Status
	next.ObservedStamp = stamp
	next.Conditions = setCondition(slices.Clone(pa.Status.Conditions), resource.PersonAccessSignInsEnded, res.status, res.reason, res.message, r.now())
	if changed && err == nil { // a time on each failed try would be a write each time, and so another try at once
		at := r.now().UTC()
		next.StampedAt = &at
	}
	if !reflect.DeepEqual(next, pa.Status) {
		if retry {
			log.Printf("person access: %s's sign-ins can't be ended at the identity provider, trying again: %v", ref.ID, err)
		}
		pa.Status = next
		if _, err := r.store.Update(ctx, pa); err != nil {
			delete(r.checked, ref.ID)
			return fmt.Errorf("person access: write %s's status: %w", ref.ID, err)
		}
	}
	return requeueWhen(nil, retry)
}
