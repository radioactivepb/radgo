package pdfcanvas

import (
	"bytes"
	"os"
	"sort"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Issue #320: doc/pdf cannot embed CFF2 (variable) fonts, such as
// Fedora's Noto Sans CJK (NotoSansCJK-VF.otf.ttc), the default CJK
// fallback there. pdfcanvas drew their glyphs as bitmaps with no text, so
// a PDF export lost copy, search and screen-reader text for every CJK
// character. Such glyphs are now vector paths under an invisible text
// layer. The fonts are text/testdata's: DejaVu Sans (Latin, Hebrew) and
// cjk-vf.ttc, a CFF2 variable font made for tests that maps U+65E5 and
// stands in for Noto Sans CJK, so no system font is needed.
func TestDrawGlyphsCFF2Fallback(t *testing.T) {
	read := func(name string) []byte {
		b, err := os.ReadFile("../../text/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	latin, err := text.Parse(read("dejavu.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	cjk, err := text.ParseCollection(read("cjk-vf.ttc"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !cjk.Sfnt().HasTable("CFF2") {
		t.Fatal("cjk-vf.ttc font 0 has no CFF2 table")
	}
	for _, tc := range []struct {
		name, src string
		fonts     []*text.Font
		rtl       bool
	}{
		{"latin-then-cjk", "abc日", []*text.Font{latin, cjk}, false},
		{"cjk-in-middle", "ab日日cd", []*text.Font{latin, cjk}, false},
		{"rtl-hebrew-cjk", "אבג日דהו", []*text.Font{latin, cjk}, true},
		{"cjk-only", "日日", []*text.Font{cjk}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := text.NewFace(20, tc.fonts...).Shape(tc.src, tc.rtl)
			var xs []float64 // pen positions of the CFF2 glyphs
			for _, g := range run.Glyphs {
				if g.Font == cjk {
					if g.ID == 0 {
						t.Fatal("U+65E5 shaped to .notdef")
					}
					xs = append(xs, 20+g.X)
				}
			}
			if len(xs) == 0 {
				t.Fatalf("no glyph of %q from the CFF2 font", tc.src)
			}
			var buf bytes.Buffer
			w := pdf.NewWriter(&buf, &pdf.WriterOptions{NoCompress: true})
			c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), &Options{Resolution: 1})
			if !c.DrawGlyphs(run, tc.src, 20, 40, gfx.RGB(0, 0, 0)) {
				t.Fatal("DrawGlyphs returned false")
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			// Drawn as vector paths, not as glyph bitmaps.
			if bytes.Contains(buf.Bytes(), []byte("/Image")) {
				t.Error("the PDF holds an image: CFF2 glyphs were rasterized")
			}
			rd, err := pdf.Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
			if err != nil {
				t.Fatal(err)
			}
			pg, err := rd.Page(0)
			if err != nil {
				t.Fatal(err)
			}
			content, err := pg.Contents()
			if err != nil {
				t.Fatal(err)
			}
			// Each CFF2 glyph places its outline, which is in the file
			// once; U+65E5 in the test font is two boxes, two closed
			// subpaths.
			if n := bytes.Count(content, []byte(" Do\n")); n < len(xs) {
				t.Errorf("content places %d outlines for %d CFF2 glyphs:\n%s", n, len(xs), content)
			}
			if n := bytes.Count(buf.Bytes(), []byte("\nh\n")); n < 2 {
				t.Errorf("the file closes %d subpaths, want at least 2", n)
			}
			chars, err := pg.Chars()
			if err != nil {
				t.Fatal(err)
			}
			var got strings.Builder
			var at []float64
			for _, ch := range chars {
				if strings.TrimSpace(ch.Text) == "" {
					continue
				}
				got.WriteString(ch.Text)
				if ch.Text == "日" {
					at = append(at, ch.X0)
				}
			}
			for _, r := range tc.src {
				if want, n := strings.Count(tc.src, string(r)), strings.Count(got.String(), string(r)); n != want {
					t.Errorf("%q appears %d times in page text %q, want %d", r, n, got.String(), want)
				}
			}
			// The text sits where its glyph is drawn, so selecting the
			// glyph selects its text.
			if len(at) != len(xs) {
				t.Fatalf("%d characters U+65E5 in the page text, %d glyphs drawn", len(at), len(xs))
			}
			sort.Float64s(xs)
			sort.Float64s(at)
			for i := range at {
				if d := at[i] - xs[i]; d < -0.5 || d > 0.5 {
					t.Errorf("text of CFF2 glyph %d at x %.2f, glyph drawn at %.2f", i, at[i], xs[i])
				}
			}
		})
	}
}
