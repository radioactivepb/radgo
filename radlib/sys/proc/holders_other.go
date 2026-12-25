//go:build !linux && !darwin

package proc

import (
	"context"
	"fmt"
)

// Windows has the Restart Manager, which answers for files, not folders.
func findHolders(context.Context, string) ([]Holder, bool, error) {
	return nil, false, fmt.Errorf("proc: holders: %w", ErrUnsupported)
}
