package jxl

import (
	"math"
)

// patch is a part of an earlier frame that is drawn into this one.
type patch struct {
	from   *picture
	sx, sy int // in from
	x, y   int
	w, h   int
	color  mix
	extra  []mix
}

// Contexts of the numbers of patches.
const (
	patchRefs = iota
	patchFrame
	patchSize
	patchFrom
	patchPosition
	patchMode
	patchOffset
	patchCount
	patchAlpha
	patchClamp
	patchContexts
)

func (fr *frame) readPatches(r *bitReader) {
	f, h := fr.f, fr.h
	s := newSymbols(readCode(r, patchContexts, false), r, 0)
	width, height := f.blocksX*8, f.blocksY*8
	pixels := width * height
	refs := int(s.read(patchRefs))
	if refs > 1024+pixels/4 {
		fail("number of patches")
	}
	area := int64(0) // on 32-bit systems an int is too small
	usesExtra := false
	for range refs {
		r.check()
		ref := s.read(patchFrame)
		if ref >= uint32(len(fr.refs)) || fr.refs[ref] == nil || !fr.refs[ref].xyb {
			fail("frame of a patch")
		}
		p := patch{from: fr.refs[ref]}
		sx, sy := s.read(patchFrom), s.read(patchFrom)
		w, ht := s.read(patchSize), s.read(patchSize)
		if uint64(sx)+uint64(w) >= uint64(p.from.w) || uint64(sy)+uint64(ht) >= uint64(p.from.h) ||
			w >= uint32(width) || ht >= uint32(height) {
			fail("size of a patch")
		}
		p.sx, p.sy, p.w, p.h = int(sx), int(sy), int(w)+1, int(ht)+1
		count := int(s.read(patchCount)) + 1
		if count > 4*(1024+pixels/4)-len(fr.patches) {
			fail("number of patches")
		}
		r.earned(int64(len(fr.patches)+count)*int64(1+len(h.extra)), 1<<16, "modes of patches")
		// Glyphs of a text may touch, but not cover a page many times.
		if area += int64(count) * int64(p.w) * int64(p.h); area > 16*int64(pixels)+1<<20 {
			tooLarge("patches of %d pixels", area)
		}
		for i := range count {
			if i == 0 {
				x, y := s.read(patchPosition), s.read(patchPosition)
				if x > uint32(width) || y > uint32(height) {
					fail("place of a patch")
				}
				p.x, p.y = int(x), int(y)
			} else {
				p.x += int(unpackSigned(s.read(patchOffset)))
				p.y += int(unpackSigned(s.read(patchOffset)))
			}
			if p.x < 0 || p.y < 0 || p.x > width-p.w || p.y > height-p.h {
				fail("place of a patch")
			}
			p.extra = nil
			for c := range 1 + len(h.extra) {
				m := mix{mode: int(s.read(patchMode))}
				if m.mode > mixAddBelow {
					fail("mode of a patch")
				}
				if m.mode >= mixBlendAbove {
					usesExtra = true
					if len(h.extra) > 1 {
						m.alpha = int(s.read(patchAlpha))
						if m.alpha >= len(h.extra) {
							fail("alpha channel of a patch")
						}
					}
				}
				if m.mode >= mixMul {
					m.clamp = s.read(patchClamp) != 0
				}
				if c == 0 {
					p.color = m
				} else {
					usesExtra = usesExtra || m.mode != mixNone
					p.extra = append(p.extra, m)
				}
			}
			if len(h.extra) == 0 && p.color.mode >= mixBlendAbove {
				p.color.alpha = 0
			}
			r.check()
			fr.patches = append(fr.patches, p)
		}
	}
	s.end()
	for _, up := range f.extraUp {
		if usesExtra && up != f.upsampling {
			fail("patches with extra channels of another size")
		}
	}
}

