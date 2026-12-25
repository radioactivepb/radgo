//go:build linux

package trash

import (
	"errors"
	"os"
	"syscall"

	"git.radon.win/radon/radgo/radlib/internal/renameat2"
)

// renameNoReplace renames src to dst with renameat2(RENAME_NOREPLACE),
// which fails with EEXIST instead of replacing an existing dst.
// supported is false, and nothing was done, when the kernel or the file
// system does not offer it (ENOSYS, EINVAL); the caller then falls back.
func renameNoReplace(src, dst string) (supported bool, err error) {
	called, err := renameat2.NoReplace(src, dst)
	switch {
	case err == nil:
		return true, nil
	case !called && errors.Is(err, errors.ErrUnsupported), called && (err == syscall.ENOSYS || err == syscall.EINVAL):
		return false, nil
	}
	return true, &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
}
