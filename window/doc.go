// Package window opens native windows and delivers their input events
// through one API on every supported platform (Wayland on Linux, and
// macOS). Apps never import the platform packages.
//
// The loop is explicit: the app polls for events, draws into the window's
// framebuffer (a *gfx.Surface in device pixels) and presents it.
//
//	app := window.NewApp()
//	w, _ := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600})
//	for app.Running() {
//		for ev := range app.Poll() {
//			switch ev.(type) {
//			case window.CloseEvent:
//				w.Close()
//			}
//		}
//		fb := w.Framebuffer()
//		fb.Clear(gfx.RGB(30, 30, 30))
//		w.Present()
//	}
//
// Backends exist for Wayland and macOS (AppKit); elsewhere NewWindow
// returns ErrUnsupported. On macOS, call NewApp from main: AppKit only
// works on the main thread. Input methods, the Character Viewer (Edit >
// Emoji & Symbols, Ctrl-Cmd-Space) and drag and drop work there as on
// Wayland. PLAN.md phase 4 lists what the macOS backend does and doesn't
// do yet.
package window