func (fr *frame) drawPatches() {
	pic, h := fr.pic, fr.h
	height := pic.color[0].h
	width := pic.color[0].w
	all := make([][]int32, divCeil(height, bandRows))
	for i := range fr.patches {
		p := &fr.patches[i]
		for b := p.y / bandRows; b <= (p.y+p.h-1)/bandRows && b < len(all); b++ {
			all[b] = append(all[b], int32(i))
		}
	}
	// Extra channels of another size are not drawn to.
	extra := len(h.extra)
	for i := range pic.extra {
		if pic.extra[i].w != width || pic.extra[i].h != height {
			extra = 0
		}
	}
	bands(height, func(y0, y1 int) {
		fresh, tmp := scratch(3+extra, width), scratch(3+extra, width)
		var old, from, part [][]float32
		for _, i := range all[y0/bandRows] {
			p := &fr.patches[i]
			x0, x1 := p.x, min(p.x+p.w, width)
			if x0 >= x1 {
				continue
			}
			for y := max(y0, p.y); y < min(y1, p.y+p.h); y++ {
				old = pic.rows(y, x0, x1, old)[:3+extra]
				from = p.from.rows(p.sy+y-p.y, p.sx, p.sx+x1-x0, from)
				part = part[:0]
				for c := range old {
					part = append(part, fresh[c][:x1-x0])
					copy(part[c], from[c])
				}
				h.blendRow(old, part, tmp, p.color, p.extra)
				for c := range old {
					copy(old[c], part[c])
				}
			}
		}
	})
}

// noise is how strong the grain of a picture is, for 8 brightnesses.
type noise [8]float32

func readNoise(r *bitReader) *noise {
	n := new(noise)
	for i := range n {
		n[i] = float32(r.bits(10)) / 1024
	}
	return n
}

func (n *noise) strength(v float32) float32 {
	const scale = float32(len(n) - 2)
	if v *= scale; !(v > 0) {
		v = 0
	}
	i, part := len(n)-2, float32(1)
	if v < scale+1 {
		i = int(v)
		part = v - float32(i)
	}
	return clamp1(n[i] + (n[i+1]-n[i])*part)
}

// random makes the numbers that all decoders have to use for the grain.
type random struct{ a, b [8]uint64 }

func newRandom(s1, s2, s3, s4 int) *random {
	split := func(z uint64) uint64 {
		z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		return z ^ z>>31
	}
	r := new(random)
	a := uint64(uint32(s1))<<32 + uint64(uint32(s2)) + 0x9e3779b97f4a7c15
	b := uint64(uint32(s3))<<32 + uint64(uint32(s4)) + 0x9e3779b97f4a7c15
	for i := range r.a {
		a, b = split(a), split(b)
		r.a[i], r.b[i] = a, b
	}
	return r
}

// fill makes 16 numbers from 1 to 2.
func (r *random) fill(out *[16]float32) {
	for i := range r.a {
		s1, s0 := r.a[i], r.b[i]
		v := s1 + s0
		r.a[i] = s0
		s1 ^= s1 << 23
		r.b[i] = s1 ^ s0 ^ s1>>18 ^ s0>>5
		out[2*i] = math.Float32frombits(uint32(v)>>9 | 0x3f800000)
		out[2*i+1] = math.Float32frombits(uint32(v>>32)>>9 | 0x3f800000)
	}
}

