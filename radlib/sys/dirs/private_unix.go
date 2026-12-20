//go:build unix

package dirs

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// checkPrivate reports whether dir is safe to keep sockets and locks in on
// a machine with other users: dir is a real directory of ours that nobody
// else can enter, and no other user can swap it out from under us by
// renaming one of its ancestors.
func checkPrivate(dir string) error {
	uid := uint32(os.Geteuid())
	for p, leaf := filepath.Clean(dir), true; ; leaf = false {
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("dirs: cannot read the owner of %s", p)
		}
		owner := uint32(st.Uid)
		if owner != uid && (leaf || owner != 0) {
			return fmt.Errorf("dirs: %s belongs to another user (uid %d)", p, owner)
		}
		switch {
		case leaf:
			if !fi.IsDir() {
				return fmt.Errorf("dirs: %s is not a directory", p)
			}
			if fi.Mode().Perm()&0o077 != 0 {
				return fmt.Errorf("dirs: %s is open to other users (mode %04o)", p, fi.Mode().Perm())
			}
		case fi.IsDir():
			// Others may write to an ancestor only if it is sticky (as
			// /tmp is), so they cannot rename what is ours.
			if fi.Mode().Perm()&0o022 != 0 && fi.Mode()&os.ModeSticky == 0 {
				return fmt.Errorf("dirs: %s is writable by other users and not sticky", p)
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			return nil
		}
		p = parent
	}
}
