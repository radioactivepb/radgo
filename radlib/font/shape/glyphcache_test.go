package shape

import (
	"bytes"
	"os"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// A CFF glyph's box, asked for by vertical text and fallback mark
// positions, and the advance of a variable TrueType glyph without HVAR
// were read from the whole glyph for every character (#309).
func TestGlyphsReadOnce(t *testing.T) {
	cff, err := os.ReadFile("../woff/testdata/cff.otf")
	if err != nil {
		t.Fatal(err)
	}
	vf, err := os.ReadFile("testdata/notosans-vf-layout.ttf")
	if err != nil {
		t.Fatal(err)
	}
	// Under another name HVAR is not found, so the phantom points count.
	vf = bytes.Replace(vf, []byte("HVAR"), []byte("XVAR"), 1)
	text := bytes.Runes(bytes.Repeat([]byte("a"), 200))
	for _, c := range []struct {
		name string
		font []byte
		loc  map[string]float64
		opt  Options
	}{
		{"vertical CFF", cff, nil, Options{Direction: TTB}},
		{"varied TrueType without HVAR", vf, map[string]float64{"wght": 700}, Options{}},
	} {
		sf, err := sfnt.Parse(c.font)
		if err != nil {
			t.Fatal(err)
		}
		if c.loc != nil {
			sf = sf.Instance(c.loc)
		}
		f := NewFont(sf)
		want := Shape(f, text, &c.opt)
		if len(want) != len(text) || want[0].XAdvance == 0 && want[0].YAdvance == 0 {
			t.Fatalf("%s: shaped %d glyphs", c.name, len(want))
		}
		if got := testing.AllocsPerRun(5, func() { Shape(f, text, &c.opt) }); got > 20 {
			t.Errorf("%s: shaping %d characters allocates %v times", c.name, len(text), got)
		}
		if c.loc != nil {
			// sfnt reads these glyphs without allocating: see what is kept.
			if a := f.advanceCache.get(uint16(want[0].ID)); a == nil || *a != want[0].XAdvance {
				t.Errorf("%s: the advance %d is not kept", c.name, want[0].XAdvance)
			}
		}
		// A new Font, shared by goroutines, gives the same glyphs.
		f = NewFont(sf)
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i, g := range Shape(f, text, &c.opt) {
					if g != want[i] {
						t.Errorf("%s: glyph %d is %+v, want %+v", c.name, i, g, want[i])
						return
					}
				}
			}()
		}
		wg.Wait()
	}
}
