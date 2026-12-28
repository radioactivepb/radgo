package yuv

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Line is a place in a plane as it goes along with the pixels of a target:
// A*(2x+1) + B*(2y+1) + C, in samples with 32 bits after the point. A place of
// 0 is the middle of the first sample.
type Line struct{ A, B, C int64 }

// At returns the place for the point (x, y).
func (l Line) At(x, y int) int64 { return l.A*int64(2*x+1) + l.B*int64(2*y+1) + l.C }

// Split returns the first of the two samples around a place, and the weight
// of the second one from 0 to 256.
func Split(v int64) (int, uint32) { return int(v >> 32), (uint32(v)>>23 + 1) >> 1 }

// Place says which samples a pixel is made of: the mean of Taps x Taps
// points in it, each mixed of the four samples around it. The point (i, j)
// in the pixel (x, y) is at (Taps*x+i, Taps*y+j) on the lines.
type Place struct {
	Taps    int
	X, Y    Line // in the luma plane
	CX, CY  Line // in the chroma planes
	Upright bool // X and CX go along with x only, and the others with y
}

// MostTaps is the largest Taps.
const MostTaps = 8

// Chroma says how the chroma planes lie on the luma plane.
type Chroma struct {
	SubX, SubY int     // 1 if they have half as many samples across, down
	AtX, AtY   float64 // where the first one is, in luma samples from the first of those
}

// NewPlace returns the place for a frame that m takes device pixels to, for
// pixels in reach. It reports false if the numbers are too large.
func NewPlace(m gfx.Affine, c Chroma, reach image.Rectangle) (Place, bool) {
	p := Place{Upright: m.B == 0 && m.C == 0}
	// Up to twice smaller, the four samples hold all that is in a pixel.
	step := max(math.Hypot(m.A, m.B), math.Hypot(m.C, m.D))
	if !(step < 1<<20) {
		return p, false
	}
	p.Taps = min(max(int(math.Ceil(step/2-1e-6)), 1), MostTaps)
	n := float64(p.Taps)
	reach = image.Rectangle{Min: reach.Min.Mul(p.Taps), Max: reach.Max.Mul(p.Taps)}
	ok := true
	line := func(a, b, c float64) Line {
		const most = 1 << 30
		x, y := max(reach.Max.X, -reach.Min.X), max(reach.Max.Y, -reach.Min.Y)
		if !(math.Abs(a)*float64(x)+math.Abs(b)*float64(y)+math.Abs(c) < most) {
			ok = false
			return Line{}
		}
		whole := func(v float64) int64 { return int64(math.Round(v * (1 << 32))) }
		// Steps that aren't exact must not take a point on the edge between
		// two samples to the wrong side.
		return Line{whole(a / 2), whole(b / 2), whole(c) + 1<<15}
	}
	p.X = line(m.A/n, m.C/n, m.E-0.5)
	p.Y = line(m.B/n, m.D/n, m.F-0.5)
	kx, ky := 1/float64(int(1)<<c.SubX), 1/float64(int(1)<<c.SubY)
	p.CX = line(m.A/n*kx, m.C/n*kx, (m.E-0.5-c.AtX)*kx)
	p.CY = line(m.B/n*ky, m.D/n*ky, (m.F-0.5-c.AtY)*ky)
	return p, ok
}
