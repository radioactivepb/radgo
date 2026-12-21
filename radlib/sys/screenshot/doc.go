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
// CoreGraphics on macOS (screencapture(1) for Pick).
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
// # Status
//
// Experimental: the X11 path has run on Xvfb and against a fake X
// server, the portal path only against a fake portal. Windows and macOS
// return ErrUnsupported for now.
package screenshot
