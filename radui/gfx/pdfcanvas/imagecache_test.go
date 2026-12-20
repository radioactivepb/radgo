package pdfcanvas

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// rgbImages returns the decoded pixels of every RGB image object in the
// PDF in data, in object order.
func rgbImages(t *testing.T, data []byte) [][]byte {
	t.Helper()
	rd, err := pdf.Open(bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for _, n := range rd.Objects() {
		s, ok := rd.Object(pdf.Ref{Num: n}).(*pdf.Stream)
		if !ok || s.Dict["Subtype"] != pdf.Name("Image") || s.Dict["ColorSpace"] != pdf.Name("DeviceRGB") {
			continue
		}
		pix, err := rd.ReadStream(s)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, pix)
	}
	return out
}

// draw draws each surface on a page of its own and returns the PDF.
func draw(t *testing.T, srcs ...func() *gfx.Surface) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	doc := NewDocument(w)
	for _, src := range srcs {
		c := doc.NewCanvas(w.NewPage(pdf.A4), nil)
		c.DrawImage(src(), gfx.Rect{W: 20, H: 20})
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func solidSurface(w, h int, c gfx.Color) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	s.Clear(c)
	return s
}

// A surface changed between two DrawImage calls is embedded again with
// its new pixels, not printed with the old ones (issue #16).
func TestDrawImageChangedSurface(t *testing.T) {
	s := solidSurface(2, 2, gfx.RGB(255, 0, 0))
	imgs := rgbImages(t, draw(t,
		func() *gfx.Surface { return s },
		func() *gfx.Surface { s.Clear(gfx.RGB(0, 0, 255)); return s },
	))
	if len(imgs) != 2 {
		t.Fatalf("%d images, want 2", len(imgs))
	}
	if !bytes.HasPrefix(imgs[0], []byte{255, 0, 0}) || !bytes.HasPrefix(imgs[1], []byte{0, 0, 255}) {
		t.Errorf("images start %v and %v, want red then blue", imgs[0][:3], imgs[1][:3])
	}
}

// Equal pixels from different surfaces are embedded once; the same
// pixels at another size are a different image.
func TestDrawImageEqualSurfaces(t *testing.T) {
	red := gfx.RGB(255, 0, 0)
	imgs := rgbImages(t, draw(t,
		func() *gfx.Surface { return solidSurface(2, 2, red) },
		func() *gfx.Surface { return solidSurface(2, 2, red) },
	))
	if len(imgs) != 1 {
		t.Errorf("%d images for two equal surfaces, want 1", len(imgs))
	}
	imgs = rgbImages(t, draw(t,
		func() *gfx.Surface { return solidSurface(2, 2, red) },
		func() *gfx.Surface { return solidSurface(1, 4, red) },
	))
	if len(imgs) != 2 {
		t.Errorf("%d images for 2x2 and 1x4, want 2", len(imgs))
	}
}

// Stride padding is not content: a surface with a wider Stride and
// junk in the padding keys like its tight copy.
func TestImageKeyIgnoresStridePadding(t *testing.T) {
	tight := solidSurface(2, 2, gfx.RGB(10, 20, 30))
	wide := &gfx.Surface{W: 2, H: 2, Stride: 12, Pix: make([]byte, 24)}
	for y := 0; y < 2; y++ {
		copy(wide.Pix[y*12:], tight.Pix[y*tight.Stride:y*tight.Stride+8])
		copy(wide.Pix[y*12+8:], []byte{1, 2, 3, 4})
	}
	a, okA := keyOf(tight)
	b, okB := keyOf(wide)
	if !okA || !okB || a != b {
		t.Errorf("keys differ: %v %v %x %x", okA, okB, a.sum, b.sum)
	}
	if _, ok := keyOf(&gfx.Surface{W: 2, H: 2, Stride: 8, Pix: make([]byte, 15)}); ok {
		t.Error("short Pix keyed")
	}
}

// BenchmarkImageKey measures the content hash DrawImage pays per call
// for a 1000x1000 surface (4 MB).
func BenchmarkImageKey(b *testing.B) {
	s := solidSurface(1000, 1000, gfx.RGB(1, 2, 3))
	b.SetBytes(int64(len(s.Pix)))
	for b.Loop() {
		keyOf(s)
	}
}
