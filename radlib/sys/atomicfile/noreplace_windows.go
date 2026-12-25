package atomicfile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// busyTimeout bounds the retries under a context without a deadline: a
// missing permission looks like a busy file and would be retried for ever.
const busyTimeout = 10 * time.Second

// renameNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which
// fails when there is something at dst, and without
// MOVEFILE_COPY_ALLOWED, which fails on another volume.
func renameNoReplace(ctx context.Context, src, dst string) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, busyTimeout)
		defer cancel()
	}
	delay := 5 * time.Millisecond
	for first := true; ; first = false {
		err := moveFileEx(src, dst, movefileWriteThrough)
		if err == nil {
			return nil
		}
		lerr := &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
		if !errors.Is(err, errorAccessDenied) && !errors.Is(err, errorSharingViolation) {
			return lerr
		}
		// Windows calls a folder moved into itself a sharing violation,
		// which no waiting would end.
		if first && inside(src, dst) {
			return lerr
		}
		select {
		case <-ctx.Done():
			// A busy src hides that dst is taken. A change of letter case
			// finds src itself there.
			if d, derr := os.Lstat(dst); derr == nil {
				if s, serr := os.Lstat(src); serr != nil || !os.SameFile(s, d) {
					return &os.LinkError{Op: "rename", Old: src, New: dst, Err: fs.ErrExist}
				}
			}
			return fmt.Errorf("%w (%w)", lerr, ctx.Err())
		case <-time.After(delay):
		}
		if delay < 100*time.Millisecond {
			delay *= 2
		}
	}
}
