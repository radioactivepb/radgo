//go:build !linux && !darwin && !windows

package atomicfile

import (
	"context"
	"errors"
	"os"
)

func renameNoReplace(_ context.Context, src, dst string) error {
	return &os.LinkError{Op: "rename", Old: src, New: dst, Err: errors.ErrUnsupported}
}
