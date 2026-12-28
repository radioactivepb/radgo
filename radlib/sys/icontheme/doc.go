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
// otherwise takes the icon in the directory closest in size. In that
// second step it departs from the specification as GTK and KDE do: a
// directory whose icons need no enlarging (and are not drawn for a higher
// scale) comes before a nearer one whose icons do. Extensions are tried
// in the order png, svg, xpm; a folder or a link to nothing with such a
// name is passed over. When no theme has the icon, it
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
// KDE's one-colour icons follow the desktop's text colour: image/svg draws
// them in it with Options.ClassColors.
//
// # Caching
//
// A Theme reads index.theme files and lists icon directories once and
// keeps what it found. At most every 5 seconds, the next lookup
// checks the modification times of the directories and index.theme files
// it used or looked for in vain, and starts over if one changed, appeared
// or went. So a theme installed while the program runs is found, and so
// are new icons whose installer touched their directory. Whether a listed
// icon is still a file is checked at every lookup. Refresh forgets
// everything at once.
//
// # Limits
//
// Theme files come from the user's disk and are treated as untrusted:
// index.theme is read up to 1 MiB, at most 4096 subdirectories of a theme
// and 1<<17 files of one directory are used, sizes and scales above
// 16384 and 64 are ignored, Inherits is followed MaxInheritDepth levels
// deep and cycles are skipped, and Load reads at most Theme.MaxFileSize
// bytes (by default DefaultMaxFileSize; ErrTooLarge beyond).
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// On Ubuntu 24.04 the lookup was compared with GTK 4.14's GtkIconTheme,
// for every icon name of the Adwaita 46 and Breeze 5.115 themes at ten
// sizes and three scales, and with KDE Frameworks 5.115's KIconTheme for
// Breeze. With Adwaita 94 of 142,140 lookups differ from GTK's, all of
// them application and file type icons from hicolor. With Breeze the
// file found has other contents than GTK's in about 3 lookups in 100 and
// than KDE's in about 4, where GTK's and KDE's own differ in about 7.
// UserTheme read the setting through the portals
// of GNOME (gtk and gnome backends) and KDE, on private session buses,
// not on a running desktop. Changes of the user's theme setting are not
// reported; call UserTheme again. On Windows and macOS there are no icon
// themes: UserTheme returns "hicolor" and lookups find only what the
// search path holds (the tests run there on GitHub's machines).
// Which of a theme's files is chosen when none matches exactly may be refined.
package icontheme
