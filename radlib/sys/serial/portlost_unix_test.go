//go:build darwin || (linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package serial

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
)

func TestPortLostErr(t *testing.T) {
	path := func(e syscall.Errno) error { return &os.PathError{Op: "write", Path: "/dev/x", Err: e} }
	for _, c := range []struct {
		err, settings error
		lost          bool
	}{
		{syscall.ENXIO, nil, true},
		{syscall.ENODEV, nil, true},
		{path(syscall.ENODEV), nil, true},
		{syscall.EIO, syscall.EIO, true},
		{path(syscall.EIO), syscall.ENXIO, true},
		{syscall.EIO, nil, false}, // the device refused a request
		{syscall.EIO, os.ErrClosed, false},
		{syscall.ENOTTY, nil, false}, // a pty has no modem lines
		{syscall.EINVAL, nil, false},
		{syscall.ENOENT, syscall.ENOTTY, true}, // a revoked tty on macOS
		{syscall.ENOTTY, syscall.ENOTTY, true},
		{os.ErrClosed, syscall.EIO, false},
		{ErrUnsupported, syscall.EIO, false},
		{io.EOF, nil, true},
		{fmt.Errorf("%w: %w", io.EOF, syscall.EIO), syscall.EIO, true}, // from read
	} {
		err := lostErr(c.err, func() error { return c.settings })
		if errors.Is(err, ErrPortLost) != c.lost {
			t.Errorf("%v, settings %v: got %v, want lost = %v", c.err, c.settings, err, c.lost)
		}
		if !errors.Is(err, c.err) {
			t.Errorf("%v, settings %v: got %v, the system's error is gone", c.err, c.settings, err)
		}
	}
}
