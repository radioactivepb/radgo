package pdfcanvas

import (
	"bytes"
	"strings"
	"testing"
	"unicode"

	"git.radon.win/radon/radlib-go/doc/pdf"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
)

// TestDrawGlyphsMixedFontText draws runs that mix a primary font with
// fallback fonts and checks the page text holds each character once:
// the text of one font's glyphs must not repeat in another's.
func TestDrawGlyphsMixedFontText(t *testing.T) {
	fonts, err := text.SystemFonts(400)
	if err != nil || len(fonts) == 0 {
		t.Skip("no system fonts:", err)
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
			if !mixedFonts(run) {
				t.Skip("no fallback font splits", tc.src)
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

// TestSubRunClusterTexts splits synthetic runs the way DrawGlyphs does
// and checks the pieces' cluster texts cover the source exactly once,
// for left-to-right, right-to-left and middle pieces.
func TestSubRunClusterTexts(t *testing.T) {
	glyphs := func(cl ...int) []text.Glyph {
		gs := make([]text.Glyph, len(cl))
		for i, c := range cl {
			gs[i].Cluster = c
		}
		return gs
	}
	for _, tc := range []struct {
		name   string
		src    string
		run    text.Run
		splits [][2]int
		want   []string
	}{
		{"ltr", "abcXYdef", text.Run{Glyphs: glyphs(0, 1, 2, 3, 4, 5, 6, 7), End: 8},
			[][2]int{{0, 3}, {3, 5}, {5, 8}}, []string{"abc", "XY", "def"}},
		{"rtl", "abcXYdef", text.Run{Glyphs: glyphs(7, 6, 5, 4, 3, 2, 1, 0), End: 8, RTL: true},
			[][2]int{{0, 3}, {3, 5}, {5, 8}}, []string{"fed", "YX", "cba"}},
		{"offset", "..abXc", text.Run{Glyphs: glyphs(2, 3, 4, 5), Start: 2, End: 6},
			[][2]int{{0, 2}, {2, 3}, {3, 4}}, []string{"ab", "X", "c"}},
		{"end-unknown", "abXc", text.Run{Glyphs: glyphs(0, 1, 2, 3)},
			[][2]int{{0, 2}, {2, 3}, {3, 4}}, []string{"ab", "X", "c"}},
		{"ligature", "affix", text.Run{Glyphs: glyphs(0, 1, 4), End: 5},
			[][2]int{{0, 1}, {1, 2}, {2, 3}}, []string{"a", "ffi", "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, sp := range tc.splits {
				sub := subRun(tc.run, sp[0], sp[1])
				texts := clusterTexts(sub, tc.src)
				var got string
				seen := map[int]bool{}
				for _, g := range sub.Glyphs {
					if !seen[g.Cluster] {
						seen[g.Cluster] = true
						got += texts[g.Cluster]
					}
				}
				if got != tc.want[k] {
					t.Errorf("piece %d: text %q, want %q", k, got, tc.want[k])
				}
			}
		})
	}
}
