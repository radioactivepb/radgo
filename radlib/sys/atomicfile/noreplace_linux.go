package atomicfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"git.radon.win/radon/radgo/radlib/internal/renameat2"
)

// renameat2NoReplace is a variable so that tests can stand in for a
// kernel or file system without the call.
var renameat2NoReplace = renameat2.NoReplace

func renameNoReplace(_ context.Context, src, dst string) error {
	called, err := renameat2NoReplace(src, dst)
	if err == nil {
		return nil
	}
	// EINVAL is how a file system without RENAME_NOREPLACE answers, and
	// also how any rename of a folder into itself is refused.
	if called && err == syscall.EINVAL && !inside(src, dst) {
		err = fmt.Errorf("%w (%w)", errors.ErrUnsupported, err)
	}
	return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
}
