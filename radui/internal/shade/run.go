package shade

import (
	"math"
	"time"
	"unsafe"
)

// Texture is a picture that an effect reads. The first row is the top one,
// while an effect counts from the bottom, as GLSL does.
type Texture struct {
	W, H   int
	Bytes  []byte    // red, green, blue and alpha, or
	Floats []float32 // the same, or with One
	One    bool      // only red: green and blue are 0, alpha is 1
	Repeat bool      // beyond its edges it goes on from the other side, not with its edge
}

type reg [lanes]uint32

func (r *reg) floats() *[lanes]float32 { return (*[lanes]float32)(unsafe.Pointer(r)) }
func (r *reg) ints() *[lanes]int32     { return (*[lanes]int32)(unsafe.Pointer(r)) }

type machine struct {
	regs []reg
	tex  []*Texture
}

func (c *Code) machine() *machine {
	m := &machine{regs: make([]reg, c.regs)}
	for i, v := range c.consts {
		m.fill(c.regs-len(c.consts)+i, v)
	}
	return m
}

func (m *machine) fill(r int, v uint32) {
	x := &m.regs[r]
	for i := range x {
		x[i] = v
	}
}

func (m *machine) run(code []instr) {
	regs := m.regs
	for pc := 0; pc < len(code); pc++ {
		x := &code[pc]
		d := &regs[x.d]
		switch x.op {
		case vJump:
			pc = int(x.a) | int(x.b)<<16 - 1
			continue
		case vJumpNone:
			any := uint32(0)
			for _, v := range d {
				any |= v
			}
			if any == 0 {
				pc = int(x.a) | int(x.b)<<16 - 1
			}
			continue
		case vJumpFirst:
			if d[0] == 0 {
				pc = int(x.a) | int(x.b)<<16 - 1
			}
			continue
		case vLoad:
			i, n, from := regs[x.a].ints(), int(x.c), regs[x.b:]
			var r reg
			for l := range r {
				r[l] = from[min(max(int(i[l]), 0), n-1)][l]
			}
			*d = r
			continue
		case vStore:
			i, n, to := regs[x.a].ints(), int(x.c), regs[x.d:]
			v, on := &regs[x.b], &regs[x.e]
			for l := range v {
				if on[l] != 0 {
					to[min(max(int(i[l]), 0), n-1)][l] = v[l]
				}
			}
			continue
		case vTexture:
			m.sample(x)
			continue
		case vFetch:
			m.fetch(x)
			continue
		case vTexSize:
			t := m.tex[x.c]
			m.fill(int(x.d), uint32(t.W))
			m.fill(int(x.d)+1, uint32(t.H))
			continue
		case vMov:
			*d = regs[x.a]
			continue
		}
		a, b := &regs[x.a], &regs[x.b]
		if x.op >= vIAdd {
			whole(x.op, d, a, b)
			continue
		}
		if x.op < vFAdd {
			switch x.op {
			case vSelect:
				c := &regs[x.c]
				for i := range d {
					d[i] = b[i]&a[i] | c[i]&^a[i]
				}
			case vAnd:
				for i := range d {
					d[i] = a[i] & b[i]
				}
			case vOr:
				for i := range d {
					d[i] = a[i] | b[i]
				}
			case vXor:
				for i := range d {
					d[i] = a[i] ^ b[i]
				}
			case vAndNot:
				for i := range d {
					d[i] = a[i] &^ b[i]
				}
			case vNot:
				for i := range d {
					d[i] = ^a[i]
				}
			}
			continue
		}
		f, g, h := d.floats(), a.floats(), b.floats()
		switch x.op {
		case vFAdd:
			for i := range f {
				f[i] = g[i] + h[i]
			}
		case vFSub:
			for i := range f {
				f[i] = g[i] - h[i]
			}
		case vFMul:
			for i := range f {
				f[i] = g[i] * h[i]
			}
		case vFDiv:
			for i := range f {
				f[i] = g[i] / h[i]
			}
		case vFMad:
			c := regs[x.c].floats()
			for i := range f {
				f[i] = g[i]*h[i] + c[i]
			}
		case vFMsb:
			c := regs[x.c].floats()
			for i := range f {
				f[i] = g[i]*h[i] - c[i]
			}
		case vFNeg:
			for i := range f {
				f[i] = -g[i]
			}
		case vFMod:
			for i := range f {
				f[i] = g[i] - h[i]*floor(g[i]/h[i])
			}
		case vFLess:
			for i := range d {
				d[i] = truth(g[i] < h[i])
			}
		case vFLessEq:
			for i := range d {
				d[i] = truth(g[i] <= h[i])
			}
		case vFEq:
			for i := range d {
				d[i] = truth(g[i] == h[i])
			}
		case vFMin:
			for i := range f {
				f[i] = least(g[i], h[i])
			}
		case vFMax:
			for i := range f {
				f[i] = most(g[i], h[i])
			}
		case vFAbs:
			for i := range d {
				d[i] = a[i] &^ (1 << 31)
			}
		case vFSign:
			for i := range f {
				v := g[i]
				switch {
				case v > 0:
					f[i] = 1
				case v < 0:
					f[i] = -1
				default:
					f[i] = 0
				}
			}
		case vFFloor:
			for i := range f {
				f[i] = floor(g[i])
			}
		case vFCeil:
			for i := range f {
				f[i] = -floor(-g[i])
			}
		case vFTrunc:
			for i := range f {
				f[i] = float32(math.Trunc(float64(g[i])))
			}
		case vFRound:
			for i := range f {
				f[i] = float32(math.RoundToEven(float64(g[i])))
			}
		case vFFract:
			for i := range f {
				f[i] = g[i] - floor(g[i])
			}
		case vFSqrt:
			for i := range f {
				f[i] = float32(math.Sqrt(float64(g[i])))
			}
		case vFInvSqrt:
			for i := range f {
				f[i] = 1 / float32(math.Sqrt(float64(g[i])))
			}
		case vFSin:
			for i := range f {
				f[i] = sin(g[i], 0)
			}
		case vFCos:
			for i := range f {
				f[i] = sin(g[i], 1)
			}
		case vFAtan2:
			for i := range f {
				f[i] = atan2(g[i], h[i])
			}
		case vFAsin:
			for i := range f {
				v := g[i]
				f[i] = atan2(v, float32(math.Sqrt(float64((1-v)*(1+v)))))
			}
		case vFAcos:
			for i := range f {
				v := g[i]
				f[i] = atan2(float32(math.Sqrt(float64((1-v)*(1+v)))), v)
			}
		case vFExp2:
			for i := range f {
				f[i] = exp2(g[i])
			}
		case vFLog2:
			for i := range f {
				f[i] = log2(g[i])
			}
		case vFPow:
			for i := range f {
				f[i] = pow(g[i], h[i])
			}
		case vFClamp:
			c := regs[x.c].floats()
			for i := range f {
				f[i] = least(most(g[i], h[i]), c[i])
			}
		case vFMix:
			c := regs[x.c].floats()
			for i := range f {
				f[i] = g[i]*(1-c[i]) + h[i]*c[i]
			}
		case vFSmooth:
			c := regs[x.c].floats()
			for i := range f {
				t := least(most((c[i]-g[i])/(h[i]-g[i]), 0), 1)
				f[i] = t * t * (3 - 2*t)
			}
		case vFIsNaN:
			for i := range d {
				d[i] = truth(g[i] != g[i])
			}
		case vFIsInf:
			for i := range d {
				d[i] = truth(a[i]&^(1<<31) == 0x7f800000)
			}
		case vFDx:
			var r [lanes]float32
			for i := range r {
				r[i] = g[(i|1)%lanes] - g[i&^1]
			}
			*f = r
		case vFDy:
			// The second row is the lower one.
			var r [lanes]float32
			for i := range rowLanes {
				v := g[i] - g[i+rowLanes]
				r[i], r[i+rowLanes] = v, v
			}
			*f = r
		}
	}
}

