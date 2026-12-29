package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/serendip-infra/serendip-infra/api/catalog"
)

// Entering the password again (spec 040 plan decision 9): the server wants it
// before a terminal and before a new password. The CLI never sees the password:
// the browser asks for it on the identity provider's page, and what comes back
// is a proof that's good for a minute. It's kept in memory only.

const (
	// confirmSignIn is the server's problem type for it, and proofHeader what
	// the proof is sent in (api/confirm.go).
	confirmSignIn = "urn:serendip:problem:confirm-sign-in"
	proofHeader   = "Serendip-Sign-In-Proof"
)

// askPassword has the person enter their password in the browser, and returns
// the proof. hc trusts the server already, and the person signed in to it with
// the same identity provider before: a server that names another one gets
// nothing.
func askPassword(ctx context.Context, hc *http.Client, server string, o loginOptions) (string, error) {
	m, e, err := discover(ctx, hc, server, o.insecure)
	if err != nil {
		return "", err
	}
	if m.ConfirmClient == "" {
		return "", fmt.Errorf("%s doesn't say how to ask for your password", server)
	}
	if issuer := strings.TrimSuffix(m.Issuers[0], "/"); !trustsIssuer(o.dir, server, issuer) {
		return "", fmt.Errorf("you haven't signed in to %s with the identity provider %s from here: run serendip login first", server, issuer)
	}
	o.again = true
	// The standard way to ask for a fresh sign-in; the client's own flow
	// allows nothing else anyway.
	tok, err := authorize(ctx, hc, e, m.ConfirmClient, url.Values{"prompt": {"login"}, "max_age": {"0"}}, o)
	if err != nil {
		return "", err
	}
	if tok.IDToken == "" {
		return "", errors.New("the identity provider gave no proof")
	}
	return tok.IDToken, nil
}

// trustsIssuer says whether the person agreed to sign in to server with issuer
// (confirmIssuer).
func trustsIssuer(dir, server, issuer string) bool {
	trusted := map[string]string{}
	if b, err := os.ReadFile(trustedPath(dir)); err == nil {
		json.Unmarshal(b, &trusted)
	}
	for s, i := range trusted {
		if i == issuer && sameServer(s, server) {
			return true
		}
	}
	return false
}

// doProved is do, and once more with the person's proof when the server asks
// for it. first runs before the person is asked, and may stop it with an answer
// that makes asking pointless; nil runs nothing.
func (c *apiClient) doProved(ctx context.Context, r catalog.Request, first func() (response, bool)) (response, error) {
	resp, err := c.do(ctx, r)
	if err != nil || c.prove == nil || resp.Status != http.StatusForbidden {
		return resp, err
	}
	var p problem
	if json.Unmarshal(resp.Body, &p) != nil || p.Type != confirmSignIn {
		return resp, nil
	}
	if first != nil {
		if instead, stop := first(); stop {
			return instead, nil
		}
	}
	proof, err := c.prove(ctx)
	if err != nil {
		return response{}, fmt.Errorf("your password wasn't confirmed: %w", err)
	}
	return c.send(ctx, r, http.Header{proofHeader: {proof}})
}
