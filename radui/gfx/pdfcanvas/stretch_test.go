package pdfcanvas

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
)

// TestStretchedText draws text twice as wide: it stays text, in its place.
func TestStretchedText(t *testing.T) {
	fs, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	run := text.NewFace(14, fs.Mono...).Shape("wide", false)
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
	for _, k := range []float64{1, 2} {
		c.SetTransform(gfx.Scale(k, 1))
		if !c.DrawGlyphs(run, "wide", 20, 40*k, gfx.RGB(0, 0, 0)) {
			t.Fatal("not drawn as text")
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := rd.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	s, err := pg.Text()
	if err != nil || strings.Join(strings.Fields(s), " ") != "wide wide" {
		t.Errorf("the page's text is %q (%v)", s, err)
	}
	chars, err := pg.Chars()
	if err != nil || len(chars) != 8 {
		t.Fatalf("%d characters (%v)", len(chars), err)
	}
	for i, a := range chars[:4] {
		b := chars[i+4]
		if math.Abs(b.X0-2*a.X0) > 0.05 || math.Abs(b.X1-2*a.X1) > 0.05 || math.Abs((b.Y1-b.Y0)-(a.Y1-a.Y0)) > 0.05 {
			t.Errorf("%+v is not twice as wide as %+v", b, a)
		}
	}
}
