package window

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"slices"
	"strings"
)

// One table of Windows clipboard formats for the clipboard
// (winclip_windows.go) and OLE drag and drop (dnd_windows.go), radgo
// #39: which MIME type a format is offered as, which formats a type is
// read from and written as, and the conversions. No Win32 calls, so it
// is tested on every platform; the Windows side only turns a format's
// name into its registered id.
//
//	MIME type                 formats, best first
//	text/plain;charset=utf-8  CF_UNICODETEXT, CF_TEXT (ANSI code page)
//	text/uri-list             CF_HDROP (files), UniformResourceLocatorW and
//	                          UniformResourceLocator (one link), "text/uri-list"
//	text/html                 "HTML Format" (CF_HTML), "text/html"
//	image/png                 "PNG", CF_DIBV5, CF_DIB, "image/png"
//	text/rtf                  "Rich Text Format", "text/rtf"
//	any other MIME type       the registered format of that name
//
// A registered format whose name is not shaped like a MIME type is not
// offered (Windows apps register many private formats). A type is
// offered only from formats it can be read from; a format can still
// fail to decode when dropped (a bitmap in a depth dibDecode does not
// take), and the drop then ends with DropLeave.

// Standard clipboard formats (winuser.h).
const (
	cfText        = 1
	cfDIB         = 8
	cfOEMText     = 7
	cfUnicodeText = 13
	cfHDrop       = 15
	cfDIBV5       = 17
)

// Registered clipboard format names.
const (
	fmtHTML = "HTML Format"
	fmtPNG  = "PNG"
	fmtRTF  = "Rich Text Format"
	fmtURLW = "UniformResourceLocatorW" // CFSTR_INETURLW
	fmtURLA = "UniformResourceLocator"  // CFSTR_INETURLA
)

// mimeRTF is the type Rich Text Format is offered as.
const mimeRTF = "text/rtf"

// winFmt is one Windows clipboard format: a standard one by id, or a
// registered one by name (id 0 until the Windows side registers it).
type winFmt struct {
	id   uint16
	name string
}

// winData is a format and the bytes written in it.
type winData struct {
	f    winFmt
	data []byte
}

// formatMime is the MIME type of an offered clipboard format, or "" for
// none. id is the format's id; name is its registered name, "" for a
// standard format.
func formatMime(id uint16, name string) string {
	switch id {
	case cfUnicodeText, cfText:
		// Not CF_OEMTEXT: Windows makes CF_UNICODETEXT from it on the
		// clipboard, and a drop is not read from it.
		return MimeText
	case cfHDrop:
		return MimeURIList
	case cfDIB, cfDIBV5:
		return MimePNG
	}
	if id != 0 && id < 0xC000 {
		return "" // another standard format: bitmaps, metafiles, locales
	}
	switch name {
	case fmtHTML:
		return MimeHTML
	case fmtPNG:
		return MimePNG
	case fmtRTF:
		return mimeRTF
	case fmtURLW, fmtURLA:
		return MimeURIList
	}
	if !mimeShaped(name) || textAliases[name] {
		// Text is read only from CF_UNICODETEXT and CF_TEXT, so a
		// registered "text/plain" is not offered as text.
		return ""
	}
	return name
}

// mimeShaped reports whether a registered format's name looks like a
// MIME type: type/subtype in printable ASCII without spaces, then
// optional parameters (where spaces may follow a ';'), at most
// maxClipboardMime bytes.
func mimeShaped(name string) bool {
	if len(name) > maxClipboardMime {
		return false
	}
	typ, params, _ := strings.Cut(name, ";")
	for i := 0; i < len(typ); i++ {
		if c := typ[i]; c <= ' ' || c >= 0x7f {
			return false
		}
	}
	for i := 0; i < len(params); i++ {
		if c := params[i]; c < ' ' || c >= 0x7f {
			return false
		}
	}
	major, minor, ok := strings.Cut(typ, "/")
	return ok && major != "" && minor != "" && !strings.Contains(minor, "/")
}

// clipName reports whether name can be a registered format's name for
// the clipboard, which takes any type an app names (as it did before
// the table), MIME-shaped or not ("Csv", "XML Spreadsheet"). The
// table's own format names are refused: those formats are written only
// with the table's conversions.
func clipName(name string) bool {
	switch name {
	case fmtHTML, fmtPNG, fmtRTF, fmtURLW, fmtURLA:
		return false
	}
	return name != "" && len(name) <= maxClipboardMime && !strings.ContainsAny(name, "\x00\r\n")
}

// offeredTypes is the MIME types of the offered formats, without
// repeats: text first, then text/uri-list, then the rest in the order
// offered (normalTypes).
func offeredTypes(formats []winFmt) []string {
	var m []string
	for _, f := range formats {
		m = append(m, formatMime(f.id, f.name))
	}
	return normalTypes(m)
}

// dropTypes is offeredTypes for a drop, files first: what
// DropEvent.Mimes lists on Windows.
func dropTypes(formats []winFmt) []string {
	m := offeredTypes(formats)
	if i := slices.Index(m, MimeURIList); i > 0 {
		m = slices.Insert(slices.Delete(m, i, i+1), 0, MimeURIList)
	}
	return m
}

