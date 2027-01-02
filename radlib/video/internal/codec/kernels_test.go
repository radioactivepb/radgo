package codec

import (
	"math/bits"
	"math/rand"
	"slices"
	"testing"
)

// The kernels have to give what their Go versions give, and write nothing
// else.

const kernelStride = 150

func randomSamples(r *rand.Rand, n int, lo, hi int) []uint16 {
	s := make([]uint16, n, n+ReadMargin)
	for i := range s {
		switch r.Intn(8) {
		case 0:
			s[i] = uint16(lo)
		case 1:
			s[i] = uint16(hi)
		default:
			s[i] = uint16(lo + r.Intn(hi-lo+1))
		}
	}
	return s
}

// randomTaps returns the taps of a filter: they add up to 128.
func randomTaps(r *rand.Rand) *[8]int16 {
	f := new([8]int16)
	rest := 128
	for i := range f {
		if i != 3 {
			f[i] = int16(r.Intn(31) - 14)
			rest -= int(f[i])
		}
	}
	f[3] = int16(rest)
	return f
}

const prepBias = 8192 // of the AV1 decoder

func eachBlock(t *testing.T, f func(r *rand.Rand, bitDepth, w, h int, compound bool, out func() []uint16)) {
	r := rand.New(rand.NewSource(1))
	for _, bitDepth := range []int{8, 10, 12} {
		for w := 2; w <= 128; w *= 2 {
			for h := 2; h <= 128; h *= 2 {
				for i := 0; i < 4; i++ {
					var outs [][]uint16
					base := randomSamples(r, kernelStride*h, 0, 4095)
					f(r, bitDepth, w, h, i&1 != 0, func() []uint16 {
						outs = append(outs, slices.Clone(base))
						return outs[len(outs)-1]
					})
					if len(outs) != 2 || !slices.Equal(outs[0], outs[1]) {
						t.Fatalf("%d bits, %dx%d, compound %v: another result than the Go version", bitDepth, w, h, i&1 != 0)
					}
				}
			}
		}
	}
}

func TestFilterKernels(t *testing.T) {
	eachBlock(t, func(r *rand.Rand, bitDepth, w, h int, compound bool, out func() []uint16) {
		src := randomSamples(r, (h+7)*kernelStride, 0, 1<<bitDepth-1)
		f := randomTaps(r)
		if r.Intn(4) == 0 { // as loop restoration does
			w = 1 + r.Intn(w)
		}
		if compound {
			a, b := out(), out()
			FilterH(a, kernelStride, src, kernelStride, w, h, f, 4-prepBias<<3, 3, -1<<15, 1<<15-1)
			filterHGo(b, kernelStride, src, kernelStride, w, h, f, 4-prepBias<<3, 3, -1<<15, 1<<15-1)
			return
		}
		a, b := out(), out()
		FilterH(a, kernelStride, src, kernelStride, w, h, f, 64, 7, 0, 1<<bitDepth-1)
		filterHGo(b, kernelStride, src, kernelStride, w, h, f, 64, 7, 0, 1<<bitDepth-1)
	})
	eachBlock(t, func(r *rand.Rand, bitDepth, w, h int, compound bool, out func() []uint16) {
		src := randomSamples(r, (h+7)*kernelStride, -4000, 1<<15-1)
		f := randomTaps(r)
		if r.Intn(4) == 0 { // as loop restoration does
			w = 1 + r.Intn(w)
		}
		lo, hi, rnd, shift := int32(0), int32(1)<<bitDepth-1, int32(1024), uint(11)
		if compound {
			lo, hi, rnd, shift = -1<<15, 1<<15-1, 64-prepBias<<7, 7
		}
		a, b := out(), out()
		FilterV(a, kernelStride, src, kernelStride, w, h, f, rnd, shift, lo, hi)
		filterVGo(b, kernelStride, src, kernelStride, w, h, f, rnd, shift, lo, hi)
	})
}

