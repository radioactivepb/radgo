//go:build !unix || darwin

package icontheme

import "context"

// UserTheme returns the name of the icon theme the user chose in the
// desktop's settings. It asks the XDG desktop portal (GNOME's and KDE's
// settings), then reads the GTK 4, GTK 3 and KDE configuration files
// under $XDG_CONFIG_HOME, and returns "hicolor" when none names a theme.
// ctx bounds the portal calls. On Windows and macOS it returns "hicolor".
func UserTheme(ctx context.Context) string { return "hicolor" }
