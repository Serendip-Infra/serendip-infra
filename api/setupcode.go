package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The setup code (spec 033 plan decisions 4 and 5). Before anyone can sign
// in, whoever holds the one-time code written beside the store may set the
// install up: a request carrying "Authorization: Setup <code>" is the setup
// principal, which may call the setup routes and nothing else. Nobody holds
// roles yet, so the policy engine never sees it.

// principalSetup is the setup code's holder. It's private to the API: no
// role can be assigned to it.
const principalSetup resource.PrincipalType = "setup"

// SetupCodeAlphabet is the setup code's 32 letters, none easily misread
// (no 0/O, no 1/I): 16 of them are 80 bits.
const SetupCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NormalizeSetupCode is a typed code as it's compared: upper case, with
// hyphens and spaces gone.
func NormalizeSetupCode(code string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ':
			return -1
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, code)
}

// SetupCodeHash is the hex SHA-256 of a code, as the store keeps it.
func SetupCodeHash(code string) string {
	sum := sha256.Sum256([]byte(NormalizeSetupCode(code)))
	return hex.EncodeToString(sum[:])
}

// SetupAccess is what the API reads of the setup state, from serendipd.
type SetupAccess struct {
	// State is the setup state; "" when it's undecided or never recorded.
	State func() resource.SetupState
	// CodeHash is the live code's hash; "" once the code stops working.
	CodeHash func() string
	// Setup is the whole setup as serendipd holds it; nil when it's
	// undecided. Optional.
	Setup func() *resource.Setup
	// Saved, when set, is told of every setup the API writes, so
	// serendipd's copy follows (confirm).
	Saved func(resource.Setup)
}

// WithSetup gives the API the setup state and the code. Without it there
// are no setup routes but GET /v1/setup, which answers "done".
func WithSetup(s SetupAccess) ServerOption {
	return func(o *serverOptions) { o.setup = &setupCodes{access: s, now: time.Now} }
}

// Limits on wrong codes: five in a minute lock setup for a minute, then
// twice as long each time, at most 15 minutes.
const (
	setupTriesPerMinute = 5
	setupFirstLock      = time.Minute
	setupMaxLock        = 15 * time.Minute
)

// setupCodes checks codes and counts wrong ones. Safe for concurrent use.
type setupCodes struct {
	access SetupAccess
	now    func() time.Time

	mu          sync.Mutex
	wrong       []time.Time
	lockedUntil time.Time
	lockFor     time.Duration
}

// check answers the setup caller's actor for a right code, or the status and
// reason to refuse with. A locked check isn't counted.
//
// A refusal is audited unless setup is locked: a try while locked isn't
// counted or recorded, so at most five rows are written per lock, however
// often someone without the code calls.
func (s *setupCodes) check(code string) (actor string, status int, reason string, retry time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Before(s.lockedUntil) {
		return "", http.StatusTooManyRequests, "deny: setup locked after wrong codes", s.lockedUntil.Sub(now)
	}
	want := s.access.CodeHash()
	if want == "" {
		// Counted like a wrong code, so its rows are bounded the same way
		// after setup as before it (RP-289).
		reason = "deny: the setup code no longer works"
		if locked := s.countWrong(now); locked > 0 {
			reason += fmt.Sprintf("; setup locked for %v", locked)
		}
		return "", http.StatusUnauthorized, reason, 0
	}
	got := SetupCodeHash(code)
	if code != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 {
		// Never any part of the code: the actor is in every audit row.
		return "setup", 0, "", 0
	}
	if code == "" {
		reason = "deny: no setup code"
	} else {
		reason = "deny: wrong setup code"
	}
	if locked := s.countWrong(now); locked > 0 {
		reason += fmt.Sprintf("; setup locked for %v", locked)
	}
	return "", http.StatusUnauthorized, reason, 0
}

// countWrong counts a wrong try, and answers how long setup is now locked
// for when this try locked it.
func (s *setupCodes) countWrong(now time.Time) time.Duration {
	keep := s.wrong[:0]
	for _, t := range s.wrong {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	s.wrong = append(keep, now)
	if len(s.wrong) >= setupTriesPerMinute {
		s.lockFor = min(max(2*s.lockFor, setupFirstLock), setupMaxLock)
		s.lockedUntil = now.Add(s.lockFor)
		s.wrong = nil
		return s.lockFor
	}
	return 0
}

// setupToken is the code in "Authorization: Setup <code>".
func setupToken(r *http.Request) (string, bool) {
	const prefix = "Setup "
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, prefix) {
		return "", false
	}
	return strings.TrimSpace(h[len(prefix):]), true
}

// authenticate resolves a Setup credential, or answers the refusal, audited.
func (s *setupCodes) authenticate(w http.ResponseWriter, r *http.Request, record dbForAudit, code string) (context.Context, bool) {
	reqID := audit.RequestIDFrom(r.Context())
	actor, status, reason, retry := s.check(code)
	if status == 0 {
		ctx := withCaller(r.Context(), policy.Principal{Type: principalSetup, ID: actor})
		return audit.WithActor(ctx, actor), true
	}
	if record != nil && status != http.StatusTooManyRequests {
		ctx := audit.WithActor(r.Context(), "setup:refused")
		if err := record(ctx, resource.KindSetup, "setup", reason); err != nil {
			log.Printf("api: audit a refused setup code (request %s): %v", reqID, err)
		}
	}
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		WriteProblem(w, status, "too many wrong setup codes", fmt.Sprintf("setup is locked for %d seconds after wrong codes", int(retry.Seconds())+1), reqID)
		return nil, false
	}
	detail := "missing or invalid setup code"
	if st := s.state(); st != resource.SetupNotSetUp && st != resource.SetupRestoring {
		detail = fmt.Sprintf("setup is %s; the setup code no longer works, sign in instead", st)
	}
	WriteProblem(w, http.StatusUnauthorized, "unauthorized", detail, reqID)
	return nil, false
}

// refuseMissing answers a setup call that carried no credential at all: a
// wrong try like any other, counted and audited the same way.
func (s *setupCodes) refuseMissing(w http.ResponseWriter, r *http.Request, record dbForAudit) {
	s.authenticate(w, r, record, "")
}

// isSetupCaller says whether the caller holds the setup code.
func isSetupCaller(p policy.Principal) bool { return p.Type == principalSetup }

// setupState is the state GET /v1/setup answers without sign-in: nothing
// but whether setup is awaited, so the console knows where to go.
func (s *setupCodes) state() resource.SetupState {
	if s == nil {
		return resource.SetupDone
	}
	if st := s.access.State(); st != "" {
		return st
	}
	return resource.SetupDone
}
