package pdfcanvas

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Issue #301: the outline of a glyph drawn as a shape is in the file once,
// however often, in whatever colour and on whichever page it is drawn, and
// its uses take a few bytes each.
func TestGlyphOutlinesWrittenOnce(t *testing.T) {
	b, err := os.ReadFile("../../text/testdata/dejavu.ttf")
	if err != nil {
		t.Fatal(err)
	}
	f, err := text.ParseCollection(restrict(t, b), 0)
	if err != nil {
		t.Fatal(err)
	}
	const line = "the quick brown fox jumps over the lazy dog"
	draw := func(pages, lines int) []byte {
		var buf bytes.Buffer
		w := pdf.NewWriter(&buf, nil)
		d := NewDocument(w)
		face := text.NewFace(10, f)
		r := text.NewRenderer()
		for p := range pages {
			c := d.NewCanvas(w.NewPage(pdf.A4), &Options{Resolution: 1})
			c.SetAlpha(1 - float64(p)/10)
			for y := range lines {
				r.DrawString(c, face, line, 20, 40+14*float64(y), gfx.RGB(uint8(y), 0, 0))
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	forms := regexp.MustCompile(`/Subtype /Form\b`)
	one, many := draw(1, 1), draw(4, 50)
	distinct := map[rune]bool{}
	for _, r := range strings.ReplaceAll(line, " ", "") {
		distinct[r] = true
	}
	for _, file := range [][]byte{one, many} {
		if n := len(forms.FindAll(file, -1)); n != len(distinct) {
			t.Errorf("%d outlines in the file, want one for each of the %d letters", n, len(distinct))
		}
	}
	// 199 further lines of 35 outlines each.
	if perGlyph := float64(len(many)-len(one)) / float64(199*35); perGlyph > 12 {
		t.Errorf("each further glyph takes %.1f bytes (%d bytes for one line, %d for 200)", perGlyph, len(one), len(many))
	}
	r, err := pdf.Open(bytes.NewReader(many), int64(len(many)), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := r.Page(3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pg.Text()
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimSpace(strings.Repeat(line+"\n", 50)); strings.TrimSpace(got) != want {
		t.Errorf("page text %q", got)
	}
}
