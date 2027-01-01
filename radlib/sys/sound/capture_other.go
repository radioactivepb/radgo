//go:build !linux && !windows && !darwin

package sound

import (
	"context"
	"errors"
	"fmt"
)

const captureHeard = false

// openCapture would take one program's sound.
func openCapture(context.Context, int, config, *captureBuffer) (func() error, error) {
	return nil, fmt.Errorf("sound: capturing a program is not supported on this system: %w", errors.ErrUnsupported)
}
