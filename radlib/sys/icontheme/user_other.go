//go:build !unix || darwin

package icontheme

import "context"

// UserTheme returns the name of the icon theme the user chose in the
// desktop's settings. It asks the XDG desktop portal for GNOME's setting
// and then KDE's, then reads the GTK 4, GTK 3 and KDE configuration
// files under $XDG_CONFIG_HOME and then $XDG_CONFIG_DIRS. When
// $XDG_CURRENT_DESKTOP names KDE, the order is instead: the portal's KDE
// setting, kdeglobals in all those folders, the portal's GNOME setting,
// the GTK files. When none names a theme it returns "breeze" on KDE Plasma
// and "Adwaita" on GNOME (their defaults, which they do not store) and
// "hicolor" elsewhere. ctx bounds the portal calls. On Windows and macOS it
// returns "hicolor".
func UserTheme(ctx context.Context) string { return "hicolor" }
