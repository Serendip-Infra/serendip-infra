package main

import "testing"

// The L480's idle node total on 2026-11-29 was 1974.9 MiB with Traefik
// (22.3 MiB), which spec 037 removed, and serendipd ran beside it at
// 28.2 MiB: 1980.8 MiB for today's platform.
const l480PlatformMiB = 1974.9 - 22.3 + 28.2

func TestPlatformRequirements(t *testing.T) {
	for name, r := range platformRequirements() {
		if r == nil {
			t.Errorf("%s: no requirements", name)
			continue
		}
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name := range wiredProviders {
		if name == capStorage {
			continue // part of compute's figure
		}
		if platformRequirements()[name] == nil {
			t.Errorf("%s is wired but has no stated cost", name)
		}
	}
	mem, cpu := platformIdle()
	if d := float64(mem) - l480PlatformMiB; d > 10 || d < -10 {
		t.Errorf("platform idle memory %d MiB, the benchmark's %.1f MiB", mem, l480PlatformMiB)
	}
	if cpu <= 0 {
		t.Errorf("platform idle CPU %d", cpu)
	}
}
