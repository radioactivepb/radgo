package pdfcanvas

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
)

// #267: a synthetic italic is embedded as the upright font and sheared
// about the baseline, not written upright.
func TestSyntheticItalic(t *testing.T) {
	home := t.TempDir()
	if err := testfont.Install(home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_DATA_HOME", "")
	cat := text.ScanFonts()
	up, err := cat.Family("Inter Gap Test", 400, false)
	if err != nil {
		t.Fatal(err)
	}
	it, err := cat.Family("Inter Gap Test", 400, true)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, &pdf.WriterOptions{NoCompress: true})
	d := NewDocument(w)
	r := text.NewRenderer()
	for _, f := range [][]*text.Font{up, it} {
		c := d.NewCanvas(w.NewPage(pdf.A4), &Options{Resolution: 1})
		face := text.NewFace(20, f...)
		l := text.LayoutRich([]text.Span{
			{Text: "Hello fjord", Style: text.Style{Face: face}},
			{Text: "2", Style: text.Style{Face: face, Position: text.Superscript}},
		}, text.Options{})
		r.DrawRich(c, l, 40, 100-l.Lines[0].Y, gfx.RGB(0, 0, 0))
	}
	if len(d.fonts) != 1 {
		t.Errorf("%d fonts embedded, want the two styles to share one", len(d.fonts))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	var pages [2]*pdf.Page
	var contents [2]string
	for i := range pages {
		if pages[i], err = rd.Page(i); err != nil {
			t.Fatal(err)
		}
		b, err := pages[i].Contents()
		if err != nil {
			t.Fatal(err)
		}
		contents[i] = string(b)
		s, err := pages[i].Text()
		if err != nil || strings.TrimSpace(s) != "Hello fjord2" {
			t.Errorf("page %d reads %q (%v)", i, s, err)
		}
	}
	// The baseline is at 100 from the top: x' = x + 0.2*(100-y). The
	// superscript has a baseline of its own, and an operator of its own.
	const shear = "1 0 -0.2 1 20 0 cm"
	if strings.Contains(contents[0], "-0.2 ") {
		t.Errorf("upright text is sheared:\n%s", contents[0])
	}
	if !strings.Contains(contents[1], shear) {
		t.Errorf("italic text is not sheared by %q:\n%s", shear, contents[1])
	}
	a, err := pages[0].Chars()
	if err != nil {
		t.Fatal(err)
	}
	b, err := pages[1].Chars()
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != len(b) {
		t.Fatalf("%d characters upright, %d italic", len(a), len(b))
	}
	// Every glyph, the raised one too, is sheared about its own origin, as
	// the Renderer draws it: all the boxes move alike.
	moved := (b[0].X0 - a[0].X0) / a[0].Size // the descent leans left
	for i := range a {
		if d := (b[i].X0 - a[i].X0) / a[i].Size; math.Abs(d-moved) > 0.003 {
			t.Errorf("character %d %q moved %v, the first %v", i, a[i].Text, d, moved)
		}
		if a[i].Text != b[i].Text || fmt.Sprintf("%.2f", a[i].BaselineY) != fmt.Sprintf("%.2f", b[i].BaselineY) {
			t.Errorf("character %d: %q at %v, italic %q at %v", i, a[i].Text, a[i].BaselineY, b[i].Text, b[i].BaselineY)
		}
	}
}
