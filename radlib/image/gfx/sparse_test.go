package gfx

import (
	"bytes"
	"image"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// plainRaster is the rasterizer without any shortcut, kept as the
// reference for the real one: it knows nothing of blocks, sums every cell
// of every row, and paints one pixel at a time, which also keeps the
// painters' shortcuts for long spans out. It must not be made faster, and
// must share no code with raster.go but clamp and finite.
type plainRaster struct {
	box, vis image.Rectangle
	acc      []float32 // vis.Dy() rows of box.Dx()+2 cells
}

func newPlainRaster(box, vis image.Rectangle, polys []polyline) *plainRaster {
	r := &plainRaster{box: box, vis: vis.Intersect(box)}
	r.acc = make([]float32, (box.Dx()+2)*r.vis.Dy())
	for _, pl := range polys {
		if len(pl.pts) < 2 {
			continue
		}
		prev := pl.pts[len(pl.pts)-1]
		for _, p := range pl.pts {
			r.line(prev, p)
			prev = p
		}
	}
	return r
}

func (r *plainRaster) line(p0, p1 Point) {
	if !finite(p0) || !finite(p1) {
		return
	}
	ox, oy := float64(r.box.Min.X), float64(r.box.Min.Y)
	x0, y0, x1, y1 := p0.X-ox, p0.Y-oy, p1.X-ox, p1.Y-oy
	if y0 == y1 {
		return
	}
	flip := x0 > x1
	if flip {
		x0, y0, x1, y1 = x1, y1, x0, y0
	}
	e := func(ax, ay, bx, by float64) {
		ay, by = clamp(ay, -1<<60, 1<<60), clamp(by, -1<<60, 1<<60)
		if flip {
			ax, ay, bx, by = bx, by, ax, ay
		}
		r.edge(ax, ay, bx, by)
	}
	w := float64(r.box.Dx())
	if x0 >= w {
		return
	}
	if x0 < 0 {
		if x1 <= 0 {
			e(0, y0, 0, y1)
			return
		}
		ym := y0 + (y1/2-y0/2)*((-x0/2)/(x1/2-x0/2))*2
		e(0, y0, 0, ym)
		x0, y0 = 0, ym
	}
	if x1 > w {
		x1, y1 = w, y0+(y1/2-y0/2)*(((w-x0)/2)/(x1/2-x0/2))*2
	}
	e(x0, y0, x1, y1)
}

func (r *plainRaster) edge(x0, y0, x1, y1 float64) {
	dir := 1.0
	if y0 > y1 {
		x0, y0, x1, y1 = x1, y1, x0, y0
		dir = -1
	}
	if !(y1-y0 > 1e-9) {
		return
	}
	dxdy := (x1 - x0) / (y1 - y0)
	w := float64(r.box.Dx())
	for i := range r.vis.Dy() {
		y := r.vis.Min.Y - r.box.Min.Y + i
		top, bot := math.Max(float64(y), y0), math.Min(float64(y+1), y1)
		if !(top < bot) {
			continue
		}
		d := (bot - top) * dir
		xa := clamp(x0+(top-y0)*dxdy, 0, w)
		xb := clamp(x0+(bot-y0)*dxdy, 0, w)
		lo, hi := math.Min(xa, xb), math.Max(xa, xb)
		row := r.acc[i*(r.box.Dx()+2):][:r.box.Dx()+2]
		first, last := int(math.Floor(lo)), int(math.Ceil(hi))
		if last <= first+1 {
			xm := 0.5*(xa+xb) - float64(first)
			row[first] += float32(d * (1 - xm))
			row[first+1] += float32(d * xm)
			continue
		}
		s := 1 / (hi - lo)
		x0f, x1f := lo-float64(first), hi-float64(last)+1
		a0 := 0.5 * s * (1 - x0f) * (1 - x0f)
		am := 0.5 * s * x1f * x1f
		row[first] += float32(d * a0)
		if last == first+2 {
			row[first+1] += float32(d * (1 - a0 - am))
		} else {
			a1 := s * (1.5 - x0f)
			row[first+1] += float32(d * (a1 - a0))
			for x := first + 2; x < last-1; x++ {
				row[x] += float32(d * s)
			}
			a2 := a1 + float64(last-first-3)*s
			row[last-1] += float32(d * (1 - a2 - am))
		}
		row[last] += float32(d * am)
	}
}

// each calls f with the coverage of every pixel of vis.
func (r *plainRaster) each(rule FillRule, aliased bool, f func(x, y int, v uint8)) {
	for i := range r.vis.Dy() {
		var a float32
		for x, d := range r.acc[i*(r.box.Dx()+2):][:r.box.Dx()] {
			a += d
			if x += r.box.Min.X; x < r.vis.Min.X || x >= r.vis.Max.X {
				continue
			}
			c := float32(math.Abs(float64(a)))
			if rule == EvenOdd {
				c = float32(math.Mod(float64(c), 2))
				if c > 1 {
					c = 2 - c
				}
			} else if c > 1 {
				c = 1
			}
			v := uint8(c*255 + 0.5)
			if aliased {
				v = 0
				if c >= 0.5 {
					v = 255
				}
			}
			f(x, r.vis.Min.Y+i, v)
		}
	}
}

// plainFill is Surface.composePolys with the plain rasterizer.
func plainFill(s *Surface, polys []polyline, rule FillRule, paint Paint) {
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	s.compose(box, func() {
		vis := box.Intersect(s.st.clip)
		pt := s.painterFor(paint)
		if pt == nil || vis.Empty() {
			return
		}
		pt = s.wrap(pt)
		newPlainRaster(box.Intersect(s.Bounds()), vis, polys).each(rule, s.st.aliased, func(x, y int, v uint8) {
			if v != 0 {
				pt.span(s, x, y, []uint8{v})
			}
		})
	})
}

// edgeWidths are the widths at which a row of w+2 cells just fits, just
// doesn't fit and half fits blocks of 64 cells and words of 64 blocks.
var edgeWidths = []int{1, 2, 61, 62, 63, 64, 65, 126, 127, 128, 129, 4030, 4031, 4094, 4095, 4096, 4097, 8190, 8191, 8192}

// randSparsePath returns shapes on [0, w) x [0, h) that leave plenty of
// empty and solid pixels between their edges, and some that don't.
func randSparsePath(r *rand.Rand, w, h float64) *Path {
	x := func() float64 { return w * (r.Float64()*1.5 - 0.25) }
	y := func() float64 { return h * (r.Float64()*1.5 - 0.25) }
	p := NewPath()
	for range 1 + r.IntN(4) {
		switch r.IntN(6) {
		case 0:
			p.RoundRect(Rect{x(), y(), x(), y()}, 8)
		case 1:
			p.Rect(Rect{math.Floor(x()), math.Floor(y()), math.Floor(x()), math.Floor(y())})
		case 2:
			p.Ellipse(x(), y(), math.Abs(x())/2, math.Abs(y())/2)
		case 3:
			// Tall thin bars, far apart: many spans in one row.
			for range 1 + r.IntN(8) {
				p.Rect(Rect{x(), y(), r.Float64() * 5, h})
			}
		case 4:
			p.MoveTo(x(), y()).CubicTo(x(), y(), x(), y(), x(), y()).LineTo(x(), y()).Close()
		case 5:
			// Edges on the borders of blocks.
			x0, x1 := math.Floor(x()/64)*64, math.Floor(x()/64)*64
			p.MoveTo(x0, y()).LineTo(x1, y()).LineTo(x1, y()).LineTo(x0, y()).Close()
		}
	}
	if r.IntN(2) == 0 {
		p.Rule = EvenOdd
	}
	return p
}

func randPaint(r *rand.Rand, w, h float64, img *Surface) Paint {
	col := func() Color {
		c := RGBA(uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255)
		if r.IntN(2) == 0 {
			c.A = uint8(r.IntN(256))
		}
		return c
	}
	pt := func() Point { return Pt(r.Float64()*w, r.Float64()*h) }
	stops := []Stop{{0, col()}, {0.4, col()}, {1, col()}}
	spread := Spread(r.IntN(3))
	switch r.IntN(8) {
	case 0:
		return LinearGradient{Start: pt(), End: pt(), Stops: stops, Spread: spread, Dither: r.IntN(2) == 0}
	case 1:
		return RadialGradient{C0: pt(), R0: w / 20, C1: pt(), R1: w / 3, Stops: stops, Spread: spread}
	case 2:
		return ConicGradient{Center: pt(), Angle: r.Float64(), Stops: stops}
	case 3:
		return Pattern{Image: img, RepeatX: r.IntN(2) == 0, RepeatY: r.IntN(2) == 0}
	}
	return col()
}

// TestSparseMatchesPlain draws random scenes twice, with the real
// rasterizer and with the plain one, and wants the same bytes: both fill
// rules, strokes, every paint and blend mode, with and without
// antialiasing, clips, alpha, and rows of several words of blocks.
func TestSparseMatchesPlain(t *testing.T) {
	n := 1500
	if testing.Short() {
		n = 250
	}
	img := NewSurface(13, 7)
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 37)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	// One surface size after another in one scratch rasterizer, so that
	// leftovers of one scene show in the next.
	var ras rasterizer
	for seed := range uint64(n) {
		r := rand.New(rand.NewPCG(seed, 37))
		w, h := 1+r.IntN(400), 1+r.IntN(50)
		switch {
		case seed%4 == 0:
			w = edgeWidths[int(seed/4)%len(edgeWidths)]
		case seed%50 == 1:
			w = 4097 + r.IntN(5000)
		}
		if w > 1000 {
			h = 1 + r.IntN(8)
		}
		fw, fh := float64(w), float64(h)
		got, want := NewSurface(w, h), NewSurface(w, h)
		both := func(f func(s *Surface)) { f(got); f(want) }
		if r.IntN(3) != 0 {
			both(func(s *Surface) { s.Clear(RGBA(200, 220, 240, 255)) })
		}
		got.ras = ras
		for range 1 + r.IntN(4) {
			both((*Surface).Save)
			clip := NewPath().Ellipse(fw*r.Float64(), fh*r.Float64(), fw/3, fh)
			rect := Rect{math.Floor(fw * r.Float64()), 0, math.Ceil(fw * r.Float64()), fh}
			op, mode, aa, alpha := r.IntN(8), BlendMode(r.IntN(int(Luminosity)+1)), r.IntN(5) != 0, r.IntN(5) == 0
			both(func(s *Surface) {
				if op&1 != 0 {
					s.ClipRect(rect)
				}
				if op&6 == 0 {
					s.ClipPath(clip)
				}
				if op&6 == 2 {
					s.SetBlendMode(mode)
				}
				if alpha {
					s.SetAlpha(0.6)
				}
				s.SetAntialias(aa)
			})
			p, paint := randSparsePath(r, fw, fh), randPaint(r, fw, fh, img)
			if r.IntN(3) == 0 {
				st := StrokeStyle{Width: 0.3 + r.Float64()*6, Join: Join(r.IntN(3)), Cap: Cap(r.IntN(3))}
				got.Stroke(p, st, paint)
				plainFill(want, strokeOutline(p, st, Identity, want.tol()), NonZero, paint)
			} else {
				got.Fill(p, paint)
				plainFill(want, p.flatten(Identity, want.tol()), p.Rule, paint)
			}
			both((*Surface).Restore)
			if !bytes.Equal(got.Pix, want.Pix) {
				i := 0
				for got.Pix[i] == want.Pix[i] {
					i++
				}
				t.Fatalf("seed %d (%dx%d): pixel (%d,%d) differs from the plain rasterizer's", seed, w, h, i%got.Stride/4, i/got.Stride)
			}
		}
		ras = got.ras
	}
	checkClean(t, &ras)
}

