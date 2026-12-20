package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radlib-go/v2/font/shape"
)

// systemFont loads a font file the tests use when it is installed.
func systemFont(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("font not installed: %s", path)
	}
	return b
}

const (
	dejaVu  = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	inter   = "/usr/share/fonts/opentype/inter/Inter-Regular.otf"
	unifont = "/usr/share/fonts/opentype/unifont/unifont_jp.otf"
)

// writeSample writes a document that uses every writer feature.
func writeSample(t *testing.T, opt *WriterOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf, opt)
	helv := w.StandardFont(Helvetica)
	times := w.StandardFont(TimesBold)

	p1 := w.NewPage(A4)
	p1.Text(helv, 24, 72, 100, "Hello, PDF writer")
	p1.Text(times, 12, 72, 130, "Caf\u00e9 \u2013 na\u00efve \u201cquotes\u201d \u20ac5")
	p1.SetFillColor(color.RGBA{200, 30, 30, 255})
	p1.Rect(72, 150, 100, 50)
	p1.Fill()
	p1.SetFillColor(color.NRGBA{0, 0, 255, 128})
	p1.Ellipse(150, 175, 40, 30)
	p1.Fill()
	p1.SetStrokeColor(color.Black)
	p1.SetLineWidth(2)
	p1.SetDash(0, 4, 2)
	p1.RoundedRect(72, 220, 200, 60, 10)
	p1.Stroke()
	p1.Link(72, 80, 200, 26, "https://example.com/")

	if b, err := os.ReadFile(dejaVu); err == nil {
		f, err := w.LoadFont(b)
		if err != nil {
			t.Fatal(err)
		}
		p1.Text(f, 14, 72, 320, "DejaVu: \u03b1\u03b2\u03b3 \u0416\u0438\u0437\u043d\u044c AVATAR")
	}
	if b, err := os.ReadFile(inter); err == nil {
		f, err := w.LoadFont(b)
		if err != nil {
			t.Fatal(err)
		}
		p1.Text(f, 14, 72, 345, "Inter CFF office")
		sf, _ := sfnt.Parse(b)
		s := "Shaped office fit"
		p1.Glyphs(f, 14, 72, 370, ShapedGlyphs(s, shape.ShapeString(shape.NewFont(sf), s, nil)))
	}
	if b, err := os.ReadFile(unifont); err == nil {
		f, err := w.LoadFont(b)
		if err != nil {
			t.Fatal(err)
		}
		p1.Text(f, 16, 72, 395, "\u65e5\u672c\u8a9e\u306e\u30c6\u30ad\u30b9\u30c8")
	}

	// A raw RGBA image with transparency and a JPEG.
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.NRGBA{uint8(x * 4), uint8(y * 8), 128, uint8(255 - x*2)})
		}
	}
	im, err := w.Image(img)
	if err != nil {
		t.Fatal(err)
	}
	p1.DrawImage(im, 300, 150, 128, 64)
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, &jpeg.Options{Quality: 90})
	jm, err := w.JPEG(jb.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p1.DrawImage(jm, 300, 230, 128, 64)

	p2 := w.NewPage(Letter.Landscape())
	p2.Text(helv, 18, 72, 72, "Second page")
	p2.LinkTo(72, 50, 150, 30, Dest{Page: p1, Y: 100})
	p1.LinkTo(72, 420, 100, 20, Dest{Page: p2})
	p3 := w.NewPage(A5)
	p3.Save()
	p3.Translate(100, 100)
	p3.Rotate(0.3)
	p3.Text(helv, 12, 0, 0, "Rotated")
	p3.Restore()

	ch := w.AddOutline("Chapter 1", Dest{Page: p1})
	ch.Add("Section 1.1", Dest{Page: p1, Y: 300})
	c2 := w.AddOutline("Chapter 2 \u2013 \u00fcber", Dest{Page: p2, Y: 72})
	c2.Closed = true
	c2.Add("Hidden", Dest{Page: p3})
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func openBytes(t *testing.T, b []byte) *Reader {
	t.Helper()
	r, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Repaired() {
		t.Error("reader had to repair the file")
	}
	return r
}

func TestWriterRoundTrip(t *testing.T) {
	data := writeSample(t, &WriterOptions{Info: Info{Title: "T\u00edtulo", Author: "Someone"}})
	if out := os.Getenv("PDF_WRITER_OUT"); out != "" {
		os.WriteFile(out, data, 0o644)
	}
	r := openBytes(t, data)
	if n := r.NumPages(); n != 3 {
		t.Fatalf("pages = %d", n)
	}
	if got := TextString(r.Info()["Title"]); got != "T\u00edtulo" {
		t.Errorf("title = %q", got)
	}
	txt, err := r.Text()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Hello, PDF writer", "Caf\u00e9 \u2013 na\u00efve \u201cquotes\u201d \u20ac5", "Second page", "Rotated"}
	if _, err := os.Stat(dejaVu); err == nil {
		want = append(want, "\u03b1\u03b2\u03b3 \u0416\u0438\u0437\u043d\u044c AVATAR")
	}
	if _, err := os.Stat(inter); err == nil {
		want = append(want, "Inter CFF office", "Shaped office fit")
	}
	if _, err := os.Stat(unifont); err == nil {
		want = append(want, "\u65e5\u672c\u8a9e\u306e\u30c6\u30ad\u30b9\u30c8")
	}
	for _, s := range want {
		if !strings.Contains(txt, s) {
			t.Errorf("text lacks %q:\n%s", s, txt)
		}
	}
}

// imageXObject returns a page's image XObject by resource name.
func imageXObject(t *testing.T, r *Reader, p *Page, name Name) *Stream {
	t.Helper()
	xo, _ := r.Resolve(p.Resources["XObject"]).(Dict)
	s, ok := r.Resolve(xo[name]).(*Stream)
	if !ok {
		t.Fatalf("no image %s", name)
	}
	return s
}

func TestWriterImagePixels(t *testing.T) {
	rgba := image.NewNRGBA(image.Rect(3, 5, 3+37, 5+23)) // odd size, offset bounds
	gray := image.NewGray(image.Rect(0, 0, 19, 7))
	for y := 0; y < 23; y++ {
		for x := 0; x < 37; x++ {
			rgba.Set(3+x, 5+y, color.NRGBA{uint8(x * 7), uint8(y * 11), uint8(x * y), uint8(255 - x - y)})
		}
	}
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 13)
	}
	opaque := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xFF
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	p := w.NewPage(A4)
	for i, img := range []image.Image{rgba, gray, opaque} {
		m, err := w.Image(img)
		if err != nil {
			t.Fatal(err)
		}
		if m.Width() != img.Bounds().Dx() || m.Height() != img.Bounds().Dy() {
			t.Errorf("image %d size %dx%d", i, m.Width(), m.Height())
		}
		p.DrawImage(m, 10, float64(10+50*i), 40, 40)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := openBytes(t, buf.Bytes())
	pg, _ := r.Page(0)

	s := imageXObject(t, r, pg, "Im1")
	pix, err := r.ReadStream(s)
	if err != nil {
		t.Fatal(err)
	}
	smask, ok := r.Resolve(s.Dict["SMask"]).(*Stream)
	if !ok {
		t.Fatal("transparent image has no SMask")
	}
	alpha, err := r.ReadStream(smask)
	if err != nil {
		t.Fatal(err)
	}
	if len(pix) != 37*23*3 || len(alpha) != 37*23 {
		t.Fatalf("decoded %d and %d bytes", len(pix), len(alpha))
	}
	for y := 0; y < 23; y++ {
		for x := 0; x < 37; x++ {
			c := rgba.NRGBAAt(3+x, 5+y)
			i := y*37 + x
			if pix[3*i] != c.R || pix[3*i+1] != c.G || pix[3*i+2] != c.B || alpha[i] != c.A {
				t.Fatalf("pixel %d,%d: %v %v, want %v", x, y, pix[3*i:3*i+3], alpha[i], c)
			}
		}
	}

	s = imageXObject(t, r, pg, "Im2")
	if s.Dict["ColorSpace"] != Name("DeviceGray") {
		t.Errorf("gray image color space %v", s.Dict["ColorSpace"])
	}
	pix, err = r.ReadStream(s)
	if err != nil || !bytes.Equal(pix, gray.Pix) {
		t.Errorf("gray pixels differ (%v)", err)
	}
	if s = imageXObject(t, r, pg, "Im3"); s.Dict["SMask"] != nil {
		t.Error("opaque image has an SMask")
	}
}