func (fr *frame) addNoise() {
	strong := false
	for _, v := range fr.noise {
		strong = strong || v > 1e-3
	}
	if !strong {
		return
	}
	f, color := fr.f, &fr.pic.color
	w, h := color[0].w, color[0].h
	grain := [3]plane{newPlane(w, h), newPlane(w, h), newPlane(w, h)}
	across := divCeil(w, f.groupSize)
	parallel(across*divCeil(h, f.groupSize), func(g int) {
		x0, y0 := g%across*f.groupSize, g/across*f.groupSize
		x1, y1 := min(w, x0+f.groupSize), min(h, y0+f.groupSize)
		r := newRandom(fr.index, fr.hidden, x0, y0)
		var batch [16]float32
		for c := range grain {
			for y := y0; y < y1; y++ {
				row := grain[c].row(y)[x0:x1]
				for len(row) > 0 {
					r.fill(&batch)
					row = row[copy(row, batch[:]):]
				}
			}
		}
	})
	bands(h, func(y0, y1 int) {
		// What is added is the difference to the 24 pixels around.
		lines := scratch(3, w)
		sums := make([]float32, w+4)
		for y := y0; y < y1; y++ {
			for c := range grain {
				clear(sums)
				for dy := -2; dy <= 2; dy++ {
					row := grain[c].row(mirror(y+dy, h))
					to := sums[2:][:len(row)]
					for x, v := range row {
						to[x] += v
					}
				}
				for _, x := range [4]int{-2, -1, w, w + 1} {
					sums[x+2] = sums[mirror(x, w)+2]
				}
				row, out := grain[c].row(y), lines[c]
				for x := range out {
					s := sums[x:][:5]
					out[x] = (s[0]+s[1]+s[2]+s[3]+s[4]-row[x])*0.16 - 3.84*row[x]
				}
			}
			xs, ys, bs := color[0].row(y), color[1].row(y), color[2].row(y)
			for x := range xs {
				red := fr.noise.strength((ys[x]+xs[x])*0.5) * 0.22 * (lines[0][x]*(1./128) + lines[2][x]*(127./128))
				green := fr.noise.strength((ys[x]-xs[x])*0.5) * 0.22 * (lines[1][x]*(1./128) + lines[2][x]*(127./128))
				both := red + green
				xs[x] += fr.baseX*both + red - green
				ys[x] += both
				bs[x] += fr.baseB * both
			}
		}
	})
}

// splines are soft lines along curves, such as hair.
type splines struct {
	adjust int32
	lines  []spline
}

type spline struct {
	points [][2]int32
	color  [3][32]int32
	sigma  [32]int32
}

// Contexts of the numbers of splines.
const (
	splineAdjust = iota
	splineStart
	splineCount
	splinePoints
	splinePoint
	splineDCT
	splineContexts
)

const splineReach = 1 << 23

func (fr *frame) readSplines(r *bitReader) {
	s := newSymbols(readCode(r, splineContexts, false), r, 0)
	most := min(1<<20, fr.f.width*fr.f.height/2)
	count := int(s.read(splineCount)) + 1
	if count > most {
		fail("number of splines")
	}
	r.earned(int64(count), 1<<12, "splines")
	total := count
	place := func(v int64) int32 {
		if v >= splineReach || v <= -splineReach {
			fail("place of a spline")
		}
		return int32(v)
	}
	out := &splines{}
	var starts [][2]int32
	for i := range count {
		x, y := s.read(splineStart), s.read(splineStart)
		p := [2]int32{}
		if i == 0 {
			p = [2]int32{place(int64(x)), place(int64(y))}
		} else {
			last := starts[i-1]
			p = [2]int32{place(int64(last[0]) + int64(unpackSigned(x))), place(int64(last[1]) + int64(unpackSigned(y)))}
		}
		starts = append(starts, p)
		r.check()
	}
	out.adjust = unpackSigned(s.read(splineAdjust))
	for i := range count {
		l := spline{points: [][2]int32{starts[i]}}
		n := int(s.read(splinePoints))
		if total += n; n > most || total > most {
			fail("number of points of a spline")
		}
		var step [2]int32
		at := starts[i]
		for range n {
			for k := range step {
				step[k] = place(int64(step[k]) + int64(unpackSigned(s.read(splinePoint))))
				at[k] = place(int64(at[k]) + int64(step[k]))
			}
			if at == l.points[len(l.points)-1] {
				fail("point of a spline twice")
			}
			l.points = append(l.points, at)
			r.check()
		}
		for c := range 4 {
			to := &l.sigma
			if c < 3 {
				to = &l.color[c]
			}
			for k := range to {
				if to[k] = unpackSigned(s.read(splineDCT)); to[k] == math.MinInt32 {
					fail("color of a spline")
				}
			}
		}
		r.check()
		out.lines = append(out.lines, l)
	}
	s.end()
	fr.splines = out
}

// dot is a part of a spline of about a pixel.
type dot struct {
	x, y         float32
	color        [3]float32
	inverseSigma float32
	strength     float32
	reach        float32
}

type point struct{ x, y float32 }

