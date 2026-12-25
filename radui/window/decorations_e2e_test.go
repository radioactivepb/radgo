package window

import (
	"os"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestDecorationsE2E takes the frame away and puts it back on the desktop it
// runs on (RADUI_E2E=1): the content keeps its size while the window floats,
// the window keeps its own while maximized, and CustomTitleBar and
// TitleBarEvent say who draws the title bar. With RADUI_E2E_SLOW=1 each step
// stays for two seconds, to look at.
func TestDecorationsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") != "1" {
		t.Skip("set RADUI_E2E=1 to open windows")
	}
	hold := 400 * time.Millisecond
	if os.Getenv("RADUI_E2E_SLOW") == "1" {
		hold = 2 * time.Second
	}
	var a *App
	onMain(func() { a = NewApp() })
	if a.Err() != nil {
		t.Skip(a.Err())
	}
	defer onMain(a.Close)
	for _, c := range []struct {
		name string
		o    Options
	}{
		{"system", Options{}},
		{"prefer system", Options{CustomTitleBar: true, PreferSystemTitleBar: true}},
		{"custom", Options{CustomTitleBar: true}},
		{"opened without", Options{Undecorated: true}},
	} {
		t.Run(c.name, func(t *testing.T) { onMain(func() { decorationsE2E(t, a, hold, c.o) }) })
	}
}

// decorationsE2E runs on macOS's main thread, so it must not call t.Fatal.
func decorationsE2E(t *testing.T, a *App, hold time.Duration, o Options) {
	o.Title, o.Width, o.Height = "radui decorations", 420, 310
	w, err := a.NewWindow(o)
	if err != nil {
		t.Error(err)
		return
	}
	defer w.Close()
	custom := w.CustomTitleBar()
	run := func(d time.Duration) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(20 * time.Millisecond) {
				if e, ok := e.(TitleBarEvent); ok {
					custom = e.Custom // the last one holds
				}
			}
			if w.NeedsFrame() && !w.FramePending() {
				s := w.Framebuffer()
				s.Clear(gfx.RGB(40, 90, 160))
				if custom {
					s.FillRect(gfx.Rect{W: float64(s.W), H: 30 * w.Scale()}, gfx.RGB(230, 150, 40))
				}
				w.Present()
			}
		}
		if a.Err() != nil {
			t.Error(a.Err())
		}
	}
	run(hold)
	if w.State().Tiled || w.State().Maximized {
		t.Log("NOT CHECKED: this window manager doesn't let windows float")
		return
	}
	app := o.CustomTitleBar && !(o.PreferSystemTitleBar && (runtime.GOOS != "linux" || custom == false))
	check := func(what string, on bool, ww, wh int) {
		t.Helper()
		run(hold)
		gw, gh := w.Size()
		t.Logf("%s: content %dx%d, scale %v, app's title bar %v, state %+v", what, gw, gh, w.Scale(), w.CustomTitleBar(), w.State())
		if ww > 0 && (gw != ww || gh != wh) {
			t.Errorf("%s: content %dx%d, want %dx%d", what, gw, gh, ww, wh)
		}
		if w.CustomTitleBar() != (app && on) || custom != w.CustomTitleBar() {
			t.Errorf("%s: CustomTitleBar %v, last event %v", what, w.CustomTitleBar(), custom)
		}
	}
	start := !o.Undecorated
	check("opened", start, 420, 310)
	if start {
		if !w.SetDecorations(false) {
			t.Error("SetDecorations(false) refused")
		}
		check("off", false, 420, 310)
	}
	w.SetDecorations(true)
	check("on", true, 420, 310)
	for range 3 { // faster than the desktop answers
		w.SetDecorations(false)
		w.SetDecorations(true)
		run(hold / 8)
	}
	check("off and on three times", true, 420, 310)

	w.SetMaximized(true)
	run(2 * hold)
	if !w.State().Maximized {
		t.Log("not maximized: no window manager that does it")
		return
	}
	check("maximized", true, 0, 0)
	mw, mh := w.Size()
	w.SetDecorations(false)
	check("maximized, off", false, 0, 0)
	if gw, gh := w.Size(); gw < mw || gh < mh {
		t.Errorf("maximized without decorations the content is smaller: %dx%d, was %dx%d", gw, gh, mw, mh)
	}
	w.SetDecorations(true)
	check("maximized, on", true, mw, mh)
	w.SetDecorations(false)
	w.SetMaximized(false)
	run(hold)
	check("restored, off", false, 420, 310)
	w.SetDecorations(true)
	check("restored, on", true, 420, 310)
	w.SetDecorations(false)
	w.Hide()
	run(hold / 4)
	w.Show()
	check("shown, off", false, 420, 310)
}