// checkClean fails when r would hand values of the last fill to the next.
func checkClean(t *testing.T, r *rasterizer) {
	t.Helper()
	for i, v := range r.acc[:cap(r.acc)] {
		if v != 0 {
			t.Fatalf("cell %d left at %g", i, v)
		}
	}
	for i, v := range r.touch[:cap(r.touch)] {
		if v != 0 {
			t.Fatalf("touch word %d left at %#x", i, v)
		}
	}
}

// TestMasksMatchPlain checks masks and clip masks against the plain
// rasterizer.
func TestMasksMatchPlain(t *testing.T) {
	n := 1500
	if testing.Short() {
		n = 250
	}
	var z Rasterizer
	var buf Mask
	masks := 0
	for seed := range uint64(n) {
		r := rand.New(rand.NewPCG(seed, 3700))
		w, h := sparseSize(r, seed)
		p := randSparsePath(r, float64(w), float64(h))
		m := Translate(float64(r.IntN(200)-100), r.Float64())
		clip := image.Rect(r.IntN(w)-20, r.IntN(h)-5, w, h)
		polys := p.flatten(m, DefaultTolerance)
		box, _ := polyBounds(polys)
		if mask := z.RasterizeClip(&buf, p, m, 0, clip); mask != nil {
			masks++
			frame := box
			if box.Dx() > 1<<14 { // framed by the clip, see RasterizeMaskClip
				frame = box.Intersect(clip)
			}
			plain := newPlainRaster(frame, box.Intersect(clip), polys)
			v := plain.vis
			want := &Mask{W: v.Dx(), H: v.Dy(), Stride: v.Dx(), X: v.Min.X, Y: v.Min.Y, Pix: make([]uint8, v.Dx()*v.Dy())}
			plain.each(p.Rule, false, func(x, y int, c uint8) { want.Pix[(y-v.Min.Y)*want.Stride+x-v.Min.X] = c })
			if !sameMask(mask, want) {
				t.Fatalf("seed %d: mask %s differs from the plain rasterizer's %s", seed, maskString(mask), maskString(want))
			}
		}

		// ClipPath's mask on a surface, whose frame is cut at the surface.
		s := NewSurface(w, h)
		s.ClipRect(Rect{float64(clip.Min.X), float64(clip.Min.Y), float64(clip.Dx()), float64(clip.Dy())})
		s.Concat(m)
		vis := box.Intersect(s.st.clip)
		if vis.Empty() {
			continue
		}
		s.ClipPath(p)
		newPlainRaster(box.Intersect(s.Bounds()), vis, polys).each(p.Rule, false, func(x, y int, c uint8) {
			var g uint8
			if image.Pt(x, y).In(s.st.clip) {
				g = 255
				if s.st.cm != nil {
					g = s.st.cm.row(y)[x-s.st.cm.box.Min.X]
				}
			}
			if g != c {
				t.Fatalf("seed %d: clip mask at (%d,%d) is %d, want %d", seed, x, y, g, c)
			}
		})
	}
	if masks < n/2 {
		t.Errorf("only %d masks", masks)
	}
	checkClean(t, &z.r)
}

