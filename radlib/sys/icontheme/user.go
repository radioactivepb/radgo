package icontheme

import (
	"io"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/internal/regfile"
	"git.radon.win/radon/radgo/radlib/encoding/desktopentry"
)

// userTheme picks the theme name: from the portal (setting, which may be
// nil), else from the GTK and KDE configuration files in configDirs, the
// user's folder first, else the default of the desktop (the value of
// XDG_CURRENT_DESKTOP), else "hicolor". On KDE, KDE's setting and file
// come before GNOME's key and the GTK files, which may be left over from
// another session.
func userTheme(setting func(namespace, key string) (any, error), configDirs []string, desktop string) string {
	kde := slices.Contains(strings.Split(desktop, ":"), "KDE")
	keys := [][2]string{
		{"org.gnome.desktop.interface", "icon-theme"},
		{"org.kde.kdeglobals.Icons", "Theme"},
	}
	// Each group of files is read in every folder before the next group.
	gtk := [3]string{"gtk-4.0/settings.ini", "Settings", "gtk-icon-theme-name"}
	gtk3 := [3]string{"gtk-3.0/settings.ini", "Settings", "gtk-icon-theme-name"}
	kdeglobals := [3]string{"kdeglobals", "Icons", "Theme"}
	files := [][][3]string{{gtk, gtk3, kdeglobals}}
	if kde {
		slices.Reverse(keys)
		files = [][][3]string{{kdeglobals}, {gtk, gtk3}}
	}
	if setting != nil {
		for _, k := range keys {
			if v, err := setting(k[0], k[1]); err == nil {
				if s, ok := v.(string); ok && validName(strings.TrimSpace(s)) {
					return strings.TrimSpace(s)
				}
			}
		}
	}
	for _, group := range files {
		for _, dir := range configDirs {
			for _, c := range group {
				if s := configValue(filepath.Join(dir, filepath.FromSlash(c[0])), c[1], c[2]); validName(s) {
					return s
				}
			}
		}
	}
	// A desktop whose theme was never changed stores none: Plasma's is
	// breeze and GNOME's Adwaita.
	if kde {
		return "breeze"
	}
	if slices.Contains(strings.Split(desktop, ":"), "GNOME") {
		return "Adwaita"
	}
	return "hicolor"
}

// configValue reads one key of a desktop-entry-style file, or "".
func configValue(path, group, key string) string {
	f, err := regfile.Open(path)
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
