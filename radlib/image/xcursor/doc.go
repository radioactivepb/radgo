// Package xcursor reads XCursor files, the cursor format of X11 and
// Wayland cursor themes, and finds cursors in installed themes the way
// libXcursor does.
//
// An XCursor file holds images at one or more nominal sizes; an animated
// cursor has several frames per size, each with a delay. Decode reads a
// file; File.Best picks the frames for a wanted size. Theme finds a named
// cursor in a theme, following index.theme Inherits lines and falling back
// to the "default" theme:
//
//	name, size := xcursor.DefaultTheme() // XCURSOR_THEME, XCURSOR_SIZE
//	t := &xcursor.Theme{Name: name}
//	f, err := t.Load("left_ptr")
//	if err != nil {
//		return err // errors.Is(err, xcursor.ErrNotFound) if no theme has it
//	}
//	frames := f.Best(size * scale)
//	img := frames[0].RGBA      // premultiplied, as XCursor stores it
//	hot := frames[0].Hotspot   // in image pixels
//
// Drawing the image is up to the caller: on Wayland, radui-go's
// platform/wayland copies it into a wl_shm buffer and sets it on the
// pointer.
//
// # Limits
//
// Files come from the user's disk and are treated as untrusted. Decode
// checks every offset and length, and bounds image sides (DefaultMaxSide),
// image count (DefaultMaxImages), total decoded pixels (DefaultMaxPixels)
// and file size (DefaultMaxFileSize); going over one returns an error
// wrapping ErrTooLarge. Options set other limits: zero means the default
// and a negative value means no limit. Theme lookups follow at most
// MaxInheritDepth levels of Inherits and skip cycles.
//
// # Status
//
// Experimental: new in this release. Decode was compared with libXcursor
// 1.2 (XcursorFilenameLoadImages) and Theme with XcursorLibraryPath and
// XcursorLibraryLoadImages over the Adwaita theme; animated cursors from
// other themes and odd index.theme files have not been compared.
package xcursor