func sparseSize(r *rand.Rand, seed uint64) (w, h int) {
	w, h = 1+r.IntN(400), 1+r.IntN(40)
	if seed%4 == 0 {
		w = edgeWidths[int(seed/4)%len(edgeWidths)]
	}
	if w > 1000 {
		h = 1 + r.IntN(8)
	}
	return w, h
}

// TestRunsMatchSurface puts pictures together from Runs and StrokeRuns and
// wants the coverage of a Surface's Fill and Stroke, with and without
// antialiasing, for paths inside and far outside it, under any clip. It
// also checks what Runs promises about its runs.
func TestRunsMatchSurface(t *testing.T) {
	n := 1500
	if testing.Short() {
		n = 250
	}
	var z Rasterizer
	solid, partial := 0, 0
	for seed := range uint64(n + 1) {
		if seed == uint64(n) {
			seed = 364 // a path whose coverage would change if clip were its frame
		}
		r := rand.New(rand.NewPCG(seed, 370))
		w, h := sparseSize(r, seed)
		p := randSparsePath(r, float64(w), float64(h))
		if seed%5 == 1 {
			p = randHugePath(r)
		}
		m := Rotate(r.Float64() * 0.02).Then(Translate(float64(r.IntN(20)-10), r.Float64()))
		clip := image.Rect(r.IntN(w)-20, r.IntN(h)-5, w+9, h+9)
		tol := []float64{0, 0.5}[r.IntN(2)]
		st := StrokeStyle{Width: 0.3 + r.Float64()*6, Join: Join(r.IntN(3)), Cap: Cap(r.IntN(3))}
		if r.IntN(3) == 0 {
			st.Dash = []float64{5, 70}
		}
		stroke := r.IntN(3) == 0

		surface := func(aa bool) *Surface {
			s := NewSurface(w, h)
			s.Tolerance = tol
			s.SetAntialias(aa)
			s.ClipRect(Rect{float64(clip.Min.X), float64(clip.Min.Y), float64(clip.Dx()), float64(clip.Dy())})
			s.Concat(m)
			if stroke {
				s.Stroke(p, st, RGB(255, 255, 255))
			} else {
				s.Fill(p, RGB(255, 255, 255))
			}
			return s
		}
		smooth, hard := surface(true), surface(false)

		got := make([]uint8, w*h)
		bounds := image.Rect(0, 0, w, h)
		py, px, wasSolid := math.MinInt, 0, false
		f := func(y, x0, x1 int, cov []uint8) {
			if x0 >= x1 || y < py || y == py && (x0 < px || x0 == px && (cov == nil) == wasSolid) {
				t.Fatalf("seed %d: run [%d,%d) of row %d (solid %v) after one to %d of row %d (solid %v)", seed, x0, x1, y, cov == nil, px, py, wasSolid)
			}
			py, px, wasSolid = y, x1, cov == nil
			if !image.Rect(x0, y, x1, y+1).In(bounds.Intersect(clip)) {
				t.Fatalf("seed %d: run [%d,%d) of row %d outside the clip", seed, x0, x1, y)
			}
			dst := got[y*w+x0 : y*w+x1]
			if cov == nil {
				solid++
				for i := range dst {
					dst[i] = 255
				}
				return
			}
			partial++
			if len(cov) != x1-x0 || cap(cov) != len(cov) || bytes.IndexByte(cov, 0) >= 0 || bytes.IndexByte(cov, 255) >= 0 {
				t.Fatalf("seed %d: run [%d,%d) of row %d has coverages %v", seed, x0, x1, y, cov)
			}
			copy(dst, cov)
		}
		if stroke {
			z.StrokeRuns(p, st, m, tol, bounds, clip, f)
		} else {
			z.Runs(p, m, tol, bounds, clip, f)
		}
		for i, c := range got {
			if a, b := smooth.Pix[i*4+3], hard.Pix[i*4+3]; a != c || (b == 255) != (c >= 128) {
				t.Fatalf("seed %d (stroke %v): pixel (%d,%d) has coverage %d, the surface %d and %d without antialiasing", seed, stroke, i%w, i/w, c, a, b)
			}
		}
	}
	if solid < n || partial < n {
		t.Errorf("only %d solid runs and %d of edges; the test no longer reaches both", solid, partial)
	}
	checkClean(t, &z.r)
}

