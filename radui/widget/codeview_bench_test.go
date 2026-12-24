package widget

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// BenchmarkCodeEditorView measures a 100,000-line file with nothing
// added, and with folds, inlay hints and code lenses in the tens of
// thousands: a scrolled frame, a typed character with its frame, and
// setting it all.
func BenchmarkCodeEditorView(b *testing.B) {
	const lines = 100_000
	var sb strings.Builder
	for i := 0; i < lines/4; i++ {
		fmt.Fprintf(&sb, "func f%d(a, b int) {\n\tx := call(a, b)\n\treturn x\n}\n", i)
	}
	src := sb.String()
	for _, kind := range []string{"plain", "folds", "hints", "lenses", "all"} {
		b.Run(kind, func(b *testing.B) {
			c, r, h := newTestCode(b, src)
			var folds []FoldRange
			var hints []InlayHint
			var lenses []CodeLens
			for ln := 0; ln+3 < lines; ln += 4 {
				if kind == "folds" || kind == "all" {
					folds = append(folds, FoldRange{Start: ln, End: ln + 2})
				}
				if kind == "hints" || kind == "all" {
					ls := c.buf.LineStart(ln + 1)
					hints = append(hints, InlayHint{Offset: ls + 2, Text: ": int"}, InlayHint{Offset: ls + 11, Text: "a:", Leading: true})
				}
				if kind == "lenses" || kind == "all" {
					lenses = append(lenses, CodeLens{Line: ln, Title: "2 references"})
				}
			}
			set := func() {
				c.SetFoldRanges(folds)
				c.SetInlayHints(hints)
				c.SetCodeLenses(lenses)
			}
			set()
			// Every other function folded.
			var closed []int
			for i := 0; i < len(folds); i += 2 {
				closed = append(closed, folds[i].Start)
			}
			c.SetFolded(closed)
			c.Select(c.buf.LineStart(lines/2+5), c.buf.LineStart(lines/2+5))
			benchFrame(b, r, h)
			b.Run("scroll", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					c.ScrollTo(gfx.Point{Y: float64(i%5000) * 300})
					benchFrame(b, r, h)
				}
			})
			b.Run("keystroke", func(b *testing.B) {
				c.Select(c.buf.LineStart(lines/2+5), c.buf.LineStart(lines/2+5))
				for i := 0; i < b.N; i++ {
					typeText(r, "x")
					benchFrame(b, r, h)
				}
			})
			if kind != "plain" {
				b.Run("set", func(b *testing.B) {
					for i := 0; i < b.N; i++ {
						set()
					}
				})
			}
		})
	}
}
