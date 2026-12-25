//go:build !linux

package shellenv

import (
	"context"
	"errors"
	"fmt"
)

func sessionEnviron(context.Context) ([]string, error) {
	return nil, fmt.Errorf("shellenv: session environment: %w", errors.ErrUnsupported)
}
