package atomicfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// renameNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which
// fails when there is something at dst, and without
// MOVEFILE_COPY_ALLOWED, which fails on another volume.
func renameNoReplace(ctx context.Context, src, dst string) error {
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
			return fmt.Errorf("%w (%w)", lerr, ctx.Err())
		case <-time.After(delay):
		}
		if delay < 100*time.Millisecond {
			delay *= 2
		}
	}
}