func whole(op vop, d, a, b *reg) {
	e, f, g := d.ints(), a.ints(), b.ints()
	switch op {
	case vIAdd:
		for i := range d {
			d[i] = a[i] + b[i]
		}
	case vISub:
		for i := range d {
			d[i] = a[i] - b[i]
		}
	case vIMul:
		for i := range d {
			d[i] = a[i] * b[i]
		}
	case vIDiv:
		for i := range e {
			if g[i] == 0 {
				e[i] = 0
			} else {
				e[i] = f[i] / g[i]
			}
		}
	case vIMod:
		for i := range e {
			if g[i] == 0 {
				e[i] = 0
			} else {
				e[i] = f[i] % g[i]
			}
		}
	case vINeg:
		for i := range d {
			d[i] = -a[i]
		}
	case vIShl:
		for i := range d {
			d[i] = a[i] << (b[i] & 31)
		}
	case vIShr:
		for i := range e {
			e[i] = f[i] >> (b[i] & 31)
		}
	case vILess:
		for i := range d {
			d[i] = truth(f[i] < g[i])
		}
	case vILessEq:
		for i := range d {
			d[i] = truth(f[i] <= g[i])
		}
	case vIEq:
		for i := range d {
			d[i] = truth(a[i] == b[i])
		}
	case vIMin:
		for i := range e {
			e[i] = min(f[i], g[i])
		}
	case vIMax:
		for i := range e {
			e[i] = max(f[i], g[i])
		}
	case vIAbs:
		for i := range e {
			e[i] = max(f[i], -f[i])
		}
	case vISign:
		for i := range e {
			e[i] = min(max(f[i], -1), 1)
		}
	case vUDiv:
		for i := range d {
			if b[i] == 0 {
				d[i] = 0
			} else {
				d[i] = a[i] / b[i]
			}
		}
	case vUMod:
		for i := range d {
			if b[i] == 0 {
				d[i] = 0
			} else {
				d[i] = a[i] % b[i]
			}
		}
	case vUShr:
		for i := range d {
			d[i] = a[i] >> (b[i] & 31)
		}
	case vULess:
		for i := range d {
			d[i] = truth(a[i] < b[i])
		}
	case vULessEq:
		for i := range d {
			d[i] = truth(a[i] <= b[i])
		}
	case vUMin:
		for i := range d {
			d[i] = min(a[i], b[i])
		}
	case vUMax:
		for i := range d {
			d[i] = max(a[i], b[i])
		}
	case vFToI:
		h := a.floats()
		for i := range e {
			e[i] = toInt(h[i])
		}
	case vFToU:
		h := a.floats()
		for i := range d {
			switch v := h[i]; {
			case !(v > 0):
				d[i] = 0
			case v >= 1<<32:
				d[i] = math.MaxUint32
			default:
				d[i] = uint32(int64(v))
			}
		}
	case vIToF:
		h := d.floats()
		for i := range h {
			h[i] = float32(f[i])
		}
	case vUToF:
		h := d.floats()
		for i := range h {
			h[i] = float32(a[i])
		}
	case vToBool:
		for i := range d {
			d[i] = truth(a[i] != 0)
		}
	}
}

