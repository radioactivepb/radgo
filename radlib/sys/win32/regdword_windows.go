//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

const regDWORD = 4 // REG_DWORD

// RegSetDWORD writes a REG_DWORD value, creating key and its missing
// parents. An empty value names the key's default value.
func RegSetDWORD(root HKEY, key, value string, data uint32) error {
	kp, vp, err := regNames(key, value)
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
	r, _, _ = procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(vp)), 0, regDWORD,
		uintptr(unsafe.Pointer(&data)), 4)
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}

var procRegDeleteKeyW = advapi32.Proc("RegDeleteKeyW")

// RegDeleteKey deletes key, which must have no subkeys (RegDeleteKey).
// Unlike RegDeleteTree it never empties another tree. The error is
// syscall.Errno ERROR_FILE_NOT_FOUND when the key is missing.
func RegDeleteKey(root HKEY, key string) error {
	if key == "" {
		return syscall.EINVAL
	}
	ku, err := utf16z(key)
	if err != nil {
		return err
	}
	if err := procRegDeleteKeyW.Find(); err != nil {
		return err
	}
	r, _, _ := procRegDeleteKeyW.Call(uintptr(root), uintptr(unsafe.Pointer(&ku[0])))
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}