func (p point) to(q point, part float32) point {
	return point{p.x + part*(q.x-p.x), p.y + part*(q.y-p.y)}
}

func (p point) distance(q point) float32 {
	dx, dy := float64(q.x-p.x), float64(q.y-p.y)
	return float32(math.Sqrt(dx*dx + dy*dy))
}

func (fr *frame) drawSplines() {
	s, color := fr.splines, &fr.pic.color
	w, h := color[0].w, color[0].h
	unit := float32(1)
	if s.adjust >= 0 {
		unit = 1 / (1 + 0.125*float32(s.adjust))
	} else {
		unit = 1 - 0.125*float32(s.adjust)
	}
	s.charge(unit, fr.baseX, fr.baseB, w*h)

	all := make([][]dot, divCeil(h, bandRows))
	for i := range s.lines {
		l := &s.lines[i]
		var tables [4][32]float32 // X, Y, B and the width
		for c, weight := range [4]float32{0.0042, 0.075, 0.07, 0.3333} {
			from := &l.sigma
			if c < 3 {
				from = &l.color[c]
			}
			for k, v := range from {
				tables[c][k] = float32(v) * weight * unit
			}
			tables[c][0] *= math.Sqrt2 / 2
		}
		for k := range tables[1] {
			tables[0][k] += fr.baseX * tables[1][k]
			tables[2][k] += fr.baseB * tables[1][k]
		}
		dots := l.dots()
		if len(dots) < 2 {
			continue
		}
		length := float32(len(dots)-2) + dots[len(dots)-1].strength
		if length <= 0 {
			continue
		}
		for k := range dots {
			d := &dots[k]
			var v [4]float32
			wave(&tables, 31*min(1, float32(k)/length), &v)
			sigma, brightness := v[3], d.strength
			inverse := 1 / sigma
			if sigma == 0 || !finite(sigma) || !finite(inverse) {
				continue
			}
			most := float32(0.01)
			for c := range 3 {
				d.color[c] = v[c]
				most = max(most, abs(v[c]*brightness))
			}
			d.inverseSigma = inverse
			d.strength = 0.25 * sigma * brightness
			d.reach = float32(math.Sqrt(-2 * float64(sigma*sigma) * (math.Log(0.1)*5 - math.Log(float64(most)))))
			if !finite(d.reach) || !finite(d.strength) || !finite(most) {
				continue
			}
			first := max(0, roundTo(d.y-d.reach, h))
			last := min(h-1, roundTo(d.y+d.reach, h))
			for b := first / bandRows; b <= last/bandRows && first <= last; b++ {
				all[b] = append(all[b], *d)
			}
		}
	}
	bands(h, func(y0, y1 int) {
		for _, d := range all[y0/bandRows] {
			x0, x1 := max(0, roundTo(d.x-d.reach, w)), min(w-1, roundTo(d.x+d.reach, w))
			if x0 > x1 {
				continue
			}
			for y := max(y0, roundTo(d.y-d.reach, h)); y < min(y1, roundTo(d.y+d.reach, h)+1); y++ {
				xs, ys, bs := color[0].row(y)[x0:x1+1], color[1].row(y)[x0:x1+1], color[2].row(y)[x0:x1+1]
				dy := float32(y) - d.y
				dy *= dy
				for i := range xs {
					dx := float32(x0+i) - d.x
					r := float32(math.Sqrt(float64(dx*dx + dy)))
					v := erf((r*0.5+0.353553391)*d.inverseSigma) - erf((r*0.5-0.353553391)*d.inverseSigma)
					v *= v * d.strength
					xs[i] += d.color[0] * v
					ys[i] += d.color[1] * v
					bs[i] += d.color[2] * v
				}
			}
		}
	})
}

func finite(v float32) bool { return v-v == 0 }

// roundTo rounds v, within a little more than 0 to n.
func roundTo(v float32, n int) int {
	return int(math.Round(float64(max(-2, min(v, float32(n+2))))))
}

