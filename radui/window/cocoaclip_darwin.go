//go:build darwin

package window

import (
	"maps"
	"net/url"
	"slices"
	"strings"
	"unsafe"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The rich clipboard on macOS: NSPasteboard with one item holding every
// type (MimeText as public.utf8-plain-text, MimeHTML as public.html,
// MimePNG as public.png, others as the Uniform Type Identifier of their
// MIME type, macOS 11 and later), and MimeURIList as one item per URI
// (public.file-url for file URIs, public.url for others), the first
// sharing the item with the other types. Reading maps the types back;
// file URLs of every item make the text/uri-list. A picture offered only
// as TIFF (public.tiff, as some older apps copy) is listed as image/tiff
// and not converted to PNG (radlib's image/tiff could decode it; the
// conversion is not done, as the package doc says). Data over 64 MiB is
// refused.

// pasteboardType is the pasteboard type for a MIME type, "" for none.
func pasteboardType(mime string) string {
	switch mime {
	case MimeText:
		return "public.utf8-plain-text"
	case MimeHTML:
		return "public.html"
	case MimePNG:
		return "public.png"
	case MimeURIList:
		return "public.file-url"
	}
	return mimePasteboardType(mime)
}

// clipMime is the MIME type of a pasteboard type, "" for none.
func clipMime(t string) string {
	switch t {
	case "public.utf8-plain-text", "public.utf16-plain-text", "public.utf16-external-plain-text", "NSStringPboardType", "public.plain-text":
		return MimeText
	case "public.html", "Apple HTML pasteboard type":
		return MimeHTML
	case "public.file-url", "NSFilenamesPboardType":
		return MimeURIList
	case "public.png":
		return MimePNG
	case "public.tiff", "NeXT TIFF v4.0 pasteboard type":
		return "image/tiff"
	case "public.url":
		return ""
	}
	return pasteboardMime(t)
}

func nsData(d []byte) darwin.ID {
	if len(d) == 0 {
		return darwin.Class("NSData").Send("data")
	}
	return darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&d[0]), len(d))
}

func (b *cocoaBackend) setClipboardData(data map[string][]byte) error {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	newItem := func() darwin.ID {
		return darwin.Class("NSPasteboardItem").Send("alloc").Send("init").Send("autorelease")
	}
	first := newItem()
	items := darwin.Alloc("NSMutableArray")
	defer items.Release()
	items.Send("addObject:", first)
	var bad []string
	for _, m := range slices.Sorted(maps.Keys(data)) {
		if m == MimeURIList {
			for i, u := range uriListLines(data[m]) {
				typ := "public.url"
				if pu, err := url.Parse(u); err == nil && strings.EqualFold(pu.Scheme, "file") {
					typ = "public.file-url"
				}
				it := first
				if i > 0 {
					it = newItem()
					items.Send("addObject:", it)
				}
				it.Send("setString:forType:", darwin.String(u), darwin.String(typ))
			}
			continue
		}
		t := pasteboardType(m)
		if t == "" || !first.SendBool("setData:forType:", nsData(data[m]), darwin.String(t)) {
			bad = append(bad, m)
		}
	}
	pb := darwin.Class("NSPasteboard").Send("generalPasteboard")
	pb.Send("clearContents")
	pb.Send("writeObjects:", items)
	if bad != nil {
		return unsupportedTypes(bad)
	}
	return nil
}

func (b *cocoaBackend) clipboardTypes() []string {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	ts := darwin.Class("NSPasteboard").Send("generalPasteboard").Send("types")
	if ts == 0 {
		return nil
	}
	var names []string
	for i := range int(ts.SendUint("count")) {
		if m := clipMime(ts.Send("objectAtIndex:", i).GoString()); m != "" {
			names = append(names, m)
		}
	}
	// MimeText is in textAliases, so normalTypes puts it first.
	return normalTypes(names)
}

func (b *cocoaBackend) clipboardData(mime string) ([]byte, bool) {
	d, err := b.readClipboardData(mime)
	return d, err == nil
}

func (b *cocoaBackend) readClipboardData(mime string) ([]byte, error) {
	if mime == MimeText {
		if s, ok := b.clipboard(false); ok {
			return []byte(s), nil
		}
		return nil, ErrNoClipboardData
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	pb := darwin.Class("NSPasteboard").Send("generalPasteboard")
	if mime == MimeURIList {
		if d, ok := readDrop(pb, mime, "public.file-url"); ok {
			return d, nil
		}
		return nil, ErrNoClipboardData
	}
	var types []string
	switch mime {
	case MimeHTML:
		types = []string{"public.html", "Apple HTML pasteboard type"}
	case "image/tiff":
		types = []string{"public.tiff", "NeXT TIFF v4.0 pasteboard type"}
	default:
		if t := pasteboardType(mime); t != "" {
			types = []string{t}
		}
	}
	for _, t := range types {
		d := pb.Send("dataForType:", darwin.String(t))
		if d == 0 {
			continue
		}
		n := d.SendUint("length")
		if n > uint64(maxClipboardData) {
			return nil, ErrClipboardTooLarge
		}
		if n == 0 {
			return []byte{}, nil
		}
		p := uintptr(d.Send("bytes"))
		return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n)...), nil
	}
	return nil, ErrNoClipboardData
}

var (
	_ clipboardBackend = (*cocoaBackend)(nil)
	_ clipboardReader  = (*cocoaBackend)(nil)
)
