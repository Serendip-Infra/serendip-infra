package main

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// confirmRetry is how long after a first failed try the next one comes,
	// twice as long each time up to confirmRetryMax. The first is soon:
	// ThunderID refuses one of two sign-ins of the administrator in the same
	// second, and at startup others sign in too.
	confirmRetry    = 5 * time.Second
	confirmRetryMax = time.Minute
	// confirmRecheck is how often the provider's side is looked at again.
	confirmRecheck = time.Hour
	// confirmTimeout bounds one try.
	confirmTimeout = 2 * time.Minute
)

// lazyConfirmer holds the console's way to have a person prove again that
// it's them, once the provider has the client for it.
type lazyConfirmer struct{ lazy[*oidc.Confirmer] }

// client returns it, or nil while it isn't ready: api.Console's Confirm.
func (l *lazyConfirmer) client() identity.Confirmer {
	c, err := l.get()
	if err != nil {
		return nil
	}
	return c
}

// confirms keeps it ready for each of the console's listeners (spec 035
// plan decision 35), under the issuer and domain in use. It works in the
// background, so nothing waits for it: without it the console shows no
// secret's value.
type confirms struct {
	// make readies the provider's client for a callback, and answers the
	// Confirmer over it and whether anything was written there.
	make func(ctx context.Context, issuer, callback string) (*oidc.Confirmer, bool, error)
	// record notes in Activity what was written for a callback.
	record func(ctx context.Context, callback string) error
	now    func() time.Time
	// after calls f once d has passed: time.AfterFunc.
	after func(d time.Duration, f func())

	plain, tls confirmListener

	mu     sync.Mutex
	issuer string
	busy   bool // a pass runs
	again  bool // and something changed since it began
}

// confirmListener is one listener's; all but the Confirmer itself is guarded
// by confirms.mu.
type confirmListener struct {
	lazyConfirmer
	callback           string // "" for none
	checkedAt, retryAt time.Time
	retryIn            time.Duration // the wait after the last failure, 0 for none
	unrecorded         bool          // written, but not in Activity yet
}

// afresh forgets what was made, and when.
func (l *confirmListener) afresh() {
	l.clear()
	l.checkedAt, l.retryAt, l.retryIn = time.Time{}, time.Time{}, 0
}

// serveTLS says which callback the console has over TLS, "" for none.
func (c *confirms) serveTLS(callback string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if callback != c.tls.callback {
		c.tls.afresh()
		c.tls.callback = callback
	}
}

// follow has both ready under issuer, soon. One for another issuer goes at
// once: it would send people where sign-in isn't.
func (c *confirms) follow(ctx context.Context, issuer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if issuer != c.issuer {
		c.issuer = issuer
		for _, l := range []*confirmListener{&c.plain, &c.tls} {
			l.afresh()
		}
	}
	c.startLocked(context.WithoutCancel(ctx))
}

// startLocked has a pass run, now or after the one that runs.
func (c *confirms) startLocked(ctx context.Context) {
	if c.busy {
		c.again = true
		return
	}
	c.busy = true
	go c.work(ctx)
}

func (c *confirms) work(ctx context.Context) {
	for {
		c.ready(ctx, &c.plain)
		c.ready(ctx, &c.tls)
		c.mu.Lock()
		if !c.again {
			c.busy = false
			c.mu.Unlock()
			return
		}
		c.again = false
		c.mu.Unlock()
	}
}

// ready makes l's Confirmer, or looks again at the provider's side of it. If
// that can't be done l has none: what it rests on isn't known.
func (c *confirms) ready(base context.Context, l *confirmListener) {
	c.mu.Lock()
	issuer, callback, now := c.issuer, l.callback, c.now()
	skip := callback == "" || issuer == "" || now.Before(l.retryAt) || (now.Sub(l.checkedAt) < confirmRecheck && !l.unrecorded)
	c.mu.Unlock()
	if skip {
		return
	}
	ctx, cancel := context.WithTimeout(base, confirmTimeout)
	defer cancel()
	made, wrote, err := c.make(ctx, issuer, callback)

	c.mu.Lock()
	defer c.mu.Unlock()
	if issuer != c.issuer || callback != l.callback {
		return // they moved meanwhile, and follow asked for another pass
	}
	if err != nil {
		l.clear()
		l.retryIn = min(max(2*l.retryIn, confirmRetry), confirmRetryMax)
		l.checkedAt, l.retryAt = time.Time{}, c.now().Add(l.retryIn)
		log.Printf("serendipd: the console can't show secrets' values yet, trying again in %s: %v", l.retryIn, err)
		c.after(l.retryIn, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.startLocked(base)
		})
		return
	}
	if l.checkedAt.IsZero() {
		log.Printf("serendipd: entering the password again enabled (callback %s, issuer %s)", callback, issuer)
	}
	l.set(made)
	l.checkedAt, l.retryAt, l.retryIn = c.now(), time.Time{}, 0
	if l.unrecorded = l.unrecorded || wrote; l.unrecorded {
		if err := c.record(ctx, callback); err != nil {
			log.Printf("serendipd: the password-again sign-in isn't in Activity yet: %v", err)
			return
		}
		l.unrecorded = false
	}
}

// newConfirms is confirms over ThunderID; ensure is its
// thunderid.HTTPS.EnsureConfirm.
func newConfirms(client *kubernetes.Client, db *sql.DB, callback string, ensure func(ctx context.Context, issuer, callback string) (bool, error)) *confirms {
	c := &confirms{now: time.Now, after: func(d time.Duration, f func()) { time.AfterFunc(d, f) }, plain: confirmListener{callback: callback}}
	c.record = func(ctx context.Context, callback string) error {
		return sqlite.RecordConfirmClient(audit.WithInterface(audit.WithActor(ctx, reconcile.ActorName), reconcile.InterfaceName), db, callback)
	}
	c.make = func(ctx context.Context, issuer, callback string) (*oidc.Confirmer, bool, error) {
		v, err := oidc.NewVerifier(oidc.Config{Issuer: issuer, Audience: thunderid.ConfirmClientID,
			JWKSURL: thunderid.JWKSProxyURL(client), HTTPClient: client.HTTPClient()})
		if err != nil {
			return nil, false, err
		}
		made, err := oidc.NewConfirmer(oidc.RPConfig{Issuer: issuer, BackChannelURL: thunderid.ProxyBaseURL(client),
			ClientID: thunderid.ConfirmClientID, RedirectURL: callback, Verifier: v, HTTPClient: client.HTTPClient()})
		if err != nil {
			return nil, false, err
		}
		wrote, err := ensure(ctx, issuer, callback)
		return made, wrote, err
	}
	return c
}
