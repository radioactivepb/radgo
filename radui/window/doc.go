// Package window opens native windows and delivers their input events
// through one API on every supported platform (Wayland on Linux, macOS
// and Windows). Linux sessions without a Wayland
// compositor fall back to X11 when DISPLAY is set, where input methods
// are IBus or Fcitx5 over D-Bus (password fields keep them out; XIM-only
// frameworks are not supported), drag and drop is XDND, and popups show
// their shadow margin only under a compositing manager.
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
// # Quick start
//
// The loop is explicit: the app polls for events, draws into the window's
// framebuffer (a *gfx.Surface in device pixels) and presents it.
//
//	app := window.NewApp()
//	defer app.Close()
//	w, _ := app.NewWindow(window.Options{Title: "demo", Width: 800, Height: 600})
//	for app.Running() {
//		for ev := range app.Poll() {
//			if _, ok := ev.(window.CloseEvent); ok {
//				w.Close()
//			}
//		}
//		w.Framebuffer().Clear(gfx.RGB(30, 30, 30))
//		w.Present()
//	}
//
// # Size, icon and monitors
//
// SetSize asks for a new content size and SetMinSize and SetMaxSize
// change the limits from Options; the window manager has the last word,
// and a ResizeEvent reports the size the window got. SetIcon sets the
// window's icon from images of several sizes (the Dock icon on macOS,
// which has no per-window icon; ErrIconUnsupported on Wayland
// compositors without xdg-toplevel-icon-v1). App.Monitors lists the
// displays with their bounds, work area, scale and refresh rate,
// Window.Monitor says which one a window is on, and a MonitorEvent
// reports changes. ScreenPosition and SetScreenPosition read and move a
// top-level window's frame in the same desktop coordinates on X11,
// Windows and macOS (Position is a popup's place in its parent).
// Wayland apps can neither learn nor choose where their windows are, so
// there both report false and the compositor places the window.
//
// At a scale such as 125% many sizes are no whole number of device pixels.
// KDE Plasma and GNOME still show each pixel of the framebuffer as one
// pixel of the screen, wherever the window is. sway draws such a window a
// pixel larger or smaller in some places, and then all of it is a little
// soft, whichever toolkit made it. Sizes that come out whole don't have
// this: at 125%, multiples of 4. Screenshots that KDE Plasma takes of a
// single window can be stretched by a pixel too, while the screen is sharp;
// to compare pixels, take the whole screen.
//
// SetSize, SetMinSize, SetMaxSize, SetIcon and the monitor calls are
// checked on Wayland against a fake compositor and on X11 against Xvfb
// only, ScreenPosition and SetScreenPosition on X11 (Xvfb without a
// window manager). On Windows and macOS tests set sizes and read
// positions, on GitHub's runners and on a real Windows 11 PC and Mac,
// and on macOS a test sizes a window up to its SetMaxSize and back.
// SetIcon and SetMaxSize did what they say in a check on a Windows 11
// PC, and SetIcon and the monitor calls in one on a Mac.
//
// # Opening as it was
//
// Options.Maximized opens a window maximized, with Width and Height as the
// size it goes back to. App.OpenSession has the desktop itself remember the
// windows that have an Options.SessionName:
//
//	id, err := app.OpenSession(saved) // saved is "" the first time
//	if err == nil && id != saved {
//		save(id)
//	}
//	w, _ := app.NewWindow(window.Options{Width: 800, Height: 600, SessionName: "main"})
//
// Where the desktop can't (ErrNoSessions: X11, Windows, macOS and Wayland
// compositors without xdg-session-management-v1), the names do nothing; an
// app that wants its size back there saves Size and State itself. Sessions
// are experimental, as that protocol is still in staging and may change;
// Maximized is not. Maximized is checked on headless KWin, Mutter and
// Weston, on X11 with Openbox and, for Windows, under Wine; sessions on
// KDE Plasma 6.8 and against a fake compositor.
//
// # Debugging input on macOS
//
// With RADUI_COCOA_DEBUG=1 in the environment, a program prints each
// input method and keyboard call it gets from macOS to standard error.
// Text typed into a password field is not printed, only how long it is.
// Text typed anywhere else is, and so are window titles: read the log
// before sending it to someone.
//
// # Show, hide, activate and keep-above
//
// Hide takes a window off the screen without closing it (an app that
// closes to the tray calls it from its close handler) and Show brings it
// back; Visible reports which. Activate shows, restores and raises a
// window and asks for the keyboard focus, with the activation token a
// later launch of the app forwarded (package widget's RunApp does this for
// AppOptions.SingleInstance) or "" for the app's own input. SetKeepAbove
// keeps a window above others where the platform can (not on Wayland,
// which has no protocol for it). These are checked on Wayland (headless
// sway and Weston, and a fake compositor) and X11 (Xvfb without a window
// manager, and a fake server), so the window managers' side of X11
// activation and keep-above is untested. On Windows and macOS, Hide and
// Show run in the owned-window tests (GitHub's runners and a real PC and
// Mac), and Activate in tests on macOS; Activate on Windows and what
// SetKeepAbove does on both have no test.
//
// RequestAttention marks a window as wanting the user's attention without
// taking the focus: a highlighted task bar entry, a flashing task bar
// button, a bouncing dock icon. X11 (_NET_WM_STATE_DEMANDS_ATTENTION) and
// Wayland (an xdg-activation-v1 token with no input serial) are checked
// against a fake server and compositor only. The Windows code
// (FlashWindowEx) ran on a Windows 11 PC by test, and nobody has looked at
// it; the macOS code (requestUserAttention:) is built and vetted but
// untested.
//
// A SuspendEvent, and Window.Suspended, say when nothing of a window can
// be seen (minimized, covered, on another workspace, screen locked), so
// that an app can stop its animations and blinking. It is a hint that
// covers less on some platforms; SuspendEvent has the list. It was tried
// on KDE Plasma, macOS 27 and Windows 11, and checked on X11 against a
// fake server only.
//
// # Owned and modal windows
//
// Options.Owner opens a window that belongs to another top-level
// window, as a dialog does: the desktop keeps it above its owner and
// out of the task bar, and it closes, hides and shows with its owner.
// With Options.Modal the owner (and its popups) gets no input while the
// owned window is open and shown: Poll holds the owner's pointer, key,
// text, scroll, touch, pen, gesture, drop and menu events back, lets
// through the ends of presses it delivered before (so a widget pressed
// when the dialog opened is let go), the End of a touchpad scroll it
// delivered, the end of a composition whose preedit it delivered before
// (its commit, so the text is not lost) and the drop of a drag that came
// over the owner before, and a press on the owner raises the modal
// window. Window events (close, resize, focus) still come. Package
// widget's Root.ShowDialogWindow is built on this.
//
// Per platform: Wayland sets the owner as the xdg_toplevel's parent and,
// where the compositor has xdg-dialog-v1, marks the window a dialog and
// modal (the compositor places it); X11 sets WM_TRANSIENT_FOR, the
// dialog window type and, when modal, _NET_WM_STATE_MODAL, and creates
// the window centered over its owner; Windows creates it owned by the
// owner's HWND with a dialog frame, off the task bar and centered over
// the owner, and disables the owner while a modal window is shown;
// macOS makes it a child window of the owner (addChildWindow:ordered:),
// with no miniaturize button and centered over the owner, and holds
// the owner's input back with the shared filter only (no
// runModalForWindow:, which would block the loop). With Options.Sheet a
// modal window is a sheet on its owner there instead
// (beginSheet:completionHandler: with no handler, and endSheet:; one at
// a time per window, the rest wait their turn), which the other
// platforms ignore. The same filter holds back a window that has a
// sheet of macOS's own, such as widget/print's.
//
// Owned windows are checked on Wayland against a fake compositor, on X11
// against a fake server and Xvfb without a window manager, and on Windows
// and macOS by tests that run on GitHub's runners and passed on a real
// Windows 11 PC and Mac. Dialog windows were tried by hand on Windows 11
// and macOS, dock panels there and on KDE Plasma (0.3); dialog windows are
// untested on real Linux desktops. Those tries found faults with dialogs;
// Cmd+Q and keyboard return on macOS are fixed since (#111). Sheets
// (Options.Sheet) are experimental: new in 0.6, and used by no app yet.
// Their tests passed on a real Mac, and they were tried on macOS 27,
// driven by a script.
//
// Options.ToolWindow makes an owned window a tool window, such as a
// floating panel or a palette: never modal, typed as a utility window
// (X11 _NET_WM_WINDOW_TYPE_UTILITY with skip-taskbar and skip-pager,
// WS_EX_TOOLWINDOW on Windows, no xdg_dialog_v1 on Wayland), not
// centered over its owner on X11, and on macOS not a child window, so it
// does not move with its owner (it floats at NSFloatingWindowLevel and
// hides while the app is inactive). Options.ScreenX, ScreenY and
// Positioned open any top-level window at a point on the desktop before
// it is first shown (not on Wayland). DragEndEvent.Kind and its screen
// point say whether a drag the app started was dropped or cancelled,
// and where: X11 and Windows tell both, macOS tells the point and
// guesses the kind from the last button release and key press, and
// Wayland tells only a drop the compositor reports (dnd_drop_performed).
// Tool windows, positions and drag results are checked like owned windows.
//
// # Pointer shapes
//
// Window.SetCursor takes a Cursor for each of the CSS cursor shapes,
// and CursorByName finds one by its CSS name. Where the platform has no
// such shape it shows a near one: an edge's two-sided arrow for a
// one-sided one, the hand for CursorGrab, the plain arrow for zooming.
//
// Wayland compositors with cursor-shape-v1 draw every shape. On the
// others it comes from the user's XCursor theme (XCURSOR_THEME,
// XCURSOR_SIZE, XCURSOR_PATH; package radlib/image/xcursor), an
// animated cursor standing still on its first picture, and where the
// theme has nothing radui draws an arrow; tablet pens get no theme
// cursor. X11 uses the core cursor font, not the theme, which has no
// context menu, vertical text, alias, copy or zoom cursors. Windows has
// no system cursor for CursorGrab (the pointing hand stands in),
// CursorGrabbing (the four-way arrow), cells (the crosshair), vertical text (the upright
// I-beam), one-sided resizing, columns and rows (the two-sided arrows),
// nor for context menus, alias, copy and zooming (the plain arrow). macOS has its own column, row and zoom cursors
// from macOS 15, and one-sided diagonal resizing shows the two-sided
// arrow. Its cursors for help, waiting (one for CursorWait and
// CursorProgress), moving and scrolling, and cells are not documented by
// Apple: where a macOS lacks them the plain arrow, the open hand and the
// crosshair stand in. The shapes were looked at on KDE Plasma, macOS
// and Windows 11; the theme cursors are checked against a fake compositor
// only.
//
// # Pointer lock and custom cursors
//
// LockPointer hides the cursor and keeps it in place while motion comes as
// RelativeMotionEvents, for endless drags (orbiting a 3D view, dragging a
// value without limit); PointerLockEvents say when the lock takes effect
// and ends (on UnlockPointer or when the window loses the focus).
// App.NewCursor makes a Cursor from an image with a hot spot, such as a
// brush outline sized to the brush, for SetCursor or package widget's
// Cursorer; ReleaseCursor frees it. Both are experimental, as no try on a
// real desktop is known (the names are marked): they are checked on Wayland against a fake
// compositor and headless sway and on X11 against Xvfb only. On Windows
// the lock was checked by script on a Windows 11 PC and custom cursors
// were not; on macOS neither was.
//
// # Custom title bars
//
// Options.CustomTitleBar opens a window without the system's title bar,
// keeping its resize borders and shadow, for apps that draw their own
// (tabs, a search field or account controls beside the window
// buttons). SetTitleBarAreas tells the window which parts of the
// content move it (TitleBarDrag), which are the app's controls, and
// which is its maximize button (Snap Layouts on Windows 11), and
// SystemButtons where macOS keeps its traffic lights. App.TitleButtons says
// which buttons the desktop's own title bars have, and where. Package widget's
// TitleBar does all of this. The areas are checked on Wayland against a
// fake compositor and on X11 against Xvfb; on macOS only a press on a
// title bar button is tested, and on Windows Snap Layouts has no test.
//
// With Options.PreferSystemTitleBar the app draws its bar only where the
// desktop has none for the window, as under GNOME on Wayland.
// Options.Undecorated and SetDecorated take the title bar and border away
// altogether, also while the window is open. Window.CustomTitleBar says
// whether the app has to draw a bar now, and a TitleBarEvent when that
// changes. All of this is checked with KDE Plasma 6.8, macOS 27 and
// Windows 11, and without a screen with Mutter 46, Weston 13 and, on X11,
// Openbox.
//
// # Window corners
//
// A window has the corners that the desktop gives its own windows, without a
// word from the app: round on macOS and Windows 11, and on Wayland under GNOME
// and under KDE Plasma with its Breeze decoration. A desktop's own title bar
// brings its corners along. Where the app draws the title bar, or there is
// none, Windows is asked for them, and on Wayland this package cuts them out
// of what the app draws, with the CPU and with a Renderer, and shapes the
// shadow after them. No protocol says how round a desktop's windows are, so
// that goes by the desktop's name and, for KDE, its settings and version, read
// once. A maximized, fullscreen or tiled window is square.
//
// Options.Corners and SetCorners ask for square or round corners instead.
// macOS has no square ones, Windows 10 and X11 no round ones. New in 1.3: it
// is checked on Wayland against a fake compositor and headless sway and KWin
// 5.27, and not yet tried on Windows 11.
//
// # Translucent windows
//
// A window shows what is behind it where the app leaves the background
// partly transparent, if Options.Translucent or SetTranslucent says that it
// may; SetTranslucent(false) tells the desktop that it needn't draw what is
// behind. SetBlur blurs what shows through, on desktops that can: Wayland
// compositors with a protocol for it, macOS, and Windows 11 from 22H2 on.
// None of it is there on X11. It is checked with KDE Plasma 6.8,
// macOS 27 and Windows 11.
//
// # Layer surfaces
//
// Options.Layer makes a window a layer surface: a launcher, a panel, an
// on-screen display or a wallpaper, which is above or below all windows and
// which the app places on the screen itself. Only Wayland has them, with
// zwlr_layer_shell_v1, and there not GNOME. NewWindow returns
// ErrNoLayerShell elsewhere and opens nothing, so the app chooses what to
// fall back on:
//
//	o := window.Options{AppID: "org.example.Launcher", Translucent: true}
//	o.Layer = &window.LayerOptions{ // fills the screen, over the panels
//		Layer:         window.LayerOverlay,
//		Anchor:        window.LayerEdgeTop | window.LayerEdgeBottom | window.LayerEdgeLeft | window.LayerEdgeRight,
//		ExclusiveZone: -1,
//		Keyboard:      window.LayerKeyboardExclusive,
//	}
//	w, err := app.NewWindow(o)
//	if errors.Is(err, window.ErrNoLayerShell) {
//		w, err = app.NewWindow(window.Options{AppID: o.AppID, Width: 720, Height: 400, Undecorated: true})
//	}
//
// The compositor chooses the monitor, usually the one in use, each time the
// surface is opened or shown again. Popups, Hide and Show, SetSize, Activate
// and input work as in a window. SetMaximized, SetFullscreen, Minimize,
// SetMinSize, SetMaxSize and SetIcon do nothing, and SetKeepAbove and
// SetDecorated return false. A layer surface has no Owner and can't be one.
//
// The compositor may take a layer surface away, as when its monitor is
// unplugged, and sway does so at once where no monitor is on. The window is
// then hidden (Visible is false), as with Hide, and a CloseEvent comes: close
// it, or Show it later.
//
// Layer surfaces are new in 1.1 and experimental (the names are marked): they
// are checked with a fake compositor, headless sway 1.9 and 1.12, headless KWin
// 5.27 and 6.7, and KDE Plasma 6.8 with two monitors at 100%.
//
// # Clipboard
//
// SetClipboard and Clipboard copy and paste text. SetClipboardData puts
// one item on the clipboard in several types at once, keyed by MIME
// type (MimeText, MimeHTML, MimeURIList, MimePNG or any other), and
// ClipboardTypes and ClipboardData read what another app copied: a
// screenshot, rich text from a browser, files from the file manager.
// Each backend maps the MIME types to its own formats (Wayland and X11
// use them as they are; Windows uses CF_UNICODETEXT, "HTML Format",
// CF_HDROP, PNG or CF_DIBV5 and "Rich Text Format"; macOS uses
// NSPasteboard types). Reads
// are capped at 64 MiB. The primary selection stays text only. On
// macOS a picture another app offers only as TIFF (public.tiff) is
// listed as image/tiff, not converted to PNG. The rich clipboard is
// checked on Wayland against a fake compositor and on X11
// against Xvfb; on Windows the format conversions ("HTML Format",
// CF_HDROP, CF_DIBV5) are unit-tested. Copying rich text, and pasting it
// and pictures, were tried by hand on Windows 11 and macOS (0.3); other
// types, files among them, were not.
//
// Window.RequestClipboard reads in the background: the window goes on
// while the other program sends, and the answer comes as a
// ClipboardEvent. Its limit is on the time in which nothing comes, not
// on the whole. It was tried on KDE Plasma, macOS 27 and Windows
// 11, and checked on X11 against a server without a desktop.
//
// # Kinetic scrolling
//
// A ScrollEvent has a Time, and End says when the fingers left a
// touchpad, so that an app can scroll on: it starts at an End without
// Momentum (macOS scrolls on itself, and sets it). Windows never says
// that the fingers left. The Wayland and X11 parts are
// checked against a fake compositor and made-up XInput events only, the
// macOS part was tried with a Mac's touchpad, and the Windows part is built
// and vetted only.
//
// # Touch, pens and gestures
//
// TouchEvents report each finger on a touchscreen, PenEvents a stylus
// (pressure, tilt, the barrel button and the eraser) and GestureEvents a
// touchpad pinch. Unless Options.NoTouchEmulation is set the first finger,
// and a pen's tip, are also reported as the mouse pointer with the left
// button, so a tap is a click; package widget adds panning, two-finger
// pinches and long-press right clicks on top. App.TouchInput says whether
// the backend reports touches: X11 does not (it has no XInput 2.2 touch;
// the X server's own pointer emulation is what X11 users get). No real
// touchscreen, tablet or pinch is known to have been tried: Wayland is checked against a fake compositor only (no
// touchscreen, tablet or touchpad), and the Windows (WM_POINTER, the
// precision-touchpad pinch as Control and the wheel) and macOS (tablet and
// magnify events) code is built and vetted only.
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
// Ctrl-Cmd-Space) and drag and drop work there as on Wayland. While the
// user resizes a window by its border, the app gets each new size and
// keeps running. A drag started with StartDrag runs in the app while the
// pointer is over its windows; outside them macOS runs it, once the
// pointer rests there for a moment or the button is released, and the app
// stands still until the pointer comes back or the drag ends. An image, a file's icon or the text follows the pointer. In a drag without
// a text/uri-list an image is offered to other apps as a temporary file
// as well, which Finder and web pages take. The file stays after such a
// drop until macOS clears the temporary folder. PLAN.md phase 4 lists
// what the macOS backend does and doesn't do yet.
//
// Command-` and Command-Shift-` go to the app's next and previous window
// there, as in every Mac app, and the app does not get those presses. It
// gets them while it has one window only, while a shortcut is being
// recorded, and when an item of its menu bar (SetMenu) has that shortcut.
// The keys are the ones macOS has by default, not ones the user put in
// their place in System Settings.
//
// On Windows some of it has no test on a real PC, as said above and below.
// Each App's windows live on an OS thread of their own, which runs only while
// the app's goroutine waits for it, so the app keeps drawing while the
// user resizes or moves a window. Windows, keyboard and text input, the
// mouse and wheel, per-monitor DPI, cursors, the clipboard, maximize,
// minimize and fullscreen, the desktop's dark mode and accent colour, and
// file dialogs work. Popups are layered windows owned by their parent that
// never take the keyboard; a grabbing popup is dismissed when its window
// loses activation, and every popup when its top-level window moves or
// resizes. Input methods (IMM32) compose inline at the caret, as on
// Wayland and macOS, only in windows that called EnableTextInput and never
// in password fields; this is untested on real Windows. Not yet: a primary
// selection (it is kept inside the app). Drag and drop uses OLE
// (dnd_windows.go; tested on GitHub's Windows machines and tried by hand
// on Windows 11 with 0.3, and with 0.4.1 with Edge, Chrome and the new
// Outlook). A drop lists every type the source offers that maps to a
// MIME type, through the same table as the clipboard: files and web links
// as text/uri-list, text as text/plain;charset=utf-8, text/html,
// image/png, text/rtf ("Rich Text Format") and formats registered under a
// MIME type's name. Only the accepted type is read. StartDrag drags text,
// files and links out, and every other type in the formats
// SetClipboardData writes it as. An image/ type in a drag without a
// text/uri-list is offered as a temporary file too, for copying only, so
// Explorer and web pages take the drop. Explorer's drag image shows over
// the window. A drop is always offered as a copy (files as a link where
// the source allows no copy): Ctrl and Shift do not change the effect or
// the cursor. Drop data is refused when it decodes to more than 64 MiB. A
// picture dragged from Edge or Chrome comes as a virtual file, a name and
// its bytes without a file on disk. A single virtual file with the name of
// a picture, from any source, is offered under the type that name stands
// for (image/png, image/jpeg, image/gif, image/webp, image/avif,
// image/jxl, image/bmp, image/svg+xml or image/tiff), whatever its bytes
// are, and a JPEG, GIF or WebP as image/png too, converted when the app
// takes that.
//
// Other virtual files (attachments and messages from a mail app, files in
// a zip folder) are offered as text/uri-list. A drop writes them to a
// temporary folder, at most 1,000 files and folders and 1 GiB, marked as
// from the Internet, and gives their file URIs; names that Windows cannot
// keep are changed, and a drop that fails in part fails whole. They are
// temporary: copy what you keep before the App closes, which removes
// them. Files that the source downloads only when they are dropped (a mail
// from the new Outlook, a download link in a page in Edge or Chrome) are
// waited for in the background, and DropDrop follows when they are there.
// Not yet: a drag image for drags out.
// PLAN.md "Windows backend" has the details.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental: window sessions
// (App.OpenSession, Options.SessionName and SessionOwnSize), Options.Sheet,
// drops taken as a move (AcceptDropMove, DropEvent.Action and MoveFailed),
// the modifier keys of a drop (DropEvent.Mods and ModsKnown), pointer lock
// and custom cursors, Option as Alt (Window.SetOptionAsAlt and OptionAsAlt),
// NewAppWithOptions with AppOptions, and RendererInfo.NoHelper.
package window
