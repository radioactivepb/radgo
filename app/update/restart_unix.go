//go:build unix

package update

import (
	"os"
	"syscall"
)

// Restart replaces the running process with a fresh start of the
// program, with the same arguments and environment, so an installed
// update takes effect. It returns only on failure. Close files, sockets
// and single-instance locks first (exec keeps the process ID, and
// descriptors without close-on-exec stay open).
func Restart() error {
	exe := os.Getenv("APPIMAGE")
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	return syscall.Exec(exe, os.Args, os.Environ())
}
