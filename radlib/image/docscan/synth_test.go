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

	// Draw, when set, replaces the test drawing; see inkAt.
	Draw func(u, v float64) bool
	// Bend lifts the paper off the desk.
	Bend paperBend
	// Worn moves side i of the paper (top, right, bottom, left) out by
	// Worn[i](t) mm, t from 0 to 1 along it: paper that lies flat but is
	// worn or cut askew.
	Worn [4]func(t float64) float64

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
	s.Bend.place(s)
}

// homography returns the sheet(mm)-to-photo mapping.
func (s scene) homography() [9]float64 {
	W, H := float64(s.W), float64(s.H)
	f := s.Focal
	R, t := s.pose()
	M := [9]float64{R[0], R[1], t[0], R[3], R[4], t[1], R[6], R[7], t[2]}
	K := [9]float64{f, 0, W / 2, 0, f, H / 2, 0, 0, 1}
	Hm := mulH(K, M)
	for i := range Hm {
		Hm[i] /= Hm[8]
	}
	return Hm
}

// pose returns the rotation from the sheet to the camera and where the
// camera sees the sheet's corner, in mm.
func (s scene) pose() (R [9]float64, t [3]float64) {
	W, H := float64(s.W), float64(s.H)
	f := s.Focal
	depth := f * s.SheetW / (s.Fill * W)
	rad := math.Pi / 180
	rx, ry, rz := s.Tilt*rad, s.Pan*rad, s.Roll*rad
	Rx := [9]float64{1, 0, 0, 0, math.Cos(rx), -math.Sin(rx), 0, math.Sin(rx), math.Cos(rx)}
	Ry := [9]float64{math.Cos(ry), 0, math.Sin(ry), 0, 1, 0, -math.Sin(ry), 0, math.Cos(ry)}
	Rz := [9]float64{math.Cos(rz), -math.Sin(rz), 0, math.Sin(rz), math.Cos(rz), 0, 0, 0, 1}
	R = mulH(Rz, mulH(Ry, Rx))
	t = [3]float64{
		-R[0]*s.SheetW/2 - R[1]*s.SheetH/2 + s.ShiftX*W*depth/f,
		-R[3]*s.SheetW/2 - R[4]*s.SheetH/2 + s.ShiftY*H*depth/f,
		-R[6]*s.SheetW/2 - R[7]*s.SheetH/2 + depth,
	}
	return R, t
}

// corners returns the sheet's true corners in the photo, clockwise from
// top-left.
func (s scene) corners() [4]Point {
	s.defaults()
	Hm := s.homography()
	q := [4]Point{{0, 0}, {s.SheetW, 0}, {s.SheetW, s.SheetH}, {0, s.SheetH}}
	for i := range q {
		q[i] = applyH(Hm, s.Bend.seen(q[i]))
	}
	return q
}

// onPaper reports whether the sheet position (u, v) in mm is on the paper.
func (s scene) onPaper(u, v float64) bool {
	out := [4]float64{-v, u - s.SheetW, v - s.SheetH, -u}
	for i, o := range out {
		most := 0.0
		if s.Worn[i] != nil {
			t := u / s.SheetW
			if i%2 == 1 {
				t = v / s.SheetH
			}
			most = s.Worn[i](min(max(t, 0), 1))
		}
		if o > most {
			return false
		}
	}
	return true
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
	if s.Draw != nil {
		return s.Draw(u, v)
	}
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
	level := func(x, y int) float64 {
		sum := 0.0
		// How the bend moves things hardly changes within a pixel.
		at := applyH(inv, Point{float64(x) + 0.5, float64(y) + 0.5})
		bent := s.Bend.onSheet(at)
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
				u = Point{u.X + (bent.X - at.X), u.Y + (bent.Y - at.Y)}
				if s.onPaper(u.X, u.Y) {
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
		return sum / 9
	}
	levels := make([]float64, s.W*s.H)
	parallelRows(s.H, func(y0, y1 int) {
		for i := y0 * s.W; i < y1*s.W; i++ {
			levels[i] = level(i%s.W, i/s.W)
		}
	})
	for i, v := range levels {
		g.Pix[i] = uint8(math.Min(255, math.Max(0, v+rng.NormFloat64()*s.Noise+0.5)))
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
