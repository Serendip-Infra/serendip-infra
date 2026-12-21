//go:build windows

package main

// syncDir: Windows has no way to sync a folder; a rename there is written
// through by NTFS's own log.
func syncDir(string) error { return nil }
