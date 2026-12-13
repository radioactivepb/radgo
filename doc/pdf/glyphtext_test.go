package pdf

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

// TestGlyphsPerUseText checks that a glyph drawn with different Text in
// different places copies as the text of each use. A ToUnicode map has
// one text per code, so each distinct text needs its own code; before,
// the first text drawn for a glyph won everywhere. This is how
// right-to-left clusters with marks lost and repeated letters: the
// cluster's whole text went on its first glyph, and that glyph and its
// base letter then extracted wrongly wherever else they were drawn.
func TestGlyphsPerUseText(t *testing.T) {
	for _, path := range []string{"../../font/sfnt/testdata/dejavu-subset.ttf", "../../font/sfnt/testdata/inter-subset.otf"} {
		t.Run(filepath.Base(path), func(t *testing.T) { testGlyphsPerUseText(t, path) })
	}
}

func testGlyphsPerUseText(t *testing.T, path string) {
	data := mustReadFile(t, path)
	sf, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	a, b := sf.GlyphIndex('d'), sf.GlyphIndex('e')
	if a == 0 || b == 0 {
		t.Fatal("test font lacks d or e")
	}
	g := func(id sfnt.GlyphID, text string) Glyph {
		adv, _ := sf.GlyphAdvance(id)
		return Glyph{ID: id, XAdvance: float64(adv), Text: text}
	}
	pages := []struct {
		glyphs []Glyph
		want   string
	}{
		{[]Glyph{g(a, "de"), g(b, "")}, "de"}, // one cluster, text on its first glyph
		{[]Glyph{g(b, "e"), g(a, "d")}, "ed"}, // the same glyphs on their own
		{[]Glyph{g(a, ""), g(b, "e")}, "e"},   // d drawn with no text
		{[]Glyph{g(a, "d"), g(a, "d")}, "dd"}, // repeated uses share a code
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	f, err := w.AddFont(sf)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		w.NewPage(A4).Glyphs(f, 14, 72, 100, p.glyphs)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// .notdef, then d "de", e "", e "e", d "d", d "": one per distinct text.
	if n := len(f.order); n != 6 {
		t.Errorf("font has %d codes, want 6", n)
	}
	r := openBytes(t, buf.Bytes())
	for i, p := range r.Pages() {
		txt, err := p.Text()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(txt); got != pages[i].want {
			t.Errorf("page %d: text %q, want %q", i+1, got, pages[i].want)
		}
	}
	if _, err := exec.LookPath("pdftotext"); err == nil {
		path := filepath.Join(t.TempDir(), "g.pdf")
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		for i, p := range pages {
			n := string(rune('1' + i))
			out, _ := exec.Command("pdftotext", "-f", n, "-l", n, path, "-").Output()
			if got := strings.TrimSpace(string(out)); got != p.want {
				t.Errorf("page %d: pdftotext %q, want %q", i+1, got, p.want)
			}
		}
	}
}

// TestGlyphsPerUseTextFull draws one glyph with more distinct texts than
// a font has codes. Close must still succeed, and once the code table is
// full every further use draws the same glyph with its first code.
func TestGlyphsPerUseTextFull(t *testing.T) {
	sf, err := sfnt.Parse(mustReadFile(t, "../../font/sfnt/testdata/dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	d := sf.GlyphIndex('d')
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	f, err := w.AddFont(sf)
	if err != nil {
		t.Fatal(err)
	}
	const n = 70000
	gs := make([]Glyph, n)
	for i := range gs {
		gs[i] = Glyph{ID: d, XAdvance: 1, Text: strconv.Itoa(i)}
	}
	codes := make([]uint16, n)
	for i, g := range gs {
		codes[i] = f.code(g)
	}
	if len(f.order) > 0xFFFF {
		t.Fatalf("%d codes, more than 65,535", len(f.order))
	}
	for i, c := range codes {
		if int(c) >= len(f.order) || f.order[c] != d {
			t.Fatalf("use %d: code %d does not draw glyph %v", i, c, d)
		}
		if i >= len(f.order)-1 && c != codes[0] {
			t.Fatalf("use %d after the table filled: code %d, want the first code %d", i, c, codes[0])
		}
	}
	w.NewPage(A4).Glyphs(f, 1, 10, 10, gs[:100])
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}
