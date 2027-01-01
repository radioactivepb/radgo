//go:build !unix

package build

import "testing"

// umask does nothing on a system without one.
func umask(*testing.T, int) {}
