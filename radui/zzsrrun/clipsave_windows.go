//go:build windows && (amd64 || arm64)

package main

import "unsafe"

// Narrator only hands its last phrase over through the clipboard, so what is
// there before the run is saved in every format and put back after it.

var (
	enumFormats = user32.NewProc("EnumClipboardFormats")
	globalSize  = kernel32.NewProc("GlobalSize")
)

type clipItem struct {
	format uintptr
	data   []byte
}

// memoryFormat reports whether a format's handle is plain memory. The others
// are GDI or private handles; Windows makes the common ones again from the
// memory formats (a bitmap from CF_DIB).
func memoryFormat(f uintptr) bool {
	switch f {
	case 2, 3, 9, 14, 0x80, 0x82, 0x83, 0x8E:
		return false
	}
	return f < 0x200 || f > 0x3FF
}

func saveClipboard() (saved []clipItem) {
	withClipboard(func() {
		for f, _, _ := enumFormats.Call(0); f != 0; f, _, _ = enumFormats.Call(f) {
			if !memoryFormat(f) {
				continue
			}
			h, _, _ := getClip.Call(f)
			if h == 0 {
				continue
			}
			n, _, _ := globalSize.Call(h)
			p, _, _ := globalLock.Call(h)
			if p == 0 {
				continue
			}
			saved = append(saved, clipItem{f, append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(p)), n)...)})
			globalUnlock.Call(h)
		}
	})
	return saved
}

func restoreClipboard(saved []clipItem) {
	withClipboard(func() {
		emptyClip.Call()
		for _, it := range saved {
			h, _, _ := globalAlloc.Call(gmemMoveable, uintptr(len(it.data)))
			if h == 0 {
				continue
			}
			p, _, _ := globalLock.Call(h)
			if p == 0 {
				continue
			}
			copy(unsafe.Slice((*byte)(unsafe.Pointer(p)), len(it.data)), it.data)
			globalUnlock.Call(h)
			setClip.Call(it.format, h)
		}
	})
}