// readFormats is the formats a MIME type is read from, best first.
func readFormats(mime string) []winFmt {
	switch mime {
	case MimeText:
		return []winFmt{{id: cfUnicodeText}, {id: cfText}}
	case MimeURIList:
		return []winFmt{{id: cfHDrop}, {name: fmtURLW}, {name: fmtURLA}, {name: MimeURIList}}
	case MimeHTML:
		return []winFmt{{name: fmtHTML}, {name: MimeHTML}}
	case MimePNG:
		return []winFmt{{name: fmtPNG}, {id: cfDIBV5}, {id: cfDIB}, {name: MimePNG}}
	case mimeRTF:
		return []winFmt{{name: fmtRTF}, {name: mimeRTF}}
	}
	if !clipName(mime) {
		return nil
	}
	return []winFmt{{name: mime}}
}

// decodeFormat turns the memory of format f, as readFormats names it,
// into the data of its MIME type. ansi decodes the ANSI code page. It
// never keeps mem, which may be locked global memory, and reads no
// further than its end; ok is false for malformed or oversized data.
func decodeFormat(f winFmt, mem []byte, ansi func([]byte) string) ([]byte, bool) {
	switch f.id {
	case cfUnicodeText:
		return dropText(utf16Text(mem))
	case cfText, cfOEMText:
		return dropText(ansi(cString(mem)))
	case cfHDrop:
		names, err := parseDropFiles(mem, ansi)
		if err != nil || len(names) == 0 {
			return nil, false
		}
		list, ok := dropFilesURIList(names)
		return []byte(list), ok
	case cfDIB, cfDIBV5:
		img, ok := dibDecode(mem)
		if !ok {
			return nil, false
		}
		return pngCapped(img, maxDropMem)
	}
	switch f.name {
	case fmtURLW, fmtURLA:
		var text string
		if f.name == fmtURLW {
			text = utf16Text(mem)
		} else {
			text = ansi(cString(mem))
		}
		u, ok := dropURL(text)
		if !ok {
			return nil, false
		}
		return []byte(dropURIList([]string{u})), true
	case fmtHTML:
		return cfHTMLDecode(mem)
	case fmtRTF:
		// RTF is 7-bit text; global memory is often longer than the
		// data, padded with NULs.
		return bytes.Clone(cString(mem)), true
	}
	switch f.name {
	case MimeHTML, MimeURIList, mimeRTF:
		// 8-bit text, as RTF: it ends at its first NUL, which also
		// drops the padding of a rounded-up block. Other types keep
		// every byte of the block, as Windows gives no other length
		// (and some text/* formats, like Firefox's, are UTF-16).
		return bytes.Clone(cString(mem)), true
	}
	return bytes.Clone(mem), true
}

// writeFormats is the formats data of a MIME type is written as, best
// first, with their bytes. Text goes as CF_UNICODETEXT (a NUL ends it),
// file URIs of a text/uri-list as CF_HDROP as well, HTML with CF_HTML's
// header, and PNG as CF_DIBV5 too for apps that take only bitmaps.
func writeFormats(mime string, d []byte) []winData {
	switch mime {
	case MimeText:
		return []winData{{winFmt{id: cfUnicodeText}, utf16Bytes(string(d))}}
	case MimeHTML:
		return []winData{{winFmt{name: fmtHTML}, cfHTMLEncode(d)}}
	case MimeURIList:
		var out []winData
		if paths := uriListPaths(string(d)); len(paths) > 0 {
			out = append(out, winData{winFmt{id: cfHDrop}, buildDropFiles(paths)})
		}
		return append(out, winData{winFmt{name: MimeURIList}, d})
	case MimePNG:
		out := []winData{{winFmt{name: fmtPNG}, d}}
		if img, err := png.Decode(bytes.NewReader(d)); err == nil {
			out = append(out, winData{winFmt{id: cfDIBV5}, dibV5Encode(img)})
		}
		return out
	case mimeRTF:
		return []winData{{winFmt{name: fmtRTF}, d}}
	}
	if !clipName(mime) {
		return nil
	}
	return []winData{{winFmt{name: mime}, d}}
}

// pngCapped encodes img as PNG, or reports false when the PNG would be
// longer than max bytes. A DIB re-encoded as PNG can come out a little
// longer than the DIB (noisy pixels get stored deflate blocks), so a DIB
// under maxDropMem may still decode past the bound that every other drop
// and clipboard type keeps. The encoder stops at the first write past
// max, so an oversized image costs no more than max bytes.
func pngCapped(img image.Image, max int) ([]byte, bool) {
	w := &cappedBuffer{max: max}
	if png.Encode(w, img) != nil {
		return nil, false
	}
	return w.buf.Bytes(), true
}

// errPNGTooLong ends a pngCapped encode.
var errPNGTooLong = errors.New("window: PNG longer than the bound")

// cappedBuffer is a bytes.Buffer that refuses to grow past max bytes.
type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if len(p) > c.max-c.buf.Len() {
		return 0, errPNGTooLong
	}
	return c.buf.Write(p)
}
