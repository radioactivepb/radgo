package serial

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// The codes drivers give once the device has gone match ErrPortLost and
// keep the system's error; other codes, and an abort by Close, do not.
func TestPortLostCodes(t *testing.T) {
	s := &sysPort{}
	for _, code := range []syscall.Errno{
		errorOperationAborted,
		errorDeviceNotConnected,
		errorGenFailure,
		errorBadCommand,
		syscall.ERROR_ACCESS_DENIED, // seen after a replug (#371)
	} {
		err := s.aborted(code)
		if !errors.Is(err, ErrPortLost) {
			t.Errorf("code %d does not match ErrPortLost: %v", uintptr(code), err)
		}
		if !errors.Is(err, code) {
			t.Errorf("code %d is not wrapped: %v", uintptr(code), err)
		}
	}
	const errorInvalidParameter = syscall.Errno(87)
	if err := s.aborted(errorInvalidParameter); err != errorInvalidParameter {
		t.Errorf("code 87 = %v, want it unchanged", err)
	}
	closed := &sysPort{closed: true}
	if err := closed.aborted(errorOperationAborted); err != os.ErrClosed {
		t.Errorf("abort after Close = %v, want os.ErrClosed", err)
	}
}
