//go:build linux || darwin

package main

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

type tty struct{ in, out *os.File }

// openScreen is the terminal in and out both are, or nil.
func openScreen(in io.Reader, out io.Writer) screen {
	i, ok := in.(*os.File)
	o, ok2 := out.(*os.File)
	if !ok || !ok2 {
		return nil
	}
	for _, f := range []*os.File{i, o} {
		if _, err := unix.IoctlGetTermios(int(f.Fd()), getTermios); err != nil {
			return nil
		}
	}
	return tty{i, o}
}

func (t tty) Read(p []byte) (int, error)  { return t.in.Read(p) }
func (t tty) Write(p []byte) (int, error) { return t.out.Write(p) }

func (t tty) size() (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(t.out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}

// raw is cfmakeraw(3).
func (t tty) raw() (func(), error) {
	fd := int(t.in.Fd())
	was, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil, err
	}
	now := *was
	now.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	now.Oflag &^= unix.OPOST
	now.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	now.Cflag &^= unix.CSIZE | unix.PARENB
	now.Cflag |= unix.CS8
	now.Cc[unix.VMIN], now.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, setTermios, &now); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, setTermios, was) }, nil
}
