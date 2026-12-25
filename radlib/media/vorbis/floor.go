package vorbis

import (
	"cmp"
	"math"
	"slices"
)

// A floor is the rough shape of the spectrum of a channel. The residue is
// multiplied by it.
type floor interface {
	// read takes the floor of one channel from a packet into f. It returns
	// false when the channel is silent or the packet ends.
	read(r *bitReader, f *floorData) bool
	// apply multiplies the spectrum by the floor.
	apply(f *floorData, spec []float32)
}

// floorData is a floor as a packet has it.
type floorData struct {
	// Kind 0.
	amplitude float64
	cos       [256]float64 // cosines of the coefficients
	// Kind 1.
	y    [maxPoints]int
	used [maxPoints]bool
}

func (s *setup) readFloor(r *bitReader) (floor, error) {
	switch r.read(16) {
	case 0:
		return s.readFloor0(r)
	case 1:
		return s.readFloor1(r)
	}
	return nil, badSetup("unknown kind of floor")
}

// floor0 is a filter curve from line spectral pairs (section 6). Only the
// first encoders wrote it.
type floor0 struct {
	order  int
	rate   float64
	size   int // of the Bark scale
	bits   uint
	offset float64
	books  []*codebook
	bark   map[int][]int32 // the place on that scale for each line, by block size
}

func (s *setup) readFloor0(r *bitReader) (floor, error) {
	f := &floor0{
		order: int(r.read(8)), rate: float64(r.read(16)), size: int(r.read(16)),
		bits: uint(r.read(6)), offset: float64(r.read(8)), bark: map[int][]int32{},
	}
	for range r.read(4) + 1 {
		b, err := s.book(int(r.read(8)), true)
		if err != nil {
			return nil, err
		}
		f.books = append(f.books, b)
	}
	if f.order == 0 || f.rate == 0 || f.size == 0 || r.end {
		return nil, badSetup("wrong floor")
	}
	return f, nil
}

func (f *floor0) read(r *bitReader, d *floorData) bool {
	low := uint64(r.read(min(f.bits, 32)))
	d.amplitude = float64(low)
	if f.bits > 32 {
		d.amplitude = float64(uint64(r.read(f.bits-32))<<32 | low)
	}
	if d.amplitude == 0 || r.end {
		return false
	}
	n := int(r.read(ilog(len(f.books))))
	if n >= len(f.books) || r.end {
		return false
	}
	var buf [256]float32
	last := 0.0
	for at := 0; at < f.order; {
		e := f.books[n].decode(r)
		if e < 0 {
			return false
		}
		v := f.books[n].vector(e, f.order-at, buf[:])
		for i, x := range v {
			d.cos[at+i] = float64(x) + last
		}
		at += len(v)
		last = d.cos[at-1]
	}
	for i := range d.cos[:f.order] {
		d.cos[i] = math.Cos(d.cos[i])
	}
	return true
}

func bark(x float64) float64 {
	return 13.1*math.Atan(.00074*x) + 2.24*math.Atan(.0000000185*x*x) + .0001*x
}

func (f *floor0) places(n int) []int32 {
	m := f.bark[n]
	if m == nil {
		m = make([]int32, n)
		for i := range m {
			x := math.Floor(bark(f.rate*float64(i)/float64(2*n)) * float64(f.size) / bark(.5*f.rate))
			m[i] = int32(min(x, float64(f.size-1)))
		}
		f.bark[n] = m
	}
	return m
}

func (f *floor0) apply(d *floorData, spec []float32) {
	places := f.places(len(spec))
	scale := d.amplitude * f.offset / (math.Ldexp(1, int(f.bits)) - 1)
	for i := 0; i < len(spec); {
		w := math.Cos(math.Pi * float64(places[i]) / float64(f.size))
		p, q := 1.0, 1.0
		for j := 0; j+1 < f.order; j += 2 {
			a, b := d.cos[j]-w, d.cos[j+1]-w
			q *= 4 * a * a
			p *= 4 * b * b
		}
		if f.order&1 != 0 {
			a := d.cos[f.order-1] - w
			q *= a * a // 4/4
			p *= 1 - w*w
		} else {
			q *= (1 + w) / 2
			p *= (1 - w) / 2
		}
		v := float32(math.Exp(.11512925 * (scale/math.Sqrt(p+q) - f.offset)))
		for at := places[i]; i < len(spec) && places[i] == at; i++ {
			spec[i] *= v
		}
	}
}

const maxPoints = 65

// floor1 is a line through points at fixed frequencies (section 7).
type floor1 struct {
	parts  []*class // the points after the first two, in groups
	factor int
	rng    int // values are below it
	points []point
	order  []uint8 // of the points by x
}

type point struct {
	x         int
	low, high uint8 // the nearest of the points before this one
}

type class struct {
	dims   int
	bits   uint
	master *codebook
	books  [8]*codebook // nil for the value 0
}

