package main

import "io"

// screen is the terminal the person sits at.
type screen interface {
	// size is its size now.
	size() (cols, rows int, err error)
	// raw hands every key and every byte of output through as they are,
	// Ctrl+C included, until restore is called.
	raw() (restore func(), err error)
	// Read gives what's typed, and Write shows output.
	io.ReadWriter
}
