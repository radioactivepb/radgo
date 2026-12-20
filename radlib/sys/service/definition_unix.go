//go:build linux || darwin

package service

import (
	"os"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
)

// writeDefinition replaces a unit file or plist. atomicfile keeps an
// existing file's owner and mode, so an old file that others could
// change (not owned by root for a System definition, or writable by
// group or others) is removed first: fixing it after the rename would
// leave a window in which they can still open or chmod it. The new file is then set to 0644 (launchd
// also ignores a daemon plist that others can write).
func writeDefinition(path string, data []byte, scope Scope) error {
	if fi, err := os.Lstat(path); err == nil {
		st, _ := fi.Sys().(*syscall.Stat_t)
		foreignOwner := scope == System && os.Geteuid() == 0 && (st == nil || st.Uid != 0)
		if foreignOwner || fi.Mode().Perm()&0o022 != 0 {
			if err := os.Remove(path); err != nil {
				return fileErr(err)
			}
		}
	}
	if err := atomicfile.WriteFile(path, data, &atomicfile.Options{Perm: 0o644}); err != nil {
		return fileErr(err)
	}
	if scope == System && os.Geteuid() == 0 {
		if err := os.Chown(path, 0, 0); err != nil {
			return fileErr(err)
		}
	}
	if err := os.Chmod(path, 0o644); err != nil {
		return fileErr(err)
	}
	return nil
}
