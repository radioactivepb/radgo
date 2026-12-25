package sfnt

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/internal/sfntpart"
)

// A font of which only some tables were read has the characters, names and
// axes of the whole one.
func TestReadPart(t *testing.T) {
	n := 0
	for _, dir := range []string{"testdata", "../../../radui/text/testdata"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.[to]t[fc]"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range files {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			col, err := ParseCollection(b)
			if err != nil {
				continue
			}
			for i := range col.NumFonts() {
				whole, err := col.Font(i)
				if err != nil {
					continue
				}
				v, err := sfntpart.Read(bytes.NewReader(b), i, "name", "cmap", "fvar", "avar")
				if err != nil {
					t.Errorf("%s %d: %v", p, i, err)
					continue
				}
				n++
				part := v.(*Font)
				if !slices.Equal(part.Coverage(), whole.Coverage()) {
					t.Errorf("%s %d: other characters", p, i)
				}
				for _, r := range whole.Coverage() {
					if part.GlyphIndex(r.Lo) != whole.GlyphIndex(r.Lo) {
						t.Errorf("%s %d: another glyph for %U", p, i, r.Lo)
					}
				}
				if part.Name(NameFamily) != whole.Name(NameFamily) || !slices.Equal(part.Axes(), whole.Axes()) {
					t.Errorf("%s %d: other names or axes", p, i)
				}
				for _, a := range whole.Axes() {
					for _, v := range []float64{a.Min, (a.Min + 2*a.Default) / 3, a.Default, (a.Max + a.Default) / 2, a.Max + 1} {
						at := map[string]float64{a.Tag: v}
						if g, w := part.Instance(at).NormalizedCoords(), whole.Instance(at).NormalizedCoords(); !slices.Equal(g, w) {
							t.Errorf("%s %d: %v is at %v, want %v", p, i, at, g, w)
						}
					}
				}
				for _, tab := range []string{"COLR", "CBDT", "sbix"} {
					if part.HasTable(tab) != whole.HasTable(tab) {
						t.Errorf("%s %d: %s", p, i, tab)
					}
				}
			}
		}
	}
	if n < 5 {
		t.Errorf("only %d fonts compared", n)
	}
	if _, err := sfntpart.Read(bytes.NewReader([]byte("not a font")), 0, "cmap"); err == nil {
		t.Error("read what is not a font")
	}
}
