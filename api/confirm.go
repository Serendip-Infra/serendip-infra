package api

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
)

// Before the console is given a secret's value, the person at it proves
// again that it's them (spec 035 plan decision 35): a console left open, or
// a session cookie taken from a browser, isn't enough. Only the session
// cookie needs it; a bearer token is asked for by its holder each hour, and
// isn't a browser left open.

const (
	// confirmedFor is how long one proof is good for.
	confirmedFor = 5 * time.Minute
	// confirmSkew is how far the identity provider's clock may be from ours.
	confirmSkew = time.Minute
)

// What a person is told when it didn't work.
const (
	confirmNotReady = "Asking for your password isn't ready yet. Try again in a minute."
	confirmNotDone  = "Your password wasn't confirmed. Try again."
)

// ProblemConfirmSignIn is the problem type of a request that needs the
// person to prove again that it's them, at GET /auth/confirm. Clients tell
// it apart from a plain 403 by this type.
const ProblemConfirmSignIn = "urn:serendip:problem:confirm-sign-in"

// noteConfirmed records that sess's person just proved it's them, unless
// it has ended meanwhile.
func (s *Sessions) noteConfirmed(sess *session) bool {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byHash[sess.hash] != sess || s.expiredLocked(sess, now) {
		return false
	}
	sess.confirmed, sess.confirmFailed = now, ""
	return true
}

// noteUnconfirmed keeps why a try didn't work, for the refusal its person
// sees next.
func (s *Sessions) noteUnconfirmed(sess *session, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.confirmFailed = why
}

func (s *Sessions) isConfirmed(sess *session) (ok bool, why string) {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	return !sess.confirmed.IsZero() && now.Sub(sess.confirmed) < confirmedFor, sess.confirmFailed
}

// confirmedKey holds whether the person proved lately it's them, and
// confirmFailedKey why their last try didn't work.
type (
	confirmedKey     struct{}
	confirmFailedKey struct{}
)

// withConfirmed marks ctx when sess's person proved lately it's them.
func (c *Console) withConfirmed(ctx context.Context, sess *session) context.Context {
	ok, why := c.Sessions.isConfirmed(sess)
	if !ok {
		return context.WithValue(ctx, confirmFailedKey{}, why)
	}
	return context.WithValue(ctx, confirmedKey{}, true)
}

// refuseUnconfirmed answers a console request whose person must prove again
// that it's them, and says whether it did.
func refuseUnconfirmed(w http.ResponseWriter, r *http.Request) bool {
	console := r.Context().Value(sessionContextKey{}) != nil
	if !console || r.Context().Value(confirmedKey{}) != nil {
		return false
	}
	detail, _ := r.Context().Value(confirmFailedKey{}).(string)
	if detail == "" {
		detail = "the console allows this only within 5 minutes of entering your password again"
	}
	writeProblemType(w, ProblemConfirmSignIn, http.StatusForbidden, "enter your password again", detail, audit.RequestIDFrom(r.Context()))
	return true
}

// confirmerFor is the Confirmer for r's listener, as loginFor.
func (c *Console) confirmerFor(r *http.Request) identity.Confirmer {
	if overTLS(r) {
		return c.TLSConfirm()
	}
	return c.Confirm()
}

// confirm sends a signed-in browser to prove again whose it is. Only the
// console starts this, or the person by hand: another site's page gets no
// session (the cookie is SameSite=Strict), and an app under the console's
// domain, the same site, is told apart by Sec-Fetch-Site, which a browser
// sends to https and localhost addresses. Whatever
// happens, the person ends up where they were: only the server knows
// whether it worked, and it says so when the value is asked for.
func (c *Console) confirm(w http.ResponseWriter, r *http.Request) {
	if from := r.Header.Get("Sec-Fetch-Site"); from != "" && from != "same-origin" && from != "none" {
		c.signinError(w, r, "invalid_request")
		return
	}
	var sess *session
	if ck, err := r.Cookie(sessionCookieName(r)); err == nil {
		sess = c.Sessions.lookup(ck.Value)
	}
	if sess == nil {
		c.signinError(w, r, "expired")
		return
	}
	p := pendingLogin{ret: safeReturn(r.URL.Query().Get("return")), confirms: sess}
	cf := c.confirmerFor(r)
	if cf == nil {
		log.Printf("api: confirming a sign-in isn't available yet (request %s)", audit.RequestIDFrom(r.Context()))
		c.Sessions.noteUnconfirmed(sess, confirmNotReady)
		http.Redirect(w, r, p.ret, http.StatusSeeOther)
		return
	}
	c.sendToProvider(w, r, p, cf.ConfirmURL, func() {
		c.Sessions.noteUnconfirmed(sess, confirmNotReady)
		http.Redirect(w, r, p.ret, http.StatusSeeOther)
	})
}

// finishConfirm checks the answer to a pending confirm: a person who has
// just signed in, and the very one whose session asked. The session comes
// from p, not a cookie: the browser arrives from another site, so it sent
// none, and the state cookie has shown it's the browser that asked.
func (c *Console) finishConfirm(r *http.Request, p pendingLogin, code string) {
	reqID := audit.RequestIDFrom(r.Context())
	refuse := func(shown, why string, args ...any) {
		c.Sessions.noteUnconfirmed(p.confirms, shown)
		log.Printf("api: a sign-in wasn't confirmed (request %s): "+why, append([]any{reqID}, args...)...)
	}
	cf := c.confirmerFor(r)
	if code == "" || cf == nil {
		refuse(confirmNotDone, "the identity provider gave no code, or isn't ready")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), providerCallTimeout)
	defer cancel()
	sub, at, err := cf.Confirmed(ctx, code, p.verifier, p.nonce)
	if err != nil {
		refuse(confirmNotDone, "%v", err)
		return
	}
	if at.Before(p.created.Add(-confirmSkew)) || at.After(c.now().Add(confirmSkew)) {
		refuse("The sign-in service's clock differs from Serendip's. An administrator must correct it.", "the identity provider says they signed in at %s, not now", at.UTC().Format(time.RFC3339))
		return
	}
	if err := p.confirms.acquire(ctx); err != nil {
		refuse(confirmNotDone, "%v", err)
		return
	}
	person := p.confirms.principal
	p.confirms.release()
	if sub != person.Subject {
		refuse("Someone else signed in there. Use your own account.", "someone other than %s signed in", identity.Actor(person))
		return
	}
	if !c.Sessions.noteConfirmed(p.confirms) {
		refuse(confirmNotDone, "the session has ended")
		return
	}
	log.Printf("api: %s confirmed their sign-in (request %s)", identity.Actor(person), reqID)
}
