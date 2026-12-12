// Package window opens native windows and delivers their input events
// through one API on every supported platform (Wayland on Linux, macOS,
// and experimentally Windows). Linux sessions without a Wayland
// compositor fall back to X11 when DISPLAY is set; input methods and
// drag and drop are not yet done there, and popups show their shadow
// margin only under a compositing manager.
// Apps never import the platform packages.
//
// Use it when the app draws its own content into a framebuffer: a
// canvas, a game, a terminal, a custom renderer. For buttons, text fields,
// lists and layout, use package widget, which runs on top of a Window
// (widget.Run replaces the loop below). To draw images without a screen,
// package gfx alone is enough.
//
// Sizes and positions in events and Options are logical pixels; the
// framebuffer is in device pixels, Scale times larger (FramebufferSize).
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
// # Keyboard shortcuts
//
// ParseShortcut reads shortcut strings such as "Primary+S", where
// Primary is ModPrimary: Command on macOS, Control on Linux and Windows.
// "Ctrl" always means the Control key. Shortcut.Match tests a KeyEvent
// and Shortcut.String formats the shortcut for menus ("⌘S" or "Ctrl+S").
// Package widget's MenuItem.Shortcut uses the same rules.
//
//	save := window.MustParseShortcut("Primary+S")
//	for ev := range app.Poll() {
//		if k, ok := ev.(window.KeyEvent); ok && save.Match(k) {
//			saveFile()
//		}
//	}
//	fmt.Println(save) // "⌘S" on macOS, "Ctrl+S" elsewhere
//
// Backends exist for Wayland on Linux, macOS (AppKit) and Windows
// (Win32); on other systems App.Err and NewWindow return ErrUnsupported.
// Every method except App.Post must be called on the goroutine that
// called NewApp.
//
// On macOS, call NewApp from main: AppKit only works on the main thread.
// Input methods, the Character Viewer (Edit > Emoji & Symbols,
// Ctrl-Cmd-Space) and drag and drop work there as on Wayland. PLAN.md
// phase 4 lists what the macOS backend does and doesn't do yet.
//
// The Windows backend is experimental and has had little time on real
// Windows. Each App's windows live on an OS thread of their own, which
// runs only while the app's goroutine waits for it, so the app keeps
// drawing while the user resizes or moves a window. Windows,
// keyboard and text input, the mouse and wheel, per-monitor DPI,
// cursors, the clipboard, maximize, minimize and fullscreen, the
// desktop's dark mode and accent colour, and file dialogs work. Popups
// are layered windows owned by their parent that never take the
// keyboard; a grabbing popup is dismissed when another app becomes
// active, and every popup when its top-level window moves or resizes.
// Input methods compose inline at the caret, as on Wayland and macOS,
// in windows that called EnableTextInput (ime_windows.go; untested on
// real Windows). Drag and drop uses OLE (dnd_windows.go; untested on
// real Windows): files arrive as text/uri-list and text as
// text/plain;charset=utf-8, and StartDrag drags text and files out.
// Not yet: a primary selection (it is kept inside the app).
// PLAN.md "Windows backend" has the details.
package window
