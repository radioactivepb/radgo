package paint

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// opaqueArea holds which pixels of a canvas are known to be opaque, for a
// canvas that can be seen through: LCD text can have colour only there, and
// the CPU doesn't see the pixels. It knows of the ones that solid colours
// cover fully, such as a menu's panel. A pixel that has become opaque in
// another way, or that a row has no room for, counts as one that hasn't.
type opaqueArea struct {
	rows []opaqueRow // none if no pixel is known to be opaque
}

// opaqueRow has the opaque parts of a row, left to right, with gaps
// between them.
type opaqueRow struct {
	n     int
	spans [mostSpans]span
}

const mostSpans = 6

type span struct{ x0, x1 int32 }

// replace makes the pixels x0 to x1 the ones of in, which lie there.
func (r *opaqueRow) replace(x0, x1 int32, in []span) {
	var out [2*mostSpans + 2]span
	n := 0
	add := func(a, b int32) {
		if a >= b {
			return
		}
		if n > 0 && out[n-1].x1 == a {
			out[n-1].x1 = b
			return
		}
		out[n] = span{a, b}
		n++
	}
	for _, s := range r.spans[:r.n] {
		add(s.x0, min(s.x1, x0))
	}
	for _, s := range in {
		add(s.x0, s.x1)
	}
	for _, s := range r.spans[:r.n] {
		add(max(s.x0, x1), s.x1)
	}
	for n > len(r.spans) {
		// The shortest one goes.
		k := 0
		for i, s := range out[:n] {
			if s.x1-s.x0 < out[k].x1-out[k].x0 {
				k = i
			}
		}
		copy(out[k:n], out[k+1:n])
		n--
	}
	r.n = copy(r.spans[:], out[:n])
}

// has reports whether all pixels from x0 to x1 are opaque.
func (r *opaqueRow) has(x0, x1 int32) bool {
	for _, s := range r.spans[:r.n] {
		if s.x0 <= x0 && x1 <= s.x1 {
			return true
		}
	}
	return false
}

// within puts the parts between x0 and x1 in dst, moved by dx.
func (r *opaqueRow) within(dst *[mostSpans]span, x0, x1, dx int32) []span {
	n := 0
	for _, s := range r.spans[:r.n] {
		if a, b := max(s.x0, x0), min(s.x1, x1); a < b {
			dst[n] = span{a + dx, b + dx}
			n++
		}
	}
	return dst[:n]
}

func (o *opaqueArea) reset() { o.rows = o.rows[:0] }

// add notes that the pixels of r, which lie on the canvas of the size, are
// opaque.
func (o *opaqueArea) add(r image.Rectangle, size image.Point) {
	if r.Empty() {
		return
	}
	if len(o.rows) == 0 {
		if cap(o.rows) < size.Y {
			o.rows = make([]opaqueRow, size.Y)
		}
		o.rows = o.rows[:size.Y]
		clear(o.rows)
	}
	x0, x1 := int32(r.Min.X), int32(r.Max.X)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if q := &o.rows[y]; !q.has(x0, x1) {
			q.replace(x0, x1, []span{{x0, x1}})
		}
	}
}

// remove notes that the pixels of r may not be opaque any more.
func (o *opaqueArea) remove(r image.Rectangle) {
	for y := max(r.Min.Y, 0); y < min(r.Max.Y, len(o.rows)); y++ {
		if q := &o.rows[y]; q.n > 0 {
			q.replace(int32(r.Min.X), int32(r.Max.X), nil)
		}
	}
}

// addShape adds the pixels that s covers fully.
func (o *opaqueArea) addShape(s *shape, size image.Point) {
	on := image.Rectangle{Max: size}
	switch s.form {
	case rectForm:
		o.add(s.box.Intersect(on), size)
	case runsForm:
		for _, r := range s.runs {
			y, x0, x1 := int(r.y), int(r.x0), int(r.x1)
			if r.at < 0 {
				o.add(image.Rect(x0, y, x1, y+1).Intersect(on), size)
				continue
			}
			cov := s.cov[r.at:][:x1-x0]
			for i := 0; i < len(cov); i++ {
				j := i
				for j < len(cov) && cov[j] == 255 {
					j++
				}
				if j > i {
					o.add(image.Rect(x0+i, y, x0+j, y+1).Intersect(on), size)
					i = j
				}
			}
		}
	}
}

// copy notes that the pixels r of from are now on o too, with r.Min at at.
// Both parts lie on the canvas of the size.
func (o *opaqueArea) copy(at image.Point, from *opaqueArea, r image.Rectangle, size image.Point) {
	if len(from.rows) == 0 {
		o.remove(image.Rectangle{Min: at, Max: at.Add(r.Size())})
		return
	}
	if len(o.rows) == 0 {
		o.add(image.Rect(0, 0, 1, 1), size) // makes the rows
		o.remove(image.Rect(0, 0, 1, 1))
	}
	h, dx := r.Dy(), int32(at.X-r.Min.X)
	for i := range h {
		if o == from && at.Y > r.Min.Y {
			i = h - 1 - i // from the bottom up, before they are overwritten
		}
		var parts [mostSpans]span
		in := from.rows[r.Min.Y+i].within(&parts, int32(r.Min.X), int32(r.Max.X), dx)
		o.rows[at.Y+i].replace(int32(at.X), int32(at.X+r.Dx()), in)
	}
}

// has returns how much of r is opaque.
func (o *opaqueArea) has(r image.Rectangle) (all, some bool) {
	if len(o.rows) == 0 || r.Empty() {
		return false, false
	}
	all = true
	x0, x1 := int32(r.Min.X), int32(r.Max.X)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		q := &o.rows[y]
		if q.has(x0, x1) {
			some = true
			continue
		}
		all = false
		for _, s := range q.spans[:q.n] {
			some = some || s.x0 < x1 && x0 < s.x1
		}
	}
	return all, some
}

// noteDraw keeps c.opaque up to date with a drawing on the canvas.
func (c *Canvas) noteDraw(s *shape, b brush, sh device.Shader, blend device.Blend) {
	if c.Opaque || !c.p.dev.Info().DualSource {
		c.opaque.reset() // nobody asks
		return
	}
	solid := sh == device.Paint && b.flags&(7<<2) == device.Solid && b.flags>>8&255 == 0 && b.word>>24 == 255
	switch {
	case blend == device.Over:
		if solid {
			c.opaque.addShape(s, c.size)
		}
	case blend == lcdBlend: // these leave what is opaque so
	case blend == device.Replace && solid && s.form == rectForm:
		c.opaque.addShape(s, c.size)
	default:
		c.opaque.remove(s.box)
	}
}
