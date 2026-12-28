//go:build !linux && !darwin && !windows

package main

import "io"

// openScreen: the CLI isn't released for this system, so it has no terminals.
func openScreen(io.Reader, io.Writer) screen { return nil }
