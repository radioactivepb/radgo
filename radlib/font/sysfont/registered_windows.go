//go:build windows

package sysfont

import (
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// fontsKey lists the installed fonts, in HKEY_CURRENT_USER and in
// HKEY_LOCAL_MACHINE: a value for each, naming its file. Fonts that app
// packages share are in a subkey for each package.
const fontsKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`

// maxRegistered bounds the values read from a key and the subkeys read.
const maxRegistered = 4096

var procRegEnumValueW = win32.NewDLL("advapi32.dll").Proc("RegEnumValueW")

// registeredFiles lists the font files the registry names, the user's
// first. A variable for tests.
var registeredFiles = func() []string {
	files := registryFonts(syscall.HKEY_CURRENT_USER, fontsKey, true)
	return append(files, registryFonts(syscall.HKEY_LOCAL_MACHINE, fontsKey, true)...)
}

// registryFonts returns the strings among the values of the key at path
// under root, and with subkeys set those of its subkeys too.
func registryFonts(root syscall.Handle, path string, subkeys bool) []string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil || procRegEnumValueW.Find() != nil {
		return nil
	}
	var key syscall.Handle
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ, &key) != nil {
		return nil
	}
	defer syscall.RegCloseKey(key)
	var files []string
	name := make([]uint16, 16384) // the longest a value's name can be
	data := make([]uint16, 4096)  // longer than any path to a font
	for i := range maxRegistered {
		var kind uint32
		n, size := uint32(len(name)), uint32(2*len(data))
		r, _, _ := procRegEnumValueW.Call(uintptr(key), uintptr(i),
			uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&n)), 0,
			uintptr(unsafe.Pointer(&kind)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)))
		if syscall.Errno(r) == syscall.ERROR_MORE_DATA {
			continue // too long to be a font's
		}
		if r != 0 {
			break // no more values
		}
		if kind == syscall.REG_SZ {
			files = append(files, syscall.UTF16ToString(data[:size/2]))
		}
	}
	if !subkeys {
		return files
	}
	for i := range maxRegistered {
		n := uint32(len(name))
		if syscall.RegEnumKeyEx(key, uint32(i), &name[0], &n, nil, nil, nil, nil) != nil {
			break
		}
		files = append(files, registryFonts(key, syscall.UTF16ToString(name[:n]), false)...)
	}
	return files
}
