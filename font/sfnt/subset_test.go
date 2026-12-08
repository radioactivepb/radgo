package sfnt

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func subsetCheck(t *testing.T, path string, text string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Skip(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	var gs []GlyphID
	for _, r := range text {
		gs = append(gs, f.GlyphIndex(r))
	}
	sub, err := f.Subset(gs)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	s, err := Parse(sub)
	if err != nil {
		t.Fatalf("%s: subset does not parse: %v", path, err)
	}
	if s.NumGlyphs() != f.NumGlyphs() || s.UnitsPerEm() != f.UnitsPerEm() {
		t.Errorf("%s: glyph count or units changed", path)
	}
	var o1, o2 Outline
	for _, g := range gs {
		if err := f.LoadGlyph(g, &o1); err != nil {
			t.Fatal(err)
		}
		if err := s.LoadGlyph(g, &o2); err != nil {
			t.Fatalf("%s: glyph %d: %v", path, g, err)
		}
		if !reflect.DeepEqual(o1.Segments, o2.Segments) {
			t.Errorf("%s: glyph %d outline changed", path, g)
		}
		a1, _ := f.GlyphAdvance(g)
		a2, _ := s.GlyphAdvance(g)
		if a1 != a2 {
			t.Errorf("%s: glyph %d advance %d, want %d", path, g, a2, a1)
		}
	}
	// A glyph that was not asked for is empty.
	if g := f.GlyphIndex('Z'); g != 0 && !containsGlyph(gs, g) {
		if err := s.LoadGlyph(g, &o2); err != nil || len(o2.Segments) != 0 {
			t.Errorf("%s: dropped glyph still drawn (%v)", path, err)
		}
	}
	if len(sub) >= len(b) {
		t.Errorf("%s: subset %d bytes, original %d", path, len(sub), len(b))
	}
	t.Logf("%s: %d -> %d bytes", filepath.Base(path), len(b), len(sub))
	// fontTools must load every table (FONTTOOLS_PYTHON names a Python
	// with fontTools installed).
	if py := os.Getenv("FONTTOOLS_PYTHON"); py != "" {
		tmp := filepath.Join(t.TempDir(), "sub")
		os.WriteFile(tmp, sub, 0o644)
		cmd := exec.Command(py, "-c", "import sys; from fontTools.ttLib import TTFont; f=TTFont(sys.argv[1]); [f[t] for t in f.keys() if t!='GlyphOrder']; f['glyf'] if 'glyf' in f else f['CFF '].cff[0].CharStrings", tmp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: fontTools rejects the subset: %v\n%s", path, err, out)
		}
	}
}

func containsGlyph(gs []GlyphID, g GlyphID) bool {
	for _, x := range gs {
		if x == g {
			return true
		}
	}
	return false
}

func TestSubset(t *testing.T) {
	subsetCheck(t, "testdata/dejavu-kern.ttf", "AVAWaveé")
	subsetCheck(t, "testdata/cantarell-subset.otf", "Hello")
	subsetCheck(t, "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", "Hello, wörld! ǅ ﬁ Ǻ")
	subsetCheck(t, "/usr/share/fonts/opentype/inter/Inter-Bold.otf", "Hello, wörld!")
	subsetCheck(t, "/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf", "Quick brown fox")
	// CID-keyed CFF.
	subsetCheck(t, "/usr/share/fonts/opentype/unifont/unifont_jp.otf", "日本語のテキスト")
	if b, err := os.ReadFile("/usr/share/fonts/opentype/unifont/unifont_jp.otf"); err == nil {
		f, _ := Parse(b)
		g := f.GlyphIndex('日')
		if cid, ok := f.GlyphCID(g); !ok || cid == 0 {
			t.Errorf("GlyphCID(%d) = %d, %v", g, cid, ok)
		}
	}
	if f, _ := Parse(mustRead(t, "testdata/dejavu-kern.ttf")); f != nil {
		if _, ok := f.GlyphCID(1); ok {
			t.Error("GlyphCID on a TrueType font")
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
