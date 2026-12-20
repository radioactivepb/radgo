//go:build !unix

package update

import "errors"

// Restart replaces the running process with a fresh start of the
// program. It is not supported on this platform.
func Restart() error { return errors.ErrUnsupported }
