package text

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radlib-go/font/sysfont"
)

// testCatalog is a Catalog of the fonts in a temporary directory holding
// copies of the named testdata files.
func testCatalog(t *testing.T, files ...string) *Catalog {
	t.Helper()
	dir := t.TempDir()
	for _, n := range files {
		b, err := os.ReadFile(filepath.Join("testdata", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &Catalog{all: sysfont.Scan(dir), opened: map[string]*Font{},
		parsed: map[string]*sfnt.Font{}, files: map[string]*sfnt.Collection{}}
}

// stem returns the right edge of the first box of U+65E5 in the test
// CJK font: 100 plus the stem width the weight gives (20 at 100, 80 at
// 400, 200 at 900; testdata/cjk-vf.py).
func stem(t *testing.T, f *Font) float32 {
	t.Helper()
	var o sfnt.Outline
	if err := f.Sfnt().LoadGlyph(f.Sfnt().GlyphIndex('日'), &o); err != nil || len(o.Segments) < 2 {
		t.Fatalf("U+65E5: %v, %v", err, o.Segments)
	}
	return o.Segments[1].Args[0].X
}

// Issue #89: Fedora installs Noto Sans CJK as a variable font collection
// with CFF2 outlines (NotoSansCJK-VF.ttc). radlib's sfnt could not read
// CFF2, so the scan skipped it and Japanese drew as boxes. It is now a
// fallback, drawn at the UI weight rather than its Thin default.
func TestCJKVariableFallback(t *testing.T) {
	c := testCatalog(t, "dejavu.ttf", "cjk-vf.ttc")
	cjk := func(fonts []*Font) *Font {
		t.Helper()
		for _, f := range fonts {
			if f.Has('日') {
				return f
			}
		}
		t.Fatalf("no font for U+65E5 among %d", len(fonts))
		return nil
	}
	ui, err := c.UI(400)
	if err != nil {
		t.Fatal(err)
	}
	if ui[0].Family() != "DejaVu Sans" {
		t.Errorf("first font %q, want DejaVu Sans", ui[0].Family())
	}
	regular := cjk(ui)
	if regular.Family() != "Noto Sans CJK JP" {
		t.Errorf("CJK fallback %q", regular.Family())
	}
	if x := stem(t, regular); x != 180 {
		t.Errorf("weight 400: stem edge %v, want 180", x)
	}

	// The text field case: the Japanese of "smoke ✓ é 日" comes from the
	// CJK font, not .notdef.
	run := NewFace(14, ui...).Shape("smoke ✓ é 日", false)
	last := run.Glyphs[len(run.Glyphs)-1]
	if last.Font != regular || last.ID == 0 {
		t.Errorf("U+65E5 shaped with %q glyph %d", last.Font.Family(), last.ID)
	}

	bold, err := c.UI(700)
	if err != nil {
		t.Fatal(err)
	}
	b := cjk(bold)
	if x := stem(t, b); !(x > 180 && x < 300) {
		t.Errorf("weight 700: stem edge %v, want between 180 and 300", x)
	}
	thin, err := c.UI(100)
	if err != nil {
		t.Fatal(err)
	}
	th := cjk(thin)
	if x := stem(t, th); x != 120 {
		t.Errorf("weight 100: stem edge %v, want 120", x)
	}

	// One instance per weight, one read of the file for the whole
	// collection, and the non-variable DejaVu shared by all weights.
	again, _ := c.UI(400)
	if cjk(again) != regular || b == regular || th == regular {
		t.Error("instances not cached per weight")
	}
	if again[0] != bold[0] {
		t.Error("DejaVu Sans opened once per weight")
	}
	if kr, err := c.open(filepath.Join(filepath.Dir(c.all[0].Path), "cjk-vf.ttc"), 1, 400); err != nil || kr.Family() != "Noto Sans CJK KR" {
		t.Errorf("KR: %v, %v", kr, err)
	}
	if len(c.files) != 2 {
		t.Errorf("%d files read, want 2", len(c.files))
	}
}
