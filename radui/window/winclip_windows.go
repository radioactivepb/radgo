//go:build windows

package window

import (
	"bytes"
	"cmp"
	"maps"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The rich clipboard on Windows. Each MIME type becomes the formats
// other Windows programs read, and reading maps them back, through the
// table in winformats.go that drag and drop uses too: text as
// CF_UNICODETEXT, HTML as "HTML Format" (CF_HTML), file URIs as CF_HDROP
// plus "text/uri-list" as is, PNG as "PNG" plus CF_DIBV5 (read back from
// CF_DIBV5 or CF_DIB too), RTF as "Rich Text Format", and other types as
// a format registered under the type's name. Every handle is read only
// up to maxClipboardData bytes (GlobalSize), larger ones are refused.

var (
	user32c                      = win32.NewDLL("user32.dll")
	procRegisterClipboardFormatW = user32c.Proc("RegisterClipboardFormatW")
	procEnumClipboardFormats     = user32c.Proc("EnumClipboardFormats")
	procGetClipboardFormatNameW  = user32c.Proc("GetClipboardFormatNameW")
)

// winFormatID returns the id of a clipboard format, registering a
// named one; 0 on failure.
func winFormatID(f winFmt) uint32 {
	if f.id != 0 {
		return uint32(f.id)
	}
	return uint32(registerFormat(f.name))
}

// clipFormatName is a registered format's name, "" for a standard one.
func clipFormatName(f uint32) string {
	if f < 0xC000 {
		return ""
	}
	var buf [256]uint16
	n, _, _ := procGetClipboardFormatNameW.Call(uintptr(f), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// openClipboard opens the clipboard for the message window, retrying
// briefly while another program holds it.
func (b *winBackend) openClipboard() error {
	var err error
	for range 10 {
		if err = win32.OpenClipboard(b.msgWin); err == nil {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return err
}

// putClip puts d on the open clipboard as format f.
func putClip(f uint32, d []byte) error {
	h, err := win32.GlobalAlloc(win32.GMEM_MOVEABLE, uintptr(max(len(d), 1)))
	if err != nil {
		return err
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		win32.GlobalFree(h)
		return err
	}
	copy(unsafe.Slice((*byte)(p), len(d)), d)
	win32.GlobalUnlock(h)
	if err := win32.SetClipboardData(f, h); err != nil {
		win32.GlobalFree(h) // still ours on failure
		return err
	}
	return nil
}

// getClip reads format f from the open clipboard, at most maxClipboardData
// bytes.
func getClip(f uint32) ([]byte, bool) {
	if f == 0 || !win32.IsClipboardFormatAvailable(f) {
		return nil, false
	}
	h, err := win32.GetClipboardData(f)
	if err != nil {
		return nil, false
	}
	n := win32.GlobalSize(h)
	if n > maxClipboardData {
		return nil, false
	}
	p, err := win32.GlobalLock(h)
	if err != nil {
		return nil, false
	}
	defer win32.GlobalUnlock(h)
	return bytes.Clone(unsafe.Slice((*byte)(p), n)), true
}

func (b *winBackend) setClipboardData(data map[string][]byte) error {
	if err := b.openClipboard(); err != nil {
		return err
	}
	defer win32.CloseClipboard()
	if err := win32.EmptyClipboard(); err != nil {
		return err
	}
	var bad []string
	// The richest format first, then text: readers that honour the order
	// take the first they understand.
	rank := func(m string) int {
		switch m {
		case MimePNG:
			return 0
		case MimeURIList:
			return 1
		case MimeHTML:
			return 2
		case MimeText:
			return 3
		}
		return 4
	}
	keys := slices.SortedFunc(maps.Keys(data), func(a, b string) int {
		return cmp.Or(rank(a)-rank(b), strings.Compare(a, b))
	})
	for _, m := range keys {
		// The type is refused when none of its formats could be put.
		wrote := false
		for _, fd := range writeFormats(m, data[m]) {
			if f := winFormatID(fd.f); f != 0 && putClip(f, fd.data) == nil {
				wrote = true
			}
		}
		if !wrote {
			bad = append(bad, m)
		}
	}
	if bad != nil {
		return unsupportedTypes(slices.Compact(bad))
	}
	return nil
}

func (b *winBackend) clipboardTypes() []string {
	if b.openClipboard() != nil {
		return nil
	}
	defer win32.CloseClipboard()
	var formats []winFmt
	for f := uint32(0); ; {
		r, _, _ := procEnumClipboardFormats.Call(uintptr(f))
		if r == 0 {
			break
		}
		f = uint32(r)
		formats = append(formats, winFmt{id: uint16(f), name: clipFormatName(f)})
	}
	return offeredTypes(formats)
}

func (b *winBackend) clipboardData(mime string) ([]byte, bool) {
	if mime == MimeText {
		s, ok := b.clipboard(false)
		return []byte(s), ok
	}
	if b.openClipboard() != nil {
		return nil, false
	}
	defer win32.CloseClipboard()
	for _, f := range readFormats(mime) {
		if d, ok := getClip(winFormatID(f)); ok {
			if out, ok := decodeFormat(f, d, ansiString); ok {
				return out, true
			}
		}
	}
	return nil, false
}

var _ clipboardBackend = (*winBackend)(nil)