// TestRunsBounds moves a path, the bounds and the clip together by whole
// pixels and wants the runs to move along. Coordinates are eighths, so
// that moving them is exact.
func TestRunsBounds(t *testing.T) {
	type run struct {
		y, x0, x1 int
		cov       string
	}
	var z Rasterizer
	r := rand.New(rand.NewPCG(1, 37))
	for i := range 200 {
		p := NewPath().MoveTo(-50, 5)
		for range 5 {
			p.LineTo(float64(r.IntN(3000)-800)/8, float64(r.IntN(600)-150)/8)
		}
		p.Close()
		bounds, clip := image.Rect(0, 0, 200, 40), image.Rect(r.IntN(100), r.IntN(20), 170, 50)
		at := func(d image.Point) (runs []run) {
			z.Runs(p, Translate(float64(d.X), float64(d.Y)), 0, bounds.Add(d), clip.Add(d), func(y, x0, x1 int, cov []uint8) {
				runs = append(runs, run{y - d.Y, x0 - d.X, x1 - d.X, string(cov)})
			})
			return runs
		}
		want := at(image.Point{})
		for _, d := range []image.Point{{1000, 1000}, {-1000, -77}, {13, -5}} {
			if got := at(d); !slices.Equal(got, want) {
				t.Fatalf("path %d moved by %v: %d runs differ from the %d before", i, d, len(got), len(want))
			}
		}
	}
}

