package oidc

import (
	"context"
	"net/url"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
)

// Confirmer is an identity.Confirmer over a client that exists for nothing
// else (spec 035 plan decision 35), so no token of an ordinary sign-in
// passes for one of its own, nor the other way round.
type Confirmer struct{ rp *RelyingParty }

var _ identity.Confirmer = (*Confirmer)(nil)

// NewConfirmer validates cfg, whose ClientID and Verifier's audience are the
// confirming client's. It does no I/O.
func NewConfirmer(cfg RPConfig) (*Confirmer, error) {
	rp, err := NewRelyingParty(cfg)
	if err != nil {
		return nil, err
	}
	return &Confirmer{rp: rp}, nil
}

// ConfirmURL implements identity.Confirmer. It asks for a fresh sign-in the
// standard way too; a provider may ignore that, so the client's own flow
// must have no way to reuse one.
func (c *Confirmer) ConfirmURL(ctx context.Context, state, nonce, codeChallenge string) (string, error) {
	return c.rp.authCodeURL(ctx, state, nonce, codeChallenge, url.Values{"prompt": {"login"}, "max_age": {"0"}})
}

// Confirmed implements identity.Confirmer. The tokens go no further.
func (c *Confirmer) Confirmed(ctx context.Context, code, codeVerifier, nonce string) (string, time.Time, error) {
	if nonce == "" {
		return "", time.Time{}, invalid("no nonce to check")
	}
	t, err := c.rp.Exchange(ctx, code, codeVerifier)
	if err != nil {
		return "", time.Time{}, err
	}
	return c.proved(ctx, t.IDToken, nonce)
}

// Proved implements identity.Confirmer: proof is an ID token of the
// confirming client. It has no nonce of ours to check; its client made the
// request, and PKCE ties the answer to it.
func (c *Confirmer) Proved(ctx context.Context, proof string) (string, time.Time, error) {
	return c.proved(ctx, proof, "")
}

func (c *Confirmer) proved(ctx context.Context, idToken, nonce string) (string, time.Time, error) {
	claims, err := c.rp.cfg.Verifier.idClaims(ctx, idToken, nonce)
	if err != nil {
		return "", time.Time{}, err
	}
	if claims.AuthTime == nil {
		return "", time.Time{}, invalid("no auth_time")
	}
	at, err := claims.AuthTime.Float64()
	if err != nil {
		return "", time.Time{}, invalid("auth_time")
	}
	return claims.Sub, time.Unix(int64(at), 0), nil
}
