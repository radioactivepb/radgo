package pdfcanvas

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Text in an instance of a variable font, as all text on macOS is (#227),
// is embedded as text, not drawn as a shape for each letter, which made
// files hundreds of times larger.
func TestVariableFontSize(t *testing.T) {
	b, err := os.ReadFile("../../text/testdata/notosansmono-vf-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := text.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("Aa", 40)
	size := func(f *text.Font) int {
		var buf bytes.Buffer
		w := pdf.NewWriter(&buf, nil)
		d := NewDocument(w)
		for range 5 {
			c := d.NewCanvas(w.NewPage(pdf.A4), &Options{Resolution: 1})
			for y := range 50 {
				if !c.DrawGlyphs(text.NewFace(11, f).Shape(line, false), line, 20, 40+14*float64(y), gfx.RGB(0, 0, 0)) {
					t.Fatal("DrawGlyphs returned false")
				}
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if p := os.Getenv("RADUI_SNAP"); p != "" {
			if err := os.WriteFile(p+"/instance.pdf", buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return buf.Len()
	}
	plain, bold := size(f), size(f.Instance(map[string]float64{"wght": 700, "wdth": 80}))
	if bold > plain*3/2+1000 {
		t.Errorf("the PDF has %d bytes, with the font's default instance %d", bold, plain)
	}
}
