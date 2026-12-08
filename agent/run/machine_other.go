//go:build !linux

package run

// freeBytes isn't read off Linux (the agent runs on Linux only; this
// lets the package build and test elsewhere).
func freeBytes(string) int64 { return 0 }