// TestRunsNaNTolerance: a tolerance that is not a number is the default,
// as it is for a Surface.
func TestRunsNaNTolerance(t *testing.T) {
	var z Rasterizer
	all := image.Rect(0, 0, 100, 100)
	p := NewPath().Circle(50, 50, 40)
	area := func(tol float64) (fill, stroke int) {
		sum := func(n *int) func(y, x0, x1 int, cov []uint8) {
			return func(y, x0, x1 int, cov []uint8) {
				if cov == nil {
					*n += 255 * (x1 - x0)
				}
				for _, c := range cov {
					*n += int(c)
				}
			}
		}
		z.Runs(p, Identity, tol, all, all, sum(&fill))
		z.StrokeRuns(p, StrokeStyle{Width: 3}, Identity, tol, all, all, sum(&stroke))
		return fill, stroke
	}
	f0, s0 := area(0)
	if f, s := area(math.NaN()); f != f0 || s != s0 || f == 0 || s == 0 {
		t.Errorf("areas %d and %d, want %d and %d", f, s, f0, s0)
	}
}

// TestStrokeScale checks that a stroke is as smooth when scaled up as the
// same ring filled, and that transforms without a scale draw nothing at
// all, not even in a mode that clears the clip.
func TestStrokeScale(t *testing.T) {
	stroke, ring := NewSurface(240, 240), NewSurface(240, 240)
	stroke.Scale(20, 20)
	stroke.Stroke(NewPath().Circle(6, 6, 5), StrokeStyle{Width: 1}, RGB(255, 255, 255))
	p := NewPath().Circle(120, 120, 110).Circle(120, 120, 90)
	p.Rule = EvenOdd
	ring.Fill(p, RGB(255, 255, 255))
	for i := 3; i < len(ring.Pix); i += 4 {
		if a, b := int(stroke.Pix[i]), int(ring.Pix[i]); a-b > 64 || b-a > 64 {
			t.Fatalf("pixel (%d,%d): stroke %d, ring %d", i/4%240, i/4/240, a, b)
		}
	}
	nan, inf := math.NaN(), math.Inf(1)
	for _, m := range []Affine{{}, {A: nan, D: 1}, {A: inf, D: inf}} {
		s := NewSurface(20, 20)
		s.Clear(RGB(9, 8, 7))
		want := bytes.Clone(s.Pix)
		s.SetTransform(m)
		s.SetBlendMode(DstIn)
		s.Stroke(NewPath().Circle(6, 6, 5), StrokeStyle{Width: 1}, RGB(255, 255, 255))
		if !bytes.Equal(s.Pix, want) {
			t.Errorf("a stroke under %v changed pixels", m)
		}
	}
}

