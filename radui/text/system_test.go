package text

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radlib-go/v2/font/sysfont"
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

// withWeightAxis returns the TrueType font b with an fvar table added
// that gives it a wght axis from 100 to 900, default 400, as a gvar
// variable font has. radlib draws such a font at its default instance.
func withWeightAxis(t *testing.T, b []byte) []byte {
	t.Helper()
	be := binary.BigEndian
	n := int(be.Uint16(b[4:]))
	fvar := make([]byte, 16+20)
	be.PutUint16(fvar[0:], 1)  // version 1.0
	be.PutUint16(fvar[4:], 16) // axes array offset
	be.PutUint16(fvar[6:], 2)
	be.PutUint16(fvar[8:], 1)   // one axis
	be.PutUint16(fvar[10:], 20) // axis record size
	be.PutUint16(fvar[14:], 8)  // instance record size
	copy(fvar[16:], "wght")
	be.PutUint32(fvar[20:], 100<<16)
	be.PutUint32(fvar[24:], 400<<16)
	be.PutUint32(fvar[28:], 900<<16)
	be.PutUint16(fvar[34:], 256) // axis name ID

	type table struct {
		tag  string
		data []byte
	}
	var tabs []table
	for i := 0; i < n; i++ {
		r := b[12+16*i:]
		off, ln := be.Uint32(r[8:]), be.Uint32(r[12:])
		tabs = append(tabs, table{string(r[:4]), b[off : off+ln]})
	}
	tabs = append(tabs, table{"fvar", fvar})
	sort.Slice(tabs, func(i, j int) bool { return tabs[i].tag < tabs[j].tag })
	n = len(tabs)
	out := make([]byte, 12+16*n)
	copy(out, b[:4])
	be.PutUint16(out[4:], uint16(n))
	es := bits.Len(uint(n)) - 1
	be.PutUint16(out[6:], uint16(16<<es))
	be.PutUint16(out[8:], uint16(es))
	be.PutUint16(out[10:], uint16(16*n-16<<es))
	for i, tb := range tabs {
		r := out[12+16*i:]
		copy(r, tb.tag)
		var sum uint32
		p := append(append([]byte(nil), tb.data...), 0, 0, 0)
		for k := 0; k+4 <= len(p); k += 4 {
			sum += be.Uint32(p[k:])
		}
		be.PutUint32(r[4:], sum)
		be.PutUint32(r[8:], uint32(len(out)))
		be.PutUint32(r[12:], uint32(len(tb.data)))
		out = append(out, tb.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return out
}

// Issue #105: a variable font with a wght axis but TrueType outlines
// (gvar) draws its default instance at every weight, so the Catalog
// opens it once rather than making an identical Font per weight. A CFF2
// font is still opened per weight, and weights past the end of its axis
// share the instance at the end.
func TestCatalogWeightOnlyWhereItVaries(t *testing.T) {
	c := testCatalog(t, "cjk-vf.ttc")
	b, err := os.ReadFile(filepath.Join("testdata", "dejavu.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dejavu-vf.ttf")
	if err := os.WriteFile(path, withWeightAxis(t, b), 0o644); err != nil {
		t.Fatal(err)
	}
	tt := func(weight int) *Font {
		t.Helper()
		f, err := c.open(path, 0, weight)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	if ax := tt(400).Sfnt().Axes(); len(ax) != 1 || ax[0].Tag != "wght" {
		t.Fatalf("test font axes %+v", ax)
	}
	if tt(700) != tt(400) || tt(100) != tt(400) {
		t.Error("TrueType variable font: one Font per weight, want one in all")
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
	installed := []string{"Leelawadee UI", "Malgun Gothic", "Microsoft JhengHei UI", "Microsoft YaHei UI",
		"Nirmala UI", "Segoe UI", "Segoe UI Historic", "Segoe UI Symbol", "Yu Gothic UI"}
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
		"Nirmala UI", "Leelawadee UI", "Segoe UI Symbol", "Segoe UI Historic"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("fonts loaded:\n%s\nwant\n%s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}
