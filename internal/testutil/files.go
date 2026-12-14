package testutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// MakeRemovable registers a cleanup that gives the owner write and
// search permission on every directory under dir, so that the
// tb.TempDir holding dir can be removed when the test ends. Call it after
// the tb.TempDir call: cleanups run last first. Tools such as unsquashfs
// and tar extract read-only directories, which a normal user cannot
// empty (root can, which is why CI never noticed; #187). Symlinks are
// not followed, and files keep their modes: removing a file needs write
// permission on its directory only.
func MakeRemovable(tb testing.TB, dir string) {
	tb.Helper()
	tb.Cleanup(func() {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if d == nil || !d.IsDir() {
				return nil
			}
			// WalkDir reads a directory after visiting it, so an
			// unreadable one is fixed before it is read.
			if info, err := d.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
				os.Chmod(p, info.Mode().Perm()|0o700)
			}
			return nil
		})
	})
}
