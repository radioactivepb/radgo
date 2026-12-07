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
// The Wayland backend is complete. The macOS backend is PLAN.md phase 4;
// until then NewWindow returns ErrUnsupported off Linux.
package window
