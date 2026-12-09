package sfnt

import (
	"bytes"
	"slices"
	"sync"
	"testing"
)

// TestFontConcurrent shares one freshly parsed Font (Font is documented
// safe for concurrent use) between goroutines that start at once. For
// seac.otf the first seac glyph builds the CFF Standard Encoding table
// lazily, so several goroutines reach that build together; Subset also
// walks seac components. Every goroutine must get the outlines, metrics
// and subset bytes a Font used from one goroutine gives.
func TestFontConcurrent(t *testing.T) {
	for _, name := range []string{"seac.otf", "cantarell-subset.otf", "dejavu-kern.ttf", "composite.ttf"} {
		t.Run(name, func(t *testing.T) {
			seq := loadFont(t, name, 0)
			n := seq.NumGlyphs()
			want := make([][]Segment, n)
			wantErr := make([]bool, n)
			for g := 0; g < n; g++ {
				var o Outline
				err := seq.LoadGlyph(GlyphID(g), &o)
				want[g], wantErr[g] = slices.Clone(o.Segments), err != nil
			}
			var all []GlyphID
			for g := 0; g < n; g++ {
				all = append(all, GlyphID(g))
			}
			wantSub, subErr := seq.Subset(all)
			wantKern := seq.Kern(seq.GlyphIndex('A'), seq.GlyphIndex('V'))

			f := loadFont(t, name, 0)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for w := 0; w < 8; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					<-start
					if w%4 == 3 {
						b, err := f.Subset(all)
						if (err != nil) != (subErr != nil) || !bytes.Equal(b, wantSub) {
							t.Errorf("worker %d: Subset differs (err %v)", w, err)
						}
						if k := f.Kern(f.GlyphIndex('A'), f.GlyphIndex('V')); k != wantKern {
							t.Errorf("worker %d: Kern %d, want %d", w, k, wantKern)
						}
						return
					}
					var o Outline
					for k := 0; k < n; k++ {
						g := (k + w*5) % n // each worker starts at a different glyph
						err := f.LoadGlyph(GlyphID(g), &o)
						if (err != nil) != wantErr[g] || !slices.Equal(o.Segments, want[g]) {
							t.Errorf("worker %d: glyph %d differs (err %v)", w, g, err)
							return
						}
						f.GlyphAdvance(GlyphID(g))
					}
				}(w)
			}
			close(start)
			wg.Wait()
		})
	}
}
