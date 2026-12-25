package docx

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"testing"
)

// widest header picture in points, per header part
func hdrWidths(t *testing.T, data []byte) (out []int) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		if ok, _ := regexp.MatchString(`^word/header\d+\.xml$`, f.Name); !ok {
			continue
		}
		r, _ := f.Open()
		x, _ := io.ReadAll(r)
		if m := regexp.MustCompile(`<wp:extent cx="(\d+)"`).FindSubmatch(x); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			out = append(out, n/12700)
		}
	}
	return
}

// A header that a portrait section inherits from a landscape one fits both.
func TestSharedHeaderFitsAll(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	hdr := []Block{Para(Picture(png, "image/png", 640, 72, "banner"))}
	for _, first := range []bool{true, false} { // which section is landscape
		a, b := &Section{Page: PageSetup{Landscape: first}}, &Section{Page: PageSetup{Landscape: !first}}
		a.Header.Default, b.Header.Default = hdr, hdr
		p := Para(Run{Text: "one"})
		p.SectionEnd = a
		var buf bytes.Buffer
		if err := (&Document{Blocks: []Block{p, Para(Run{Text: "two"})}, Section: b}).Write(&buf); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint(hdrWidths(t, buf.Bytes())); got != "[468]" {
			t.Errorf("landscape first %v: header pictures %s pt wide, want [468]", first, got)
		}
	}
}

// The way a user gets there: a Word file whose second section has no
// headerReference, read, then written.
func TestSharedHeaderReadWrite(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	a, b := &Section{Page: PageSetup{Landscape: true}}, &Section{}
	a.Header.Default = []Block{Para(Picture(png, "image/png", 640, 72, "banner"))}
	b.Header.Default = a.Header.Default
	p := Para(Run{Text: "one"})
	p.SectionEnd = a
	var buf bytes.Buffer
	if err := (&Document{Blocks: []Block{p, Para(Run{Text: "two"})}, Section: b}).Write(&buf); err != nil {
		t.Fatal(err)
	}
	// make it Word's: 640 pt in the header, no reference in the last section
	z, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	var in bytes.Buffer
	zw := zip.NewWriter(&in)
	for _, f := range z.File {
		r, _ := f.Open()
		x, _ := io.ReadAll(r)
		if f.Name == "word/document.xml" {
			i := bytes.LastIndex(x, []byte("<w:sectPr>"))
			x = append(x[:i:i], regexp.MustCompile(`<w:headerReference[^>]*/>`).ReplaceAll(x[i:], nil)...)
		}
		x = regexp.MustCompile(`cx="\d+" cy="\d+"`).ReplaceAll(x, []byte(`cx="8128000" cy="914400"`))
		w, _ := zw.Create(f.Name)
		w.Write(x)
	}
	zw.Close()
	d, err := Read(bytes.NewReader(in.Bytes()), int64(in.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if err := d.Write(&buf); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(hdrWidths(t, buf.Bytes())); got != "[468]" {
		t.Errorf("read and written: header pictures %s pt wide, want [468]", got)
	}
}
