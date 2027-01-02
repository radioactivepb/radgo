package jxl

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// plane is a picture of one number for each pixel.
type plane struct {
	w, h   int
	stride int
	pix    []float32
}

func newPlane(w, h int) plane { return plane{w: w, h: h, stride: w, pix: make([]float32, w*h)} }

func (p *plane) row(y int) []float32 { return p.pix[y*p.stride : y*p.stride+p.w : y*p.stride+p.w] }

// picture is a frame, or what frames made so far. Its planes don't change once
// it is kept for later frames.
type picture struct {
	w, h  int
	color [3]plane
	extra []plane
	xyb   bool // kept before the color transform
}

// parallel calls f with 0 to n-1, on all processors, and passes a panic on.
func parallel(n int, f func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		for i := range n {
			f(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	var once sync.Once
	var caught any
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					next.Store(int64(n))
					once.Do(func() { caught = p })
				}
			}()
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				f(i)
			}
		}()
	}
	wg.Wait()
	if caught != nil {
		panic(caught)
	}
}

const bandRows = 32

// bands calls f for parts of h rows.
func bands(h int, f func(y0, y1 int)) {
	parallel(divCeil(h, bandRows), func(i int) { f(i*bandRows, min(h, (i+1)*bandRows)) })
}

// eachRow calls f with each row of the colors.
func (p *picture) eachRow(f func(*[3][]float32)) {
	bands(p.color[0].h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			rows := [3][]float32{p.color[0].row(y), p.color[1].row(y), p.color[2].row(y)}
			f(&rows)
		}
	})
}

// mirror brings a position outside of 0 to n-1 back.
func mirror(x, n int) int {
	for x < 0 || x >= n {
		if x < 0 {
			x = -x - 1
		} else {
			x = 2*n - 1 - x
		}
	}
	return x
}

// doubleH makes a chroma plane wider; w is the width to give it.
func doubleH(p plane, w int) plane {
	out := newPlane(w, p.h)
	bands(p.h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			in, to := p.row(y), out.row(y)
			for x := range to {
				k := x >> 1
				near := k - 1 + x&1*2
				if near < 0 || near >= len(in) {
					near = k
				}
				to[x] = 0.75*in[k] + 0.25*in[near]
			}
		}
	})
	return out
}

func doubleV(p plane, h int) plane {
	out := newPlane(p.w, h)
	bands(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			k := y >> 1
			near := k - 1 + y&1*2
			if near < 0 || near >= p.h {
				near = k
			}
			a, b, to := p.row(k), p.row(near), out.row(y)
			b, to = b[:len(a)], to[:len(a)]
			for x, v := range a {
				to[x] = 0.75*v + 0.25*b[x]
			}
		}
	})
	return out
}

// kernels makes the filters for the n x n pixels that one becomes of the
// weights of a file, which has each only once.
func kernels(n int, weights []float32) [][25]float32 {
	half := n / 2
	out := make([][25]float32, n*n)
	for ky := range half {
		for kx := range half {
			for py := range 5 {
				for px := range 5 {
					j, i := 5*ky+py, 5*kx+px
					low, high := min(i, j), max(i, j)
					w := weights[5*half*low-low*(low-1)/2+high-low]
					out[ky*n+kx][py*5+px] = w
					out[ky*n+n-1-kx][py*5+4-px] = w
					out[(n-1-ky)*n+kx][(4-py)*5+px] = w
					out[(n-1-ky)*n+n-1-kx][(4-py)*5+4-px] = w
				}
			}
		}
	}
	return out
}

