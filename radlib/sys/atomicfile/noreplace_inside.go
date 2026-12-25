//go:build linux || windows

package atomicfile

import (
	"os"
	"path/filepath"
)

// inside reports whether src is a folder and dst would be put in it or
// below it. The system refuses such a rename with the same error as for
// other things that RenameNoReplace must treat differently. It is only
// used to tell errors apart, after the rename has failed.
func inside(src, dst string) bool {
	s, err := os.Lstat(src)
	if err != nil || !s.IsDir() {
		return false
	}
	d, err := filepath.EvalSymlinks(parent(dst))
	if err != nil {
		return false
	}
	if d, err = filepath.Abs(d); err != nil {
		return false
	}
	for {
		if fi, err := os.Stat(d); err == nil && os.SameFile(s, fi) {
			return true
		}
		up := filepath.Dir(d)
		if up == d {
			return false
		}
		d = up
	}
}
