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

var (
	procRegCreateKeyExW    = advapi32.Proc("RegCreateKeyExW")
	procRegSetValueExW     = advapi32.Proc("RegSetValueExW")
	procRegCloseKey        = advapi32.Proc("RegCloseKey")
	procRegDeleteKeyValueW = advapi32.Proc("RegDeleteKeyValueW")
	procRegDeleteTreeW     = advapi32.Proc("RegDeleteTreeW")
)

const (
	regKeySetValue = 0x0002 // KEY_SET_VALUE
	regSZ          = 1      // REG_SZ
)

// RegSetString writes a REG_SZ value, creating key and its missing
// parents. An empty value names the key's default value. A string
// holding a NUL is refused.
func RegSetString(root HKEY, key, value, data string) error {
	kp, vp, err := regNames(key, value)
	if err != nil {
		return err
	}
	du, err := utf16z(data)
	if err != nil {
		return err
	}
	for _, p := range []*Proc{procRegCreateKeyExW, procRegSetValueExW, procRegCloseKey} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	var h HKEY
	r, _, _ := procRegCreateKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), 0, 0, 0,
		regKeySetValue, 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	defer procRegCloseKey.Call(uintptr(h))
	r, _, _ = procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(vp)), 0, regSZ,
		uintptr(unsafe.Pointer(&du[0])), uintptr(len(du)*2))
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}

// RegDeleteValue deletes a value of key (RegDeleteKeyValue). The error is
// syscall.Errno ERROR_FILE_NOT_FOUND when the key or value is missing.
func RegDeleteValue(root HKEY, key, value string) error {
	kp, vp, err := regNames(key, value)
	if err != nil {
		return err
	}
	if err := procRegDeleteKeyValueW.Find(); err != nil {
		return err
	}
	r, _, _ := procRegDeleteKeyValueW.Call(uintptr(root), uintptr(unsafe.Pointer(kp)), uintptr(unsafe.Pointer(vp)))
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}

// RegDeleteTree deletes key with all its subkeys and values
// (RegDeleteTree). The error is syscall.Errno ERROR_FILE_NOT_FOUND when
// the key is missing. An empty key is refused: it would empty root.
func RegDeleteTree(root HKEY, key string) error {
	if key == "" {
		return syscall.EINVAL
	}
	ku, err := utf16z(key)
	if err != nil {
		return err
	}
	if err := procRegDeleteTreeW.Find(); err != nil {
		return err
	}
	r, _, _ := procRegDeleteTreeW.Call(uintptr(root), uintptr(unsafe.Pointer(&ku[0])))
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}