// toInt is what fits best, and 0 for what is no number.
func toInt(v float32) int32 {
	switch {
	case v != v:
		return 0
	case v >= 1<<31:
		return math.MaxInt32
	case v < -1<<31:
		return math.MinInt32
	}
	return int32(v)
}

// least and most return the other number if one is none, as cards do.
func least(a, b float32) float32 {
	if a < b || b != b {
		return a
	}
	return b
}

func most(a, b float32) float32 {
	if a > b || b != b {
		return a
	}
	return b
}

func floor(v float32) float32 {
	if v > -1<<23 && v < 1<<23 {
		t := float32(int32(v))
		if t > v {
			t--
		}
		return t
	}
	return v // whole anyway, or no number
}

// sin returns the sine of v plus some quarters of a turn.
func sin(v float32, quarters int64) float32 {
	if !(v > -1e9 && v < 1e9) {
		return v - v // cards give up long before
	}
	// To an eighth of a turn around the nearest quarter.
	x := float64(v)
	n := int64(math.Floor(x*(2/math.Pi) + 0.5))
	r := float32(x - float64(n)*(math.Pi/2))
	q := r * r
	n += quarters
	var s float32
	if n&1 == 0 {
		s = r + r*q*(-1.6666654611e-1+q*(8.3321608736e-3+q*-1.9515295891e-4))
	} else {
		s = 1 - 0.5*q + q*q*(4.166664568298827e-2+q*(-1.388731625493765e-3+q*2.443315711809948e-5))
	}
	if n&2 != 0 {
		return -s
	}
	return s
}