func TestWriterJPEG(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 16, 8), image.YCbCrSubsampleRatio420)
	var jb bytes.Buffer
	jpeg.Encode(&jb, img, nil)
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	m, err := w.JPEG(jb.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	w.NewPage(A4).DrawImage(m, 0, 0, 16, 8)
	if _, err := w.JPEG([]byte("not a jpeg")); err == nil {
		t.Error("JPEG accepted garbage")
	}
	w.Close()
	r := openBytes(t, buf.Bytes())
	pg, _ := r.Page(0)
	s := imageXObject(t, r, pg, "Im1")
	raw, _ := r.RawStream(s)
	if !bytes.Equal(raw, jb.Bytes()) || s.Dict["Filter"] != Name("DCTDecode") || s.Dict["ColorSpace"] != Name("DeviceRGB") {
		t.Errorf("JPEG not stored as is: %v", s.Dict)
	}
}

func TestWriterStructure(t *testing.T) {
	data := writeSample(t, nil)
	r := openBytes(t, data)
	cat := r.Catalog()
	if cat["PageMode"] != Name("UseOutlines") {
		t.Error("no PageMode /UseOutlines")
	}
	root, _ := r.Resolve(cat["Outlines"]).(Dict)
	if fmt.Sprint(root["Count"]) != "3" { // Chapter 1, Section 1.1, Chapter 2 (closed)
		t.Errorf("outline count %v", root["Count"])
	}
	first, _ := r.Resolve(root["First"]).(Dict)
	second, _ := r.Resolve(first["Next"]).(Dict)
	if TextString(first["Title"]) != "Chapter 1" || TextString(second["Title"]) != "Chapter 2 \u2013 \u00fcber" || fmt.Sprint(second["Count"]) != "-1" {
		t.Errorf("outline entries %v / %v", first, second)
	}
	var links []int
	for _, p := range r.Pages() {
		annots, _ := r.Resolve(p.Dict["Annots"]).(Array)
		links = append(links, len(annots))
	}
	if !reflect.DeepEqual(links, []int{2, 1, 0}) {
		t.Errorf("links per page %v", links)
	}
	// Alpha uses an ExtGState.
	pg, _ := r.Page(0)
	if gs, _ := r.Resolve(pg.Resources["ExtGState"]).(Dict); len(gs) == 0 {
		t.Error("no ExtGState for alpha")
	}
}

