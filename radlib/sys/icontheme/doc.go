// Package icontheme finds icons by name in the desktop's icon theme, as
// the freedesktop.org Icon Theme Specification describes: "folder",
// "text-x-go" or "audio-volume-muted-symbolic" becomes a PNG, SVG or XPM
// file for a size and scale, from the user's theme, the themes it
// inherits from, and hicolor.
//
//	t := &icontheme.Theme{Name: icontheme.UserTheme(ctx)}
//	path, err := t.FindAny([]string{"text-x-go", "text-x-generic"}, 32, 2)
//	if errors.Is(err, icontheme.ErrNotFound) {
//		// use a bundled icon instead
//	}
//	data, path, err := t.Load("folder", 32, 2) // the file's bytes
//
// Find follows the specification's lookup algorithm: in each theme, from
// the theme asked for along its Inherits lines (depth first, in the order
// listed) and then hicolor, it first looks for an icon in a directory
// whose Size, Type and Scale match the wanted size and scale, and
// otherwise takes the icon in the directory closest in size. Extensions
// are tried in the order png, svg, xpm. When no theme has the icon, it
// looks for <name>.png, .svg or .xpm directly in the search path
// directories (such as /usr/share/pixmaps). Sizes are in pixels at scale
// 1; a 32-pixel icon at scale 2 is drawn with 64 device pixels. The
// returned file may be of another size: SVGs are scaled and bitmaps may
// need scaling by the caller.
//
// FindAny takes a list of names, best first, and returns the first name
// found in the nearest theme, so a theme's own generic icon beats an
// inherited theme's specific one, as the specification asks. Shortening
// names at dashes ("text-x-go" to "text-x" to "text") is left to the
// caller: list the names it wants tried.
//
// # Caching
//
// A Theme reads index.theme files and lists icon directories once and
// keeps what it found. At most every CheckInterval, the next lookup
// checks the modification times of the directories it used and starts
// over if one changed, so icons installed while the program runs (and
// whose installer touched a directory) are found. Refresh forgets
// everything at once.
//
// # Limits
//
// Theme files come from the user's disk and are treated as untrusted:
// index.theme is read up to 1 MiB, at most 4096 subdirectories of a theme
// and 1<<17 files of one directory are used, sizes and scales above
// 16384 and 64 are ignored, Inherits is followed MaxInheritDepth levels
// deep and cycles are skipped, and Load reads at most DefaultMaxFileSize
// bytes (ErrTooLarge beyond).
//
// # Status
//
// Experimental: new in 2.1. The lookup was written from the
// specification (version 0.13) and tested against made-up themes in
// temporary directories only; it has not been compared with GTK or Qt
// over real installed themes. UserTheme's portal keys (GNOME's
// org.gnome.desktop.interface icon-theme, KDE's org.kde.kdeglobals.Icons
// Theme) and its configuration-file fallbacks have not been run on a real
// desktop. Changes of the user's theme setting are not reported; call
// UserTheme again. On Windows and macOS there are no icon themes:
// UserTheme returns "hicolor" and lookups find only what the search path
// holds.
package icontheme
