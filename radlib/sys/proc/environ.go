package proc

import (
	"os"

	"git.radon.win/radon/radgo/radlib/internal/appimage"
)

// CleanEnviron returns a copy of env without what the AppImage runtime
// set for this program, for the Env of a command that starts another
// program. A program started from an AppImage otherwise inherits
// APPIMAGE and the rest, and may take them for its own. A nil env means
// os.Environ(), as in exec.Cmd; the result is never nil.
//
//	cmd := exec.Command("xdg-open", url)
//	cmd.Env = proc.CleanEnviron(cmd.Env)
//
// Left out are APPIMAGE, APPDIR, ARGV0 and OWD, where env has the value
// this process has; another value, set by the caller, stays. The runtime
// sets no OWD when it unpacks the image instead of mounting it
// (--appimage-extract-and-run), so OWD then stays. Where the folder
// <image>.config or <image>.home made the image portable, an
// XDG_CONFIG_HOME naming the first is left out, and a HOME naming the
// second is changed to the home folder in the user database (it stays if
// that is not known).
//
// Nothing is changed unless this program itself runs from an AppImage:
// the variables of an AppImage that started it, such as a terminal's,
// are not its own to remove. So it is only Linux where anything is.
//
// What an AppRun script in the image sets, such as PATH or
// LD_LIBRARY_PATH entries below APPDIR, stays as it is. So do the file
// descriptors the runtime leaves open, through which a started program
// can keep the image mounted after this one has ended.
//
// Do not use it for a program that is part of the image and needs APPDIR.
//
// Experimental: new in 0.7.
func CleanEnviron(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	return appimage.CleanEnviron(env)
}
