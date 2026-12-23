package widget_test

import (
	"git.radon.win/radon/radgo/radui/widget"
)

// A dialog in a window of its own, which the user can move off the
// main window. Where no window can open (an offscreen Root, or an
// error from the window package), it shows in the window instead.
// Setting root.DialogWindows does the same for every dialog,
// the built-in ones included.
func ExampleRoot_ShowDialogWindow() {
	var root *widget.Root // the window's Root
	name := widget.NewTextField("Name")
	d := widget.NewDialog("Rename", name)
	d.AddButton("Rename", widget.ButtonPrimary, func() bool {
		// Use name.Text() here.
		return true
	})
	d.AddCancelButton("", nil)
	if err := root.ShowDialogWindow(d); err != nil {
		root.ShowDialog(d)
	}
}
