package docscan

import (
	"image"
	"math"
	"math/rand"
)

// scene describes a synthetic phone photo of a sheet with a line drawing
// on a desk, for tests that need perspective, clutter and shadows. The
// camera model is a pinhole with square pixels and the principal point at
// the photo's centre, the model estimateAspect assumes.
type scene struct {
	W, H int // photo size in pixels

	SheetW, SheetH float64 // sheet size in mm; zero means 279.4 x 215.9

	// Camera pose in degrees: Tilt turns the sheet's top away from the
	// camera, Pan its right side away, Roll turns it in the image plane.
	Tilt, Pan, Roll float64
	// Focal is the focal length in pixels; zero means 0.75*max(W, H)
	// (a 26 mm-equivalent phone lens on a 4:3 sensor).
	Focal float64
	// Fill is the sheet's untilted width as a fraction of the photo
	// width (zero means 0.7); ShiftX and ShiftY move the sheet, as
	// fractions of the photo's width and height.
	Fill, ShiftX, ShiftY float64

	Desk  float64 // desk gray level; zero means 90
	Paper float64 // paper gray level; zero means 235
	// Objects are drawn on the desk under the sheet: axis-aligned
	// rectangles in photo pixels with a gray level.
	Objects []object

	// Stroke is the ink line width in mm (zero means 0.6).
	Stroke float64
	// Grid is the spacing of the drawing's grid lines in mm; zero means
	// 30 and below zero means no grid (only the border and a circle).
	Grid float64

	// Shadow darkens the photo by the factor 1-Shadow on one side of the
	// line through ShadowAt (photo pixels) with direction angle
	// ShadowAngle (degrees); ShadowSoft is the width of the transition
	// in pixels (zero is a hard edge).
	Shadow, ShadowAngle, ShadowSoft float64
	ShadowAt                        Point

	Noise float64 // Gaussian noise standard deviation, levels
	Seed  int64
}

type object struct {
	R    image.Rectangle
	Gray float64
}

func (s *scene) defaults() {
	if s.SheetW == 0 {
		s.SheetW, s.SheetH = 279.4, 215.9
	}
	if s.Focal == 0 {
		s.Focal = 0.75 * float64(max(s.W, s.H))
	}
	if s.Fill == 0 {
		s.Fill = 0.7
	}
	if s.Desk == 0 {
		s.Desk = 90
	}
	if s.Paper == 0 {
		s.Paper = 235
	}
	if s.Stroke == 0 {
		s.Stroke = 0.6
	}
	if s.Grid == 0 {
		s.Grid = 30
	}
}

// homography returns the sheet(mm)-to-photo mapping.
func (s scene) homography() [9]float64 {
	W, H := float64(s.W), float64(s.H)
	f := s.Focal
	depth := f * s.SheetW / (s.Fill * W)
	rad := math.Pi / 180
	rx, ry, rz := s.Tilt*rad, s.Pan*rad, s.Roll*rad
	Rx := [9]float64{1, 0, 0, 0, math.Cos(rx), -math.Sin(rx), 0, math.Sin(rx), math.Cos(rx)}
	Ry := [9]float64{math.Cos(ry), 0, math.Sin(ry), 0, 1, 0, -math.Sin(ry), 0, math.Cos(ry)}
	Rz := [9]float64{math.Cos(rz), -math.Sin(rz), 0, math.Sin(rz), math.Cos(rz), 0, 0, 0, 1}
	R := mulH(Rz, mulH(Ry, Rx))
	t := [3]float64{
		-R[0]*s.SheetW/2 - R[1]*s.SheetH/2 + s.ShiftX*W*depth/f,
		-R[3]*s.SheetW/2 - R[4]*s.SheetH/2 + s.ShiftY*H*depth/f,
		-R[6]*s.SheetW/2 - R[7]*s.SheetH/2 + depth,
	}
	M := [9]float64{R[0], R[1], t[0], R[3], R[4], t[1], R[6], R[7], t[2]}
	K := [9]float64{f, 0, W / 2, 0, f, H / 2, 0, 0, 1}
	Hm := mulH(K, M)
	for i := range Hm {
		Hm[i] /= Hm[8]
	}
	return Hm
}

