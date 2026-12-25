//go:build linux

package widget

import (
	"os"
	"os/exec"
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

// TestPasteXclipX11E2E pastes plain text of xclip, which answers any type
// it is asked for with it, into a RichEditor: it must not come in as HTML,
// Markdown or a picture.
func TestPasteXclipX11E2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and DISPLAY to an Xvfb server")
	}
	if _, err := exec.LookPath("xclip"); err != nil {
		t.Skip(err)
	}
	t.Setenv("RADUI_BACKEND", "x11")
	xclip := func(data string, args ...string) {
		c := exec.Command("xclip", append([]string{"-selection", "clipboard"}, args...)...)
		c.Stdin = strings.NewReader(data)
		if err := c.Run(); err != nil {
			t.Fatal(err)
		}
	}
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	e := NewRichEditor(nil)
	e.OnPasteImage = func(m string, _ []byte) (InlineImage, bool) {
		t.Errorf("pasted as %s", m)
		return InlineImage{}, false
	}
	r := NewRoot(w, testTheme(t, Light))
	r.SetContent(e)
	r.SetFocus(e)
	turns := func(n int) {
		for range n {
			for ev := range app.PollTimeout(5 * time.Millisecond) {
				r.Step(ev)
			}
			if err := r.Step(nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	turns(10)
	for _, m := range []string{"text/html", "image/png", "text/markdown"} {
		xclip("x", "-t", m) // the X server knows the type from now on
	}
	const text = "if a <b and c> d: 2*3*4"
	xclip(text)
	turns(20)
	e.Paste()
	for end := time.Now().Add(5 * time.Second); e.PlainText() == "" && time.Now().Before(end); {
		turns(1)
	}
	if got := strings.TrimSpace(e.PlainText()); got != text {
		t.Errorf("pasted %q", got)
	}
}
