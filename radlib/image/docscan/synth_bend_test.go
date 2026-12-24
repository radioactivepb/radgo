package docscan

import "math"

// paperBend describes paper that does not lie flat: a curl and up to two
// folds, each a height over the desk that changes in one direction only, as
// paper bends. The camera sees a raised spot moved away from the point under
// it, and that, not the height, is what a flattened photo suffers from. The
// zero value is flat paper.
type paperBend struct {
	// Curl is the height of the middle of a sheet curled like a piece of a
	// roll, relative to its ends, which are CurlDir apart, in degrees: 0
	// lifts the middle between the left and right sides, 90 that between
	// the top and the bottom.
	Curl, CurlDir float64
	// Folds are creases that stand up from the desk.
	Folds [2]crease
	// Shift is the most the camera sees anything moved, in mm on the sheet:
	// all heights are scaled together to give it. Zero is flat paper.
	Shift float64

	// Set by place: the camera over the sheet, the scale of the heights,
	// and the size of the sheet.
	camX, camY, camZ, scale, w, h float64
}

// crease is a ridge through X, Y (shares of the sheet's width and height)
// that falls off to both sides along Dir (degrees) over Reach mm.
type crease struct{ Height, X, Y, Dir, Reach float64 }

// place sets the bend up under the scene's camera.
func (b *paperBend) place(s *scene) {
	if b.Shift <= 0 {
		return
	}
	R, t := s.pose()
	b.w, b.h, b.scale = s.SheetW, s.SheetH, 1
	b.camX = -(R[0]*t[0] + R[3]*t[1] + R[6]*t[2])
	b.camY = -(R[1]*t[0] + R[4]*t[1] + R[7]*t[2])
	b.camZ = R[2]*t[0] + R[5]*t[1] + R[8]*t[2]
	for range 8 {
		most := 0.0
		for i := range 41 {
			for j := range 41 {
				p := Point{b.w * float64(i) / 40, b.h * float64(j) / 40}
				most = math.Max(most, dist(p, b.seen(p)))
			}
		}
		b.scale *= b.Shift / most
	}
}

// curlHeight returns the height a(1-(s/half)²) at s, and how much shorter
// the sheet looks from above between 0 and s, since it runs uphill: half the
// slope squared, to second order.
func curlHeight(a, s, half float64) (z, short float64) {
	k := a / (half * half)
	return a - k*s*s, 2 * k * k * s * s * s / 3
}

// creaseHeight is the same for a tent a(1-|s|/reach)² with a rounded top.
func creaseHeight(a, s, reach float64) (z, short float64) {
	const round = 3.0
	r := math.Sqrt(s*s+round*round) - round
	q := math.Max(0, 1-r/reach)
	return a * q * q, math.Copysign(2*a*a/(3*reach)*(1-q*q*q), s)
}

// seen maps a sheet position to where the camera sees it on the plane of
// the desk, both in mm.
func (b *paperBend) seen(p Point) Point {
	if b.Shift <= 0 {
		return p
	}
	z, x, y := 0.0, p.X, p.Y
	add := func(at Point, dir float64, height func(s float64) (float64, float64)) {
		sin, cos := math.Sincos(dir * math.Pi / 180)
		h, short := height((p.X-at.X)*cos + (p.Y-at.Y)*sin)
		z += h
		x -= short * cos
		y -= short * sin
	}
	if b.Curl != 0 {
		sin, cos := math.Sincos(b.CurlDir * math.Pi / 180)
		half := (b.w*math.Abs(cos) + b.h*math.Abs(sin)) / 2
		add(Point{b.w / 2, b.h / 2}, b.CurlDir, func(s float64) (float64, float64) { return curlHeight(b.Curl*b.scale, s, half) })
	}
	for _, f := range b.Folds {
		if f.Height != 0 {
			add(Point{b.w * f.X, b.h * f.Y}, f.Dir, func(s float64) (float64, float64) { return creaseHeight(f.Height*b.scale, s, f.Reach) })
		}
	}
	k := z / (b.camZ - z)
	return Point{x + (x-b.camX)*k, y + (y-b.camY)*k}
}

// onSheet is the inverse of seen.
func (b *paperBend) onSheet(q Point) Point {
	if b.Shift <= 0 || q.X < -20 || q.Y < -20 || q.X > b.w+20 || q.Y > b.h+20 {
		return q
	}
	p := q
	for range 12 {
		s := b.seen(p)
		ex, ey := q.X-s.X, q.Y-s.Y
		p.X, p.Y = p.X+ex, p.Y+ey
		if math.Abs(ex)+math.Abs(ey) < 1e-3 {
			break
		}
	}
	return p
}
