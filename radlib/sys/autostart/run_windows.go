//go:build windows

package autostart

import (
	"context"
	"errors"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

const (
	runKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	approvedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

var (
	advapi32        = win32.NewDLL("advapi32.dll")
	procRegGetValue = advapi32.Proc("RegGetValueW")
)

const (
	rrfRTAny          = 0x0000ffff // RRF_RT_ANY
	rrfRTRegBinary    = 0x00000008 // RRF_RT_REG_BINARY
	errorFileNotFound = syscall.Errno(2)
	errorMoreData     = syscall.Errno(234)
)

// Enable starts the program at login from now on, through a value named
// a.ID under HKCU\Software\Microsoft\Windows\CurrentVersion\Run. Windows
// lists it under Startup apps in Task Manager and Settings. If the user
// turned the entry off there, Enable turns it back on.
func Enable(ctx context.Context, a App) error {
	if err := checkID(a.ID); err != nil {
		return err
	}
	cmd, err := a.command()
	if err != nil {
		return err
	}
	line, err := runCommandLine(cmd)
	if err != nil {
		return err
	}
	if err := win32.RegSetString(win32.HKEY_CURRENT_USER, runKey, a.ID, line); err != nil {
		return regErr("write the Run value", err)
	}
	if err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, approvedKey, a.ID); err != nil && !errors.Is(err, errorFileNotFound) {
		return regErr("clear the StartupApproved value", err)
	}
	return nil
}

// Disable removes the Run value and the StartupApproved value that Task
// Manager may have added.
func Disable(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, runKey, id); err != nil && !errors.Is(err, errorFileNotFound) {
		return regErr("delete the Run value", err)
	}
	if err := win32.RegDeleteValue(win32.HKEY_CURRENT_USER, approvedKey, id); err != nil && !errors.Is(err, errorFileNotFound) {
		return regErr("delete the StartupApproved value", err)
	}
	return nil
}

// Enabled reports whether the Run value exists and the user has not
// turned it off in Task Manager or Settings.
func Enabled(id string) (bool, error) {
	if err := checkID(id); err != nil {
		return false, err
	}
	if err := regExists(runKey, id); errors.Is(err, errorFileNotFound) {
		return false, nil
	} else if err != nil {
		return false, regErr("read the Run value", err)
	}
	data, err := regBinary(approvedKey, id)
	if errors.Is(err, errorFileNotFound) {
		return true, nil
	} else if err != nil {
		return false, regErr("read the StartupApproved value", err)
	}
	return !approvedDisabled(data), nil
}

func regErr(what string, err error) error {
	return &regError{what, err}
}

type regError struct {
	what string
	err  error
}

func (e *regError) Error() string { return "autostart: " + e.what + ": " + e.err.Error() }
func (e *regError) Unwrap() error { return e.err }

// regExists reports a value of any type under HKCU (nil when present).
func regExists(key, value string) error {
	kp, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return err
	}
	vp, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	r, _, err := procRegGetValue.Call(uintptr(win32.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(kp)),
		uintptr(unsafe.Pointer(vp)), rrfRTAny, 0, 0, 0)
	if err != nil && errors.Is(err, win32.ErrProcNotFound) {
		return err
	}
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// regBinary reads a REG_BINARY value under HKCU, up to 1 KB (the
// StartupApproved values are 12 bytes).
func regBinary(key, value string) ([]byte, error) {
	kp, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return nil, err
	}
	vp, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 64)
	for {
		n := uint32(len(buf))
		r, _, err := procRegGetValue.Call(uintptr(win32.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(kp)),
			uintptr(unsafe.Pointer(vp)), rrfRTRegBinary, 0,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if err != nil && errors.Is(err, win32.ErrProcNotFound) {
			return nil, err
		}
		switch {
		case r == 0:
			return buf[:n], nil
		case syscall.Errno(r) == errorMoreData && n <= 1024:
			buf = make([]byte, n)
		default:
			return nil, syscall.Errno(r)
		}
	}
}
