//go:build linux

package widget

import (
	"os"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// TestPasteX11E2E pastes another client's clipboard, and then the app's
// own, into a real window:
//
//	Xvfb :99 & RADUI_E2E=1 DISPLAY=:99 go test -run PasteX11E2E ./widget
func TestPasteX11E2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	t.Setenv("RADUI_BACKEND", "x11")
	other, app := window.NewApp(), window.NewApp()
	defer other.Close()
	defer app.Close()
	if other.Err() != nil || app.Err() != nil {
		t.Fatal(other.Err(), app.Err())
	}
	w, err := app.NewWindow(window.Options{Width: 300, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	a := NewTextArea()
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(a)
	r.SetFocus(a)
	step := func() {
		for ev := range app.PollTimeout(5 * time.Millisecond) {
			r.Step(ev)
		}
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
	}
	for range 10 {
		step()
	}
	text := strings.Repeat("0123456789", 100000)
	other.SetClipboard(text)
	for range 10 {
		step() // sees that the clipboard is another's
	}
	key := func(k window.Key) {
		start := time.Now()
		r.Step(window.KeyEvent{Window: w, Key: k, Pressed: true, Mods: ModCommand})
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Errorf("the key press took %v", d)
		}
	}
	key(window.KeyV)
	r.Step(window.TextEvent{Window: w, Text: "!"})
	// The other client is busy; the loop goes on.
	frames := 0
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); frames++ {
		step()
	}
	if a.Text() != "" || frames < 20 {
		t.Fatalf("while it waits: %d bytes, %d turns of the loop", len(a.Text()), frames)
	}
	for end := time.Now().Add(5 * time.Second); a.Text() == "" && time.Now().Before(end); {
		for range other.PollTimeout(time.Millisecond) {
		}
		step()
	}
	if a.Text() != text+"!" {
		t.Fatalf("got %d bytes", len(a.Text()))
	}

	// The app's own clipboard is at hand.
	r.SetClipboard("own")
	a.SetText("")
	key(window.KeyV)
	if a.Text() != "own" {
		t.Errorf("own clipboard: %q", a.Text())
	}
}