func (s *setup) readFloor1(r *bitReader) (floor, error) {
	parts := make([]int, r.read(5))
	classes := make([]*class, 0, 16)
	for i := range parts {
		parts[i] = int(r.read(4))
		classes = classes[:max(len(classes), parts[i]+1)]
	}
	for i := range classes {
		c := &class{dims: int(r.read(3) + 1), bits: uint(r.read(2))}
		var err error
		if c.bits > 0 {
			if c.master, err = s.book(int(r.read(8)), false); err != nil {
				return nil, err
			}
		}
		for j := range 1 << c.bits {
			if n := int(r.read(8)); n > 0 {
				if c.books[j], err = s.book(n-1, false); err != nil {
					return nil, err
				}
			}
		}
		classes[i] = c
	}
	f := &floor1{factor: int(r.read(2)) + 1}
	f.rng = [4]int{256, 128, 86, 64}[f.factor-1]
	width := uint(r.read(4))
	f.points = append(f.points, point{x: 0}, point{x: 1 << width})
	for _, n := range parts {
		f.parts = append(f.parts, classes[n])
		for range classes[n].dims {
			f.points = append(f.points, point{x: int(r.read(width))})
		}
	}
	if r.end {
		return nil, errSetupEnd
	}
	if len(f.points) > maxPoints {
		return nil, badSetup("floor with too many points")
	}
	for i := range f.points {
		f.order = append(f.order, uint8(i))
		if i < 2 {
			continue
		}
		p := &f.points[i]
		p.low, p.high = 0, 1
		for j, o := range f.points[:i] {
			if o.x == p.x {
				return nil, badSetup("floor with two points in one place")
			}
			if o.x < p.x && o.x > f.points[p.low].x {
				p.low = uint8(j)
			}
			if o.x > p.x && o.x < f.points[p.high].x {
				p.high = uint8(j)
			}
		}
	}
	slices.SortFunc(f.order, func(a, b uint8) int { return cmp.Compare(f.points[a].x, f.points[b].x) })
	return f, nil
}

func (f *floor1) read(r *bitReader, d *floorData) bool {
	if !r.flag() {
		return false
	}
	width := ilog(f.rng - 1)
	y := &d.y
	y[0], y[1] = int(r.read(width)), int(r.read(width))
	at := 2
	for _, c := range f.parts {
		n := 0
		if c.bits > 0 {
			n = c.master.decode(r)
		}
		for range c.dims {
			b := c.books[n&(1<<c.bits-1)]
			n >>= c.bits
			y[at] = 0
			if b != nil {
				y[at] = b.decode(r)
			}
			at++
		}
	}
	if r.end {
		return false
	}

	// The values are differences to a line between the neighbours.
	d.used[0], d.used[1] = true, true
	y[0], y[1] = min(y[0], f.rng-1), min(y[1], f.rng-1)
	for i := 2; i < len(f.points); i++ {
		p := &f.points[i]
		low, high := &f.points[p.low], &f.points[p.high]
		guess := y[p.low] + (y[p.high]-y[p.low])*(p.x-low.x)/(high.x-low.x)
		v := y[i]
		d.used[i] = v != 0
		if v == 0 {
			y[i] = guess
			continue
		}
		d.used[p.low], d.used[p.high] = true, true
		above, below := f.rng-guess, guess
		switch {
		case v >= 2*min(above, below) && above > below:
			v = v - below + guess
		case v >= 2*min(above, below):
			v = guess - v + above - 1
		case v&1 != 0:
			v = guess - (v+1)/2
		default:
			v = guess + v/2
		}
		y[i] = min(max(v, 0), f.rng-1)
	}
	return true
}

func (f *floor1) apply(d *floorData, spec []float32) {
	x0, y0 := 0, d.y[0]*f.factor
	for _, i := range f.order[1:] {
		if d.used[i] {
			x1, y1 := f.points[i].x, d.y[i]*f.factor
			multiplyLine(spec, x0, y0, x1, y1)
			x0, y0 = x1, y1
		}
	}
	if x0 < len(spec) {
		v := floorTable[y0]
		for i := range spec[x0:] {
			spec[x0+i] *= v
		}
	}
}

// multiplyLine multiplies the spectrum by a line from x0 to before x1, with
// the rounding of render_line in section 9.2.7.
func multiplyLine(spec []float32, x0, y0, x1, y1 int) {
	dx, dy := x1-x0, y1-y0
	step, sign := dy/dx, 1
	if dy < 0 {
		sign, dy = -1, -dy
	}
	rest := dy % dx
	y, err := y0, 0
	if x1 > len(spec) {
		x1 = len(spec)
	}
	for x := x0; x < x1; x++ {
		spec[x] *= floorTable[y&255]
		y += step
		if err += rest; err >= dx {
			err -= dx
			y += sign
		}
	}
}