// TestRunsLimits covers paths without runs, a huge one, and allocations.
func TestRunsLimits(t *testing.T) {
	var z Rasterizer
	calls := 0
	count := func(y, x0, x1 int, cov []uint8) { calls++ }
	huge := NewPath().Rect(Rect{-1e7, -1e7, 2e7, 2e7})
	cell := image.Rect(0, 0, 9, 9)
	for name, f := range map[string]func(){
		"nil":          func() { z.Runs(nil, Identity, 0, cell, cell, count) },
		"empty":        func() { z.Runs(NewPath(), Identity, 0, cell, cell, count) },
		"empty clip":   func() { z.Runs(huge, Identity, 0, cell, image.Rectangle{}, count) },
		"empty bounds": func() { z.Runs(huge, Identity, 0, image.Rectangle{}, cell, count) },
		"missed":       func() { z.Runs(NewPath().Circle(50, 50, 9), Identity, 0, cell, cell, count) },
		"clip outside": func() { z.Runs(huge, Identity, 0, cell, cell.Add(image.Pt(9, 0)), count) },
		"nil stroke":   func() { z.StrokeRuns(nil, StrokeStyle{Width: 2}, Identity, 0, cell, cell, count) },
		"flat stroke":  func() { z.StrokeRuns(NewPath().Circle(5, 5, 3), StrokeStyle{Width: 2}, Affine{}, 0, cell, cell, count) },
	} {
		if f(); calls != 0 {
			t.Fatalf("%s: %d runs, want none", name, calls)
		}
	}
	z.Runs(huge, Rotate(1), 0, image.Rect(0, 0, 20000, 9), image.Rect(7, 3, 19007, 5), func(y, x0, x1 int, cov []uint8) {
		if calls++; x0 != 7 || x1 != 19007 || cov != nil {
			t.Errorf("row %d: run [%d,%d), solid %v; want one solid run", y, x0, x1, cov == nil)
		}
	})
	if calls != 2 {
		t.Errorf("%d runs in 2 rows", calls)
	}
	p := NewPath().Circle(3000, 20, 3000).Circle(300, 20, 15)
	all := image.Rect(0, 0, 6000, 40)
	if a := testing.AllocsPerRun(20, func() { z.Runs(p, Identity, 0, all, all, count) }); a != 0 {
		t.Errorf("warm Runs: %v allocations, want 0", a)
	}
}

