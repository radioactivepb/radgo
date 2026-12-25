package window

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
)

// Pure helpers for OLE drag and drop on Windows (dnd_windows.go), kept
// free of Win32 so they are tested on every platform.

// The MIME types Windows drags are offered as. Files (CF_HDROP) become a
// text/uri-list of file URIs, as on Wayland and macOS; text
// (CF_UNICODETEXT) is UTF-8.
const (
	mimeURIList = "text/uri-list"
	mimeUTF8    = "text/plain;charset=utf-8"
)

// DROPEFFECT values (oleidl.h).
const (
	dropEffectNone = 0
	dropEffectCopy = 1
	dropEffectMove = 2
	dropEffectLink = 4
)

// HRESULTs the drag and drop code returns or checks (winerror.h). They
// are uint32 so that the negative ones read as written.
const (
	hrOK                      = 0
	hrNoInterface             = 0x80004002
	hrPointer                 = 0x80004003
	hrUnexpected              = 0x8000FFFF
	hrDragDropSDrop           = 0x00040100 // DRAGDROP_S_DROP
	hrDragDropSCancel         = 0x00040101 // DRAGDROP_S_CANCEL
	hrDragDropSDefaultCursors = 0x00040102 // DRAGDROP_S_USEDEFAULTCURSORS
)

// MK_ key-state bits of grfKeyState (winuser.h and oleidl.h).
const (
	mkLButton = 0x0001
	mkRButton = 0x0002
	mkShift   = 0x0004
	mkControl = 0x0008
	mkMButton = 0x0010
	mkAlt     = 0x0020
)

// keyStateMods are the modifiers in a grfKeyState.
func keyStateMods(keys uint32) Mods {
	var m Mods
	if keys&mkShift != 0 {
		m |= ModShift
	}
	if keys&mkControl != 0 {
		m |= ModCtrl
	}
	if keys&mkAlt != 0 {
		m |= ModAlt
	}
	return m
}

// modsKeyState is keyStateMods' inverse.
func modsKeyState(m Mods) uint32 {
	var keys uint32
	if m.Has(ModShift) {
		keys |= mkShift
	}
	if m.Has(ModCtrl) {
		keys |= mkControl
	}
	if m.Has(ModAlt) {
		keys |= mkAlt
	}
	return keys
}

// Vtable sizes: IUnknown's three methods, then the interface's own.
const (
	dropTargetMethods = 7 // QueryInterface AddRef Release DragEnter DragOver DragLeave Drop
	dropSourceMethods = 5 // QueryInterface AddRef Release QueryContinueDrag GiveFeedback
)

// IDataObject method slots (objidl.h).
const (
	dataObjRelease       = 2
	dataObjGetData       = 3
	dataObjQueryGetData  = 5
	dataObjSetData       = 7
	dataObjEnumFormatEtc = 8
	enumRelease          = 2 // IEnumFORMATETC
	enumNext             = 3
	streamRead           = 3 // IStream (ISequentialStream::Read)
	streamSeek           = 5
	streamSeekSet        = 0 // STREAM_SEEK_SET
	storageRelease       = 2 // IStorage
	storageCopyTo        = 7
	storageCommit        = 9
)

