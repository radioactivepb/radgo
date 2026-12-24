package sfnt

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// ReadInfo says which fonts are monospaced and variable (#292). What it
// says of monospacing from parts of cmap and hmtx is what the whole font,
// parsed, says.
func TestReadInfoTraits(t *testing.T) {
	type traits struct {
		mono, variable bool
		min, max       int
	}
	for name, want := range map[string]traits{
		"dejavu-subset.ttf":             {},
		"inter-subset.otf":              {},
		"cantarell-subset.otf":          {},
		"cantarell-cff2.otf":            {},
		"notosansmono-vf-w700-wd80.ttf": {mono: true},
		"notosansmono-vf-subset.ttf":    {mono: true, variable: true, min: 100, max: 900},
		"jetbrainsmono-vf-subset.ttf":   {mono: true, variable: true, min: 100, max: 800},
		"cff2-vf.otf":                   {variable: true, min: 100, max: 900},
	} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		info, _, err := ReadInfo(bytes.NewReader(b), 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := (traits{info.Monospaced, info.Variable, info.MinWeight, info.MaxWeight}); got != want || info.Color {
			t.Errorf("%s: %+v, colour %v; want %+v", name, got, info.Color, want)
		}
		f, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		mono, width := true, -1
		for _, r := range monoSample {
			g := f.GlyphIndex(r)
			a, _ := f.GlyphAdvance(g)
			if g == 0 || width >= 0 && a != width {
				mono = false
			}
			width = a
		}
		if mono != want.mono || (f.Axes() != nil) != want.variable {
			t.Errorf("%s: parsed, monospaced is %v and it has %d axes", name, mono, len(f.Axes()))
		}
	}
}
