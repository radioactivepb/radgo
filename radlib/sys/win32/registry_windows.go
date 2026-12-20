//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

var procRegGetValueW = advapi32.Proc("RegGetValueW")

// regNames converts a key and value name, refusing a NUL in either (it
// would name a different key or value).
func regNames(key, value string) (k, v *uint16, err error) {
	ku, err := utf16z(key)
	if err != nil {
		return nil, nil, err
	}
	vu, err := utf16z(value)
	if err != nil {
		return nil, nil, err
	}
	return &ku[0], &vu[0], nil
}

// RegDWORD reads a REG_DWORD value. The error is syscall.Errno
// ERROR_FILE_NOT_FOUND when the key or value is missing. A name holding
// a NUL is refused.
func RegDWORD(root HKEY, key, value string) (uint32, error) {
	if err := procRegGetValueW.Find(); err != nil {
		return 0, err
	}
	kp, vp, err := regNames(key, value)
	if err != nil {
		return 0, err
	}
	var v, n uint32 = 0, 4
	r, _, _ := procRegGetValueW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)),
		uintptr(unsafe.Pointer(vp)), RRF_RT_REG_DWORD, 0,
		uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&n)))
	if r != ERROR_SUCCESS {
		return 0, syscall.Errno(r)
	}
	return v, nil
}

// RegString reads a REG_SZ value, up to 64 KB. A name holding a NUL is
// refused.
func RegString(root HKEY, key, value string) (string, error) {
	if err := procRegGetValueW.Find(); err != nil {
		return "", err
	}
	kp, vp, err := regNames(key, value)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 256)
	for {
		n := uint32(len(buf) * 2)
		r, _, _ := procRegGetValueW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)),
			uintptr(unsafe.Pointer(vp)), RRF_RT_REG_SZ, 0,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		switch {
		case r == ERROR_SUCCESS:
			return syscall.UTF16ToString(buf), nil
		case r == ERROR_MORE_DATA && n <= 64<<10:
			buf = make([]uint16, n/2+1)
		default:
			return "", syscall.Errno(r)
		}
	}
}
