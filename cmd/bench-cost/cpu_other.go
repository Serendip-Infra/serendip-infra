//go:build !linux

package main

import "time"

// processCPU isn't read off Linux: ticks report wall time only.
func processCPU() (time.Duration, bool) { return 0, false }
