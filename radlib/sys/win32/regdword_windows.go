//go:build windows

package win32

import (
	"errors"
	"strings"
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

var (
	procRegOpenKeyExW    = advapi32.Proc("RegOpenKeyExW")
	procRegQueryValueExW = advapi32.Proc("RegQueryValueExW")
	procRegDeleteValueW  = advapi32.Proc("RegDeleteValueW")
	procRegEnumValueW    = advapi32.Proc("RegEnumValueW")
)

// ErrRegLink is returned by RegDeleteKeyNoLink for a registry symbolic
// link on the key's path.
var ErrRegLink = errors.New("win32: registry key is a symbolic link")

// RegDeleteKeyNoLink deletes the named values of key and then key
// itself, which must have no subkeys. It opens every key on the path
// one level at a time with REG_OPTION_OPEN_LINK and refuses with
// ErrRegLink when one of them is a registry symbolic link, then deletes
// through that same handle, so no link is followed: RegDeleteTree and
// RegDeleteKeyValue follow links and change the tree they point to. A
// value that is missing is not an error; a key that still holds other
// values stays (nil error), one with subkeys stays with RegDeleteKey's
// error.
func RegDeleteKeyNoLink(root HKEY, key string, values []string) error {
	if key == "" {
		return syscall.EINVAL
	}
	for _, p := range []*Proc{procRegOpenKeyExW, procRegQueryValueExW, procRegDeleteValueW, procRegEnumValueW, procRegDeleteKeyW, procRegCloseKey} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	const (
		regOptionOpenLink = 0x8
		keyQueryValue     = 0x1
		keySetValue       = 0x2
		accessDelete      = 0x10000
	)
	parts := strings.Split(key, `\`)
	h, owned := root, false
	defer func() {
		if owned {
			procRegCloseKey.Call(uintptr(h))
		}
	}()
	for i, part := range parts {
		pu, err := utf16z(part)
		if err != nil || part == "" {
			return syscall.EINVAL
		}
		access := uintptr(keyQueryValue)
		if i == len(parts)-1 {
			access |= keySetValue | accessDelete
		}
		var nh HKEY
		r, _, _ := procRegOpenKeyExW.Call(uintptr(h), uintptr(unsafe.Pointer(&pu[0])), regOptionOpenLink, access, uintptr(unsafe.Pointer(&nh)))
		if owned {
			procRegCloseKey.Call(uintptr(h))
		}
		if r != ERROR_SUCCESS {
			owned = false
			return syscall.Errno(r)
		}
		h, owned = nh, true
		name, _ := utf16z("SymbolicLinkValue")
		var size uint32
		r, _, _ = procRegQueryValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(&name[0])), 0, 0, 0, uintptr(unsafe.Pointer(&size)))
		switch syscall.Errno(r) {
		case syscall.ERROR_FILE_NOT_FOUND:
		case 0, syscall.ERROR_MORE_DATA:
			return ErrRegLink
		default:
			return syscall.Errno(r)
		}
	}
	for _, v := range values {
		vu, err := utf16z(v)
		if err != nil {
			return err
		}
		r, _, _ := procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(&vu[0])))
		if r != ERROR_SUCCESS && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
			return syscall.Errno(r)
		}
	}
	// A value someone else wrote keeps the key (RegDeleteKey would
	// delete it with its values).
	var nb [256]uint16
	n := uint32(len(nb))
	if r, _, _ := procRegEnumValueW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&nb[0])), uintptr(unsafe.Pointer(&n)), 0, 0, 0, 0); r != 259 { // ERROR_NO_MORE_ITEMS
		return nil
	}
	empty, _ := utf16z("")
	r, _, _ := procRegDeleteKeyW.Call(uintptr(h), uintptr(unsafe.Pointer(&empty[0])))
	if r != ERROR_SUCCESS {
		return syscall.Errno(r)
	}
	return nil
}
