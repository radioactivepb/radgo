package widget

import "git.radon.win/radon/radgo/radui/gfx"

// region is a set of damaged rectangles. Rectangles that overlap enough
// that painting their bounding box costs little more are merged, and
// there are at most maxRects, so far-apart changes are repainted apart
// without the list growing without bound.
type region []gfx.Rect

const maxRects = 8

func area(r gfx.Rect) float64 {
	if r.Empty() {
		return 0
	}
	return r.W * r.H
}

// add adds r.
func (g region) add(r gfx.Rect) region {
	if r.Empty() {
		return g
	}
	for merged := true; merged; {
		merged = false
		for i, e := range g {
			u := union(e, r)
			// Merge when the box wastes little: at most an eighth more
			// than the two areas, or when one holds the other.
			if area(u) <= (area(e)+area(r))*1.125 || !e.Intersect(r).Empty() && area(u) <= area(e)+area(r) {
				r = u
				g = append(g[:i], g[i+1:]...)
				merged = true
				break
			}
		}
	}
	g = append(g, r)
	for len(g) > maxRects {
		// Merge the pair whose box grows least.
		bi, bj, best := 0, 1, -1.0
		for i := range g {
			for j := i + 1; j < len(g); j++ {
				if d := area(union(g[i], g[j])) - area(g[i]) - area(g[j]); best < 0 || d < best {
					bi, bj, best = i, j, d
				}
			}
		}
		u := union(g[bi], g[bj])
		g = append(g[:bj], g[bj+1:]...)
		g[bi] = u
	}
	return g
}

// addAll adds every rectangle of h.
func (g region) addAll(h region) region {
	for _, r := range h {
		g = g.add(r)
	}
	return g
}

// clip intersects every rectangle with c and drops the empty ones.
func (g region) clip(c gfx.Rect) region {
	out := g[:0:0]
	for _, r := range g {
		if r = r.Intersect(c); !r.Empty() {
			out = append(out, r)
		}
	}
	return out
}

// without returns what of g lies outside h.
func (g region) without(h region) region {
	out := append(region(nil), g...)
	for _, r := range h {
		var rest region
		for _, e := range out {
			i := e.Intersect(r)
			if i.Empty() {
				rest = append(rest, e)
				continue
			}
			for _, part := range [...]gfx.Rect{
				{X: e.X, Y: e.Y, W: e.W, H: i.Y - e.Y},
				{X: e.X, Y: i.Y + i.H, W: e.W, H: e.Y + e.H - i.Y - i.H},
				{X: e.X, Y: i.Y, W: i.X - e.X, H: i.H},
				{X: i.X + i.W, Y: i.Y, W: e.X + e.W - i.X - i.W, H: i.H},
			} {
				if !part.Empty() {
					rest = append(rest, part)
				}
			}
		}
		out = rest
	}
	return out
}

// bounds returns the box around the region.
func (g region) bounds() gfx.Rect {
	var b gfx.Rect
	for _, r := range g {
		b = union(b, r)
	}
	return b
}

// area returns the summed area of the rectangles (they may overlap a
// little).
func (g region) area() float64 {
	a := 0.0
	for _, r := range g {
		a += area(r)
	}
	return a
}

// covers reports whether the region is all of full.
func (g region) covers(full gfx.Rect) bool {
	return len(g) == 1 && g[0] == full
}
