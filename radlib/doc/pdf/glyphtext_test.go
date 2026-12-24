package pdf

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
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

// A font in the file takes 65,535 codes, one for each glyph and text.
// Past that a further copy of the font takes the rest, so that no text is
// ever wrong for want of a code (#301; the blank font radui writes the text
// of outlines in has many such pairs).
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
	w.NewPage(A4).Glyphs(f, 1, 10, 10, gs)
	fonts := map[*Font]bool{}
	for i, g := range gs {
		p, c := f.code(g)
		fonts[p] = true
		if len(p.order) > 0xFFFF {
			t.Fatalf("%d codes in one font, more than 65,535", len(p.order))
		}
		if int(c) >= len(p.order) || p.order[c] != d || p.text[c] != g.Text {
			t.Fatalf("use %d: code %d is glyph %v with text %q, want %v with %q", i, c, p.order[c], p.text[c], d, g.Text)
		}
	}
	if len(fonts) != 2 {
		t.Errorf("%d fonts in the file, want 2", len(fonts))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// The text of a page whose codes run over several copies of a font reads
// as it was written, missing characters and repeats included.
func TestGlyphsFontCopiesText(t *testing.T) {
	sf, err := sfnt.Parse(mustReadFile(t, "../../font/sfnt/testdata/dejavu-subset.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := NewWriter(&buf, nil)
	w.maxCodes = 4 // .notdef and three more
	f, err := w.AddFont(sf)
	if err != nil {
		t.Fatal(err)
	}
	c := w.NewPage(A4)
	// Characters the font lacks and a glyph with two texts are among them.
	const line = "abcdefgh abcdefgh 日本 日本"
	var gs []Glyph
	for _, r := range line {
		id := sf.GlyphIndex(r)
		gs = append(gs, Glyph{ID: id, XAdvance: float64(sf.AdvanceWidth(id)), Text: string(r)})
	}
	gs = append(gs, Glyph{ID: sf.GlyphIndex('a'), XAdvance: 2000, Text: "A"})
	c.Glyphs(f, 12, 10, 20, gs)
	c.Glyphs(f, 12, 10, 40, gs)
	if len(w.fonts) < 3 {
		t.Fatalf("%d fonts in the file, want several", len(w.fonts))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rd, err := Open(bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := rd.Page(0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pg.Text()
	if err != nil {
		t.Fatal(err)
	}
	if want := line + "A\n" + line + "A"; strings.TrimSpace(got) != want {
		t.Errorf("page text %q, want %q", got, want)
	}
}
