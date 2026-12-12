//go:build linux

package window

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/internal/x11"
)

// needX11E2E skips t unless RADUI_E2E and DISPLAY are set, and pins the
// window package to the X11 backend.
func needX11E2E(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
}

// serving runs a's event loop on another goroutine while f runs, so a
// can answer selection requests.
func serving(a *App, f func()) {
	stop, done := make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for range a.PollTimeout(10 * time.Millisecond) {
			}
		}
	}()
	defer func() { close(stop); <-done }()
	f()
}

// TestX11ClipboardE2E copies text between two App connections, both
// ways, small and large enough for INCR, and with xclip when it is
// installed:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run X11Clipboard ./window
func TestX11ClipboardE2E(t *testing.T) {
	needX11E2E(t)
	a, b := NewApp(), NewApp()
	defer a.Close()
	defer b.Close()
	if a.Err() != nil || b.Err() != nil {
		t.Fatal(a.Err(), b.Err())
	}
	if _, ok := a.be.(*x11Backend); !ok {
		t.Fatal("not the X11 backend")
	}

	a.SetClipboard("hello ✓ clipboard")
	a.SetPrimarySelection("primary ✓")
	if s, ok := a.Clipboard(); !ok || s != "hello ✓ clipboard" {
		t.Fatalf("own clipboard = %q, %v", s, ok)
	}
	serving(a, func() {
		if s, ok := b.Clipboard(); !ok || s != "hello ✓ clipboard" {
			t.Errorf("B reads A's clipboard = %q, %v", s, ok)
		}
		if s, ok := b.PrimarySelection(); !ok || s != "primary ✓" {
			t.Errorf("B reads A's primary = %q, %v", s, ok)
		}
	})

	// Large text goes with INCR, both ways.
	big := strings.Repeat("0123456789abcdef✓", 70000) // about 1.3 MB
	a.SetClipboard(big)
	serving(a, func() {
		if s, ok := b.Clipboard(); !ok || s != big {
			t.Errorf("INCR A to B: %d bytes, %v", len(s), ok)
		}
	})
	big2 := strings.Repeat("ß", 400000)
	b.SetClipboard(big2) // A loses the clipboard to B
	for range a.PollTimeout(50 * time.Millisecond) {
	}
	serving(b, func() {
		if s, ok := a.Clipboard(); !ok || s != big2 {
			t.Errorf("INCR B to A: %d bytes, %v", len(s), ok)
		}
	})

	// A client that owns the clipboard and never answers.
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	clip, _ := ctl.InternAtom("CLIPBOARD", false)
	win, _ := ctl.NewID()
	ctl.CreateWindow(win, ctl.Screen().Root, 0, 0, 1, 1, 0, 0, nil)
	ctl.SetSelectionOwner(win, clip, 0)
	ctl.Sync()
	for range b.PollTimeout(50 * time.Millisecond) {
	}
	start := time.Now()
	if s, ok := b.Clipboard(); ok {
		t.Errorf("silent owner: got %q", s)
	}
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Errorf("silent owner: gave up after %v", d)
	}
	ctl.DestroyWindow(win) // gives up the selection
	ctl.Sync()

	if _, err := exec.LookPath("xclip"); err != nil {
		t.Log("xclip not installed; skipping the xclip checks")
		return
	}
	// xclip reads ours, small and large (INCR).
	for _, text := range []string{"to xclip ✓", big} {
		a.SetClipboard(text)
		var out []byte
		var err error
		serving(a, func() {
			out, err = exec.Command("xclip", "-selection", "clipboard", "-o").Output()
		})
		if err != nil || string(out) != text {
			t.Errorf("xclip -o: %d bytes (want %d), %v", len(out), len(text), err)
		}
	}
	a.SetPrimarySelection("primary to xclip")
	var out []byte
	serving(a, func() { out, err = exec.Command("xclip", "-selection", "primary", "-o").Output() })
	if string(out) != "primary to xclip" {
		t.Errorf("xclip -o primary: %q %v", out, err)
	}
	// We read xclip's, small and large.
	for _, text := range []string{"from xclip ✓", big} {
		cmd := exec.Command("xclip", "-selection", "clipboard", "-i", "-quiet", "-loops", "2")
		cmd.Stdin = bytes.NewReader([]byte(text))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		// Wait until xclip owns the clipboard.
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			o, _ := ctl.GetSelectionOwner(clip)
			if o != 0 && o != a.be.(*x11Backend).sel.Window() && o != b.be.(*x11Backend).sel.Window() {
				break
			}
		}
		for range b.PollTimeout(50 * time.Millisecond) { // B takes its SelectionClear
		}
		s, ok := b.Clipboard()
		if !ok || s != text {
			t.Errorf("from xclip: %d bytes (want %d), %v", len(s), len(text), ok)
		}
		cmd.Process.Kill()
		cmd.Wait()
	}
}
