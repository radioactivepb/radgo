//go:build !unix && !windows

package appctl

import (
	"context"
	"errors"
	"fmt"
)

func askQuit(context.Context, int) error {
	return fmt.Errorf("appctl: %w", errors.ErrUnsupported)
}

func bringToFront(context.Context, int) error {
	return fmt.Errorf("appctl: %w", errors.ErrUnsupported)
}
