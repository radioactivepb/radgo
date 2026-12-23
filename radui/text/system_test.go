package text

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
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
	// Not c.UI, whose first family is the user's choice.
	ui := func(weight int) ([]*Font, error) { return c.load([]string{"DejaVu Sans"}, weight) }
	regularUI, err := ui(400)
	if err != nil {
		t.Fatal(err)
	}
	if regularUI[0].Family() != "DejaVu Sans" {
		t.Errorf("first font %q, want DejaVu Sans", regularUI[0].Family())
	}
	regular := cjk(regularUI)
	if regular.Family() != "Noto Sans CJK JP" {
		t.Errorf("CJK fallback %q", regular.Family())
	}
	if x := stem(t, regular); x != 180 {
		t.Errorf("weight 400: stem edge %v, want 180", x)
	}

	// The text field case: the Japanese of "smoke ✓ é 日" comes from the
	// CJK font, not .notdef.
	run := NewFace(14, regularUI...).Shape("smoke ✓ é 日", false)
	last := run.Glyphs[len(run.Glyphs)-1]
	if last.Font != regular || last.ID == 0 {
		t.Errorf("U+65E5 shaped with %q glyph %d", last.Font.Family(), last.ID)
	}

	bold, err := ui(700)
	if err != nil {
		t.Fatal(err)
	}
	b := cjk(bold)
	if x := stem(t, b); !(x > 180 && x < 300) {
		t.Errorf("weight 700: stem edge %v, want between 180 and 300", x)
	}
	thin, err := ui(100)
	if err != nil {
		t.Fatal(err)
	}
	th := cjk(thin)
	if x := stem(t, th); x != 120 {
		t.Errorf("weight 100: stem edge %v, want 120", x)
	}

	// One instance per weight, one read of the file for the whole
	// collection, and the non-variable DejaVu shared by all weights.
	again, _ := ui(400)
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

// Issues #105 and #189: one Font per weight a variable font is drawn
// at, CFF2 and TrueType alike, and weights past the end of its axis share
// the instance at the end.
func TestCatalogWeightOnlyWhereItVaries(t *testing.T) {
	c := testCatalog(t, "cjk-vf.ttc", "notosansmono-vf-subset.ttf", "dejavu.ttf")
	dir := filepath.Dir(c.all[0].Path)
	open := func(name string, weight int) *Font {
		t.Helper()
		f, err := c.open(filepath.Join(dir, name), 0, weight)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	// A TrueType (gvar) variable font is drawn at the weight (#189),
	// clamped to its axis (100 to 900).
	tt := func(weight int) *Font { return open("notosansmono-vf-subset.ttf", weight) }
	if tt(700) == tt(400) || tt(300) == tt(400) {
		t.Error("TrueType variable font not opened per weight")
	}
	if tt(700) != tt(700) || tt(1000) != tt(900) || tt(50) != tt(100) {
		t.Error("one weight opened twice, or weights past the axis not shared")
	}
	if tt(400).Sfnt().NormalizedCoords() != nil {
		t.Error("default weight is not the default instance")
	}
	if a4, a7 := NewFace(16, tt(400)).Advance("W"), NewFace(16, tt(700)).Advance("W"); a4 != a7 {
		// Monospace: the advance must not move with the weight.
		t.Errorf("advance %v at 400, %v at 700", a4, a7)
	}
	// A font that is not variable is opened once.
	if open("dejavu.ttf", 700) != open("dejavu.ttf", 400) {
		t.Error("static font opened per weight")
	}

	cjk := filepath.Join(filepath.Dir(c.all[0].Path), "cjk-vf.ttc")
	cff := func(weight int) *Font {
		t.Helper()
		f, err := c.open(cjk, 0, weight)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if cff(700) == cff(400) || cff(100) == cff(400) {
		t.Error("CFF2 variable font not opened per weight")
	}
	if cff(1000) != cff(900) {
		t.Error("weights past the axis end not shared")
	}
	if x := stem(t, cff(1000)); x != 300 {
		t.Errorf("weight 1000: stem edge %v, want 300 (900)", x)
	}
	if cff(50) != cff(100) {
		t.Error("weights below the axis not shared with its default")
	}
}

// Issue #322: the fallback list named no Windows fonts, so on Windows,
// whose UI font Segoe UI has no CJK, Indic or Thai, those scripts drew
// as boxes. A catalog laid out like a stock Windows 11 install (every
// family a copy of the DejaVu subset, only the names matter) loads the
// Windows fallbacks after Segoe UI, Simplified Chinese before Japanese.
func TestWindowsFallbackFamilies(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "dejavu.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	info, _, err := sfnt.ReadInfo(bytes.NewReader(b), 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := &Catalog{opened: map[string]*Font{}, parsed: map[string]*sfnt.Font{}, files: map[string]*sfnt.Collection{}}
	// In the order Windows' directory listing gives, not the wanted one.
	installed := []string{"Khmer UI", "Lao UI", "Leelawadee UI", "Malgun Gothic", "Microsoft JhengHei UI", "Microsoft YaHei UI",
		"Myanmar Text", "Nirmala UI", "Segoe UI", "Segoe UI Historic", "Segoe UI Symbol", "Yu Gothic UI"}
	path := map[string]string{}
	for i, fam := range installed {
		p := filepath.Join(dir, strconv.Itoa(i)+".ttf")
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		f := sysfont.Font{Path: p, Info: info}
		f.Family = fam
		c.all = append(c.all, f)
		path[p] = fam
	}
	fonts, err := c.load([]string{"Segoe UI", "Tahoma", "Arial"}, 400)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fonts {
		for p, fam := range path {
			if c.opened[p+"#0"] == f {
				got = append(got, fam)
			}
		}
	}
	want := []string{"Segoe UI", "Microsoft YaHei UI", "Yu Gothic UI", "Microsoft JhengHei UI", "Malgun Gothic",
		"Nirmala UI", "Leelawadee UI", "Lao UI", "Khmer UI", "Myanmar Text", "Segoe UI Symbol", "Segoe UI Historic"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("fonts loaded:\n%s\nwant\n%s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// Marks above a Lao letter take no room of their own. Arial Unicode MS,
// which macOS has, gives them some, so the font made for Lao comes first.
// Other scripts keep one font for a word.
func TestLaoMarks(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("about macOS's fonts")
	}
	fonts, err := ScanFonts().UI(400)
	if err != nil {
		t.Skip(err)
	}
	f := NewFace(16, fonts...)
	if !f.pick("ດ").Has('ດ') {
		t.Skip("no font with Lao")
	}
	for _, s := range []string{"ດີ", "ປັ", "ກຸ"} {
		if got, want := f.Advance(s), f.Advance(string([]rune(s)[:1])); got != want {
			t.Errorf("%q is %.2f wide, its letter %.2f", s, got, want)
		}
	}
	if f.pick("们").Has('们') {
		for _, s := range []string{"中", "国", "说", "这", "见"} {
			if f.pick(s) != f.pick("们") {
				t.Errorf("%s and 们 come from two fonts", s)
			}
		}
	}
}
