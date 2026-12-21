//go:build windows

package privilege

import (
	"syscall"
	"unsafe"
)

// tokenElevation is TOKEN_INFORMATION_CLASS TokenElevation.
const tokenElevation = 20

func elevated() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return true // cannot tell: fail closed
	}
	defer t.Close()
	var e uint32 // TOKEN_ELEVATION.TokenIsElevated
	var n uint32
	if err := syscall.GetTokenInformation(t, tokenElevation, (*byte)(unsafe.Pointer(&e)), uint32(unsafe.Sizeof(e)), &n); err != nil {
		return true // cannot tell: fail closed
	}
	return e != 0
}
