package elevate

import (
	"syscall"
	"unsafe"
)

const tokenElevation = 20 // TOKEN_INFORMATION_CLASS TokenElevation

func isElevated() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	var e, n uint32 // TOKEN_ELEVATION.TokenIsElevated
	if err := syscall.GetTokenInformation(t, tokenElevation, (*byte)(unsafe.Pointer(&e)), uint32(unsafe.Sizeof(e)), &n); err != nil {
		return false
	}
	return e != 0
}
