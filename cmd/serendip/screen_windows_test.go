package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// pseudoConsole runs this test binary's test in a console of its own, whose
// keyboard and screen the test holds.
type pseudoConsole struct {
	t       *testing.T
	console windows.Handle
	process windows.Handle
	keys    *os.File

	mu    sync.Mutex
	shown bytes.Buffer
}

func startInConsole(t *testing.T, test string, env ...string) *pseudoConsole {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var keysIn, keysOut, screenIn, screenOut windows.Handle
	must(windows.CreatePipe(&keysIn, &keysOut, nil, 0))
	must(windows.CreatePipe(&screenIn, &screenOut, nil, 0))
	c := &pseudoConsole{t: t, keys: os.NewFile(uintptr(keysOut), "keys")}
	must(windows.CreatePseudoConsole(windows.Coord{X: 90, Y: 25}, keysIn, screenOut, 0, &c.console))
	windows.CloseHandle(keysIn)
	windows.CloseHandle(screenOut)
	screen := os.NewFile(uintptr(screenIn), "screen")
	go func() {
		p := make([]byte, 4096)
		for {
			n, err := screen.Read(p)
			c.mu.Lock()
			c.shown.Write(p[:n])
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	attrs, err := windows.NewProcThreadAttributeList(1)
	must(err)
	defer attrs.Delete()
	must(attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&c.console)), unsafe.Sizeof(c.console)))
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Without this, the test runner's own pipes are taken for the console.
	si.Flags = windows.STARTF_USESTDHANDLES
	exe, err := os.Executable()
	must(err)
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, "-test.run=^" + test + "$", "-test.count=1"}))
	must(err)
	for _, kv := range append(env, "SERENDIP_TEST_IN_CONSOLE="+test) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	var pi windows.ProcessInformation
	must(windows.CreateProcess(nil, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT, nil, nil, &si.StartupInfo, &pi))
	windows.CloseHandle(pi.Thread)
	c.process = pi.Process
	t.Cleanup(func() {
		windows.TerminateProcess(c.process, 1)
		windows.CloseHandle(c.process)
		windows.ClosePseudoConsole(c.console)
		c.keys.Close()
	})
	return c
}

func (c *pseudoConsole) sees(want string) {
	c.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		c.mu.Lock()
		shown := c.shown.String()
		at := strings.Index(shown, want)
		if at >= 0 {
			c.shown.Next(at + len(want))
		}
		c.mu.Unlock()
		if at >= 0 {
			return
		}
		if time.Now().After(end) {
			c.t.Fatalf("the screen never showed %q: %q", want, shown)
		}
	}
}

func (c *pseudoConsole) press(keys string) {
	c.t.Helper()
	if _, err := io.WriteString(c.keys, keys); err != nil {
		c.t.Fatal(err)
	}
}

// consoleScreen is the screen of a test that startInConsole started.
func consoleScreen(t *testing.T) (screen, *os.File) {
	t.Helper()
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	sc := openScreen(in, out)
	if sc == nil {
		t.Fatal("no screen")
	}
	return sc, out
}

// Every key arrives as it is, Ctrl+C and Ctrl+Z too, arrows as the sequences
// Linux programs know, and the size follows the window.
func TestScreen_Keys(t *testing.T) {
	if os.Getenv("SERENDIP_TEST_IN_CONSOLE") == t.Name() {
		sc, _ := consoleScreen(t)
		restore, err := sc.raw()
		if err != nil {
			t.Fatal(err)
		}
		defer restore()
		cols, rows, err := sc.size()
		fmt.Fprintf(sc, "ready %dx%d %v\r\n", cols, rows, err)
		p := make([]byte, 64)
		for {
			n, err := sc.Read(p)
			cols, rows, _ := sc.size()
			fmt.Fprintf(sc, "[%x] %dx%d %v\r\n", p[:n], cols, rows, err)
			if bytes.ContainsRune(p[:n], 'q') {
				return
			}
		}
	}
	c := startInConsole(t, t.Name())
	c.sees("ready 90x25 <nil>")
	for keys, want := range map[string]string{"\x03": "[03]", "\x1a": "[1a]", "\x1b[A": "[1b5b41]", "é": "[c3a9]", "\r": "[0d]"} {
		c.press(keys)
		c.sees(want)
	}
	if err := windows.ResizePseudoConsole(c.console, windows.Coord{X: 120, Y: 40}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	c.press("x")
	c.sees("[78] 120x40 <nil>")
	c.press("q")
}

// The CLI's terminal in a running app, from a Windows console: spec 035's
// testdata/t032-live.py runs it.
//
//	SERENDIP_TERMINAL_LIVE=<deployment> SERENDIP_SERVER=... SERENDIP_TOKEN=...
func TestScreen_Live(t *testing.T) {
	deployment := os.Getenv("SERENDIP_TERMINAL_LIVE")
	if deployment == "" {
		t.Skip("SERENDIP_TERMINAL_LIVE isn't set")
	}
	if os.Getenv("SERENDIP_TEST_IN_CONSOLE") == t.Name() {
		sc, out := consoleScreen(t)
		code := runWith(context.Background(), []string{"deployments", "terminal", deployment}, env{getenv: os.Getenv,
			stdin: strings.NewReader(""), stdout: out, stderr: out, screen: sc})
		fmt.Fprintf(out, "exit code %d\r\n", code)
		time.Sleep(time.Second) // until it's drawn
		return
	}
	c := startInConsole(t, t.Name(), "SERENDIP_CONFIG_DIR="+t.TempDir())
	c.sees("Connected to")
	c.press("stty size\r")
	c.sees("25 90")
	if err := windows.ResizePseudoConsole(c.console, windows.Coord{X: 120, Y: 40}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	c.press("stty size\r")
	c.sees("40 120")
	c.press("sleep 100\r")
	time.Sleep(time.Second)
	c.press("\x03")
	time.Sleep(500 * time.Millisecond)
	c.press("echo back-$((1+1))\r")
	c.sees("back-2")
	c.press("vi /tmp/t032-win\r")
	c.sees("~")
	c.press("ifrom Windows")
	time.Sleep(500 * time.Millisecond)
	c.press("\x1b")
	time.Sleep(time.Second)
	c.press(":wq\r")
	time.Sleep(time.Second)
	c.press("wc -c < /tmp/t032-win; rm /tmp/t032-win\r")
	c.sees("13")
	c.press("exit\r")
	c.sees("The shell ended.")
	c.sees("exit code 0")
}
