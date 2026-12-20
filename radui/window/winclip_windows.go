//go:build windows

package window

import (
	"bytes"
	"cmp"
	"image/png"
	"maps"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// The rich clipboard on Windows. Each MIME type becomes the format other
// Windows programs read:
//
//	MimeText     CF_UNICODETEXT
//	MimeHTML     "HTML Format" (CF_HTML, with its offset header)
//	MimeURIList  CF_HDROP for the file:// URIs, and "text/uri-list" as is
//	MimePNG      "PNG" (the bytes as given) and CF_DIBV5 (decoded)
//	others       a format registered under the MIME type's name
//
// and reading maps them back: MimePNG from "PNG", else from CF_DIBV5 or
// CF_DIB converted to PNG. Every handle is read only up to maxClipboardData
// bytes (GlobalSize), larger ones are refused.

var (
	user32c                      = win32.NewDLL("user32.dll")
	procRegisterClipboardFormatW = user32c.Proc("RegisterClipboardFormatW")
	procEnumClipboardFormats     = user32c.Proc("EnumClipboardFormats")
	procGetClipboardFormatNameW  = user32c.Proc("GetClipboardFormatNameW")
)

const (
	cfOEMText = 7
	cfDIB     = 8
	cfDIBV5   = 17
)

// clipFormat returns the id of a registered format, 0 on failure.
func clipFormat(name string) uint32 {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r)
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

func utf16z(s string) []byte {
	u, _ := syscall.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	return unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), 2*len(u))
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
	put := func(m string, f uint32, d []byte) {
		if f == 0 || putClip(f, d) != nil {
			bad = append(bad, m)
		}
	}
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
		d := data[m]
		switch m {
		case MimeText:
			put(m, win32.CF_UNICODETEXT, utf16z(string(d)))
		case MimeHTML:
			put(m, clipFormat("HTML Format"), cfHTMLEncode(d))
		case MimeURIList:
			var paths []string
			for _, u := range uriListLines(d) {
				if p, ok := uriWindowsPath(u); ok {
					paths = append(paths, p)
				}
			}
			if paths != nil {
				put(m, win32.CF_HDROP, dropFilesEncode(paths))
			}
			put(m, clipFormat(MimeURIList), d)
		case MimePNG:
			put(m, clipFormat("PNG"), d)
			if img, err := png.Decode(bytes.NewReader(d)); err == nil {
				putClip(cfDIBV5, dibV5Encode(img))
			}
		default:
			put(m, clipFormat(m), d)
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
	var names []string
	for f := uint32(0); ; {
		r, _, _ := procEnumClipboardFormats.Call(uintptr(f))
		if r == 0 {
			break
		}
		f = uint32(r)
		switch f {
		case win32.CF_UNICODETEXT, win32.CF_TEXT, cfOEMText:
			names = append(names, MimeText)
		case win32.CF_HDROP:
			names = append(names, MimeURIList)
		case cfDIB, cfDIBV5:
			names = append(names, MimePNG)
		default:
			switch n := clipFormatName(f); n {
			case "HTML Format":
				names = append(names, MimeHTML)
			case "PNG":
				names = append(names, MimePNG)
			default:
				names = append(names, n) // non-MIME names are dropped below
			}
		}
	}
	return normalTypes(names)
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
	switch mime {
	case MimeHTML:
		if d, ok := getClip(clipFormat("HTML Format")); ok {
			return cfHTMLDecode(d)
		}
	case MimeURIList:
		if d, ok := getClip(win32.CF_HDROP); ok {
			if paths, ok := dropFilesDecode(d); ok && len(paths) > 0 {
				uris := make([]string, len(paths))
				for i, p := range paths {
					uris[i] = windowsPathURI(p)
				}
				return uriList(uris), true
			}
		}
	case MimePNG:
		if d, ok := getClip(clipFormat("PNG")); ok {
			return d, true
		}
		for _, f := range []uint32{cfDIBV5, cfDIB} {
			if d, ok := getClip(f); ok {
				img, ok := dibDecode(d)
				if !ok {
					continue
				}
				var buf bytes.Buffer
				if png.Encode(&buf, img) == nil {
					return buf.Bytes(), true
				}
			}
		}
		return nil, false
	}
	return getClip(clipFormat(mime))
}

var _ clipboardBackend = (*winBackend)(nil)
