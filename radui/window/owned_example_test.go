package window_test

import (
	"log"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// A modal dialog in a window of its own. The dialog belongs to the
// main window, which gets no input while the dialog is open. Closing
// the dialog gives the input back; closing the main window closes the
// dialog too.
func ExampleWindow_Owner() {
	app := window.NewApp()
	defer app.Close()
	notes, err := app.NewWindow(window.Options{Title: "Notes", AppID: "org.example.Notes"})
	if err != nil {
		log.Fatal(err)
	}
	dlg, err := app.NewWindow(window.Options{
		Title: "Delete note?", Width: 360, Height: 140,
		Owner: notes, Modal: true,
	})
	if err != nil {
		log.Fatal(err)
	}
	for app.Running() {
		for ev := range app.Poll() {
			if _, ok := ev.(window.CloseEvent); ok {
				ev.Target().Close()
			}
		}
		for _, w := range []*window.Window{notes, dlg} {
			if !w.Closed() && !w.FramePending() {
				w.Framebuffer().Clear(gfx.RGB(255, 255, 255))
				w.Present()
			}
		}
	}
}
