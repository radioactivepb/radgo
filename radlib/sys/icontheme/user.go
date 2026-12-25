package icontheme

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

// userTheme picks the theme name: from the portal (setting, which may be
// nil), else from the GTK and KDE configuration files in configDirs, the
// user's folder first, else the default of the desktop (the value of
// XDG_CURRENT_DESKTOP), else "hicolor".
func userTheme(setting func(namespace, key string) (any, error), configDirs []string, desktop string) string {
	if setting != nil {
		for _, k := range [][2]string{
			{"org.gnome.desktop.interface", "icon-theme"},
			{"org.kde.kdeglobals.Icons", "Theme"},
		} {
			if v, err := setting(k[0], k[1]); err == nil {
				if s, ok := v.(string); ok && validName(strings.TrimSpace(s)) {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	for _, dir := range configDirs {
		for _, c := range [][3]string{
			{"gtk-4.0/settings.ini", "Settings", "gtk-icon-theme-name"},
			{"gtk-3.0/settings.ini", "Settings", "gtk-icon-theme-name"},
			{"kdeglobals", "Icons", "Theme"},
		} {
			if s := configValue(filepath.Join(dir, filepath.FromSlash(c[0])), c[1], c[2]); validName(s) {
				return s
			}
		}
	}
	// A desktop whose theme was never changed stores none: Plasma's is
	// breeze and GNOME's Adwaita.
	for _, d := range strings.Split(desktop, ":") {
		switch d {
		case "KDE":
			return "breeze"
		case "GNOME":
			return "Adwaita"
		}
	}
	return "hicolor"
}

// configValue reads one key of a desktop-entry-style file, or "".
func configValue(path, group, key string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	df, err := desktopentry.Parse(io.LimitReader(f, maxIndexSize))
	if err != nil {
		return ""
	}
	g := df.Group(group)
	if g == nil {
		return ""
	}
	v, _ := g.Get(key)
	return strings.TrimSpace(v)
}
