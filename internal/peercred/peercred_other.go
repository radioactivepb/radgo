//go:build !linux

package peercred

import (
	"errors"
	"fmt"
	"syscall"
)

func uid(syscall.RawConn) (uint32, error) {
	return 0, fmt.Errorf("peercred: %w", errors.ErrUnsupported)
}
