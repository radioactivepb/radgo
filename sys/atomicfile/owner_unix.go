//go:build unix

package atomicfile

import (
	"io/fs"
	"os"
	"syscall"
)

// keepOwner gives f the owner and group of old where the process may (as
// root, or changing only the group to one the user is in). Errors are
// ignored: a file the user replaces becomes theirs, as with any editor.
func keepOwner(f *os.File, old fs.FileInfo) {
	st, ok := old.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	uid, gid := int(st.Uid), int(st.Gid)
	if uid == os.Geteuid() || os.Geteuid() != 0 {
		uid = -1 // only root can give a file away
	}
	if nf, err := f.Stat(); err == nil {
		if ns, ok := nf.Sys().(*syscall.Stat_t); ok && int(ns.Gid) == gid {
			gid = -1
		}
	}
	if uid == -1 && gid == -1 {
		return
	}
	_ = f.Chown(uid, gid)
}