// TestSparseWidths ends edges at the right border of rows whose cells just
// fill, or just overflow, the blocks and the words that note them.
func TestSparseWidths(t *testing.T) {
	var z Rasterizer
	for _, w := range edgeWidths {
		p := NewPath().MoveTo(0, 0).LineTo(float64(w), 0).LineTo(float64(w), 3).Close()
		p.Rect(Rect{float64(w) - 0.5, 0, 0.5, 3})
		polys := p.flatten(Identity, DefaultTolerance)
		m := z.Rasterize(nil, p, Identity, 0)
		if m == nil || m.W != w || m.H != 3 {
			t.Fatalf("width %d: mask %s", w, maskString(m))
		}
		newPlainRaster(image.Rect(0, 0, w, 3), image.Rect(0, 0, w, 3), polys).each(NonZero, false, func(x, y int, v uint8) {
			if g := m.Pix[y*w+x]; g != v {
				t.Fatalf("width %d: pixel (%d,%d) is %d, want %d", w, x, y, g, v)
			}
		})
		if z.r.dirty {
			t.Fatal("still marked dirty after a fill: the next one clears everything")
		}
		checkClean(t, &z.r)
	}
}

// TestCoverageAliased checks around the exact halves what Runs' doc says of
// drawing without antialiasing: it fills the pixels with a coverage of 128 or more.
func TestCoverageAliased(t *testing.T) {
	half := math.Float32bits(0.5)
	for _, rule := range []FillRule{NonZero, EvenOdd} {
		for d := -2000; d <= 2000; d++ {
			a := math.Float32frombits(uint32(int(half) + d))
			for _, a := range []float32{a, -a, 2 - a, 2 + a, float32(d) / 700} {
				if v, on := coverage(a, rule, false), coverage(a, rule, true); on != 0 && on != 255 || (v >= 128) != (on == 255) {
					t.Fatalf("rule %v, sum %g: coverage %d, aliased %d", rule, a, v, on)
				}
			}
		}
	}
}

