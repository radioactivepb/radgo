//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"syscall"
	"testing"
	"unsafe"
)

// Run by hand, not on a desktop in use: it writes to the clipboard.
func TestClipboardKept(t *testing.T) {
	defer restoreClipboard(saveClipboard())
	name, err := syscall.UTF16PtrFromString("zzsr-test")
	if err != nil {
		t.Fatal(err)
	}
	custom, _, _ := user32.NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(name)))
	want := []clipItem{{cfUnicodeText, []byte{'h', 0, 'i', 0, 0, 0}}, {custom, []byte{1, 2, 3, 4}}}
	restoreClipboard(want)
	saved := saveClipboard()
	setClipboard("something else")
	restoreClipboard(saved)
	got := saveClipboard()
	for _, w := range want {
		found := false
		for _, g := range got {
			// GlobalSize may round a block up.
			found = found || g.format == w.format && bytes.HasPrefix(g.data, w.data)
		}
		if !found {
			t.Errorf("format %#x was not kept", w.format)
		}
	}
}