func TestBlendKernels(t *testing.T) {
	eachBlock(t, func(r *rand.Rand, bitDepth, w, h int, distance bool, out func() []uint16) {
		p := randomSamples(r, h*w, -1<<14, 1<<14)
		q := randomSamples(r, h*w, -1<<14, 1<<14)
		w0, w1, shift := int32(1), int32(1), uint(5)
		if distance {
			w0 = int32(r.Intn(17))
			w1, shift = 16-w0, 8
		}
		rnd := int32(1)<<(shift-1) + (w0+w1)*prepBias
		a, b := out(), out()
		Weigh(a, kernelStride, p, w, q, w, w, h, w0, w1, rnd, shift, 1<<bitDepth-1)
		weighGo(b, kernelStride, p, w, q, w, w, h, w0, w1, rnd, shift, 1<<bitDepth-1)
	})
	eachBlock(t, func(r *rand.Rand, bitDepth, w, h int, samples bool, out func() []uint16) {
		p := randomSamples(r, h*w, -1<<14, 1<<14)
		q := randomSamples(r, h*w, -1<<14, 1<<14)
		m := randomSamples(r, h*128, 0, 64)
		rnd, shift := int32(512+64*prepBias), uint(10)
		if samples {
			p = randomSamples(r, h*w, 0, 1<<bitDepth-1)
			q = randomSamples(r, h*w, 0, 1<<bitDepth-1)
			rnd, shift = 32, 6
		}
		a, b := out(), out()
		Blend(a, kernelStride, p, w, q, w, m, 128, w, h, rnd, shift, 1<<bitDepth-1)
		blendGo(b, kernelStride, p, w, q, w, m, 128, w, h, rnd, shift, 1<<bitDepth-1)
	})
}

func TestCdefKernel(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const ss, ds = 20, 24
	for i := 0; i < 20000; i++ {
		depth := uint(i%3) * 2
		lo := r.Intn(200) << depth
		src := randomSamples(r, 12*ss, lo, min(lo+1+r.Intn(256)<<depth, 256<<depth-1))
		// Samples outside, on some sides.
		sides := r.Intn(16) * r.Intn(2)
		for j := range src {
			x, y := j%ss, j/ss
			if sides&1 != 0 && x < 2 || sides&2 != 0 && x >= 10 || sides&4 != 0 && y < 2 || sides&8 != 0 && y >= 10 {
				src[j] = CdefOutside
			}
		}
		pri, sec := r.Intn(16)<<depth, []int{0, 1, 2, 4}[r.Intn(4)]<<depth
		if r.Intn(2) == 0 {
			pri = pri * (4 + r.Intn(13)) >> 4
		}
		damping := 2 + r.Intn(5) + int(depth)
		p := CdefParams{
			Pri: int16(pri), Sec: int16(sec),
			PriShift: int16(max(0, damping-bits.Len(uint(pri))+1)), SecShift: int16(max(0, damping-bits.Len(uint(sec))+1)),
			PriTap0: int16(4 - i&1), PriTap1: int16(2 + i&1),
		}
		for i := range p.Off {
			p.Off[i] = int32(r.Intn(5)-2)*ss + int32(r.Intn(5)-2)
		}
		w, h := 8, 8
		if i&4 != 0 {
			w = 4
		}
		if i&12 == 12 {
			h = 4
		}
		a := randomSamples(r, 8*ds, 0, 4095)
		b := slices.Clone(a)
		Cdef(a, ds, src, 2*ss+2, ss, w, h, &p)
		cdefGo(b, ds, src, 2*ss+2, ss, w, h, &p)
		if !slices.Equal(a, b) {
			t.Fatalf("%dx%d, %+v: another result than the Go version", w, h, p)
		}
	}
}

func TestPackBytes(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for n := 0; n < 100; n++ {
		src := randomSamples(r, n, 0, 255)
		a, b := make([]byte, n+1), make([]byte, n+1)
		PackBytes(a[:n], src)
		packBytesGo(b[:n], src)
		if !slices.Equal(a, b) {
			t.Fatalf("%d samples: another result than the Go version", n)
		}
	}
}

// warpParams returns parameters like those of AV1: the positions stay within
// the table, right up to its ends. It returns the largest sample too.
func warpParams(r *rand.Rand, filters *[WarpFilterCount][8]int16) (WarpParams, int) {
	depth := 8 + 2*r.Intn(3)
	// AV1 warps where 4*|a|+7*|b| and 4*|c|+4*|d| are below 1<<16.
	steps := func(na, nb int) (int32, int32) {
		a := (r.Intn(1<<16/na*2-1) - 1<<16/na + 1) &^ 63
		left := (1<<16-1-na*max(a, -a))/nb + 1
		b := (r.Intn(2*left-1) - left + 1) / 64 * 64
		return int32(a), int32(b)
	}
	alpha, beta := steps(4, 7)
	gamma, delta := steps(4, 4)
	at := func() int {
		switch r.Intn(4) {
		case 0:
			return 0
		case 1:
			return 1<<16 - 1
		}
		return r.Intn(1 << 16)
	}
	const bias = 1<<9 + 64<<10
	p := WarpParams{
		Filters: filters,
		X:       int32(at()) - 4*alpha - 7*beta + bias, Alpha: alpha, Beta: beta,
		Y: int32(at()) - 4*gamma - 4*delta + bias, Gamma: gamma, Delta: delta,
	}
	r0, r1 := int32(3), int32(11)
	if depth == 12 {
		r0, r1 = 5, 9
	}
	hi := int32(1)<<depth - 1
	p.Round0, p.Shift0, p.Hi = 1<<(r0-1), r0, hi
	if r.Intn(2) == 0 { // one part of a compound block
		r1 = 7
		p.Lo, p.Hi = -1<<15, 1<<15-1
		p.Round1 = -prepBias << r1
	}
	p.Round1 += 1 << (r1 - 1)
	p.Shift1 = r1
	return p, int(hi)
}

