package window_test

import (
	"log"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// trayOpen is the event a tray icon's callback posts (with App.Post,
// from its own goroutine) when the user picks "Open".
type trayOpen struct{}

func (trayOpen) Target() *window.Window { return nil }

// An app that closes to the tray: the close button hides the window,
// and the tray icon (radlib sys/tray, not shown) brings it back with
// Activate, whose empty token says the request answers the app's own
// input. The loop keeps running while the window is hidden, and draws
// nothing then: FramePending is true.
func ExampleWindow_Hide() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Chat", AppID: "org.example.Chat"})
	if err != nil {
		log.Fatal(err)
	}
	for app.Running() {
		for ev := range app.Poll() {
			switch ev.(type) {
			case window.CloseEvent:
				w.Hide()
			case trayOpen:
				w.Activate("")
			}
		}
		if !w.FramePending() {
			w.Framebuffer().Clear(gfx.RGB(255, 255, 255))
			w.Present()
		}
	}
}

// A mini player that stays above other windows where the platform
// allows it.
func ExampleWindow_SetKeepAbove() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Mini player", Width: 320, Height: 80})
	if err != nil {
		log.Fatal(err)
	}
	if !w.SetKeepAbove(true) {
		log.Print("this desktop cannot keep windows above others (Wayland)")
	}
}
