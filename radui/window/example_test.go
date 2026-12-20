package window_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Open a window, draw into its framebuffer and handle events. This is
// the layer under package widget, for programs that paint everything
// themselves; most apps use widget.Root and widget.Run instead.
func Example() {
	app := window.NewApp()
	w, err := app.NewWindow(window.Options{Title: "Hello", Width: 400, Height: 300})
	if err != nil {
		log.Fatal(err) // no display, or an unsupported platform
	}
	draw := func() {
		fb := w.Framebuffer() // device pixels; check w.Scale() for HiDPI
		fb.FillRect(gfx.Rect{W: float64(fb.W), H: float64(fb.H)}, gfx.RGB(246, 246, 247))
		fb.Fill(gfx.NewPath().Circle(float64(fb.W)/2, float64(fb.H)/2, 60), gfx.RGB(38, 112, 222))
		w.Present()
	}
	draw()
	for !w.Closed() {
		for ev := range app.Poll() { // blocks until there are events
			switch e := ev.(type) {
			case window.CloseEvent:
				e.Window.Close()
			case window.ResizeEvent, window.ScaleEvent:
				draw()
			case window.KeyEvent:
				if e.Pressed && e.Key == window.KeyEscape {
					w.Close()
				}
			}
		}
	}
}

// ParseKey reads the names Key.String writes, and a few common
// spellings, ignoring case.
func ExampleParseKey() {
	for _, name := range []string{"F5", "pgdn", "Esc", "/", "Nope"} {
		k, ok := window.ParseKey(name)
		fmt.Println(k, ok)
	}
	// Output:
	// F5 true
	// PageDown true
	// Escape true
	// / true
	// Unknown false
}

// "Primary" is Command on macOS and Control elsewhere, so one string
// serves every platform. String formats the shortcut the platform's way
// ("⇧⌘Z" on macOS, "Ctrl+Shift+Z" on Linux and Windows).
func ExampleParseShortcut() {
	sc, err := window.ParseShortcut("Primary+Shift+Z")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sc.Mods == window.ModPrimary|window.ModShift, sc.Key)
	_, err = window.ParseShortcut("Primary+")
	fmt.Println(err)
	// Output:
	// true Z
	// window: bad shortcut: "Primary+"
}

// Match a shortcut against key events in a poll loop; the menu or help
// text shows sc.String().
func ExampleShortcut_Match() {
	save := window.MustParseShortcut("Primary+S")
	ev := window.KeyEvent{Key: window.KeyS, Mods: window.ModPrimary | window.ModCapsLock, Pressed: true}
	fmt.Println(save.Match(ev))
	ev.Mods |= window.ModShift
	fmt.Println(save.Match(ev))
	// Output:
	// true
	// false
}
