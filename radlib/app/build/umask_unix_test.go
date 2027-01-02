//go:build unix

package build

import (
	"syscall"
	"testing"
)

// umask sets the process umask for the rest of the test.
func umask(t *testing.T, mask int) {
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}
