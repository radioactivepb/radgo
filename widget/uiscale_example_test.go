package widget_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// A View menu with Zoom In, Zoom Out and Actual Size. "Primary++" also
// matches Primary+= and the keypad plus (window.Shortcut.Match), so the
// "+" key works with or without Shift on any layout that has it.
func ExampleRoot_ZoomIn() {
	var root *widget.Root // the window's root
	zoom := func(what string, f func()) func() {
		return func() {
			fmt.Println(what)
			if root != nil {
				f()
			}
		}
	}
	bar := widget.NewMenuBar().AddMenu("View",
		&widget.MenuItem{Label: "Zoom In", Shortcut: "Primary++", Action: zoom("zoom in", func() { root.ZoomIn() })},
		&widget.MenuItem{Label: "Zoom Out", Shortcut: "Primary+-", Action: zoom("zoom out", func() { root.ZoomOut() })},
		&widget.MenuItem{Label: "Actual Size", Shortcut: "Primary+0", Action: zoom("actual size", func() { root.ResetZoom() })},
	)
	// Ctrl+Shift+= (Cmd+Shift+= on a Mac) is "+" on a US keyboard.
	bar.Shortcut(&widget.KeyEvent{Key: window.KeyEqual, Mods: window.ModPrimary | window.ModShift, Pressed: true})
	bar.Shortcut(&widget.KeyEvent{Key: window.Key0, Mods: window.ModPrimary, Pressed: true})
	// Output:
	// zoom in
	// actual size
}

// Remembering the user's zoom between runs: set it before the first
// frame, save it when it changes. Without a View menu, ZoomKeys gives
// the usual shortcuts.
func ExampleRoot_SetUIScale() {
	var root *widget.Root                  // the window's root
	load := func() float64 { return 1.25 } // from the app's settings
	save := func(f float64) {}             // to the app's settings
	start := func() {
		root.SetUIScale(load())
		root.OnUIScaleChange = save
		root.ZoomKeys = true
	}
	_ = start
}
