package window

import (
	"encoding/binary"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

// latin1Decode reads ISO 8859-1 bytes, the ANSI form a DROPFILES may hold
// in tests. (Not latin1: x11_linux.go has that name for the other direction.)
func latin1Decode(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func TestDropFilesRoundTrip(t *testing.T) {
	for _, paths := range [][]string{
		{`C:\Users\Anna\a.txt`},
		{`C:\a b\c#d.txt`, `\\server\share\x y`, `D:\ünïcödé\日本語\😀.png`},
		nil,
	} {
		b := buildDropFiles(paths)
		got, err := parseDropFiles(b, latin1Decode)
		if err != nil || !slices.Equal(got, paths) {
			t.Errorf("%q: got %q, %v", paths, got, err)
		}
	}
}

func TestParseDropFilesANSI(t *testing.T) {
	b := make([]byte, dropFilesSize)
	binary.LittleEndian.PutUint32(b, dropFilesSize) // fWide stays 0
	b = append(b, "C:\\a.txt\x00C:\\caf\xe9\x00\x00"...)
	got, err := parseDropFiles(b, latin1Decode)
	if want := []string{`C:\a.txt`, `C:\café`}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestParseDropFilesOffset(t *testing.T) {
	// pFiles may point past a bigger header, as some sources write.
	b := buildDropFiles([]string{`C:\x`})
	pad := append(append([]byte{}, b[:dropFilesSize]...), make([]byte, 12)...)
	binary.LittleEndian.PutUint32(pad, dropFilesSize+12)
	pad = append(pad, b[dropFilesSize:]...)
	got, err := parseDropFiles(pad, latin1Decode)
	if err != nil || !slices.Equal(got, []string{`C:\x`}) {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestParseDropFilesMalformed(t *testing.T) {
	good := buildDropFiles([]string{`C:\abc`})
	off := func(n uint32) []byte {
		b := slices.Clone(good)
		binary.LittleEndian.PutUint32(b, n)
		return b
	}
	for name, b := range map[string][]byte{
		"short":            good[:dropFilesSize-1],
		"offset in header": off(4),
		"offset past end":  off(uint32(len(good) + 1)),
		"name not ended":   good[:dropFilesSize+4], // "C:" and no NUL
		"odd byte only":    append(slices.Clone(good[:dropFilesSize+12]), 'x'),
	} {
		if got, err := parseDropFiles(b, latin1Decode); err == nil {
			t.Errorf("%s: got %q, want an error", name, got)
		}
	}
	// A list that ends right after a name (no final empty name) is taken.
	cut := good[:len(good)-2]
	if got, err := parseDropFiles(cut, latin1Decode); err != nil || !slices.Equal(got, []string{`C:\abc`}) {
		t.Errorf("cut list: got %q, %v", got, err)
	}
	// Offset at the end: no names.
	if got, err := parseDropFiles(off(uint32(len(good))), latin1Decode); err != nil || len(got) != 0 {
		t.Errorf("empty: got %q, %v", got, err)
	}
}

func TestUTF16Text(t *testing.T) {
	for _, s := range []string{"", "hello", "line\r\nline", "日本語 😀"} {
		if got := utf16Text(utf16Bytes(s)); got != s {
			t.Errorf("%q: got %q", s, got)
		}
	}
	// Stops at NUL, ignores a trailing odd byte and what follows the NUL.
	b := append(utf16Bytes("ab"), 'c', 0, 'x')
	if got := utf16Text(b); got != "ab" {
		t.Errorf("got %q", got)
	}
	if got := utf16Text([]byte{'a', 0, 'b'}); got != "a" {
		t.Errorf("no NUL: got %q", got)
	}
	if got := utf16Text(utf16Bytes("a\x00b")); got != "a" {
		t.Errorf("embedded NUL: got %q", got)
	}
}

func TestPathFileURI(t *testing.T) {
	for _, c := range []struct{ path, uri string }{
		{`C:\Users\Anna\a.txt`, "file:///C:/Users/Anna/a.txt"},
		{`C:\a b\c#d%e?.txt`, "file:///C:/a%20b/c%23d%25e%3F.txt"},
		{`D:\ünï\😀`, "file:///D:/%C3%BCn%C3%AF/%F0%9F%98%80"},
		{`\\server\share\x y`, "file://server/share/x%20y"},
		{`\\?\C:\long\path`, "file:///C:/long/path"},
		{`\\?\UNC\server\share\f`, "file://server/share/f"},
	} {
		got := pathFileURI(c.path)
		if got != c.uri {
			t.Errorf("%q: got %q, want %q", c.path, got, c.uri)
			continue
		}
		if _, err := url.Parse(got); err != nil {
			t.Errorf("%q: %v", got, err)
		}
		back, ok := fileURIPath(got)
		want := c.path
		switch want {
		case `\\?\C:\long\path`:
			want = `C:\long\path`
		case `\\?\UNC\server\share\f`:
			want = `\\server\share\f`
		}
		if !ok || back != want {
			t.Errorf("%q back: got %q, %v; want %q", got, back, ok, want)
		}
	}
}

func TestFileURIPath(t *testing.T) {
	for _, c := range []struct {
		uri, path string
		ok        bool
	}{
		{"file:///c:/x", `c:\x`, true},
		{"file:///C|/x", `C:\x`, true},
		{"file://localhost/C:/x", `C:\x`, true},
		{"FILE:///C:/x", `C:\x`, true},
		{"file:///home/josh/x", "", false}, // no drive
		{"file://C:/x/y", `C:\x\y`, true},  // malformed, but a drive
		{"file://c:/", `c:\`, true},
		{"file:///C:/a%00C:/Windows/x", "", false}, // NUL would split a CF_HDROP name
		{"file://srv/a%00b", "", false},
		{"file://srv%00x/a", "", false},
		{"https://example.com/a", "", false},
		{"file://", "", false},
		{"%zz", "", false},
	} {
		got, ok := fileURIPath(c.uri)
		if got != c.path || ok != c.ok {
			t.Errorf("%q: got %q, %v", c.uri, got, ok)
		}
	}
}

func TestURIListPaths(t *testing.T) {
	list := "# comment\r\nfile:///C:/a%20b.txt\r\nhttps://example.com/\r\n\r\nfile://srv/s/f\n"
	want := []string{`C:\a b.txt`, `\\srv\s\f`}
	if got := uriListPaths(list); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := dropURIList([]string{"a", "b"}); got != "a\r\nb\r\n" {
		t.Errorf("uriList: %q", got)
	}
}

func TestDropEffect(t *testing.T) {
	const c, m, l = dropEffectCopy, dropEffectMove, dropEffectLink
	for _, x := range []struct {
		mime    string
		allowed uint32
		want    uint32
	}{
		{"", c | m | l, dropEffectNone},
		{mimeUTF8, c | m | l, c},
		{mimeUTF8, c, c},
		{mimeUTF8, m, m}, // text is read in Drop, before the source removes it
		{mimeUTF8, m | l, m},
		{mimeUTF8, l, dropEffectNone},
		{mimeUTF8, 0, dropEffectNone},
		// Files are never moved: the app only has their paths.
		{mimeURIList, c | m | l, c},
		{mimeURIList, c | m, c},
		{mimeURIList, m | l, l},
		{mimeURIList, m, dropEffectNone},
		{mimeURIList, l, l},
		{mimeURIList, 0, dropEffectNone},
	} {
		if got := dropEffect(x.mime, x.allowed); got != x.want {
			t.Errorf("dropEffect(%q, %#x) = %#x, want %#x", x.mime, x.allowed, got, x.want)
		}
	}
}

func TestDragAction(t *testing.T) {
	for _, x := range []struct {
		hr, effect uint32
		want       DragAction
	}{
		{hrDragDropSDrop, dropEffectCopy, DragCopy},
		{hrDragDropSDrop, dropEffectMove, DragMove},
		{hrDragDropSDrop, dropEffectLink, DragCopy},
		{hrDragDropSDrop, dropEffectNone, DragNone},
		{hrDragDropSCancel, dropEffectCopy, DragNone},
		{hrUnexpected, dropEffectMove, DragNone},
	} {
		if got := dragAction(x.hr, x.effect); got != x.want {
			t.Errorf("dragAction(%#x, %d) = %d, want %d", x.hr, x.effect, got, x.want)
		}
	}
}

func TestQueryContinue(t *testing.T) {
	if got := queryContinue(true, mkLButton, mkLButton); got != hrDragDropSCancel {
		t.Errorf("escape: %#x", got)
	}
	if got := queryContinue(false, mkLButton|0x4, mkLButton); got != hrOK {
		t.Errorf("held: %#x", got)
	}
	if got := queryContinue(false, mkRButton, mkLButton); got != hrDragDropSDrop {
		t.Errorf("released: %#x", got)
	}
	if got := dragButtons([]Button{ButtonLeft, ButtonMiddle, ButtonBack}); got != mkLButton|mkMButton {
		t.Errorf("dragButtons: %#x", got)
	}
}

func TestDragSourceData(t *testing.T) {
	o := dragSourceData(map[string][]byte{
		"text/plain":           []byte("plain"),
		mimeUTF8:               []byte("utf8"),
		mimeURIList:            []byte("file:///C:/a\r\nhttps://x/\r\n"),
		"application/x-whatev": []byte("?"),
	})
	if o.text != "utf8" || !o.hasText || !slices.Equal(o.paths, []string{`C:\a`}) || o.url != "" || o.allowed != dropEffectCopy {
		t.Errorf("files and text: %+v", o)
	}
	o = dragSourceData(map[string][]byte{"UTF8_STRING": []byte("")})
	if o.text != "" || !o.hasText || o.paths != nil || o.allowed != dropEffectCopy|dropEffectMove {
		t.Errorf("empty text: %+v", o)
	}
	// A link with no text: the URL goes as a link and as text.
	o = dragSourceData(map[string][]byte{"image/png": {1}, mimeURIList: []byte("# c\r\nhttps://x/a?b=1\r\nhttps://y/\r\n")})
	if o.url != "https://x/a?b=1" || o.text != o.url || !o.hasText || o.paths != nil || o.allowed != dropEffectCopy|dropEffectLink {
		t.Errorf("link: %+v", o)
	}
	// A link with text keeps the app's text.
	o = dragSourceData(map[string][]byte{mimeUTF8: []byte("label"), mimeURIList: []byte("https://x/")})
	if o.url != "https://x/" || o.text != "label" || o.allowed != dropEffectCopy|dropEffectLink {
		t.Errorf("link and text: %+v", o)
	}
	// Nothing Windows takes: a relative reference is not a link.
	if o = dragSourceData(map[string][]byte{"image/png": {1}, mimeURIList: []byte("a/b")}); o.allowed != 0 {
		t.Errorf("nothing Windows takes: %+v", o)
	}
}

func TestDropURL(t *testing.T) {
	long := "https://x/" + strings.Repeat("a", maxDropURL)
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"https://example.com/a?b=c#d", "https://example.com/a?b=c#d", true},
		{"  https://x/ \r\n", "https://x/", true},
		{"mailto:a@b", "mailto:a@b", true},
		{"", "", false},
		{"   ", "", false},
		{"a/b", "", false},                                // relative
		{"https://x/\r\nfile:///C:/Windows/x", "", false}, // a second line
		{"https://x/\x00y", "", false},
		{"https://x/\x7f", "", false},
		{"http://[::1", "", false}, // malformed
		{long, "", false},
		{long[:maxDropURL], long[:maxDropURL], true},
	} {
		if got, ok := dropURL(c.in); got != c.want || ok != c.ok {
			t.Errorf("dropURL(%.40q) = %.40q, %v; want %.40q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestURIListURL(t *testing.T) {
	if got := uriListURL("file:///C:/a\r\n#x\r\nrel\r\nhttps://x/\r\n"); got != "https://x/" {
		t.Errorf("got %q", got)
	}
	if got := uriListURL("file:///C:/a\r\n"); got != "" {
		t.Errorf("files only: %q", got)
	}
}

func TestPointLParts(t *testing.T) {
	neg := func(v int32) uint64 { return uint64(uint32(v)) }
	for _, c := range []struct{ x, y int32 }{{0, 0}, {100, 200}, {-1920, -5}, {-1, 2160}, {1 << 30, -(1 << 30)}} {
		x, y := pointLParts(neg(c.x) | neg(c.y)<<32)
		if x != c.x || y != c.y {
			t.Errorf("%d,%d: got %d,%d", c.x, c.y, x, y)
		}
	}
}

// The COM structures must have the Windows SDK's layout for the
// pointer size: FORMATETC is 32 bytes on 64-bit and 20 on 32-bit
// Windows, STGMEDIUM 24 and 12, GUID 16. Run with GOARCH=386 too.
func TestCOMLayout(t *testing.T) {
	ptr := unsafe.Sizeof(uintptr(0))
	wantFE, wantSM := uintptr(32), uintptr(24)
	if ptr == 4 {
		wantFE, wantSM = 20, 12
	}
	var fe formatEtc
	if s := unsafe.Sizeof(fe); s != wantFE {
		t.Errorf("FORMATETC %d bytes, want %d", s, wantFE)
	}
	if o := unsafe.Offsetof(fe.ptd); o != ptr {
		t.Errorf("FORMATETC.ptd at %d, want %d", o, ptr)
	}
	if o := unsafe.Offsetof(fe.tymed); o != 2*ptr+8 {
		t.Errorf("FORMATETC.tymed at %d", o)
	}
	var sm stgMedium
	if s := unsafe.Sizeof(sm); s != wantSM {
		t.Errorf("STGMEDIUM %d bytes, want %d", s, wantSM)
	}
	if o := unsafe.Offsetof(sm.handle); o != ptr {
		t.Errorf("STGMEDIUM union at %d, want %d", o, ptr)
	}
	if s := unsafe.Sizeof(comGUID{}); s != 16 {
		t.Errorf("GUID %d bytes", s)
	}
	if dropTargetMethods != 7 || dropSourceMethods != 5 {
		t.Errorf("vtable sizes %d %d", dropTargetMethods, dropSourceMethods)
	}
	// IDataObject: IUnknown (3), GetData, GetDataHere, QueryGetData,
	// GetCanonicalFormatEtc, SetData.
	if dataObjGetData != 3 || dataObjQueryGetData != 5 || dataObjSetData != 7 || dataObjRelease != 2 {
		t.Error("IDataObject slots")
	}
	// The GUIDs' byte layout as in the SDK: {00000122-0000-0000-C000-000000000046}.
	b := (*[16]byte)(unsafe.Pointer(&iidIDropTarget))
	if want := [16]byte{0x22, 0x01, 0, 0, 0, 0, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46}; *b != want {
		t.Errorf("IID_IDropTarget bytes %x", *b)
	}
	if f := hglobalFormat(13); !reflect.DeepEqual(f, formatEtc{cfFormat: 13, aspect: 1, lindex: -1, tymed: 1}) {
		t.Errorf("hglobalFormat: %+v", f)
	}
}

func TestCString(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"abc\x00def", "abc"},
		{"abc", "abc"},
		{"\x00", ""},
		{"", ""},
	} {
		if got := string(cString([]byte(c.in))); got != c.want {
			t.Errorf("cString(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDropMemLen(t *testing.T) {
	if n, ok := dropMemLen(0); !ok || n != 0 {
		t.Errorf("0: %d, %v", n, ok)
	}
	if n, ok := dropMemLen(64 << 20); !ok || n != 64<<20 {
		t.Errorf("64 MiB: %d, %v", n, ok)
	}
	if _, ok := dropMemLen(64<<20 + 1); ok {
		t.Error("64 MiB + 1 accepted")
	}
	if _, ok := dropMemLen(^uintptr(0)); ok {
		t.Error("max uintptr accepted")
	}
}

func TestURIListPathsNUL(t *testing.T) {
	// The reviewer's case: one URI must not become two CF_HDROP names.
	list := "file:///C:/a%00C:/Windows/x\r\nfile:///C:/ok\r\n"
	if got := uriListPaths(list); !slices.Equal(got, []string{`C:\ok`}) {
		t.Errorf("got %q", got)
	}
}

// TestDropDecodedCap: maxDropMem bounds the decoded drop, not only the
// raw CF_HDROP (review 2, D1). Non-ASCII names grow about 4.5 times as
// percent-escaped file URIs, so a CF_HDROP well under the cap decodes
// past it and is refused.
func TestDropDecodedCap(t *testing.T) {
	name := `C:\` + strings.Repeat("日", 1<<15) // 64 KiB of UTF-16
	names := make([]string, 512)               // 32 MiB of CF_HDROP
	for i := range names {
		names[i] = name
	}
	raw := buildDropFiles(names)
	if len(raw) > maxDropMem {
		t.Fatalf("raw CF_HDROP %d bytes, want under the cap", len(raw))
	}
	got, err := parseDropFiles(raw, latin1Decode)
	if err != nil || len(got) != len(names) {
		t.Fatalf("parseDropFiles: %d names, %v", len(got), err)
	}
	if list, ok := dropFilesURIList(got); ok {
		t.Errorf("decoded list of %d bytes accepted", len(list))
	}
	if list, ok := dropFilesURIList(got[:2]); !ok || !strings.HasPrefix(list, "file:///C:/%E6%97%A5") {
		t.Errorf("small list refused or wrong: %v %.30q", ok, list)
	}
	if _, ok := dropText(strings.Repeat("x", maxDropMem+1)); ok {
		t.Error("text over the cap accepted")
	}
	if b, ok := dropText("hi"); !ok || string(b) != "hi" {
		t.Errorf("dropText: %q %v", b, ok)
	}
}

// The key state of an OLE drag gives the modifiers the drop carries.
func TestKeyStateMods(t *testing.T) {
	if got := keyStateMods(mkLButton | mkControl); got != ModCtrl {
		t.Errorf("Ctrl drag: %v", got)
	}
	if got := keyStateMods(mkLButton | mkMButton | mkRButton); got != 0 {
		t.Errorf("buttons alone: %v", got)
	}
	for _, m := range []Mods{0, ModShift, ModCtrl, ModAlt, ModShift | ModCtrl | ModAlt} {
		if got := keyStateMods(modsKeyState(m)); got != m {
			t.Errorf("%v: back %v", m, got)
		}
	}
}