func TestWriterFinish(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	f := w.StandardFont(Courier)
	p1 := w.NewPage(A5)
	p1.Save() // left open on purpose
	p1.Text(f, 10, 20, 20, "first")
	p1.Finish()
	p1.Text(f, 10, 20, 40, "ignored")
	p2 := w.NewPage(A5)
	p2.Text(f, 10, 20, 20, "second")
	p1.LinkTo(0, 0, 10, 10, Dest{Page: p2}) // links still work after Finish
	if p2.PageIndex() != 1 || w.PageCount() != 2 {
		t.Error("page index or count")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != ErrClosed {
		t.Errorf("second Close: %v", err)
	}
	r := openBytes(t, buf.Bytes())
	txt, _ := r.Text()
	if !strings.Contains(txt, "first") || strings.Contains(txt, "ignored") || !strings.Contains(txt, "second") {
		t.Errorf("text %q", txt)
	}
	pg, _ := r.Page(0)
	c, _ := pg.Contents()
	if bytes.Count(c, []byte("q")) > bytes.Count(c, []byte("Q")) {
		t.Errorf("unbalanced q/Q: %s", c)
	}
	if annots, _ := r.Resolve(pg.Dict["Annots"]).(Array); len(annots) != 1 {
		t.Error("link on finished page lost")
	}
}

func TestWriterEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := NewWriter(&buf, nil).Close(); err != nil {
		t.Fatal(err)
	}
	if r := openBytes(t, buf.Bytes()); r.NumPages() != 1 {
		t.Error("an empty document should get one blank page")
	}
}

