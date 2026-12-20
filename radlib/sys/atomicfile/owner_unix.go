//go:build unix

package atomicfile

import (
	"io/fs"
	"os"
	"syscall"
)

// keepOwner gives f the owner and group of old where the process may (as
// root, or changing only the group to one the user is in), and returns
// the permission bits f should get. Errors are ignored: a file the user
// replaces becomes theirs, as with any editor.
//
// When the old group could not be kept, the group bits are set from the
// "other" bits (as vim does), so a file that was 0640 alice:secret does
// not become readable by the whole of the user's own group.
func keepOwner(f *os.File, old fs.FileInfo) fs.FileMode {
	perm := old.Mode().Perm()
	st, ok := old.Sys().(*syscall.Stat_t)
	if !ok {
		return perm
	}
	uid, gid := int(st.Uid), int(st.Gid)
	if uid == os.Geteuid() || os.Geteuid() != 0 {
		uid = -1 // only root can give a file away
	}
	if fileGid(f) == gid {
		gid = -1
	}
	if uid == -1 && gid == -1 {
		return perm
	}
	_ = f.Chown(uid, gid)
	if gid != -1 && fileGid(f) != gid {
		perm = groupFromOther(perm)
	}
	return perm
}

// groupFromOther returns perm with the group bits replaced by the other
// bits.
func groupFromOther(perm fs.FileMode) fs.FileMode {
	return perm&^0o070 | (perm&0o007)<<3
}

// fileGid returns the group of f, or -1 if it cannot be read.
func fileGid(f *os.File) int {
	fi, err := f.Stat()
	if err != nil {
		return -1
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return -1
	}
	return int(st.Gid)
}