func atan2(y, x float32) float32 {
	ax, ay := x, y
	if ax < 0 {
		ax = -ax
	}
	if ay < 0 {
		ay = -ay
	}
	lo, hi := ax, ay
	if lo > hi {
		lo, hi = hi, lo
	}
	if hi == 0 {
		return 0 // GLSL leaves it open
	}
	t := lo / hi // 0 to 1
	base := float32(0)
	if t > 0.4142135623730950 {
		base = math.Pi / 4
		t = (t - 1) / (t + 1)
	}
	z := t * t
	r := base + t + t*z*(-3.33329491539e-1+z*(1.99777106478e-1+z*(-1.38776856032e-1+z*8.05374449538e-2)))
	if ay > ax {
		r = math.Pi/2 - r
	}
	if x < 0 {
		r = math.Pi - r
	}
	if y < 0 {
		r = -r
	}
	return r
}

func exp2(v float32) float32 {
	switch {
	case v != v:
		return v
	case v >= 128:
		return float32(math.Inf(1))
	case v < -126:
		return 0
	}
	n := floor(v + 0.5)
	r := (v - n) * math.Ln2 // -0.35 to 0.35
	p := 1 + r + r*r*(5.0000001201e-1+r*(1.6666665459e-1+r*(4.1665795894e-2+r*(8.3334519073e-3+r*(1.3981999507e-3+r*1.9875691500e-4)))))
	// In two steps, since n can be 128.
	h := int32(n) / 2
	return p * power(h) * power(int32(n)-h)
}

// power returns 2 to the n, for -126 to 127.
func power(n int32) float32 { return math.Float32frombits(uint32(n+127) << 23) }

func log2(v float32) float32 {
	switch {
	case v != v || v < 0:
		return float32(math.NaN())
	case v < 1.1754944e-38:
		return float32(math.Inf(-1)) // cards take what is this small for zero
	case v > math.MaxFloat32:
		return v
	}
	b := math.Float32bits(v)
	e := int32(b>>23) - 127
	m := math.Float32frombits(b&0x7fffff | 127<<23) // 1 to 2
	if m > math.Sqrt2 {
		m *= 0.5
		e++
	}
	s := (m - 1) / (m + 1)
	z := s * s
	return float32(e) + s*(2.8853900817779268+z*(0.9617966939259756+z*(0.5770780163555854+z*(0.4121985831111324+z*0.3205988979753252))))
}

func pow(x, y float32) float32 {
	switch {
	case y == 0:
		return 1
	case x == 0:
		if y > 0 {
			return 0
		}
		return float32(math.Inf(1))
	case x == 1:
		return 1
	}
	return exp2(y * log2(x)) // no number below zero, as on cards
}

// Set gives the uniforms and textures of an effect their values.
type Set struct {
	Values   map[string][]uint32 // the bits of the numbers
	Textures map[string]*Texture
}

// Run is an effect that is ready to be drawn with one set of values. It can be
// used by several goroutines if each has a Worker of its own.
type Run struct {
	code *Code
	set  []uint32
	tex  []*Texture
	w, h int

	// Until, if not zero, is when Rows gives up.
	Until time.Time
}

// costly is the cost of a pixel from which on Rows looks at the clock all
// along a row, and not only where that begins.
const costly = 1 << 10

var black = &Texture{W: 1, H: 1, Bytes: make([]byte, 4)}