// enlarge makes a plane n times as large, up to w x h.
func (h *imageHeader) enlarge(p plane, n, w, ht int) plane {
	var weights []float32
	switch n {
	case 2:
		weights = h.weights2[:]
	case 4:
		weights = h.weights4[:]
	case 8:
		weights = h.weights8[:]
	default:
		return p
	}
	filters := kernels(n, weights)
	out := newPlane(w, ht)
	parallel(p.h, func(y int) {
		var rows [5][]float32
		for i := range rows {
			rows[i] = p.row(mirror(y+i-2, p.h))
		}
		var around [25]float32
		for x := range p.w {
			low, high := rows[2][x], rows[2][x]
			for i := range 5 {
				at := x + i - 2
				if at < 0 || at >= p.w {
					at = mirror(at, p.w)
				}
				for j := range rows {
					v := rows[j][at]
					around[5*j+i] = v
					low, high = min(low, v), max(high, v)
				}
			}
			for oy := 0; oy < n && y*n+oy < ht; oy++ {
				to := out.row(y*n + oy)
				for ox := 0; ox < n && x*n+ox < w; ox++ {
					sum := float32(0)
					for i, k := range &filters[oy*n+ox] {
						sum += k * around[i]
					}
					to[x*n+ox] = max(low, min(sum, high))
				}
			}
		}
	})
	return out
}

// Ways to lay one picture over another.
const (
	mixNone = iota
	mixReplace
	mixAdd
	mixMul
	mixBlendAbove
	mixBlendBelow
	mixAddAbove
	mixAddBelow
)

type mix struct {
	mode  int
	alpha int // extra channel
	clamp bool
}

// blendRow lays the row new over old, and leaves the result in new. Both have
// the colors and then the extra channels. tmp has room for as many.
func (h *imageHeader) blendRow(old, fresh, tmp [][]float32, color mix, extra []mix) {
	for c := range fresh {
		m := color
		if c >= 3 {
			m = extra[c-3]
			// Blending the colors gives the alpha channel too.
			if c-3 == color.alpha && (color.mode == mixBlendAbove || color.mode == mixBlendBelow) {
				m = color
			}
		}
		a, b := old[c], fresh[c]
		out := tmp[c][:len(b)]
		a = a[:len(b)]
		mode := m.mode
		if h.alpha() < 0 {
			switch mode {
			case mixBlendAbove, mixBlendBelow:
				mode = mixReplace
			case mixAddAbove, mixAddBelow:
				mode = mixAdd
			}
		}
		switch mode {
		case mixNone:
			copy(out, a)
		case mixReplace:
			copy(out, b)
		case mixAdd:
			for x, v := range b {
				out[x] = a[x] + v
			}
		case mixMul:
			for x, v := range b {
				if m.clamp {
					v = clamp1(v)
				}
				out[x] = a[x] * v
			}
		default:
			below, above, alphaBelow, alphaAbove := a, b, old[3+m.alpha], fresh[3+m.alpha]
			if mode == mixBlendBelow || mode == mixAddBelow {
				below, above, alphaBelow, alphaAbove = above, below, alphaAbove, alphaBelow
			}
			self := c == 3+m.alpha
			if mode == mixAddAbove || mode == mixAddBelow {
				for x := range out {
					f := alphaAbove[x]
					if m.clamp {
						f = clamp1(f)
					}
					if out[x] = below[x]; !self {
						out[x] += above[x] * f
					}
				}
				continue
			}
			associated := h.extra[m.alpha].associated
			for x := range out {
				f := alphaAbove[x]
				if m.clamp {
					f = clamp1(f)
				}
				all := 1 - (1-f)*(1-alphaBelow[x])
				switch {
				case self:
					out[x] = all
				case associated:
					out[x] = above[x] + below[x]*(1-f)
				case all > 0:
					out[x] = (above[x]*f + below[x]*alphaBelow[x]*(1-f)) * (1 / all)
				default:
					out[x] = 0
				}
			}
		}
	}
	for c := range fresh {
		copy(fresh[c], tmp[c])
	}
}

func clamp1(v float32) float32 { return max(0, min(v, 1)) }

// rows returns the parts x0 to x1 of the rows of a picture.
func (p *picture) rows(y, x0, x1 int, dst [][]float32) [][]float32 {
	dst = dst[:0]
	for i := range p.color {
		dst = append(dst, p.color[i].row(y)[x0:x1])
	}
	for i := range p.extra {
		dst = append(dst, p.extra[i].row(y)[x0:x1])
	}
	return dst
}

func scratch(channels, w int) [][]float32 {
	all := make([]float32, channels*w)
	rows := make([][]float32, channels)
	for i := range rows {
		rows[i] = all[i*w : (i+1)*w]
	}
	return rows
}
