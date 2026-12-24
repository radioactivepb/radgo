package docscan

import (
	"image"
	"math"
	"slices"
)

// rolledMin is how far, in degrees, every side of a sheet must be turned
// from the photo's directions for rolledSheet. On the turned copy the
// photo's own edges are 45° off, so it also keeps them from being taken
// for a sheet's.
const rolledMin = 20

// rolledSheet looks for a sheet turned 20 to 70 degrees in g, as
// edgeSheet does, but on a copy turned by 45 degrees, where its sides run
// roughly along the edges. brightPage cannot do it: it opens the paper's
// region with a square, which cuts the sharp ends off the corners of such
// a sheet. small is g reduced by the factor f. No side is cut: the edge
// of the copy is not the photo's.
func rolledSheet(g, small *image.Gray, f int) (Sheet, bool) {
	t, back := turn45(small)
	if min(t.Rect.Dx(), t.Rect.Dy()) < 16 {
		return Sheet{}, false
	}
	v := closeInk(t)
	for _, s := range houghOutlines(v) {
		if s.Cut != [4]bool{} {
			continue
		}
		s = refineOutline(v, s, 4)
		for i, p := range s.Corners {
			p = back(p)
			s.Corners[i] = Point{p.X * float64(f), p.Y * float64(f)}
		}
		if !shapeOK(g, s) {
			continue
		}
		s = refineOutline(g, s, float64(2*f+2))
		if offAxis(s.Corners) >= rolledMin && checkOutline(g, s, f) {
			return orderSheet(s), true
		}
	}
	return Sheet{}, false
}

// offAxis returns the smallest angle in degrees between a side of q and
// the photo's directions, 0 to 45.
func offAxis(q [4]Point) float64 {
	least := 45.0
	for i := range 4 {
		a, b := q[i], q[(i+1)%4]
		t := math.Mod(math.Abs(math.Atan2(b.Y-a.Y, b.X-a.X))*180/math.Pi, 90)
		least = math.Min(least, math.Min(t, 90-t))
	}
	return least
}

// turn45 returns the middle of g (packed, origin (0, 0)) turned by 45
// degrees, on a square, and the mapping from the square's positions back
// to g's. The square has g's area: a sheet must fill a share of the
// image, and a whole turned sheet does not reach into the photo's
// corners, which are left out. Where the square reaches past g it has the
// middle level of g's border, so that the border looks less like an edge.
func turn45(g *image.Gray) (*image.Gray, func(Point) Point) {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	n := int(math.Sqrt(float64(w) * float64(h)))
	rim := append([]uint8(nil), g.Pix[:w]...)
	rim = append(rim, g.Pix[(h-1)*w:]...)
	for y := range h {
		rim = append(rim, g.Pix[y*w], g.Pix[y*w+w-1])
	}
	slices.Sort(rim)
	fill := rim[len(rim)/2]

	c, half := math.Sqrt2/2, float64(n)/2
	back := func(p Point) Point {
		x, y := p.X-half, p.Y-half
		return Point{c*(x-y) + float64(w)/2, c*(x+y) + float64(h)/2}
	}
	out := image.NewGray(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			v := fill
			if p := back(Point{float64(x) + 0.5, float64(y) + 0.5}); inImage(g, p) {
				v = uint8(levelAt(g, p))
			}
			out.Pix[y*n+x] = v
		}
	}
	return out, back
}