// A painter, or a function given to Runs, that panics half-way must not
// spoil the shapes drawn after it.
func TestPanicLeavesNothing(t *testing.T) {
	panics := func(f func()) (did bool) {
		defer func() { did = recover() != nil }()
		f()
		return false
	}
	shapes := func(s *Surface) {
		s.Clear(Color{})
		s.Fill(NewPath().Circle(16, 9, 8), RGB(1, 2, 3))
		s.Fill(NewPath().RoundRect(Rect{0, 0, 300, 40}, 9), RGBA(99, 2, 3, 100))
	}
	s, want := NewSurface(300, 40), NewSurface(300, 40)
	bad := &Surface{Pix: make([]byte, 40), Stride: 40, W: 10, H: 10} // Pix is too short
	if !panics(func() { s.Fill(NewPath().Circle(150, 20, 18), Pattern{Image: bad, RepeatX: true, RepeatY: true}) }) {
		t.Fatal("no panic; this test needs another bad paint")
	}
	shapes(s)
	shapes(want)
	if !bytes.Equal(s.Pix, want.Pix) {
		t.Error("a fill that panicked left something behind")
	}
	checkClean(t, &s.ras)

	var z Rasterizer
	p := NewPath().Circle(150, 20, 18)
	n := 0
	if !panics(func() {
		z.Runs(p, Identity, 0, image.Rect(0, 0, 300, 40), image.Rect(0, 0, 300, 40), func(y, x0, x1 int, cov []uint8) {
			if n++; n == 20 {
				panic("stop")
			}
		})
	}) {
		t.Fatal("no panic")
	}
	small := NewPath().Circle(9, 9, 7)
	if !sameMask(z.Rasterize(nil, small, Identity, 0), RasterizeMask(small, Identity, 0)) {
		t.Error("a Runs that panicked left something behind")
	}
	checkClean(t, &z.r)
}

// BenchmarkFill4K repaints a 3840x2160 surface with shapes that are
// mostly inside or mostly outside: the work the block shortcuts save.
func BenchmarkFill4K(b *testing.B) {
	const w, h = 3840, 2160
	chart := NewPath().MoveTo(0, h/2)
	for x := 8.0; x <= w; x += 8 {
		chart.LineTo(x, h/2+h/2.5*math.Sin(x/300)*math.Cos(x/37))
	}
	round := NewPath().RoundRect(Rect{0.5, 0.5, w - 1, h - 1}, 24)
	ring := NewPath().Circle(w/2, h/2, 1000).Circle(w/2, h/2, 990)
	ring.Rule = EvenOdd
	for _, c := range []struct {
		name string
		draw func(s *Surface)
	}{
		{"roundrect", func(s *Surface) { s.Fill(round, RGB(40, 60, 90)) }},
		{"translucent", func(s *Surface) { s.Fill(round, RGBA(40, 60, 90, 128)) }},
		{"chart", func(s *Surface) { s.Stroke(chart, StrokeStyle{Width: 3}, RGB(200, 60, 90)) }},
		{"ring", func(s *Surface) { s.Fill(ring, RGB(200, 60, 90)) }},
	} {
		b.Run(c.name, func(b *testing.B) {
			s := NewSurface(w, h)
			s.Clear(RGB(255, 255, 255))
			b.ReportAllocs()
			for b.Loop() {
				c.draw(s)
			}
		})
	}
}

// BenchmarkRuns is BenchmarkFill4K's work for a renderer that paints
// elsewhere.
func BenchmarkRuns(b *testing.B) {
	p := NewPath().RoundRect(Rect{0.5, 0.5, 3839, 2159}, 24)
	var z Rasterizer
	n := 0
	all := image.Rect(0, 0, 3840, 2160)
	b.ReportAllocs()
	for b.Loop() {
		z.Runs(p, Identity, 0, all, all, func(y, x0, x1 int, cov []uint8) { n += len(cov) })
	}
}
