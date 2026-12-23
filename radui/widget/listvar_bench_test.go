package widget

import (
	"fmt"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// benchVarList returns a 100k-row variable-height list in a 400x600
// root, its rows measured by MeasureRow (heights 12 to 131 px).
func benchVarList(b *testing.B, text bool) (*List, *Root) {
	b.Helper()
	const n = 100_000
	var l *List
	if text {
		l = NewList(n, func(i int) string { return fmt.Sprint("message ", i, " ", "with some words that wrap"[:5+(i*7)%20]) })
	} else {
		l = NewList(n, nil)
		l.MeasureRow = func(i int, w float64) float64 { return varHeight(i) }
		l.PaintRow = func(p *Painter, i int, r gfx.Rect, st RowState) {}
	}
	l.SetVariableHeight(true)
	r, _ := newTestRoot(b, 400, 600, l)
	return l, r
}

// Scrolling through 100k rows, measuring each as it comes on screen.
func BenchmarkVarListScroll100k(b *testing.B) {
	for _, text := range []bool{false, true} {
		b.Run(map[bool]string{false: "MeasureRow", true: "Text"}[text], func(b *testing.B) {
			l, r := benchVarList(b, text)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if l.AtEnd() {
					l.ScrollToRow(0)
				}
				l.s.scrollBy(gfx.Point{Y: 97}, false)
				r.Layout()
			}
		})
	}
}

// The same scroll for an equal-height list, for comparison.
func BenchmarkListScroll100kEqual(b *testing.B) {
	l := NewList(100_000, func(i int) string { return fmt.Sprint("message ", i) })
	r, _ := newTestRoot(b, 400, 600, l)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if l.AtEnd() {
			l.ScrollToRow(0)
		}
		l.s.scrollBy(gfx.Point{Y: 97}, false)
		r.Layout()
	}
}

// Jumping to random rows of 100k: estimate, reveal, measure, reveal.
func BenchmarkVarListScrollToRow100k(b *testing.B) {
	l, r := benchVarList(b, false)
	rng := rand.New(rand.NewSource(1))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.ScrollToRow(rng.Intn(100_000))
		r.Layout()
	}
}

// Loading older rows above the view (a chat's history), then dropping
// them: O(n) each, the trees being rebuilt.
func BenchmarkVarListInsertTop100k(b *testing.B) {
	l, r := benchVarList(b, false)
	l.ScrollToRow(50_000)
	r.Layout()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.InsertRows(0, 20)
		r.Layout()
		l.RemoveRows(0, 20)
		r.Layout()
	}
}

// A growing log stuck to the bottom: one row appended per frame.
func BenchmarkVarListAppend100k(b *testing.B) {
	l, r := benchVarList(b, false)
	l.StickToBottom = true
	l.ScrollToEnd()
	r.Layout()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.InsertRows(l.Count(), 1)
		r.Layout()
	}
}

// Painting a frame of a scrolled variable-height text list.
func BenchmarkVarListPaint100k(b *testing.B) {
	l, r := benchVarList(b, true)
	l.ScrollToRow(60_000)
	r.Layout()
	fb := r.host.(*testHost).Framebuffer()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.Invalidate()
		r.Paint(fb)
	}
}

// The height index alone: a row's top and the row at a height.
func BenchmarkVarRows100k(b *testing.B) {
	v := newVarRows(100_000)
	for i := 0; i < 100_000; i += 3 {
		v.set(i, varHeight(i))
	}
	est := v.est(0, 28)
	total := v.top(v.n(), est)
	b.Run("top", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = v.top(i%100_000, est)
		}
	})
	b.Run("index", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = v.index(float64(i%1000)/1000*total, est)
		}
	})
	b.Run("set", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			v.set(i%100_000, float64(10+i%50))
		}
	})
	b.Run("rebuild", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			v.rebuild()
		}
	})
}
