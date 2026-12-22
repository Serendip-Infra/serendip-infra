package api

import (
	"net/http"
	"testing"
	"time"
)

// The lock doubles each time, up to 15 minutes, and a locked try isn't
// counted.
func TestSetupCodes_LockDoubles(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	s := &setupCodes{access: SetupAccess{CodeHash: func() string { return SetupCodeHash("RIGHT") }}, now: func() time.Time { return now }}
	wrongs := func() {
		for i := 0; i < setupTriesPerMinute; i++ {
			if _, status, _, _ := s.check("WRONG"); status != http.StatusUnauthorized {
				t.Fatalf("wrong try %d: %d", i, status)
			}
		}
	}
	var want []time.Duration
	for _, d := range []time.Duration{1, 2, 4, 8, 15, 15} {
		want = append(want, d*time.Minute)
	}
	for i, lock := range want {
		wrongs()
		if _, status, _, retry := s.check("RIGHT"); status != http.StatusTooManyRequests || retry != lock {
			t.Fatalf("round %d: status %d, retry %v, want 429 for %v", i, status, retry, lock)
		}
		now = now.Add(lock)
		if actor, status, _, _ := s.check("RIGHT"); status != 0 || actor == "" {
			t.Fatalf("round %d: after the lock the right code got %d", i, status)
		}
	}
	// Wrong tries spread over more than a minute don't lock.
	s = &setupCodes{access: s.access, now: func() time.Time { return now }}
	for i := 0; i < 10; i++ {
		s.check("WRONG")
		now = now.Add(20 * time.Second)
	}
	if _, status, _, _ := s.check("RIGHT"); status != 0 {
		t.Errorf("slow wrong tries locked setup: %d", status)
	}
}