func warpFilterTable(r *rand.Rand) *[WarpFilterCount][8]int16 {
	f := new([WarpFilterCount][8]int16)
	for i := range f {
		f[i] = *randomTaps(r)
	}
	return f
}

func TestWarpKernel(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	filters := warpFilterTable(r)
	const ss, ds = 23, 19
	for i := range 20000 {
		p, hi := warpParams(r, filters)
		if !p.inTable() {
			t.Fatalf("%+v: positions outside the table", p)
		}
		src := randomSamples(r, 15*ss, 0, hi)
		a := randomSamples(r, 8*ds, 0, 4095)
		b := slices.Clone(a)
		Warp(a, ds, src, ss, &p)
		warpGo(b, ds, src, ss, &p)
		if !slices.Equal(a, b) {
			t.Fatalf("%d: %+v: another result than the Go version", i, p)
		}
	}
}

func TestWarpInTable(t *testing.T) {
	const end = WarpFilterCount<<10 - 1
	for _, c := range []struct {
		pos, col, row int32
		want          bool
	}{
		{0, 0, 0, true}, {end, 0, 0, true}, {-1, 0, 0, false}, {end + 1, 0, 0, false},
		{end - 7*64 - 14*128, 64, 128, true}, {end - 7*64 - 14*128 + 1, 64, 128, false},
		{7*64 + 14*128, -64, -128, true}, {7*64 + 14*128 - 1, -64, -128, false},
		{0, 1 << 30, 0, false},
	} {
		if got := warpInTable(c.pos, c.col, c.row, 15); got != c.want {
			t.Errorf("warpInTable(%d, %d, %d, 15) = %v", c.pos, c.col, c.row, got)
		}
	}
}

func BenchmarkWarp(b *testing.B) {
	r := rand.New(rand.NewSource(1))
	p, hi := warpParams(r, warpFilterTable(r))
	src := randomSamples(r, 15*16, 0, hi)
	dst := make([]uint16, 64)
	for range b.N {
		Warp(dst, 8, src, 16, &p)
	}
}

// TestDeblockKernels filters steps between regions of every roughness.
func TestDeblockKernels(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	const stride = 40
	for i := range 40000 {
		bitDepth := 8 + 2*r.Intn(3)
		size := 4 + 2*r.Intn(2)
		if size == 6 {
			bitDepth = 8
		}
		sharpness, level := r.Intn(8), 1+r.Intn(63)
		limit := max(1, level>>(sharpness/4))
		l := NewDeblockLimits(limit, 2*(level+2)+limit, level>>4, bitDepth)
		if i%5 == 0 {
			l.Set(i&1, 0, -1, 0) // not filtered
		} else if i%5 == 1 {
			up := bitDepth - 8
			l.Set(i&1, int16(r.Intn(64)<<up), int16(r.Intn(256)<<up), int16(r.Intn(4)<<up))
		}
		hi := 1<<bitDepth - 1
		pix := make([]uint16, stride*24)
		up := 1 << (bitDepth - 8)
		level1, step := r.Intn(hi+1), (r.Intn(2*level+4)-level-2)*up
		noise := []int{1, up, 2*up + 1, 3 * up, 8 * up, 40 * up}[r.Intn(6)]
		vertical := i&1 != 0
		for y := range 24 {
			for x := range stride {
				v := level1 + r.Intn(noise)
				if vertical && x >= 16 || !vertical && y >= 12 {
					v += step
				}
				pix[y*stride+x] = uint16(max(0, min(hi, v)))
			}
		}
		want := slices.Clone(pix)
		if vertical {
			deblockGo(want, 8*stride+16, 1, stride, size, 8, &l)
			DeblockV(pix, 8*stride+16, stride, size, &l)
		} else {
			deblockGo(want, 12*stride+16, stride, 1, size, 8, &l)
			DeblockH(pix, 12*stride+16, stride, size, &l)
		}
		if !slices.Equal(pix, want) {
			t.Fatalf("%d bits, size %d, level %d, vertical %v: another result than the Go version", bitDepth, size, level, vertical)
		}
	}
}
