package pdfcanvas

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Font-dependent tests use the fonts installed on the machine. When a
// font they need is missing (no system fonts at all, or no fallback
// font that splits a mixed-script run) they skip, so a bare CI image
// still passes. Set RADUI_REQUIRE_FONTS to a true value (strconv.ParseBool:
// 1, t, true, ...) on machines that are meant to have the fonts, and
// those tests fail instead, naming the missing font:
//
//	RADUI_REQUIRE_FONTS=1 go test ./gfx/pdfcanvas/

// needFont skips t because the font described by format and args is
// missing, or fails it when RADUI_REQUIRE_FONTS is true.
func needFont(t *testing.T, format string, args ...any) {
	t.Helper()
	msg := "missing font: " + fmt.Sprintf(format, args...)
	if requireFonts() {
		t.Fatalf("%s (RADUI_REQUIRE_FONTS is set)", msg)
	}
	t.Skip(msg)
}

// requireFonts reports whether RADUI_REQUIRE_FONTS is set to a true
// value. Unset or unparsable values mean false.
func requireFonts() bool {
	v, err := strconv.ParseBool(os.Getenv("RADUI_REQUIRE_FONTS"))
	return err == nil && v
}

// TestDrawGlyphsMixedFontText draws runs that need fallback fonts, mixed
// with the primary font or not, and checks the page text holds each
// character once: the text of one font's glyphs must not repeat in
// another's.
func TestDrawGlyphsMixedFontText(t *testing.T) {
	fonts, err := text.SystemFonts(400)
	if err != nil || len(fonts) == 0 {
		needFont(t, "no system fonts (err %v)", err)
	}
	face := text.NewFace(14, fonts...)
	for _, tc := range []struct {
		name, src string
		rtl       bool
	}{
		{"latin-then-cjk", "abc日本", false},
		{"cjk-in-middle", "ab日本cd", false},
		{"rtl-hebrew-cjk", "אבג日本דהו", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := face.Shape(tc.src, tc.rtl)
			// One fallback font may draw the whole run, as on macOS,
			// where the primary Helvetica Neue has neither Hebrew nor
			// CJK and Arial Unicode MS has both (#325). The text check
			// holds for that run too; only a run all in the primary
			// font tests nothing here.
			if !mixedFonts(run) && run.Glyphs[0].Font == fonts[0] {
				needFont(t, "no fallback font for %q: the primary font draws the whole run", tc.src)
			}
			var buf bytes.Buffer
			w := pdf.NewWriter(&buf, nil)
			c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
			if !c.DrawGlyphs(run, tc.src, 20, 40, gfx.RGB(0, 0, 0)) {
				t.Fatal("DrawGlyphs returned false")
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
			txt, err := pg.Text()
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Map(func(r rune) rune {
				if unicode.IsSpace(r) {
					return -1
				}
				return r
			}, txt)
			for _, r := range tc.src {
				if n := strings.Count(got, string(r)); n != 1 {
					t.Errorf("%q appears %d times in page text %q", r, n, txt)
				}
			}
			if n, want := len([]rune(got)), len([]rune(tc.src)); n != want {
				t.Errorf("page text %q has %d characters, want %d", txt, n, want)
			}
		})
	}
}

func mixedFonts(run text.Run) bool {
	for _, g := range run.Glyphs {
		if g.Font != run.Glyphs[0].Font {
			return true
		}
	}
	return false
}

// TestGlyphTextsPieces splits synthetic runs into font pieces the way
// DrawGlyphs does and checks the pieces' texts: each piece gets the
// text of its own clusters, and together they hold every source byte
// exactly once, for left-to-right, right-to-left and interleaved runs
// whose clusters are out of order across fonts.
func TestGlyphTextsPieces(t *testing.T) {
	const A, B = 1, 2
	glyphs := func(cl ...int) []text.Glyph {
		gs := make([]text.Glyph, len(cl))
		for i, c := range cl {
			gs[i].Cluster = c
		}
		return gs
	}
	for _, tc := range []struct {
		name  string
		src   string
		run   text.Run
		fonts []int // font of each glyph; a piece is a maximal same-font stretch
		want  []string
	}{
		{"ltr", "abcXYdef", text.Run{Glyphs: glyphs(0, 1, 2, 3, 4, 5, 6, 7), End: 8},
			[]int{A, A, A, B, B, A, A, A}, []string{"abc", "XY", "def"}},
		{"rtl", "abcXYdef", text.Run{Glyphs: glyphs(7, 6, 5, 4, 3, 2, 1, 0), End: 8, RTL: true},
			[]int{A, A, A, B, B, A, A, A}, []string{"fed", "YX", "cba"}},
		{"offset", "..abXc", text.Run{Glyphs: glyphs(2, 3, 4, 5), Start: 2, End: 6},
			[]int{A, A, B, A}, []string{"ab", "X", "c"}},
		{"end-unknown", "abXc", text.Run{Glyphs: glyphs(0, 1, 2, 3)},
			[]int{A, A, B, A}, []string{"ab", "X", "c"}},
		{"ligature", "affix", text.Run{Glyphs: glyphs(0, 1, 4), End: 5},
			[]int{A, B, A}, []string{"a", "ffi", "x"}},
		// The reviewer's case: clusters 0,3,2,4 in fonts A,A,B,A. Split
		// per piece, the first piece's cluster 0 ran to 3 and took the X
		// of the B piece, so X appeared twice.
		{"out-of-order", "abXcd", text.Run{Glyphs: glyphs(0, 3, 2, 4), End: 5},
			[]int{A, A, B, A}, []string{"abc", "X", "d"}},
		{"out-of-order-rtl", "abXcd", text.Run{Glyphs: glyphs(4, 2, 3, 0), End: 5, RTL: true},
			[]int{A, B, A, A}, []string{"d", "X", "cab"}},
		{"interleaved", "aXbYc", text.Run{Glyphs: glyphs(0, 2, 1, 4, 3), End: 5},
			[]int{A, A, B, A, B}, []string{"ab", "X", "c", "Y"}},
		// Known gap (glyphTexts doc): base e and combining acute share
		// cluster 0 but come from different fonts; the whole text goes
		// on the first glyph, so the mark's piece carries none.
		{"split-cluster", "e\u0301x", text.Run{Glyphs: glyphs(0, 0, 3), End: 4},
			[]int{A, B, A}, []string{"e\u0301", "", "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fonts := map[int]*text.Font{A: new(text.Font), B: new(text.Font)}
			run := tc.run
			run.Glyphs = append([]text.Glyph(nil), run.Glyphs...)
			for i := range run.Glyphs {
				run.Glyphs[i].Font = fonts[tc.fonts[i]]
			}
			texts := glyphTexts(run, tc.src)
			if len(texts) != len(tc.run.Glyphs) {
				t.Fatalf("%d texts for %d glyphs", len(texts), len(tc.run.Glyphs))
			}
			var got []string
			for i := 0; i < len(texts); {
				j := i + 1
				for j < len(texts) && tc.fonts[j] == tc.fonts[i] {
					j++
				}
				got = append(got, strings.Join(texts[i:j], ""))
				i = j
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("pieces %q, want %q", got, tc.want)
			}
			all := strings.Join(got, "")
			src := tc.src[tc.run.Start:]
			if len(all) != len(src) {
				t.Errorf("pieces hold %q, want each byte of %q once", all, src)
			}
			for _, r := range src {
				if strings.Count(all, string(r)) != strings.Count(src, string(r)) {
					t.Errorf("%q appears %d times in %q, want %d", r, strings.Count(all, string(r)), all, strings.Count(src, string(r)))
				}
			}
		})
	}
}