// charge refuses splines that take far longer to draw than pictures have.
func (s *splines) charge(unit, baseX, baseB float32, pixels int) {
	limit := float64(min(8*int64(pixels)+1<<25, 1<<30))
	area := 0.
	for i := range s.lines {
		l := &s.lines[i]
		length := 0.
		for k := range l.points[1:] {
			a, b := l.points[k], l.points[k+1]
			length += math.Abs(float64(b[0]-a[0])) + math.Abs(float64(b[1]-a[1]))
		}
		var sums [3]float64
		for c := range sums {
			for _, v := range l.color[c] {
				sums[c] += math.Ceil(float64(unit) * math.Abs(float64(v)))
			}
		}
		sums[0] += math.Ceil(math.Abs(float64(baseX))) * sums[1]
		sums[2] += math.Ceil(math.Abs(float64(baseB))) * sums[1]
		log := max(1, math.Ceil(math.Log2(1+max(sums[0], sums[1], sums[2]))))
		width := 0.
		for _, v := range l.sigma {
			n := max(1, math.Ceil(float64(unit)*math.Abs(float64(v))))
			width += n * n * log
		}
		area += width * length
	}
	if !(area <= limit) {
		tooLarge("splines of %.0f pixels", area)
	}
}

// wave returns the values at a place of four rows of numbers that are given by
// their cosine transforms.
func wave(tables *[4][32]float32, t float32, out *[4]float32) {
	// cos(k*a) from the two before it.
	sin, cos := math.Sincos(float64(t+0.5) * math.Pi / 32)
	re, im := 1., 0.
	var sums [4]float64
	for k := range 32 {
		for c := range sums {
			sums[c] += float64(tables[c][k]) * re
		}
		re, im = re*cos-im*sin, re*sin+im*cos
	}
	for c := range out {
		out[c] = float32(math.Sqrt2 * sums[c])
	}
}

// erf is the error function, as coarse as decoders have it.
func erf(x float32) float32 {
	a := abs(x)
	d := (((a*7.77394369e-02+2.05260015e-04)*a+2.32120216e-01)*a+2.77820801e-01)*a + 1
	d *= d
	d = 1 / d
	v := 1 - d*d
	if x <= 0 {
		return -v
	}
	return v
}

// dots returns points along the curve, a pixel apart, with that distance, or
// less for the last, as their strength.
func (l *spline) dots() []dot {
	curve := l.curve()
	out := []dot{{x: curve[0].x, y: curve[0].y, strength: 1}}
	current := curve[0]
	next := 0
	for next < len(curve) {
		previous, covered := current, float32(0)
		for {
			if next == len(curve) {
				return append(out, dot{x: previous.x, y: previous.y, strength: covered})
			}
			d := previous.distance(curve[next])
			if covered+d >= 1 {
				current = previous.to(curve[next], (1-covered)/d)
				out = append(out, dot{x: current.x, y: current.y, strength: 1})
				break
			}
			covered += d
			previous = curve[next]
			next++
		}
	}
	return out
}

// curve puts a centripetal Catmull-Rom spline through the points.
func (l *spline) curve() []point {
	points := make([]point, 1, len(l.points)+2)
	for _, p := range l.points {
		points = append(points, point{float32(p[0]), float32(p[1])})
	}
	n := len(points)
	if n == 2 {
		return points[1:]
	}
	points[0] = points[1].to(points[2], -1)
	points = append(points, points[n-1].to(points[n-2], -1))
	const parts = 16
	var out []point
	for ; len(points) >= 4; points = points[1:] {
		out = append(out, points[1])
		var d [3]float32
		var t [4]float32
		for k := range d {
			d[k] = float32(math.Sqrt(float64(points[k].distance(points[k+1]))))
			t[k+1] = t[k] + d[k]
		}
		for i := 1; i < parts; i++ {
			at := d[0] + float32(i)/parts*d[1]
			var a [3]point
			for k := range a {
				a[k] = points[k].to(points[k+1], (at-t[k])/d[k])
			}
			var b [2]point
			for k := range b {
				b[k] = a[k].to(a[k+1], (at-t[k])/(d[k]+d[k+1]))
			}
			out = append(out, b[0].to(b[1], (at-t[1])/d[1]))
		}
	}
	return append(out, points[1])
}
