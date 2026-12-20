package window

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestCFHTML(t *testing.T) {
	frag := []byte("<b>héllo</b> & more")
	d := cfHTMLEncode(frag)
	got, ok := cfHTMLDecode(d)
	if !ok || !bytes.Equal(got, frag) {
		t.Fatalf("round trip %q %v\n%s", got, ok, d)
	}
	// Offsets point at the markers, as readers expect.
	if !bytes.Contains(d, []byte("<!--StartFragment-->"+string(frag)+"<!--EndFragment-->")) {
		t.Errorf("markers missing: %s", d)
	}
	// A browser's data: only StartHTML/EndHTML, NUL-terminated.
	doc := "<html>x</html>"
	hdr := fmt.Sprintf("Version:1.0\r\nStartHTML:%09d\r\nEndHTML:%09d\r\n", 53, 53+len(doc))
	if got, ok := cfHTMLDecode([]byte(hdr + doc + "\x00junk")); !ok || string(got) != doc {
		t.Errorf("StartHTML only: %q %v", got, ok)
	}
	for _, bad := range []string{"", "Version:0.9\r\n<p>", "StartFragment:10\r\nEndFragment:5\r\n<p>", "StartFragment:0\r\nEndFragment:999\r\n<p>", "StartFragment:-1\r\nEndFragment:2\r\n<"} {
		if _, ok := cfHTMLDecode([]byte(bad)); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	// Only the header's first maxCFHTMLHeader bytes are read: offsets
	// after a flood of other lines are not found.
	flood := bytes.Repeat([]byte("X-Pad:1\r\n"), 1<<20)
	late := append(slices.Clone(flood), "StartHTML:0\r\nEndHTML:5\r\n<p>"...)
	if _, ok := cfHTMLDecode(late); ok {
		t.Error("offsets found past the header limit")
	}
	early := append([]byte("StartHTML:0\r\nEndHTML:5\r\n"), flood...)
	if got, ok := cfHTMLDecode(early); !ok || string(got) != "Start" {
		t.Errorf("offsets before the padding: %q %v", got, ok)
	}
}

func TestURIListLines(t *testing.T) {
	if got := uriListLines([]byte("# comment\r\nfile:///a\r\n\r\nfile:///b\n")); !slices.Equal(got, []string{"file:///a", "file:///b"}) {
		t.Errorf("uri list %q", got)
	}
}

func TestDIB(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	src.SetNRGBA(2, 1, color.NRGBA{0, 0, 255, 128})
	d := dibV5Encode(src)
	got, ok := dibDecode(d)
	if !ok || !bytes.Equal(got.Pix, src.Pix) {
		t.Fatalf("V5 round trip %v\n got %v\nwant %v", ok, got, src.Pix)
	}
	// A 24-bit bottom-up BITMAPINFOHEADER, rows padded to 4 bytes.
	le := binary.LittleEndian
	h := make([]byte, 40)
	le.PutUint32(h, 40)
	le.PutUint32(h[4:], 1)
	le.PutUint32(h[8:], 2)
	le.PutUint16(h[12:], 1)
	le.PutUint16(h[14:], 24)
	px := []byte{0, 255, 0, 0 /* bottom row: green */, 255, 0, 0, 0 /* top row: blue */}
	img, ok := dibDecode(append(h, px...))
	if !ok || img.NRGBAAt(0, 0) != (color.NRGBA{0, 0, 255, 255}) || img.NRGBAAt(0, 1) != (color.NRGBA{0, 255, 0, 255}) {
		t.Errorf("24-bit: %v %v", img, ok)
	}
	// 32-bit BI_RGB with zero alpha: opaque.
	le.PutUint16(h[14:], 32)
	img, ok = dibDecode(append(h, 1, 2, 3, 0, 4, 5, 6, 0))
	if !ok || img.NRGBAAt(0, 0).A != 255 || img.NRGBAAt(0, 0).R != 6 {
		t.Errorf("32-bit zero alpha: %v %v", img, ok)
	}
	// Malformed: short data, huge sizes, 8-bit, odd masks.
	short := append(bytes.Clone(h), 1, 2, 3)
	huge := bytes.Clone(h)
	le.PutUint32(huge[4:], 0x7fffffff)
	le.PutUint32(huge[8:], 0x7fffffff)
	pal := bytes.Clone(h)
	le.PutUint16(pal[14:], 8)
	odd := bytes.Clone(d)
	le.PutUint32(odd[40:], 0x00ff00f0)
	for name, b := range map[string][]byte{"short": short, "huge": huge, "8-bit": pal, "odd mask": odd, "nothing": nil, "header only": h[:30]} {
		if _, ok := dibDecode(b); ok {
			t.Errorf("%s accepted", name)
		}
	}
}

func FuzzClipCodecs(f *testing.F) {
	f.Add(cfHTMLEncode([]byte("<p>x</p>")))
	f.Add(buildDropFiles([]string{`C:\a`}))
	f.Add(dibV5Encode(image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	f.Fuzz(func(t *testing.T, d []byte) {
		cfHTMLDecode(d)
		parseDropFiles(d, func(b []byte) string { return string(b) })
		dibDecode(d)
	})
}
