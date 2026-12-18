//go:build !windows && (!unix || darwin)

package sysproxy

import (
	"context"
	"time"
)

// openDesktop has no reader on this system yet: the environment only.
func openDesktop(ctx context.Context, getenv func(string) string, timeout time.Duration) desktop {
	return nil
}
