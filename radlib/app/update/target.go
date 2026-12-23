package update

import (
	"os"
	"path/filepath"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/appimage"
	"git.radon.win/radon/radgo/radlib/internal/sandbox"
)

// Target returns what an update replaces for the running program: the
// AppImage file when running from one ($APPIMAGE), the enclosing .app
// bundle on macOS, or the executable itself, with symlinks resolved.
//
// $APPIMAGE counts only when it belongs to this process: the executable
// lies inside $APPDIR, $APPDIR is the AppImage's mount point (or the
// folder --appimage-extract-and-run unpacked it into) or a folder
// inside it, and $APPIMAGE is a regular file. A program started from an
// AppImage terminal or launcher inherits that launcher's $APPIMAGE, which
// Target ignores (radgo #74).
func Target() (string, error) {
	if p, ok := appimage.Path(); ok {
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
//
// Only the program itself counts: it runs inside a Flatpak sandbox, or
// its executable lies in the snap $SNAP names. A program started from a
// terminal that is a Snap or a Flatpak inherits that terminal's
// variables, which Managed ignores.
func Managed() string {
	switch {
	case inFlatpak():
		return "flatpak"
	case sandbox.Snap():
		return "snap"
	}
	return ""
}

var inFlatpak = sandbox.Flatpak // tests replace it
