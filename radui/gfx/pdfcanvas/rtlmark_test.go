package pdfcanvas

import (
	"bytes"
	"strings"
	"testing"
	"unicode"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// TestDrawGlyphsRTLMarks draws Hebrew with vowel points and checks every
// character comes back once in the page text. In a right-to-left cluster
// the mark glyph comes first in glyph order and takes the cluster's
// text; doc/pdf used to keep only the first text drawn per glyph, so the
// same mark and base letter elsewhere extracted wrongly (QA's repro:
// "בר ואז בָּרָא" came out as "ואז ָר ָרא").
func TestDrawGlyphsRTLMarks(t *testing.T) {
	fonts, err := text.SystemFonts(400)
	if err != nil || len(fonts) == 0 {
		needFont(t, "no system fonts (err %v)", err)
	}
	face := text.NewFace(14, fonts...)
	const src = "בר ואז בָּרָא"
	run := face.Shape(src, true)
	for _, g := range run.Glyphs {
		if g.ID == 0 {
			needFont(t, "no font with Hebrew points for %q", src)
		}
	}
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	c := NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)
	if !c.DrawGlyphs(run, src, 20, 40, gfx.RGB(0, 0, 0)) {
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
	count := func(s string) map[rune]int {
		m := map[rune]int{}
		for _, r := range s {
			if !unicode.IsSpace(r) {
				m[r]++
			}
		}
		return m
	}
	got, want := count(txt), count(src)
	for r, n := range want {
		if got[r] != n {
			t.Errorf("%q (U+%04X) appears %d times in page text %q, want %d", r, r, got[r], strings.TrimSpace(txt), n)
		}
	}
	for r, n := range got {
		if want[r] == 0 {
			t.Errorf("page text %q has %q (U+%04X) %d times, not in %q", strings.TrimSpace(txt), r, r, n, src)
		}
	}
}