// Start readies the effect for a picture of w by h pixels. What the set lacks
// is zero or black.
func (c *Code) Start(s *Set, w, h int) *Run {
	r := &Run{code: c, w: w, h: h}
	for _, in := range c.inputs {
		v := s.Values[in.v.Name]
		for i := range in.v.Type.size {
			b := uint32(0)
			if i < len(v) {
				b = v[i]
			}
			r.set = append(r.set, b)
		}
	}
	for _, n := range c.samplers {
		t := s.Textures[n]
		if t == nil || t.W <= 0 || t.H <= 0 {
			t = black
		}
		r.tex = append(r.tex, t)
	}
	return r
}

// Worker draws rows of a Run.
type Worker struct {
	run    *Run
	m      *machine
	colour [4][]float32 // for put
}

// Worker returns a new one, or old for another run of the same effect.
func (r *Run) Worker(old *Worker) *Worker {
	w := old
	if w == nil || w.run.code != r.code {
		w = &Worker{m: r.code.machine()}
	}
	w.run, w.m.tex = r, r.tex
	for i, v := range r.set {
		w.m.fill(firstInput+i, v)
	}
	return w
}

// Rows draws the rows y and y+1, y being even, and gives the colours of each
// to put: red, green, blue and alpha of n pixels from x on. It returns how many
// pixels of each are done, which are fewer than all if Until came.
func (w *Worker) Rows(y int, put func(x, y, n int, c *[4][]float32)) int {
	r := w.run
	m := w.m
	px, py := m.regs[posX].floats(), m.regs[posY].floats()
	for i := range px {
		py[i] = float32(r.h-y-i/rowLanes) - 0.5
	}
	for x := 0; x < r.w; x += rowLanes {
		if (x == 0 || r.code.Cost > costly) && !r.Until.IsZero() && time.Now().After(r.Until) {
			return x
		}
		for i := range px {
			px[i] = float32(x+i%rowLanes) + 0.5
		}
		m.run(r.code.code)
		n := min(rowLanes, r.w-x)
		for row := range 2 {
			if y+row >= r.h {
				break
			}
			c := &w.colour
			for k, reg := range r.code.color {
				c[k] = m.regs[reg].floats()[row*rowLanes:][:n]
			}
			put(x, y+row, n, c)
		}
	}
	return r.w
}

func (t *Texture) texel(x, y int, c *[4]float32) {
	i := y*t.W + x
	switch {
	case t.Bytes != nil:
		b := t.Bytes[4*i:][:4]
		c[0], c[1], c[2], c[3] = float32(b[0])*(1.0/255), float32(b[1])*(1.0/255), float32(b[2])*(1.0/255), float32(b[3])*(1.0/255)
	case t.One:
		c[0], c[1], c[2], c[3] = t.Floats[i], 0, 0, 1
	default:
		*c = [4]float32(t.Floats[4*i:])
	}
}

// split finds the two pixels around v, in pixels, and how far v is to the
// second.
func split(v float32, n int, repeat bool) (int, int, float32) {
	v -= 0.5
	f := floor(v)
	i := int(f)
	j := i + 1
	if repeat {
		// v is from -0.5 to n+0.5 here.
		if i < 0 {
			i += n
		}
		if i >= n {
			i -= n
		}
		if j >= n {
			j -= n
		}
	} else {
		i, j = min(max(i, 0), n-1), min(max(j, 0), n-1)
	}
	return i, j, v - f
}

func (m *machine) sample(x *instr) {
	t := m.tex[x.c]
	u, v := *m.regs[x.a].floats(), *m.regs[x.b].floats()
	out := m.regs[x.d:][:4]
	r, g, b, a := out[0].floats(), out[1].floats(), out[2].floats(), out[3].floats()
	w, h := float32(t.W), float32(t.H)
	for l := range u {
		s, q := u[l], 1-v[l]
		if t.Repeat {
			s -= floor(s)
			q -= floor(q)
		}
		// This also takes care of what is no number.
		if !(s > 0) {
			s = 0
		} else if s > 1 {
			s = 1
		}
		if !(q > 0) {
			q = 0
		} else if q > 1 {
			q = 1
		}
		s, q = s*w, q*h
		var c [4]float32
		x0, x1, fx := split(s, t.W, t.Repeat)
		y0, y1, fy := split(q, t.H, t.Repeat)
		var c01, c10, c11 [4]float32
		t.texel(x0, y0, &c)
		t.texel(x1, y0, &c01)
		t.texel(x0, y1, &c10)
		t.texel(x1, y1, &c11)
		for k := range c {
			top := c[k] + (c01[k]-c[k])*fx
			low := c10[k] + (c11[k]-c10[k])*fx
			c[k] = top + (low-top)*fy
		}
		r[l], g[l], b[l], a[l] = c[0], c[1], c[2], c[3]
	}
}

