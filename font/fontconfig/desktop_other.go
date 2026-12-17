//go:build !unix || darwin || ios

package fontconfig

import (
	"context"
	"errors"
	"fmt"
	"runtime"
)

func readDesktop(context.Context, *DesktopOptions) (*Desktop, error) {
	return &Desktop{}, fmt.Errorf("fontconfig: desktop font settings on %s: %w", runtime.GOOS, errors.ErrUnsupported)
}
