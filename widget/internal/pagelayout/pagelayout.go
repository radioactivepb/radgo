// Package pagelayout lays a widget tree out on pages: it attaches the
// widget to a Root of its own at the page width and finds page breaks
// that do not cut through a line of text. Package pdfexport paints the
// pages as PDF and package print (on Windows) as raster images, so both
// break pages in the same places.
package pagelayout

import (
	"math"
	"sort"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/window"
)

// Pages is a widget tree laid out on pages.
type Pages struct {
	// Root holds the content; paint a page with Root.PaintContent and
	// the page's View.
	Root *widget.Root
	// Width is the content's width in widget units (a whole number).
	Width float64
	// Breaks are the page boundaries in widget units, from 0 to the
	// content's height: page i runs from Breaks[i] to Breaks[i+1].
	Breaks []float64
}

// Lay lays content out width units wide (rounded down to a whole unit)
// at its natural height, for pages pageH units high. scale is the
// device pixels per widget unit the pages will be painted at; it
// affects how text is shaped and images are picked, not the layout.
// content must not be shown in a window: Lay attaches it to a Root of
// its own.
func Lay(content widget.Widget, th *widget.Theme, width, pageH, scale float64) *Pages {
	h := &host{w: max(1, int(math.Floor(width))), h: 1, scale: scale}
	root := widget.NewRoot(h, th)
	root.FollowSystem = false
	root.NativePopups = false
	root.SetContent(content)
	root.Layout()
	size := widget.MeasureChild(content, widget.Constraints{MinW: float64(h.w), MaxW: float64(h.w), MaxH: widget.Inf})
	h.h = max(1, int(math.Ceil(size.H)))
	root.Layout()
	return &Pages{Root: root, Width: float64(h.w), Breaks: PageBreaks(content, float64(h.h), pageH)}
}

// Len is the number of pages.
func (p *Pages) Len() int { return len(p.Breaks) - 1 }

// View is page i's part of the content, in widget units: pass it to
// Root.PaintContent.
func (p *Pages) View(i int) gfx.Rect {
	return gfx.Rect{X: 0, Y: p.Breaks[i], W: p.Width, H: p.Breaks[i+1] - p.Breaks[i]}
}

// leaf is a widget pages must not cut through, except at its inner
// breaks (between lines of text).
type leaf struct {
	top, bottom float64
	inner       []float64
	heading     bool
}

// PageBreaks returns the page boundaries, from 0 to total, for pages
// pageH high.
func PageBreaks(content widget.Widget, total, pageH float64) []float64 {
	var leaves []leaf
	widget.Walk(content, func(w widget.Widget) bool {
		b := w.WidgetBase()
		if b.Hidden() {
			return false
		}
		r := b.WindowRect()
		if len(b.Children()) > 0 && !isText(w) {
			return true
		}
		lf := leaf{top: r.Y, bottom: r.Y + r.H}
		if t, ok := w.(*widget.RichText); ok {
			// Keep at least two lines together on each side of a break
			// (no widows or orphans).
			if lb := t.LineBreaks(); len(lb) >= 3 {
				for _, y := range lb[1 : len(lb)-1] {
					lf.inner = append(lf.inner, r.Y+y)
				}
			}
			lf.heading = t.HeadingLevel > 0
		}
		leaves = append(leaves, lf)
		return false
	})
	// Candidates: the edges of leaves and their inner breaks.
	var cands []float64
	for _, l := range leaves {
		cands = append(cands, l.top, l.bottom)
		cands = append(cands, l.inner...)
	}
	sort.Float64s(cands)
	safe := func(y float64) bool {
		for _, l := range leaves {
			if l.top < y-0.5 && y+0.5 < l.bottom {
				in := false
				for _, v := range l.inner {
					if math.Abs(v-y) < 0.5 {
						in = true
						break
					}
				}
				if !in {
					return false
				}
			}
		}
		return true
	}
	// headingAbove reports a heading ending just above y, which should
	// not be left at the bottom of a page.
	headingAbove := func(y float64) (float64, bool) {
		best, ok := 0.0, false
		for _, l := range leaves {
			if l.heading && l.bottom <= y+0.5 && y-l.bottom < 24 && (!ok || l.top > best) {
				best, ok = l.top, true
			}
		}
		return best, ok
	}
	breaks := []float64{0}
	top := 0.0
	for total-top > pageH+0.5 {
		limit := top + pageH
		best := -1.0
		i := sort.SearchFloat64s(cands, limit+0.001) - 1
		for ; i >= 0 && cands[i] > top+1; i-- {
			if safe(cands[i]) {
				best = cands[i]
				break
			}
		}
		if best < 0 {
			best = limit // a single thing taller than a page: cut it
		} else if hy, ok := headingAbove(best); ok && hy > top+pageH*0.3 {
			best = hy
		}
		breaks = append(breaks, best)
		top = best
	}
	return append(breaks, total)
}

// isText reports widgets drawn as one block of text even when they have
// children.
func isText(w widget.Widget) bool {
	_, ok := w.(*widget.RichText)
	return ok
}

// host is the offscreen window the content is laid out in.
type host struct {
	w, h  int
	scale float64
	fb    *gfx.Surface
}

func (h *host) Size() (int, int) { return h.w, h.h }
func (h *host) Scale() float64   { return h.scale }
func (h *host) Framebuffer() *gfx.Surface {
	if h.fb == nil {
		h.fb = gfx.NewSurface(1, 1)
	}
	return h.fb
}
func (h *host) Present() error          { return nil }
func (h *host) FramePending() bool      { return false }
func (h *host) SetCursor(window.Cursor) {}