// comGUID is a GUID as COM lays it out.
type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIUnknown    = comGUID{0x00000000, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIDataObject = comGUID{0x0000010e, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIDropSource = comGUID{0x00000121, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIDropTarget = comGUID{0x00000122, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// formatEtc is FORMATETC (objidl.h): 32 bytes on 64-bit Windows, 20 on
// 32-bit.
type formatEtc struct {
	cfFormat uint16
	ptd      uintptr // DVTARGETDEVICE*, always nil here
	aspect   uint32
	lindex   int32
	tymed    uint32
}

// stgMedium is STGMEDIUM (objidl.h) with its union as one handle: 24
// bytes on 64-bit Windows, 12 on 32-bit.
type stgMedium struct {
	tymed         uint32
	handle        uintptr // HGLOBAL for TYMED_HGLOBAL
	unkForRelease uintptr // IUnknown*
}

const (
	dvAspectContent = 1
	tymedHGlobal    = 1
	tymedIStream    = 4
	tymedIStorage   = 8
	dataDirGet      = 1 // DATADIR_GET
)

// maxDropFormats bounds how many formats of a drag source are looked
// at: a hostile source could list formats without end.
const maxDropFormats = 256

// A stream is read streamChunk bytes at a time, in at most
// maxStreamReads reads: four times what a full 64 MiB stream needs.
const (
	streamChunk    = 64 << 10
	maxStreamReads = 4 * maxDropMem / streamChunk
)

// hglobalFormat is the FORMATETC for a clipboard format in global memory.
func hglobalFormat(cf uint16) formatEtc {
	return formatEtc{cfFormat: cf, aspect: dvAspectContent, lindex: -1, tymed: tymedHGlobal}
}

// dropFilesSize is the size of DROPFILES (shlobj.h): pFiles, a POINT,
// fNC and fWide, all 32-bit.
const dropFilesSize = 20

// pointLParts splits a POINTL that the 64-bit calling conventions (amd64
// and arm64) pass by value in one register into its x and y.
func pointLParts(v uint64) (x, y int32) { return int32(uint32(v)), int32(uint32(v >> 32)) }

var errDropFiles = errors.New("window: malformed DROPFILES")

// parseDropFiles reads the file names of a CF_HDROP's memory (DROPFILES
// followed by a list of NUL-terminated names ending in an empty one).
// ansi decodes names in the ANSI code page, used when fWide is false.
// It never reads past b, which is the global memory's size.
func parseDropFiles(b []byte, ansi func([]byte) string) ([]string, error) {
	if len(b) < dropFilesSize {
		return nil, errDropFiles
	}
	off := binary.LittleEndian.Uint32(b[0:])
	wide := binary.LittleEndian.Uint32(b[16:]) != 0
	if off < dropFilesSize || uint64(off) > uint64(len(b)) {
		return nil, errDropFiles
	}
	b = b[off:]
	var names []string
	if wide {
		for {
			n := 0
			for ; 2*n+1 < len(b); n++ {
				if b[2*n] == 0 && b[2*n+1] == 0 {
					break
				}
			}
			if 2*n+1 >= len(b) { // no terminator before the end
				if n > 0 {
					return nil, errDropFiles
				}
				return names, nil // a list cut short of its final NUL
			}
			if n == 0 {
				return names, nil
			}
			u := make([]uint16, n)
			for i := range u {
				u[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
			names = append(names, string(utf16.Decode(u)))
			b = b[2*n+2:]
		}
	}
	for {
		n := 0
		for n < len(b) && b[n] != 0 {
			n++
		}
		if n == len(b) {
			if n > 0 {
				return nil, errDropFiles
			}
			return names, nil
		}
		if n == 0 {
			return names, nil
		}
		names = append(names, ansi(b[:n]))
		b = b[n+1:]
	}
}

// buildDropFiles makes a CF_HDROP's memory for paths, with wide names.
func buildDropFiles(paths []string) []byte {
	b := make([]byte, dropFilesSize, dropFilesSize+64)
	binary.LittleEndian.PutUint32(b[0:], dropFilesSize)
	binary.LittleEndian.PutUint32(b[16:], 1) // fWide
	for _, p := range paths {
		for _, u := range utf16.Encode([]rune(p)) {
			b = binary.LittleEndian.AppendUint16(b, u)
		}
		b = append(b, 0, 0)
	}
	return append(b, 0, 0)
}

// utf16Text decodes CF_UNICODETEXT: UTF-16LE up to the first NUL or the
// end of the memory, an odd trailing byte dropped.
func utf16Text(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u))
}

// cString is b up to its first NUL: CF_TEXT's memory.
func cString(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
}

// maxDropMem is the largest global memory block a drop is read from:
// 64 MiB, the same bound as a Wayland or X11 clipboard or drop read
// (maxReceive). The drag source is another process, so its data is
// untrusted; a larger block is refused, not cut. It also keeps the slice
// in range on 32-bit Windows, where a panic in an OLE callback would end
// the process.
const maxDropMem = 64 << 20

// maxDropURL is the longest URL, in bytes, that a URL drag (a link from
// a browser's address bar or page) is taken as.
const maxDropURL = 64 << 10

// dropURL checks the text of a UniformResourceLocatorW (or ANSI
// UniformResourceLocator) drag: one absolute URL. Surrounding space is
// trimmed; empty text, a control character (which would split the
// text/uri-list line), a relative reference or more than maxDropURL
// bytes is refused.
func dropURL(text string) (string, bool) {
	u := strings.TrimSpace(text)
	if u == "" || len(u) > maxDropURL {
		return "", false
	}
	for i := 0; i < len(u); i++ {
		if u[i] < 0x20 || u[i] == 0x7f {
			return "", false
		}
	}
	if p, err := url.Parse(u); err != nil || p.Scheme == "" {
		return "", false
	}
	return u, true
}

// dropMemLen is the slice length for a global memory block of size
// bytes, and false when it is too large to read.
func dropMemLen(size uintptr) (int, bool) {
	if uint64(size) > maxDropMem {
		return 0, false
	}
	return int(size), true
}

// utf16Bytes encodes s as NUL-terminated UTF-16LE for CF_UNICODETEXT.
// A NUL in s ends the text there, as it would for any reader.
func utf16Bytes(s string) []byte {
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, 2*len(u)+2)
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return append(b, 0, 0)
}

// pathFileURI turns a Windows path into a file URI (RFC 8089):
// C:\a b → file:///C:/a%20b, \\host\share\x → file://host/share/x.
// Long-path prefixes (\\?\) are dropped.
func pathFileURI(p string) string {
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		p = `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`):
		p = p[len(`\\?\`):]
	}
	p = strings.ReplaceAll(p, `\`, "/")
	u := url.URL{Scheme: "file"}
	if rest, ok := strings.CutPrefix(p, "//"); ok {
		host, path, _ := strings.Cut(rest, "/")
		u.Host, u.Path = host, "/"+path
	} else {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		u.Path = p
	}
	if u.Host == "" {
		// url.URL writes "file:" plus the path when Host is empty; force
		// the empty authority.
		return "file://" + u.EscapedPath()
	}
	return u.String()
}

// dropFilesURIList is the text/uri-list of dropped file names, and false
// when it would exceed maxDropMem. maxDropMem bounds the raw CF_HDROP,
// but a UTF-16 unit can grow to nine bytes once percent-escaped, so the
// decoded list is bounded too (API.md "Limits and budgets"); it is
// refused while being built, never cut.
func dropFilesURIList(names []string) (string, bool) {
	var sb strings.Builder
	for _, n := range names {
		u := pathFileURI(n)
		if sb.Len()+len(u)+2 > maxDropMem {
			return "", false
		}
		sb.WriteString(u)
		sb.WriteString("\r\n")
	}
	return sb.String(), true
}

// dropText is decoded drop text as DropEvent.Data, and false when it is
// longer than maxDropMem: CF_UNICODETEXT grows up to 1.5 times and
// CF_TEXT up to 3 times when decoded to UTF-8.
func dropText(s string) ([]byte, bool) {
	if len(s) > maxDropMem {
		return nil, false
	}
	return []byte(s), true
}

// dropURIList joins URIs as text/uri-list (RFC 2483): CRLF after each line.
func dropURIList(uris []string) string {
	var sb strings.Builder
	for _, u := range uris {
		sb.WriteString(u)
		sb.WriteString("\r\n")
	}
	return sb.String()
}

// uriListPaths returns the local and UNC file paths of a text/uri-list,
// skipping comments and URIs that are not file URIs.
func uriListPaths(list string) []string {
	var paths []string
	for line := range strings.SplitSeq(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if p, ok := fileURIPath(line); ok {
			paths = append(paths, p)
		}
	}
	return paths
}

// fileURIPath turns a file URI into a Windows path (pathFileURI's
// inverse): file:///C:/x → C:\x, file://host/s/x → \\host\s\x. The
// common malformed file://C:/x is read as the drive C:, not a host. A
// path with a NUL is refused: Windows would end the name there (a
// CF_HDROP list would read it as two names).
func fileURIPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || !strings.EqualFold(u.Scheme, "file") || u.Path == "" {
		return "", false
	}
	p := u.Path
	if strings.IndexByte(p, 0) >= 0 || strings.IndexByte(u.Host, 0) >= 0 {
		return "", false
	}
	switch h := u.Host; {
	case len(h) == 2 && isASCIILetter(h[0]) && (h[1] == ':' || h[1] == '|'):
		p = "/" + h + p // file://C:/x: a drive, not a host
	case h != "" && !strings.EqualFold(h, "localhost"):
		return `\\` + h + strings.ReplaceAll(p, "/", `\`), true
	}
	if len(p) >= 3 && p[0] == '/' && isASCIILetter(p[1]) && (p[2] == ':' || p[2] == '|') {
		p = p[1:2] + ":" + p[3:]
	} else {
		return "", false // no drive: not a path Windows can open
	}
	return strings.ReplaceAll(p, "/", `\`), true
}

func isASCIILetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// dropEffect is the DROPEFFECT a target answers when the app accepted
// the type mime ("" for nothing) and the source allows the effects in
// allowed. The app's agreement to a move (AcceptDropMove) is not asked
// for here yet, and the source is told at once, so it must never be
// a move of files: the source would delete the originals once Drop
// returns, before the app has used the paths it was given (Shift over a
// file from Explorer, or a source that offers only a move). Files are a
// copy where allowed, else a link (the app gets a reference to the
// path), else nothing. Text is a copy where allowed, else a move when
// that is all the source offers: the text is read in Drop, before the
// source removes it.
func dropEffect(mime string, allowed uint32) uint32 {
	switch {
	case mime == "":
		return dropEffectNone
	case allowed&dropEffectCopy != 0:
		return dropEffectCopy
	case mime == mimeURIList:
		if allowed&dropEffectLink != 0 {
			return dropEffectLink
		}
	case allowed&dropEffectMove != 0:
		return dropEffectMove
	}
	return dropEffectNone
}

// dragAction is what a DoDragDrop result means for the app's drag.
func dragAction(hr, effect uint32) DragAction {
	if hr != hrDragDropSDrop {
		return DragNone
	}
	switch {
	case effect&dropEffectMove != 0:
		return DragMove
	case effect&(dropEffectCopy|dropEffectLink) != 0:
		return DragCopy
	}
	return DragNone
}

// dragTextMimes are the types a drag's text may come in, best first (the
// ones widget.TextField takes).
var dragTextMimes = []string{mimeUTF8, "text/plain", "UTF8_STRING", "TEXT", "STRING"}

// dragRichTypes is the types of a drag out that go in the formats the
// clipboard writes them as (writeFormats): all MIME-shaped types but
// text and text/uri-list, which dragSourceData handles. Sorted, for a stable
// order.
func dragRichTypes(data map[string][]byte) []string {
	var out []string
	for m := range data {
		if m != mimeURIList && !slices.Contains(dragTextMimes, m) && mimeShaped(m) {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// dragSourceData picks what a drag out of the app carries on Windows:
// text for CF_UNICODETEXT, file paths for CF_HDROP, and else the first
// web link of a text/uri-list for UniformResourceLocatorW (and as text
// when there is none), from the app's MIME types. allowed is the
// DROPEFFECTs offered: copy only when files go, since Explorer moves
// files by default on the same drive; copy or link for a link (Explorer
// makes a shortcut for a link); copy or move for text.
func dragSourceData(data map[string][]byte) (o dragOffer) {
	for _, m := range dragTextMimes {
		if b, ok := data[m]; ok {
			o.text, o.hasText = string(b), true
			break
		}
	}
	if b, ok := data[mimeURIList]; ok {
		o.paths = uriListPaths(string(b))
		if len(o.paths) == 0 {
			o.url = uriListURL(string(b))
		}
	}
	if o.url != "" && !o.hasText {
		// Targets that take only text (Notepad, a search box) get
		// the URL as text, as a browser's link drag offers it.
		o.text, o.hasText = o.url, true
	}
	switch {
	case len(o.paths) > 0:
		o.allowed = dropEffectCopy
	case o.url != "":
		o.allowed = dropEffectCopy | dropEffectLink
	case o.hasText:
		o.allowed = dropEffectCopy | dropEffectMove
	}
	return o
}

// dragOffer is what a drag out of the app carries on Windows.
type dragOffer struct {
	text    string   // CF_UNICODETEXT, when hasText
	hasText bool     // text may be empty
	paths   []string // CF_HDROP
	url     string   // UniformResourceLocatorW: a non-file URI, when no paths
	allowed uint32   // the DROPEFFECTs offered
}

// uriListURL is the first URI of a text/uri-list that is not a file
// path and passes dropURL, or "".
func uriListURL(list string) string {
	for line := range strings.SplitSeq(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if _, ok := fileURIPath(line); ok {
			continue
		}
		if u, ok := dropURL(line); ok {
			return u
		}
	}
	return ""
}

// dragButtons is the grfKeyState mask for the buttons held when a drag
// starts; the drag drops when none of them is held any more.
func dragButtons(held []Button) uint32 {
	var m uint32
	for _, b := range held {
		switch b {
		case ButtonLeft:
			m |= mkLButton
		case ButtonRight:
			m |= mkRButton
		case ButtonMiddle:
			m |= mkMButton
		}
	}
	return m
}

// queryContinue is IDropSource::QueryContinueDrag's answer.
func queryContinue(escape bool, keyState, buttons uint32) uint32 {
	switch {
	case escape:
		return hrDragDropSCancel
	case keyState&buttons == 0:
		return hrDragDropSDrop
	}
	return hrOK
}
