//go:build windows || darwin

package nowplaying

import (
	"context"
	"errors"
	"fmt"
)

// newBackend: this system's backend is not written yet.
func newBackend(context.Context, *Session) (backend, error) {
	return nil, fmt.Errorf("%w: %w", ErrUnavailable, errors.ErrUnsupported)
}