// corners returns the sheet's true corners in the photo, clockwise from
// top-left.
func (s scene) corners() [4]Point {
	s.defaults()
	Hm := s.homography()
	return [4]Point{
		applyH(Hm, Point{0, 0}), applyH(Hm, Point{s.SheetW, 0}),
		applyH(Hm, Point{s.SheetW, s.SheetH}), applyH(Hm, Point{0, s.SheetH}),
	}
}

// inv3 inverts a 3x3 matrix.
func inv3(m [9]float64) [9]float64 {
	a, b, c, d, e, f, g, h, i := m[0], m[1], m[2], m[3], m[4], m[5], m[6], m[7], m[8]
	A, B, C := e*i-f*h, -(d*i - f*g), d*h-e*g
	det := a*A + b*B + c*C
	return [9]float64{
		A / det, -(b*i - c*h) / det, (b*f - c*e) / det,
		B / det, (a*i - c*g) / det, -(a*f - c*d) / det,
		C / det, -(a*h - b*g) / det, (a*e - b*d) / det,
	}
}

// inkAt reports whether sheet position (u, v) in mm is on a line of the
// test drawing: a border 10 mm in, a grid of lines Grid mm apart, and a
// circle.
func (s scene) inkAt(u, v float64) bool {
	hw := s.Stroke / 2
	near := func(a, b float64) bool { return math.Abs(a-b) <= hw }
	in := func(a, lo, hi float64) bool { return a >= lo-hw && a <= hi+hw }
	m := 10.0
	W, H := s.SheetW, s.SheetH
	if (near(u, m) || near(u, W-m)) && in(v, m, H-m) || (near(v, m) || near(v, H-m)) && in(u, m, W-m) {
		return true
	}
	for x := m + s.Grid; s.Grid > 0 && x < W-m-5; x += s.Grid {
		if near(u, x) && in(v, m+20, H-m-20) {
			return true
		}
	}
	for y := m + s.Grid; s.Grid > 0 && y < H-m-5; y += s.Grid {
		if near(v, y) && in(u, m+20, W-m-20) {
			return true
		}
	}
	return near(math.Hypot(u-W/2, v-H/2), 40)
}

// render draws the photo. Each pixel averages 3x3 samples, so edges and
// lines are antialiased.
func (s scene) render() *image.Gray {
	s.defaults()
	Hm := s.homography()
	inv := inv3(Hm)
	g := image.NewGray(image.Rect(0, 0, s.W, s.H))
	rng := rand.New(rand.NewSource(s.Seed))
	sa, ca := math.Sin(s.ShadowAngle*math.Pi/180), math.Cos(s.ShadowAngle*math.Pi/180)
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			sum := 0.0
			for j := 0; j < 3; j++ {
				for i := 0; i < 3; i++ {
					px, py := float64(x)+(float64(i)+0.5)/3, float64(y)+(float64(j)+0.5)/3
					v := s.Desk
					for _, o := range s.Objects {
						if px >= float64(o.R.Min.X) && px < float64(o.R.Max.X) && py >= float64(o.R.Min.Y) && py < float64(o.R.Max.Y) {
							v = o.Gray
						}
					}
					u := applyH(inv, Point{px, py})
					if u.X >= 0 && u.X <= s.SheetW && u.Y >= 0 && u.Y <= s.SheetH {
						v = s.Paper
						if s.inkAt(u.X, u.Y) {
							v = 30
						}
					}
					if s.Shadow > 0 {
						// signed distance from the shadow line
						d := -(px-s.ShadowAt.X)*sa + (py-s.ShadowAt.Y)*ca
						k := 0.0
						if s.ShadowSoft > 0 {
							k = math.Min(1, math.Max(0, d/s.ShadowSoft+0.5))
						} else if d > 0 {
							k = 1
						}
						v *= 1 - s.Shadow*k
					}
					sum += v
				}
			}
			v := sum/9 + rng.NormFloat64()*s.Noise
			g.Pix[y*s.W+x] = uint8(math.Min(255, math.Max(0, v+0.5)))
		}
	}
	return g
}

// cornerErr returns the largest distance between found and true corners.
func cornerErr(a, b [4]Point) float64 {
	e := 0.0
	for i := range a {
		e = math.Max(e, dist(a[i], b[i]))
	}
	return e
}
