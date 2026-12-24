//go:build windows

package widget

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/window"
)

// TestWinLostInputDoesNotClickE2E presses a button in a real window with
// Space and with the mouse and has Windows take the keyboard and the
// mouse away, as Alt+Tab or a dialog does. RADUI_E2E=1, as package
// window's tests.
func TestWinLostInputDoesNotClickE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") != "1" {
		t.Skip("set RADUI_E2E=1 to open real windows on the Windows desktop")
	}
	a := window.NewApp()
	if err := a.Err(); err != nil {
		t.Skipf("no Windows app: %v", err)
	}
	defer a.Close()
	w, err := a.NewWindow(window.Options{Title: "lost input", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	r := NewRoot(w, testTheme(t, Light))
	clicks := 0
	b := NewButton("Write to Drive", func() { clicks++ })
	r.SetContent(b)
	step := func() {
		for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); {
			for ev := range a.PollTimeout(20 * time.Millisecond) {
				r.Step(ev)
			}
			r.Step(nil)
		}
	}
	step()
	b.Focus()
	h := win32.HWND(w.Native())
	const (
		space      = 0x39<<16 | 1
		cancelMode = 0x001F
		at         = 150<<16 | 200
	)
	for _, tc := range []struct {
		name          string
		down, up, end func()
	}{
		{"Space",
			func() { win32.SendMessage(h, win32.WM_KEYDOWN, win32.VK_SPACE, space) },
			func() { win32.SendMessage(h, win32.WM_KEYUP, win32.VK_SPACE, 3<<30|space) },
			func() { win32.SendMessage(h, win32.WM_KILLFOCUS, 0, 0) }},
		{"the mouse",
			func() { win32.SendMessage(h, win32.WM_LBUTTONDOWN, 1, at) },
			func() { win32.SendMessage(h, win32.WM_LBUTTONUP, 0, at) },
			func() { win32.SendMessage(h, cancelMode, 0, 0) }},
	} {
		// The messages are sent from another goroutine: the window's
		// thread takes them while the app polls.
		clicks = 0
		go tc.down()
		step()
		go tc.end()
		step()
		if clicks != 0 {
			t.Errorf("%s: taking it away clicked the button %d times", tc.name, clicks)
		}
		clicks = 0
		go tc.down()
		step()
		go tc.up()
		step()
		if clicks != 1 {
			t.Errorf("%s: %d clicks from a press and its release, want 1", tc.name, clicks)
		}
	}
}
