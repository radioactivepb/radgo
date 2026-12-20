//go:build unix && !darwin

package icontheme

import (
	"context"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// UserTheme returns the name of the icon theme the user chose in the
// desktop's settings. It asks the XDG desktop portal (GNOME's and KDE's
// settings), then reads the GTK 4, GTK 3 and KDE configuration files
// under $XDG_CONFIG_HOME, and returns "hicolor" when none names a theme.
// ctx bounds the portal calls. On Windows and macOS it returns "hicolor".
func UserTheme(ctx context.Context) string {
	var setting func(ns, key string) (any, error)
	if p, err := portal.OpenContext(ctx); err == nil {
		defer p.Close()
		setting = func(ns, key string) (any, error) { return p.Setting(ctx, ns, key) }
	}
	return userTheme(setting, configHome())
}
