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
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// Checked against libXcursor 1.2.1 on the cursor themes of ten
// distribution packages (2,469 cursor files, 132 of them animated): at 19
// sizes Decode and File.Best give the same frames, sizes, hotspots,
// delays and pixels, and Theme loads the same cursor for every name in
// every one of those themes. On 20,000 random small theme trees with odd
// index.theme files the lookups differ only where libXcursor finds nothing
// and Theme finds a cursor: libXcursor gives up the whole search when a
// parent list leads back to the theme it started from, or goes 32 themes
// deep, and takes a CR at the end of a line as part of a name. Theme also
// searches $XDG_DATA_DIRS (see SearchPath), which libXcursor does not.
package xcursor