func (m *machine) fetch(x *instr) {
	t := m.tex[x.c]
	u, v := *m.regs[x.a].ints(), *m.regs[x.b].ints()
	out := m.regs[x.d:][:4]
	r, g, b, a := out[0].floats(), out[1].floats(), out[2].floats(), out[3].floats()
	for l := range u {
		var c [4]float32
		i := min(max(int(u[l]), 0), t.W-1)
		j := t.H - 1 - min(max(int(v[l]), 0), t.H-1)
		t.texel(i, j, &c)
		r[l], g[l], b[l], a[l] = c[0], c[1], c[2], c[3]
	}
}

// At returns the colour at a place, both numbers from 0 to 1 and counted from
// the top left corner.
func (t *Texture) At(u, v float32) (c [4]float32) {
	x0, x1, fx := split(u*float32(t.W), t.W, false)
	y0, y1, fy := split(v*float32(t.H), t.H, false)
	var c01, c10, c11 [4]float32
	t.texel(x0, y0, &c)
	t.texel(x1, y0, &c01)
	t.texel(x0, y1, &c10)
	t.texel(x1, y1, &c11)
	for k := range c {
		top := c[k] + (c01[k]-c[k])*fx
		low := c10[k] + (c11[k]-c10[k])*fx
		c[k] = top + (low-top)*fy
	}
	return c
}

// Put changes a pixel.
func (t *Texture) Put(x, y int, c [4]float32) {
	i := 4 * (y*t.W + x)
	for k, v := range c {
		if t.Bytes != nil {
			t.Bytes[i+k] = toByte(v)
		} else {
			t.Floats[i+k] = toHalf(v)
		}
	}
}

func toByte(v float32) byte {
	if !(v > 0) { // no number is black
		return 0
	}
	if v >= 1 {
		return 255
	}
	return byte(v*255 + 0.5)
}

// toHalf keeps v to what a card's 16 bits can hold. A result that is no
// number would spread over the whole picture if it stayed.
func toHalf(v float32) float32 {
	const most = 65504
	switch {
	case v != v:
		return 0
	case v > most:
		return most
	case v < -most:
		return -most
	}
	return v
}

// PutRow changes n pixels from x on. It fits Worker.Rows.
func (t *Texture) PutRow(x, y, n int, c *[4][]float32) {
	i := 4 * (y*t.W + x)
	r, g, b, a := c[0][:n], c[1][:n], c[2][:n], c[3][:n]
	if t.Bytes != nil {
		to := t.Bytes[i:][:4*n]
		for k := range r {
			p := to[4*k:][:4]
			p[0], p[1], p[2], p[3] = toByte(r[k]), toByte(g[k]), toByte(b[k]), toByte(a[k])
		}
		return
	}
	to := t.Floats[i:][:4*n]
	for k := range r {
		p := to[4*k:][:4]
		p[0], p[1], p[2], p[3] = toHalf(r[k]), toHalf(g[k]), toHalf(b[k]), toHalf(a[k])
	}
}

// CopyRow writes a row as blue, green, red and an alpha of 255.
func (t *Texture) CopyRow(y int, to []byte) {
	for x := range t.W {
		i, p := 4*(y*t.W+x), to[4*x:][:4]
		if t.Bytes != nil {
			b := t.Bytes[i:][:4]
			p[0], p[1], p[2], p[3] = b[2], b[1], b[0], 255
		} else {
			f := t.Floats[i:][:4]
			p[0], p[1], p[2], p[3] = toByte(f[2]), toByte(f[1]), toByte(f[0]), 255
		}
	}
}