// TestWriterPoppler checks the sample with poppler when it is installed:
// pdftotext must find the text, and pdffonts must see the embedded
// subsets with ToUnicode maps.
func TestWriterPoppler(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("poppler-utils not installed")
	}
	path := filepath.Join(t.TempDir(), "sample.pdf")
	os.WriteFile(path, writeSample(t, nil), 0o644)
	// -enc UTF-8: on Windows pdftotext otherwise writes the console code page.
	out, err := exec.Command("pdftotext", "-enc", "UTF-8", path, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("pdftotext: %v\n%s", err, out)
	}
	for _, s := range []string{"Hello, PDF writer", "Caf\u00e9 \u2013 na\u00efve", "Second page"} {
		if !bytes.Contains(out, []byte(s)) {
			t.Errorf("pdftotext lacks %q:\n%s", s, out)
		}
	}
	if _, err := os.Stat(dejaVu); err == nil && !bytes.Contains(out, []byte("\u0416\u0438\u0437\u043d\u044c")) {
		t.Errorf("pdftotext lacks the Cyrillic text:\n%s", out)
	}
	if _, err := exec.LookPath("pdffonts"); err != nil {
		t.Skip("pdffonts not installed (some poppler builds ship only pdftotext)")
	}
	fonts, err := exec.Command("pdffonts", path).CombinedOutput()
	if err != nil {
		t.Fatalf("pdffonts: %v\n%s", err, fonts)
	}
	for _, line := range strings.Split(string(fonts), "\n") {
		if strings.Contains(line, "Identity-H") && !strings.Contains(line, "yes yes yes") {
			t.Errorf("embedded font not a subset with ToUnicode: %s", line)
		}
	}
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm not installed")
	}
	if err := exec.Command("pdftoppm", "-r", "20", "-png", path, filepath.Join(t.TempDir(), "p")).Run(); err != nil {
		t.Errorf("pdftoppm: %v", err)
	}
}

// FuzzWriterText draws arbitrary text with standard and embedded fonts;
// the result must read back without repair.
func FuzzWriterText(f *testing.F) {
	f.Add("Hello \u00e9\u20ac", 12.5, -3.0)
	f.Add("\u65e5\u672c\x00\xff(\\)", 0.0, 1e9)
	ttf, _ := os.ReadFile("../../font/sfnt/testdata/dejavu-kern.ttf")
	f.Fuzz(func(t *testing.T, s string, size, x float64) {
		var buf bytes.Buffer
		w := NewWriter(&buf, &WriterOptions{Info: Info{Title: s}})
		p := w.NewPage(A4)
		p.Text(w.StandardFont(Helvetica), size, x, 100, s)
		if ttf != nil {
			fnt, err := w.LoadFont(ttf)
			if err != nil {
				t.Fatal(err)
			}
			p.Text(fnt, size, x, 200, s)
		}
		w.AddOutline(s, Dest{Page: p, Y: x})
		p.Link(x, x, size, size, s)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		r, err := Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Repaired() || r.NumPages() != 1 {
			t.Fatalf("repaired %v, pages %d", r.Repaired(), r.NumPages())
		}
		if _, err := r.Text(); err != nil {
			t.Fatal(err)
		}
	})
}

// TestWriterMissingGlyphs checks that characters a font lacks still copy
// as themselves: each gets its own code mapped to .notdef.
func TestWriterMissingGlyphs(t *testing.T) {
	for _, path := range []string{"../../font/sfnt/testdata/dejavu-subset.ttf", "../../font/sfnt/testdata/inter-subset.otf"} {
		data := mustReadFile(t, path)
		var buf bytes.Buffer
		w := NewWriter(&buf, nil)
		f, err := w.LoadFont(data)
		if err != nil {
			t.Fatal(err)
		}
		const s = "is: x; is: y"
		w.NewPage(A4).Text(f, 14, 10, 100, s)
		w.Close()
		r := openBytes(t, buf.Bytes())
		if txt, _ := r.Text(); strings.TrimSpace(txt) != s {
			t.Errorf("%s: text %q", path, txt)
		}
		if _, err := exec.LookPath("pdftotext"); err == nil {
			p := filepath.Join(t.TempDir(), "m.pdf")
			os.WriteFile(p, buf.Bytes(), 0o644)
			out, _ := exec.Command("pdftotext", p, "-").Output()
			if strings.TrimSpace(string(out)) != s {
				t.Errorf("%s: pdftotext %q", path, out)
			}
		}
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
