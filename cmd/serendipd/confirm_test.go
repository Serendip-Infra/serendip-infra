package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/identity/oidc"
)

// Spec 035 plan decision 35: each listener's is made on its own, follows the
// issuer and the domain, is looked at again, and is gone while the
// provider's side isn't known to be right.
func TestConfirms(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var asked, recorded []string
	fails, wrote, recordErr := map[string]bool{}, false, error(nil)
	c := &confirms{now: func() time.Time { return now }, plain: confirmListener{callback: "plain"}}
	c.make = func(_ context.Context, issuer, callback string) (*oidc.Confirmer, bool, error) {
		asked = append(asked, issuer+" "+callback)
		if fails[callback] {
			return nil, false, errors.New("down")
		}
		return &oidc.Confirmer{}, wrote, nil
	}
	c.record = func(_ context.Context, callback string) error {
		recorded = append(recorded, callback)
		return recordErr
	}
	// What it asked to have run later, and when.
	var later []func()
	var waits []time.Duration
	c.after = func(d time.Duration, f func()) { later, waits = append(later, f), append(waits, d) }
	settle := func() {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			c.mu.Lock()
			busy := c.busy
			c.mu.Unlock()
			if !busy {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("still busy")
			}
		}
	}
	step := func(what, issuer string, wantAsked []string, plain, tls bool) {
		t.Helper()
		asked = nil
		c.follow(t.Context(), issuer)
		settle()
		if !slices.Equal(asked, wantAsked) || (c.plain.client() != nil) != plain || (c.tls.client() != nil) != tls {
			t.Errorf("%s: asked %q, want %q; plain %v, tls %v", what, asked, wantAsked, c.plain.client() != nil, c.tls.client() != nil)
		}
	}
	wrote, recordErr = true, errors.New("busy")
	step("first", "a", []string{"a plain"}, true, false)
	wrote, recordErr = false, nil
	step("not in Activity yet", "a", []string{"a plain"}, true, false)
	step("nothing to do", "a", nil, true, false)
	if want := []string{"plain", "plain"}; !slices.Equal(recorded, want) {
		t.Errorf("recorded %q, want %q", recorded, want)
	}
	c.serveTLS("tls")
	fails["plain"] = true
	step("a domain", "b", []string{"b plain", "b tls"}, false, true)
	step("too soon", "b", nil, false, true)
	now, fails["plain"] = now.Add(confirmRetry), false
	step("again", "b", []string{"b plain"}, true, true)
	now, fails["tls"] = now.Add(confirmRecheck), true
	step("looked at again", "b", []string{"b plain", "b tls"}, true, false)
	c.serveTLS("")
	now = now.Add(confirmRetry)
	step("the domain given up", "b", nil, true, false)

	// It tries again by itself, less and less often, until it works.
	later, waits, fails["plain"] = nil, nil, true
	step("down", "c", []string{"c plain"}, false, false)
	for range 5 {
		now = now.Add(waits[len(waits)-1])
		later[len(later)-1]()
		settle()
	}
	if want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute}; !slices.Equal(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
	now, fails["plain"] = now.Add(time.Minute), false
	later[len(later)-1]()
	settle()
	if c.plain.client() == nil || len(waits) != 6 {
		t.Errorf("up again: %v, waits %v", c.plain.client(), waits)
	}
}
