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
		errorDevNotExist,
		errorNoSuchDevice,
		errorDeviceRemoved,
		syscall.ERROR_FILE_NOT_FOUND,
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

// For the other methods a code that can also be a refused request counts
// only if the driver's status request fails like a lost port too.
func TestPortLostControl(t *testing.T) {
	const invalidFunction = syscall.Errno(1)
	for _, c := range []struct {
		err, status error
		lost        bool
	}{
		{errorDeviceNotConnected, nil, true},
		{errorDevNotExist, nil, true},
		{errorNoSuchDevice, nil, true},
		{errorDeviceRemoved, nil, true},
		{syscall.ERROR_ACCESS_DENIED, syscall.ERROR_ACCESS_DENIED, true},
		{errorGenFailure, errorBadCommand, true},
		{errorBadCommand, errorNoSuchDevice, true},
		{errorOperationAborted, errorGenFailure, true},
		{errorIODevice, errorIODevice, true},
		{errorIODevice, nil, false},
		{syscall.ERROR_ACCESS_DENIED, nil, false},
		{errorGenFailure, nil, false},
		{errorBadCommand, nil, false},
		{errorOperationAborted, nil, false},
		{errorGenFailure, invalidFunction, false},
		{errorGenFailure, os.ErrClosed, false},
		{invalidFunction, errorGenFailure, false},
		{errWritePurged, errorGenFailure, false},
		{ErrUnsupported, errorGenFailure, false},
	} {
		s := &sysPort{}
		err := s.lostErr(c.err, func() error { return c.status })
		if errors.Is(err, ErrPortLost) != c.lost {
			t.Errorf("%v, status %v: got %v, want lost = %v", c.err, c.status, err, c.lost)
		}
		if !errors.Is(err, c.err) {
			t.Errorf("%v, status %v: got %v, the system's error is gone", c.err, c.status, err)
		}
	}
	closed := &sysPort{closed: true}
	if err := closed.lostErr(errorGenFailure, func() error { return errorOperationAborted }); err != errorGenFailure {
		t.Errorf("status request cancelled by Close: %v, want the first error alone", err)
	}
	if err := closed.lost(errorOperationAborted); err != os.ErrClosed {
		t.Errorf("abort after Close = %v, want os.ErrClosed", err)
	}
}

// The handle is not a serial port, so each request fails; the error must
// keep its code and not be called a lost port, since the handle is still
// good. (That each method's error reaches lost is Port.wrap's work, the
// same on every system; TestPortLostAtHangup shows it on Linux.)
func TestControlErrorsKeepCode(t *testing.T) {
	h, err := syscall.Open("NUL", syscall.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	p := &Port{name: "NUL"}
	p.sys.h = h
	defer syscall.CloseHandle(h)
	for name, f := range portCalls(p) {
		err := f()
		var code syscall.Errno
		if !errors.As(err, &code) && !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v, want a system error", name, err)
		}
		if errors.Is(err, ErrPortLost) {
			t.Errorf("%s: %v matches ErrPortLost", name, err)
		}
	}
}
