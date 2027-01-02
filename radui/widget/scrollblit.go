package widget

import (
	"image"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Scrolling moves pixels instead of repainting: when a scrolled view's
// offset changes, the root copies the part of the last frame that is
// still visible to its new place and repaints only the strip scrolled
// into view, the view's frame and its scroll bars.
//
// The copy moves every pixel in the view's area, also those of widgets
// that are not in the view but are drawn in its area: a button floating
// over it in a Stack, a label under a view with no background of its
// own, a neighbour's focus ring, the scroll bar of a ScrollView around
// it. Where such a widget may draw, and where the copy puts those
// pixels, is repainted (#254). What an ancestor of the view paints
// itself under the area is not known and is taken to be one colour
// there, like a window or panel background.

// FrameCopier hosts keep the pixels of the last frame they presented
// (window.Window.PreviousFrame). With one, scrolling copies pixels at
// any buffer age, and parts of an older framebuffer are brought up to
// date by copying rather than repainting.
type FrameCopier interface {
	// PreviousFrame returns the pixels of the frame presented last, or nil
	// when they are not kept. The Root only reads them, before the next
	// Present.
	PreviousFrame() *gfx.Surface
}

// shift is one scrolled view's move this frame.
type shift struct {
	owner *Base
	area  gfx.Rect  // window coordinates: the part that moves rigidly
	d     gfx.Point // the offset grew by d, so the pixels moved by -d
	// hidden is damage of content scrolled out of area, which another
	// scroll in the same frame may bring back.
	hidden region
}

// scrolled records that the content of w inside area (w's coordinates)
// moved by -d. It returns false when the move can't be copied (the view
// is in a popup, under a layer drawn in the window, or mostly shared
// with widgets outside it), and the caller must repaint the view
// instead.
func (r *Root) scrolled(w *Base, area gfx.Rect, d gfx.Point) bool {
	top := w.self
	for t := w.parent; t != nil; t = t.WidgetBase().parent {
		top = t
	}
	if r.nativeLayer(top) != nil {
		return false
	}
	li := -1 // w's layer, -1 for the content
	for i, l := range r.layers {
		if l.Widget == top {
			li = i
		}
	}
	if li < 0 && top != r.content {
		return false
	}
	wr := w.WindowRect()
	a := gfx.Rect{X: wr.X + area.X, Y: wr.Y + area.Y, W: area.W, H: area.H}
	// What of it is visible: inside the window and every clipping
	// ancestor.
	a = a.Intersect(r.windowRect())
	for p := w.parent; p != nil; p = p.WidgetBase().parent {
		if pb := p.WidgetBase(); pb.clip {
			a = a.Intersect(pb.WindowRect())
		}
	}
	if a.Empty() {
		return false
	}
	for _, l := range r.layers[li+1:] {
		if l.win == nil && (l.Modal || !l.Widget.WidgetBase().WindowRect().Inset(-overflowMargin).Intersect(a).Empty()) {
			return false
		}
	}
	// Where widgets outside the view may draw in the area. The copy
	// moves their pixels too: they are repainted where they belong and,
	// by shiftDamage below, where the copy puts them.
	others, ok := strangers(w, a)
	if !ok {
		return false
	}
	// The image of a drag, with its shadow, is over everything.
	if d := r.drag; d != nil && !d.imgRect.Empty() {
		if in := d.imgRect.Inset(-overflowMargin).Intersect(a); !in.Empty() {
			others = others.add(in)
		}
	}
	for i := range r.shifts {
		s := &r.shifts[i]
		if s.owner == w && s.area == a {
			s.d.X += d.X
			s.d.Y += d.Y
			for _, o := range others {
				r.damage(o)
			}
			r.shiftDamage(s, d)
			r.dirty = true
			return true
		}
		if !s.area.Intersect(a).Empty() {
			return false // nested views scrolling together: repaint
		}
	}
	r.shifts = append(r.shifts, shift{owner: w, area: a, d: d})
	for _, o := range others {
		r.damage(o)
	}
	r.shiftDamage(&r.shifts[len(r.shifts)-1], d)
	// The view's frame around the area shows moved content too.
	r.damage(gfx.Rect{X: wr.X, Y: wr.Y, W: wr.W, H: a.Y - wr.Y})
	r.damage(gfx.Rect{X: wr.X, Y: a.Y + a.H, W: wr.W, H: wr.Y + wr.H - a.Y - a.H})
	r.damage(gfx.Rect{X: wr.X, Y: a.Y, W: a.X - wr.X, H: a.H})
	r.damage(gfx.Rect{X: a.X + a.W, Y: a.Y, W: wr.X + wr.W - a.X - a.W, H: a.H})
	r.dirty = true
	return true
}

// strangers returns the parts of a, the area of w's scrolled content in
// window coordinates, where a widget that is not in w's subtree may
// draw: the siblings of w and of its ancestors with their subtrees,
// under the area or over it, and the scroll bars of a ScrollView around
// w. A widget draws inside its rectangle, but for the lean of a synthetic
// italic, and an Overflower up to overflowMargin outside it. ok is false
// when they share so much of the area that a copy saves little, or when an
// ancestor draws over its children where it alone knows (an OverPainter).
func strangers(w *Base, a gfx.Rect) (parts region, ok bool) {
	// Half the area is the limit: past it the view is repainted.
	limit := area(a) / 2
	add := func(part gfx.Rect) bool {
		if part = part.Intersect(a); !part.Empty() {
			parts = parts.add(part)
		}
		return parts.area() < limit
	}
	// walk visits x's subtree as paintTree does for a clip of a.
	var walk func(x Widget, clip gfx.Rect) bool
	walk = func(x Widget, clip gfx.Rect) bool {
		b := x.WidgetBase()
		if b.hidden || b.rect.Empty() {
			return true
		}
		wr := b.WindowRect()
		reach := wr.Inset(-overflowMargin)
		over := overflows(x)
		if !over && reach.Intersect(clip).Empty() {
			return true // paintTree culls it, and its subtree
		}
		own := wr
		if over {
			own = reach
		} else if l, ok := x.(leaner); ok {
			own = wr.Inset(-l.inkReach())
		}
		if !add(own.Intersect(clip)) {
			return false
		}
		if b.clip {
			if clip = clip.Intersect(wr); clip.Empty() {
				return true
			}
		}
		for _, c := range b.children {
			if !walk(c, clip) {
				return false
			}
		}
		return true
	}
	node := w.self
	for p := w.parent; p != nil; p = p.WidgetBase().parent {
		pb := p.WidgetBase()
		for _, c := range pb.children {
			if c != node && !walk(c, a) {
				return nil, false
			}
		}
		if _, over := p.(OverPainter); over {
			sv, isView := p.(*ScrollView)
			if !isView {
				return nil, false
			}
			for _, strip := range sv.s.barStrips(pb.WindowRect()) {
				if !add(strip) {
					return nil, false
				}
			}
		}
		node = p
	}
	return parts, true
}

// shiftDamage moves damage already recorded for the content of s along
// with its pixels, now that it scrolled by d, so it is repainted where
// its stale pixels end up. Damage outside the area may be of a part of
// the content that is scrolled or clipped away; it can't be told from a
// neighbour's, so it is moved too, and kept aside until it comes into
// the area.
func (r *Root) shiftDamage(s *shift, d gfx.Point) {
	old := append(slices.Clone(r.damaged), s.hidden...)
	s.hidden = nil
	for _, x := range old {
		x.X -= d.X
		x.Y -= d.Y
		in := x.Intersect(s.area)
		if !in.Empty() {
			r.damaged = r.damaged.add(in)
		}
		if in != x {
			s.hidden = s.hidden.add(x)
		}
	}
}

// fieldScrollArea is the moving part of a scrolled field (List,
// TextArea): inside its border and focus ring, and clear of its rounded
// corners.
func fieldScrollArea(b *Base) gfx.Rect {
	t := b.Theme()
	in := math.Ceil(max(t.BorderWidth, t.FocusWidth)) + 1
	iy := max(in, math.Ceil(t.Radius))
	r := b.Bounds()
	return gfx.Rect{X: in, Y: iy, W: r.W - 2*in, H: r.H - 2*iy}
}

// blit is a planned copy in device pixels.
type blit struct {
	sx, sy, w, h, dx, dy int
}

// planShifts turns this frame's scrolls into copies. Parts that can't
// be copied (fractional device offsets, no source pixels) and the
// strips scrolled into view are added to dmg; every moved area is
// returned in moved, as the pixels there changed.
func (r *Root) planShifts(canCopy bool, scale float64, dmg region) (blits []blit, out, moved region) {
	out = dmg
	for _, s := range r.shifts {
		a := s.area
		moved = moved.add(a)
		// The area's whole device pixels, and the move in device
		// pixels. The slivers outside whole pixels are repainted.
		x0, y0 := math.Ceil(a.X*scale-1e-6), math.Ceil(a.Y*scale-1e-6)
		x1, y1 := math.Floor((a.X+a.W)*scale+1e-6), math.Floor((a.Y+a.H)*scale+1e-6)
		ddx, ddy := s.d.X*scale, s.d.Y*scale
		integral := math.Abs(ddx-math.Round(ddx)) < 1e-6 && math.Abs(ddy-math.Round(ddy)) < 1e-6
		mx, my := int(math.Round(ddx)), int(math.Round(ddy))
		w, h := int(x1-x0)-abs(mx), int(y1-y0)-abs(my)
		if !canCopy || !integral || w <= 0 || h <= 0 {
			out = out.add(a)
			continue
		}
		b := blit{sx: int(x0), sy: int(y0), w: w, h: h, dx: int(x0), dy: int(y0)}
		if mx > 0 {
			b.sx += mx
		} else {
			b.dx -= mx
		}
		if my > 0 {
			b.sy += my
		} else {
			b.dy -= my
		}
		blits = append(blits, b)
		// Everything in the area the copy did not fill.
		dst := gfx.Rect{X: float64(b.dx) / scale, Y: float64(b.dy) / scale, W: float64(w) / scale, H: float64(h) / scale}
		for _, e := range subtract(a, dst) {
			out = out.add(e)
		}
	}
	r.shifts = r.shifts[:0]
	return blits, out, moved
}

// catchUp returns the device pixels of copies, the parts of an older
// framebuffer that are brought up to date from the last frame, without
// those that this frame draws over anyway: where it paints, and where its
// blits put moved pixels. While a view scrolls that is most of them, as the
// whole view changed in the frame before too.
func catchUp(copies, paint region, blits []blit, scale float64) []image.Rectangle {
	var todo []image.Rectangle
	for _, c := range copies {
		x0, y0 := int(math.Floor(c.X*scale+1e-6)), int(math.Floor(c.Y*scale+1e-6))
		x1, y1 := int(math.Ceil((c.X+c.W)*scale-1e-6)), int(math.Ceil((c.Y+c.H)*scale-1e-6))
		todo = append(todo, image.Rect(x0, y0, x1, y1))
	}
	cut := func(hole image.Rectangle) {
		if hole.Empty() || len(todo) > 4*maxRects {
			return // enough pieces: copying a little twice costs less
		}
		var rest []image.Rectangle
		for _, t := range todo {
			i := t.Intersect(hole)
			if i.Empty() {
				rest = append(rest, t)
				continue
			}
			for _, r := range [4]image.Rectangle{
				{Min: t.Min, Max: image.Pt(t.Max.X, i.Min.Y)},                      // above
				{Min: image.Pt(t.Min.X, i.Max.Y), Max: t.Max},                      // below
				{Min: image.Pt(t.Min.X, i.Min.Y), Max: image.Pt(i.Min.X, i.Max.Y)}, // left
				{Min: image.Pt(i.Max.X, i.Min.Y), Max: image.Pt(t.Max.X, i.Max.Y)}, // right
			} {
				if !r.Empty() {
					rest = append(rest, r)
				}
			}
		}
		todo = rest
	}
	for _, b := range blits {
		cut(image.Rect(b.dx, b.dy, b.dx+b.w, b.dy+b.h))
	}
	for _, p := range paint {
		cut(image.Rect(int(math.Ceil(p.X*scale-1e-6)), int(math.Ceil(p.Y*scale-1e-6)),
			int(math.Floor((p.X+p.W)*scale+1e-6)), int(math.Floor((p.Y+p.H)*scale+1e-6))))
	}
	return todo
}

// subtract returns a minus b as up to four rectangles.
func subtract(a, b gfx.Rect) []gfx.Rect {
	i := a.Intersect(b)
	if i.Empty() {
		return []gfx.Rect{a}
	}
	var out []gfx.Rect
	add := func(r gfx.Rect) {
		if !r.Empty() {
			out = append(out, r)
		}
	}
	add(gfx.Rect{X: a.X, Y: a.Y, W: a.W, H: i.Y - a.Y})                   // above
	add(gfx.Rect{X: a.X, Y: i.Y + i.H, W: a.W, H: a.Y + a.H - i.Y - i.H}) // below
	add(gfx.Rect{X: a.X, Y: i.Y, W: i.X - a.X, H: i.H})                   // left
	add(gfx.Rect{X: i.X + i.W, Y: i.Y, W: a.X + a.W - i.X - i.W, H: i.H}) // right
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
