//go:build unix

package update

import (
	"os"
	"syscall"

	"git.radon.win/radon/radgo/internal/restart"
	"git.radon.win/radon/radgo/radlib/internal/appimage"
)

// Restart replaces the running process with a fresh start of the
// program, with the same arguments and environment, so an installed
// update takes effect. It returns only on failure. Close files, sockets
// and single-instance locks first (exec keeps the process ID, and
// descriptors without close-on-exec stay open). From an AppImage it
// starts the AppImage file again, as Target names it. If windows draw with
// the graphics card, its helper process is ended first, and after a failure
// they start another one.
func Restart() error {
	exe, ok := appimage.Path() // not an $APPIMAGE inherited from a launcher (#74)
	if !ok {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	return restart.Run(func() error { return syscall.Exec(exe, os.Args, os.Environ()) })
}
