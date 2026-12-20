//go:build !unix && !windows

package assoc

import "context"

// Open is not supported on this system.
func Open(context.Context, string) error { return ErrUnsupported }
