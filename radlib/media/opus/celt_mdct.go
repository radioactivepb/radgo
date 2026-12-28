package opus

import (
	"math"
	"math/cmplx"
	"sync"
)

// overlap is the length of the window's slopes, for every frame size.
const overlap = 120

// transform is a DCT-IV of n values by a complex Fourier transform of half
// the length.
type transform struct {
	n      int
	turn   []complex64 // exp(-i*pi*(8k+1)/8n)
	stages []stage
}

// scratch is the work area of a transform.
type scratch struct {
	a, b [480]complex64
	v    [960]float32
}

// stage is one step of the Fourier transform, by the factor radix.
type stage struct {
	radix int
	turn  []complex64 // radix-1 for each group
}

// transforms are the twiddles for 120, 240, 480 and 960 values.
var transforms = sync.OnceValue(func() *[4]transform {
	t := new([4]transform)
	for i := range t {
		n := 120 << i
		t[i].n = n
		t[i].turn = make([]complex64, n/2)
		for k := range t[i].turn {
			t[i].turn[k] = unit(float64(8*k+1) / float64(16*n))
		}
		left := n / 2
		for _, r := range [...]int{4, 4, 4, 5, 3, 2} {
			if left%r != 0 {
				continue
			}
			s := stage{radix: r}
			for p := range left / r {
				for j := 1; j < r; j++ {
					s.turn = append(s.turn, unit(float64(p*j)/float64(left)))
				}
			}
			t[i].stages = append(t[i].stages, s)
			left /= r
		}
	}
	return t
})

// unit returns exp(-2*pi*i*x).
func unit(x float64) complex64 {
	return complex64(cmplx.Exp(complex(0, -2*math.Pi*x)))
}

// window holds the rising slope of the window, and its square.
var window = sync.OnceValue(func() *[2][overlap]float32 {
	w := new([2][overlap]float32)
	for i := range overlap {
		s := math.Sin(math.Pi / 2 * (float64(i) + 0.5) / overlap)
		v := math.Sin(math.Pi / 2 * s * s)
		w[0][i] = float32(v)
		w[1][i] = float32(v * v)
	}
	return w
})

// mul multiplies without the checks for infinities that Go's product of
// complex numbers has.
func mul(a, b complex64) complex64 {
	return complex(real(a)*real(b)-imag(a)*imag(b), real(a)*imag(b)+imag(a)*real(b))
}

// dct4 sets dst[m] to the sum over k of src[k*stride] times
// cos(pi/n*(m+1/2)*(k+1/2)).
func (t *transform) dct4(dst, src []float32, stride int, tmp *scratch) {
	n := t.n
	x, y := tmp.a[:n/2], tmp.b[:n/2]
	for i, w := range t.turn {
		x[i] = mul(complex(src[2*i*stride], src[(n-1-2*i)*stride]), w)
	}
	left, done := n/2, 1
	for _, s := range t.stages {
		left /= s.radix
		// done is 1 in the first stage and a multiple of 4 after it, and
		// the SIMD kernels take four values or two at a time.
		if done%4 != 0 {
			butterfliesGo(y, x, s.turn, s.radix, done, left)
		} else {
			butterflies(y, x, s.turn, s.radix, done, left)
		}
		done *= s.radix
		x, y = y, x
	}
	for i, w := range t.turn {
		v := mul(x[i], w)
		dst[2*i] = real(v)
		dst[n-1-2*i] = -imag(v)
	}
}

// butterfliesGo is one stage of the Fourier transform, by the factor
// radix: it joins done times left groups of values from x into y. turn has
// radix-1 factors for each of left places. amd64 and arm64 do the stages
// after the first with SIMD instructions that every such processor has
// (fft_amd64.s, fft_arm64.s).
func butterfliesGo(y, x, turn []complex64, radix, done, left int) {
	for p := range left {
		w := turn[p*(radix-1):][:radix-1]
		in, out := x[p*done:], y[p*done*radix:]
		step := left * done
		switch radix {
		case 2:
			for q := range done {
				a, b := in[q], in[q+step]
				out[q] = a + b
				out[q+done] = mul(a-b, w[0])
			}
		case 3:
			for q := range done {
				a, b, c := in[q], in[q+step], in[q+2*step]
				s, d := b+c, b-c
				m := a - complex(real(s)/2, imag(s)/2)
				const h = 0.8660254037844386
				e := complex(imag(d)*h, -real(d)*h)
				out[q] = a + s
				out[q+done] = mul(m+e, w[0])
				out[q+2*done] = mul(m-e, w[1])
			}
		case 4:
			for q := range done {
				a, b, c, d := in[q], in[q+step], in[q+2*step], in[q+3*step]
				s, u := a+c, a-c
				v, e := b+d, b-d
				e = complex(imag(e), -real(e))
				out[q] = s + v
				out[q+done] = mul(u+e, w[0])
				out[q+2*done] = mul(s-v, w[1])
				out[q+3*done] = mul(u-e, w[2])
			}
		case 5:
			const (
				c1 = 0.30901699437494745
				c2 = -0.8090169943749473
				s1 = 0.9510565162951535
				s2 = 0.5877852522924732
			)
			for q := range done {
				a := in[q]
				b, e := in[q+step], in[q+4*step]
				c, d := in[q+2*step], in[q+3*step]
				sb, db := b+e, b-e
				sc, dc := c+d, c-d
				m1 := a + complex(real(sb)*c1+real(sc)*c2, imag(sb)*c1+imag(sc)*c2)
				m2 := a + complex(real(sb)*c2+real(sc)*c1, imag(sb)*c2+imag(sc)*c1)
				e1 := complex(imag(db)*s1+imag(dc)*s2, -real(db)*s1-real(dc)*s2)
				e2 := complex(imag(db)*s2-imag(dc)*s1, -real(db)*s2+real(dc)*s1)
				out[q] = a + sb + sc
				out[q+done] = mul(m1+e1, w[0])
				out[q+2*done] = mul(m2+e2, w[1])
				out[q+3*done] = mul(m2-e2, w[2])
				out[q+4*done] = mul(m1-e1, w[3])
			}
		}
	}
}

// imdct is the inverse MDCT of n = len(dst)-overlap coefficients from src
// with the window. Only the part that the window leaves is made: the slopes
// of overlap samples at both ends are added to what is in dst (section
// 4.3.7).
func (t *transform) imdct(dst, src []float32, stride int, tmp *scratch) {
	n := t.n
	work := tmp.v[:n]
	t.dct4(work, src, stride, tmp)
	w := &window()[0]
	const half = overlap / 2
	head, tail := dst[:overlap], dst[n:][:overlap]
	for i := range half {
		a := work[n-half+i]
		head[i] += a * w[i]
		head[overlap-1-i] -= a * w[overlap-1-i]
		tail[i] -= work[half-1-i] * w[overlap-1-i]
		tail[half+i] -= work[i] * w[half-1-i]
	}
	middle := dst[overlap:n]
	for i := range middle {
		middle[i] -= work[n-1-half-i]
	}
}
