package icontheme

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radlib-go/v2/encoding/desktopentry"
)

// userTheme picks the theme name: from the portal (setting, which may be
// nil), else from the GTK and KDE configuration files under configHome,
// else "hicolor".
func userTheme(setting func(namespace, key string) (any, error), configHome string) string {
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
	if configHome != "" {
		for _, c := range [][3]string{
			{"gtk-4.0/settings.ini", "Settings", "gtk-icon-theme-name"},
			{"gtk-3.0/settings.ini", "Settings", "gtk-icon-theme-name"},
			{"kdeglobals", "Icons", "Theme"},
		} {
			if s := configValue(filepath.Join(configHome, filepath.FromSlash(c[0])), c[1], c[2]); validName(s) {
				return s
			}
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

func configHome() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return d
	}
	if h := os.Getenv("HOME"); h != "" {
		return filepath.Join(h, ".config")
	}
	return ""
}
