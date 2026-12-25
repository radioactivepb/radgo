// Package screenshot takes still screenshots: the whole desktop, an
// area of it, one window, or what the user picks. It returns the pixels
// as an *image.RGBA, for "share a screenshot" in a chat program,
// "insert a screenshot" in a notes program, or a bug reporter.
//
//	shot, err := screenshot.Screen(ctx, nil)
//	if errors.Is(err, screenshot.ErrPermission) {
//		// macOS: ask the user to allow screen recording.
//	}
//	png.Encode(f, shot.Image)
//
// Backends: the xdg Screenshot portal on Wayland (and for Pick on X11),
// the X11 core protocol on X11 sessions, GDI on Windows, and
// CoreGraphics on macOS (screencapture(1) for Pick). Other systems
// return ErrUnsupported.
//
// # Desktop coordinates
//
// Area, Monitor.Bounds and Shot.Bounds use the platform's own global
// coordinates: points on macOS, physical pixels on Windows (as a per
// monitor DPI aware program sees them) and pixels on X11. Shot.Scale is
// image pixels per desktop unit (2 on a Retina display). radui's monitor
// bounds use other units on Windows; convert with the monitor's scale.
//
// # Linux and the BSDs
//
// With WAYLAND_DISPLAY set the package uses the portal, also from an
// XWayland program (X11 there sees only X11 programs). The portal gives
// only the whole desktop without asking the user, so Area, Window and
// Monitors return ErrUnsupported on Wayland; Pick lets the user choose
// an area or a window in the desktop's own dialog. The portal writes the
// image to a file the desktop owns, often in the Pictures folder; the
// package reads it and leaves it alone (see Shot.File).
//
// With only DISPLAY set the package talks X11 directly: no dialog, no
// file. Window captures the window named by the XID, without the window
// manager's frame. Without a compositing manager, parts of it covered
// by other windows may come out wrong. Pick uses the portal when the
// desktop runs one.
//
// # Windows
//
// GDI copies the screen (BitBlt, layered windows included) with the
// calling thread made per monitor DPI aware for the call, so a program
// that is not DPI aware still gets sharp, physical pixels. Window has
// the window draw itself (PrintWindow), so covered parts and GPU content
// come out, and crops the shadow; a window of a program that is not
// responding, or of a DPI unaware program on a scaled monitor, is copied
// from the screen instead, with whatever covers it. PrintWindow waits
// for the window's thread: do not call Window from a goroutine that
// thread is waiting for (calling it on the window's own thread is fine).
// When ctx ends Window returns at once; a PrintWindow still waiting
// finishes in the background, and until it does, windows of that
// thread are copied from the screen. So are windows of a thread that
// already has two captures running, and all windows while eight run. On an HDR display the image is the
// SDR version. Windows that ask to be left out of captures come out
// black. Pick returns ErrUnsupported: Windows has no picker a program
// can get pixels back from; draw your own over a Screen capture.
//
// # macOS
//
// CoreGraphics (CGWindowListCreateImage) captures from any goroutine,
// converted to sRGB. Capturing other programs' windows or the screen
// needs the Screen Recording permission: without it Screen and Area
// return ErrPermission (macOS would return only the wallpaper and this
// program's windows), and RequestPermission shows the prompt. A window
// of this program needs no permission, so a bug reporter can capture
// its own window. A radui program gets its window's CGWindowID from
// Native(), the content NSView:
//
//	id := objc.ID(win.Native()).Send("window").SendUint("windowNumber")
//	shot, err := screenshot.Window(ctx, uintptr(id), nil)
//
// Area takes points; the image is in pixels (Shot.Scale is 2 on a Retina
// display), and an area across monitors of different scales comes back
// at the larger one. Pick runs screencapture(1) -i, whose pictures are
// converted from the display's colours to sRGB as well. Where
// CGWindowListCreateImage is gone or returns nothing (it is marked
// obsolete since macOS 15), Screen, Area and Window run screencapture(1)
// too. Pick and screencapture(1) need the permission even for this
// program's own windows.
//
// # Status
//
// Experimental: no capture of the screen has been seen on a Mac. The X11
// path has run on Xvfb and against a fake X server. The portal path has run
// against xdg-desktop-portal 1.18.4 with KDE's backend 5.27.11 (on KWin) and
// GNOME's 46.2 (on GNOME Shell 46.0), headless; not on Plasma 6, later GNOME
// or other desktops. On a Windows 11 x64 PC the monitors agreed with
// Windows' own list and a window of known colours was captured. On a Mac
// (Apple silicon, macOS 27) the monitors agreed with system_profiler, but
// screen recording was not allowed, so no picture was taken there; a window
// capture was run by hand (0.3), and Pick has never returned a picture.
package screenshot
