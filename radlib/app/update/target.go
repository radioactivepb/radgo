package update

import (
	"os"
	"path/filepath"
	"strings"
)

// Target returns what an update replaces for the running program: the
// AppImage file when running from one ($APPIMAGE), the enclosing .app
// bundle on macOS, or the executable itself, with symlinks resolved.
func Target() (string, error) {
	if p := os.Getenv("APPIMAGE"); p != "" && filepath.IsAbs(p) {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	// .../Name.app/Contents/MacOS/name
	if dir := filepath.Dir(exe); filepath.Base(dir) == "MacOS" {
		contents := filepath.Dir(dir)
		if bundle := filepath.Dir(contents); filepath.Base(contents) == "Contents" && strings.HasSuffix(bundle, ".app") {
			return bundle, nil
		}
	}
	return exe, nil
}

// Managed reports whether the running program is installed by something
// that does its own updates, which Install then refuses: "flatpak" and
// "snap" are detected; otherwise it returns "". A program installed by a
// distribution package usually cannot write its own executable, so
// Install fails there with a permission error instead.
func Managed() string {
	if os.Getenv("FLATPAK_ID") != "" {
		return "flatpak"
	}
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return "flatpak"
	}
	if os.Getenv("SNAP") != "" && os.Getenv("SNAP_NAME") != "" {
		return "snap"
	}
	return ""
}
