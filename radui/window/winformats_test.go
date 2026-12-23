package window

import (
	"bytes"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func latin1Text(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func TestFormatMime(t *testing.T) {
	for _, c := range []struct {
		id   uint16
		name string
		want string
	}{
		{cfUnicodeText, "", MimeText},
		{cfText, "", MimeText},
		{cfOEMText, "", ""},
		{cfHDrop, "", MimeURIList},
		{cfDIB, "", MimePNG},
		{cfDIBV5, "", MimePNG},
		{2, "", ""},  // CF_BITMAP
		{16, "", ""}, // CF_LOCALE
		{0xC001, fmtHTML, MimeHTML},
		{0xC002, fmtPNG, MimePNG},
		{0xC003, fmtRTF, mimeRTF},
		{0xC004, fmtURLW, MimeURIList},
		{0xC005, fmtURLA, MimeURIList},
		{0xC006, "application/x-thing", "application/x-thing"},
		{0xC007, "text/plain;charset=utf-8", ""},
		{0xC011, "text/plain", ""},
		{0xC008, "Shell IDList Array", ""},
		{0xC009, "FileGroupDescriptorW", ""},
		{0xC00A, "a/b/c", ""},
		{0xC00B, "/x", ""},
		{0xC00C, "x/", ""},
		{0xC00D, "text/a b", ""},
		{0xC012, "text/x; charset=utf-8", "text/x; charset=utf-8"},
		{0xC00E, "text/x\x00", ""},
		{0xC00F, "text/" + strings.Repeat("x", maxClipboardMime), ""},
		{0xC010, "", ""},
	} {
		got := formatMime(c.id, c.name)
		if c.want == MimeText && got == "text/plain;charset=utf-8" {
			continue
		}
		if got != c.want {
			t.Errorf("formatMime(%#x, %q) = %q, want %q", c.id, c.name, got, c.want)
		}
	}
}

func TestDropTypes(t *testing.T) {
	f := []winFmt{
		{id: 0xC001, name: fmtHTML},
		{id: cfUnicodeText},
		{id: cfText},
		{id: 0xC002, name: "Radui Private"},
		{id: cfHDrop},
		{id: 0xC004, name: fmtURLW},
		{id: 0xC003, name: fmtPNG},
		{id: cfDIBV5},
	}
	if got, want := dropTypes(f), []string{MimeURIList, MimeText, MimeHTML, MimePNG}; !slices.Equal(got, want) {
		t.Errorf("dropTypes = %q, want %q", got, want)
	}
	if got, want := offeredTypes(f), []string{MimeText, MimeHTML, MimeURIList, MimePNG}; !slices.Equal(got, want) {
		t.Errorf("offeredTypes = %q, want %q", got, want)
	}
	if got := dropTypes([]winFmt{{id: 2}, {id: 0xC000, name: "Private"}}); len(got) != 0 {
		t.Errorf("dropTypes of formats with no type = %q", got)
	}
}

// TestWinFormatRoundTrip writes each type as writeFormats does and
// reads every format back with decodeFormat, as the clipboard and a
// drop do.
func TestWinFormatRoundTrip(t *testing.T) {
	var pngBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	img.Pix[0], img.Pix[3] = 255, 255
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		MimeText:              []byte("héllo 😀"),
		MimeHTML:              []byte("<p>x &amp; y</p>"),
		MimeURIList:           []byte("file:///C:/a%20b/c.txt\r\nfile://srv/share/x%231.txt\r\n"),
		MimePNG:               pngBuf.Bytes(),
		mimeRTF:               []byte(`{\rtf1 x}`),
		"application/x-thing": {0, 1, 2, 0xff},
	}
	for m, d := range cases {
		out := writeFormats(m, d)
		if len(out) == 0 {
			t.Errorf("%s: no formats", m)
			continue
		}
		readable := readFormats(m)
		for _, fd := range out {
			if !slices.Contains(readable, fd.f) {
				t.Errorf("%s: written as %+v, which readFormats does not read", m, fd.f)
			}
			got, ok := decodeFormat(fd.f, fd.data, latin1Text)
			if !ok {
				t.Errorf("%s: %+v does not decode", m, fd.f)
				continue
			}
			want := d
			if fd.f.id == cfDIBV5 {
				// Decoded from the bitmap: same pixels, new PNG.
				a, err1 := png.Decode(bytes.NewReader(got))
				b, err2 := png.Decode(bytes.NewReader(d))
				if err1 != nil || err2 != nil || a.Bounds() != b.Bounds() {
					t.Errorf("%s: CF_DIBV5 round trip %v %v", m, err1, err2)
				}
				continue
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s: %+v gives %q, want %q", m, fd.f, got, want)
			}
		}
	}
	// Files go as CF_HDROP too, with the paths.
	out := writeFormats(MimeURIList, cases[MimeURIList])
	if len(out) != 2 || out[0].f.id != cfHDrop {
		t.Fatalf("uri-list formats %+v", out)
	}
	names, err := parseDropFiles(out[0].data, latin1Text)
	if err != nil || !slices.Equal(names, []string{`C:\a b\c.txt`, `\\srv\share\x#1.txt`}) {
		t.Errorf("CF_HDROP paths %q %v", names, err)
	}
	// A web link is no file: no CF_HDROP.
	if out := writeFormats(MimeURIList, []byte("https://example.com/\r\n")); len(out) != 1 || out[0].f.id == cfHDrop {
		t.Errorf("web link formats %+v", out)
	}
	// A broken PNG still goes as "PNG", with no bitmap.
	if out := writeFormats(MimePNG, []byte("not a png")); len(out) != 1 || out[0].f.name != fmtPNG {
		t.Errorf("broken PNG formats %+v", out)
	}
	// The clipboard takes any name an app gives, as before the table.
	if w := writeFormats("XML Spreadsheet", []byte("x")); len(w) != 1 || w[0].f.name != "XML Spreadsheet" {
		t.Errorf("a non-MIME name is written as %+v", w)
	}
	if r := readFormats("Csv"); len(r) != 1 || r[0].name != "Csv" {
		t.Errorf("a non-MIME name is read from %+v", r)
	}
	if writeFormats("", []byte("x")) != nil || readFormats("a\x00b") != nil {
		t.Error("an impossible name got formats")
	}
	// The table's own names get no raw copy: it would replace the
	// converted data under the same format.
	for _, n := range []string{fmtHTML, fmtPNG, fmtRTF, fmtURLW, fmtURLA} {
		if writeFormats(n, []byte("x")) != nil || readFormats(n) != nil {
			t.Errorf("%q got raw formats", n)
		}
	}
	if !mimeShaped("text/html; charset=utf-8") || mimeShaped("text /html") || mimeShaped("text/html;\x01") {
		t.Error("mimeShaped and parameters")
	}
}

func TestDecodeFormat(t *testing.T) {
	ansi := func(b []byte) string { return "A:" + latin1Text(b) }
	for _, c := range []struct {
		f    winFmt
		mem  []byte
		want string
		ok   bool
	}{
		{winFmt{id: cfText}, []byte("abc\x00junk"), "A:abc", true},
		{winFmt{id: cfUnicodeText}, utf16Bytes("hi"), "hi", true},
		{winFmt{name: fmtURLW}, utf16Bytes(" https://example.com/x "), "https://example.com/x\r\n", true},
		{winFmt{name: fmtURLW}, utf16Bytes("not a url"), "", false},
		{winFmt{name: fmtURLW}, utf16Bytes("https://e.com/a\nb"), "", false},
		{winFmt{name: fmtHTML}, []byte("no header"), "", false},
		{winFmt{name: fmtRTF}, []byte("{\\rtf1}\x00\x00\x00"), "{\\rtf1}", true},
		{winFmt{id: cfHDrop}, []byte{1, 2, 3}, "", false},
		{winFmt{id: cfDIB}, []byte("short"), "", false},
		{winFmt{name: MimeHTML}, []byte("<p>\x00pad"), "<p>", true},
		{winFmt{name: MimeURIList}, []byte("file:///C:/x\r\n\x00\x00"), "file:///C:/x\r\n", true},
		{winFmt{name: "text/x-moz-url"}, []byte("h\x00t\x00"), "h\x00t\x00", true},
		{winFmt{name: "application/x-a"}, []byte("raw\x00"), "raw\x00", true},
	} {
		got, ok := decodeFormat(c.f, c.mem, ansi)
		if ok != c.ok || string(got) != c.want {
			t.Errorf("decodeFormat(%+v, %q) = %q, %v; want %q, %v", c.f, c.mem, got, ok, c.want, c.ok)
		}
	}
	// The ANSI link form.
	if got, ok := decodeFormat(winFmt{name: fmtURLA}, []byte("https://e.com/\x00"), latin1Text); !ok || string(got) != "https://e.com/\r\n" {
		t.Errorf("UniformResourceLocator: %q %v", got, ok)
	}
	// The decoded data is a copy: changing the memory after does not
	// change it.
	mem := []byte("text/x")
	got, _ := decodeFormat(winFmt{name: "text/x-a"}, mem, latin1Text)
	mem[0] = 'X'
	if string(got) != "text/x" {
		t.Error("decodeFormat kept the memory")
	}
}

func TestDragRichTypes(t *testing.T) {
	got := dragRichTypes(map[string][]byte{
		MimeText: nil, "text/plain": nil, MimeURIList: nil, MimeHTML: nil, MimePNG: nil,
		mimeRTF: nil, "application/x-z": nil, "STRING": nil, "not mime": nil,
	})
	if want := []string{"application/x-z", MimePNG, MimeHTML, mimeRTF}; !slices.Equal(got, want) {
		t.Errorf("dragRichTypes = %q, want %q", got, want)
	}
}

func FuzzDecodeFormat(f *testing.F) {
	f.Add(uint16(cfHDrop), "", buildDropFiles([]string{`C:\a`}))
	f.Add(uint16(0), fmtHTML, cfHTMLEncode([]byte("<p>x</p>")))
	f.Add(uint16(cfDIBV5), "", dibV5Encode(image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	f.Add(uint16(0), fmtURLW, utf16Bytes("https://e.com/"))
	f.Fuzz(func(t *testing.T, id uint16, name string, mem []byte) {
		decodeFormat(winFmt{id: id, name: name}, mem, latin1Text)
		formatMime(id, name)
	})
}

// TestPNGCapped: a DIB decodes to a PNG no longer than the drop bound
// (bug hunt 0.3 phase 3, D-1). Noisy pixels make the PNG a little longer
// than the DIB, so a DIB just under maxDropMem decoded past it before.
// The bound is the encoder's argument, so a small image shows it.
func TestPNGCapped(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	x := uint32(1)
	for i := range img.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = byte(x)
	}
	dib := dibV5Encode(img)
	full, ok := pngCapped(img, len(dib)*2)
	if !ok {
		t.Fatal("PNG refused under a generous bound")
	}
	if got, ok := pngCapped(img, len(full)); !ok || !bytes.Equal(got, full) {
		t.Errorf("PNG of exactly the bound: %v, %d bytes", ok, len(got))
	}
	if got, ok := pngCapped(img, len(full)-1); ok {
		t.Errorf("PNG one byte over the bound accepted (%d bytes)", len(got))
	}
	// decodeFormat uses it: the DIB still round-trips as a PNG.
	got, ok := decodeFormat(winFmt{id: cfDIBV5}, dib, latin1Text)
	if !ok || !bytes.Equal(got, full) {
		t.Fatalf("decodeFormat(CF_DIBV5): %v, %d bytes, want %d", ok, len(got), len(full))
	}
	back, err := png.Decode(bytes.NewReader(got))
	if err != nil || back.Bounds() != img.Bounds() {
		t.Errorf("PNG does not decode: %v", err)
	}
}
