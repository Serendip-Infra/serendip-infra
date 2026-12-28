package main

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

type console struct{ in, out *os.File }

// openScreen is the console in and out both are, or nil.
func openScreen(in io.Reader, out io.Writer) screen {
	i, ok := in.(*os.File)
	o, ok2 := out.(*os.File)
	if !ok || !ok2 {
		return nil
	}
	for _, f := range []*os.File{i, o} {
		var mode uint32
		if windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) != nil {
			return nil
		}
	}
	return console{i, o}
}

// Read gives what's typed. os.File takes a Ctrl+Z at the start of a read for
// the end of a console's input; here it's a key like any other.
func (c console) Read(p []byte) (int, error) {
	n, err := c.in.Read(p)
	if n == 0 && errors.Is(err, io.EOF) && len(p) > 0 {
		p[0] = 0x1a
		return 1, nil
	}
	return n, err
}

func (c console) Write(p []byte) (int, error) { return c.out.Write(p) }

func (c console) size() (int, int, error) {
	var i windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(c.out.Fd()), &i); err != nil {
		return 0, 0, err
	}
	return int(i.Window.Right-i.Window.Left) + 1, int(i.Window.Bottom-i.Window.Top) + 1, nil
}

// raw makes the console speak escape sequences both ways, as a terminal on
// Linux does, and stops it handling keys itself.
func (c console) raw() (func(), error) {
	in, out := windows.Handle(c.in.Fd()), windows.Handle(c.out.Fd())
	var wasIn, wasOut uint32
	if err := errors.Join(windows.GetConsoleMode(in, &wasIn), windows.GetConsoleMode(out, &wasOut)); err != nil {
		return nil, err
	}
	restore := func() {
		_ = windows.SetConsoleMode(in, wasIn)
		_ = windows.SetConsoleMode(out, wasOut)
	}
	nowIn := wasIn&^(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT) | windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	nowOut := wasOut | windows.ENABLE_PROCESSED_OUTPUT | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.DISABLE_NEWLINE_AUTO_RETURN
	if err := errors.Join(windows.SetConsoleMode(in, nowIn), windows.SetConsoleMode(out, nowOut)); err != nil {
		restore()
		return nil, err
	}
	return restore, nil
}
