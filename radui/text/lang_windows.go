package text

import (
	"slices"
	"syscall"
	"unsafe"
)

var (
	kernel32                        = syscall.NewLazyDLL("kernel32.dll")
	procGetUserPreferredUILanguages = kernel32.NewProc("GetUserPreferredUILanguages")
	procGetUserDefaultLocaleName    = kernel32.NewProc("GetUserDefaultLocaleName")
)

// systemLanguages returns the display languages of Windows's settings and
// then the language of the regional format, which is where many who keep
// Windows in English name their own.
func systemLanguages() []string {
	const muiLanguageName = 0x8
	var out []string
	var n, size uint32
	if procGetUserPreferredUILanguages.Find() == nil {
		// The first call asks how long the list is.
		r, _, _ := procGetUserPreferredUILanguages.Call(muiLanguageName,
			uintptr(unsafe.Pointer(&n)), 0, uintptr(unsafe.Pointer(&size)))
		if r != 0 && size > 0 {
			buf := make([]uint16, size)
			r, _, _ = procGetUserPreferredUILanguages.Call(muiLanguageName,
				uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
			// Names that each end in a zero, and one more after the last.
			for i := slices.Index(buf, 0); r != 0 && i > 0; i = slices.Index(buf, 0) {
				out = append(out, syscall.UTF16ToString(buf[:i]))
				buf = buf[i+1:]
			}
		}
	}
	if procGetUserDefaultLocaleName.Find() == nil {
		var name [85]uint16 // LOCALE_NAME_MAX_LENGTH
		r, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		if r != 0 {
			out = append(out, syscall.UTF16ToString(name[:]))
		}
	}
	return out
}
