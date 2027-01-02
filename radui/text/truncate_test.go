package text

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
)

// truncateRef is what Options.Truncate meant before it measured less: the
// longest start of s, trailing space left out, that fits with an ellipsis,
// found by trying every one.
func truncateRef(f *Face, s string, w float64) string {
	if i := strings.IndexAny(s, lineEnds); i >= 0 {
		s = s[:i] + "…"
	}
	if f.Advance(s) <= w {
		return s
	}
	s = strings.TrimSuffix(s, "…")
	ell := f.Advance("…")
	n := 0
	for g := range graphemes(s) {
		if f.Advance(s[:trimSpace(s, 0, n+len(g))])+ell > w {
			break
		}
		n += len(g)
	}
	return s[:trimSpace(s, 0, n)] + "…"
}

// TestTruncateAgainstReference checks Layout with Truncate against the text
// cut by truncateRef and laid out by the general path.
func TestTruncateAgainstReference(t *testing.T) {
	f := truncFace(t)
	parts := []string{"a", "W", "AV", "fi", "ffl", " ", "  ", "To", "é", "e\u0301", "…", "語", "👍🏽", "\t", ".", "word ", "שלום", "\n", "\r\n", "0", "\u2028"}
	rnd := rand.New(rand.NewSource(1))
	cut := 0
	for k := range 3000 {
		n := len(parts)
		if k%2 == 0 {
			n = 8 // mostly plain text
		}
		var b strings.Builder
		for range rnd.Intn(40) {
			b.WriteString(parts[rnd.Intn(n)])
		}
		if k%50 == 0 {
			b.WriteString(strings.Repeat("long text ", 40))
		}
		s, w := b.String(), 1+rnd.Float64()*300
		o := Options{MaxWidth: w, Truncate: true, Align: Align(rnd.Intn(5)), Dir: []bidi.Direction{bidi.Auto, bidi.LeftToRight, bidi.RightToLeft}[rnd.Intn(3)]}
		got := f.Layout(s, o)
		ref := truncateRef(f, s, w)
		if got.Text != ref {
			t.Fatalf("%q in %v: %q, want %q", s, w, got.Text, ref)
		}
		if ref != s {
			cut++
		}
		// The same text through wrapLines, as every layout went once.
		res := resolve(ref, o.Dir)
		want := f.wrapLines(ref, res, 0)
		if len(want) != len(got.Lines) {
			t.Fatalf("%q: %d lines, want %d", s, len(got.Lines), len(want))
		}
		for i := range want {
			g, w := got.Lines[i], want[i]
			if g.Width != w.Width || g.Ascent != w.Ascent || g.Descent != w.Descent || g.Start != w.Start || g.End != w.End || len(g.Runs) != len(w.Runs) {
				t.Fatalf("%q line %d: %+v, want %+v", s, i, g, w.Line)
			}
			for j := range g.Runs {
				if !reflect.DeepEqual(g.Runs[j].Glyphs, w.Runs[j].Glyphs) {
					t.Fatalf("%q line %d run %d: other glyphs", s, i, j)
				}
			}
		}
	}
	if cut < 500 {
		t.Errorf("only %d texts were cut", cut)
	}
}

// TestTruncateWork checks that a cell that fits is shaped once, and that
// one that does not fit is not measured cluster by cluster (the cells of a
// table are laid out while it scrolls).
func TestTruncateWork(t *testing.T) {
	f := truncFace(t)
	countShaped.Store(true)
	defer countShaped.Store(false)
	s := "a cell of a table with some words in it"
	for _, c := range []struct {
		w   float64
		max int
	}{{1000, len(s)}, {f.Advance(s) / 2, 4 * len(s)}} {
		at := shapedBytes.Load()
		f.Layout(s, Options{MaxWidth: c.w, Truncate: true})
		if n := int(shapedBytes.Load() - at); n > c.max {
			t.Errorf("width %v: %d bytes shaped for %d, want at most %d", c.w, n, len(s), c.max)
		}
	}
}

func BenchmarkLayoutTruncate(b *testing.B) {
	f := truncFace(b)
	s := "a cell of a table with some words in it"
	for _, w := range []float64{1000, f.Advance(s) / 2} {
		b.Run(fmt.Sprintf("fits=%v", w == 1000), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				f.Layout(s, Options{MaxWidth: w, Truncate: true})
			}
		})
	}
}

// truncFace is Inter with DejaVu for what it lacks.
func truncFace(t testing.TB) *Face {
	dv, in := testFonts(t)
	return NewFace(14, in, dv)
}
