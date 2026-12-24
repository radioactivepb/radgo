package blur

import "math"

// Shrunk plans a blur of colour pixels, which gfx runs on a smaller copy
// when it is large: f is the factor that the pixels are shrunk by first,
// and p the blur that runs at that size. ok is as New's.
func Shrunk(sigma float64) (f int, p Plan, ok bool) {
	f = 1
	for f < 8 && sigma/float64(2*f) >= 4 {
		f *= 2
	}
	if f == 1 {
		p, ok = New(sigma)
		return f, p, ok
	}
	sigma = min(sigma, MaxSigma)
	// Averaging f×f blocks and scaling back up bilinearly add
	// (f²-1)/12 and f²/6 of variance; the small blur makes up the rest
	// of σ², with the box widths whose variance comes closest.
	ff := float64(f * f)
	want := (sigma*sigma - (ff-1)/12 - ff/6) / ff
	d := max(2, int(math.Sqrt(4*want+1)))
	for BoxVar(d+1) <= want || math.Abs(BoxVar(d+1)-want) < math.Abs(BoxVar(d)-want) {
		d++
	}
	return f, Box(d), true
}

// width is that of the first of the boxes, as Box takes it.
func (p Plan) width() int { return p.Boxes[0][0] + p.Boxes[0][1] + 1 }

// Weights returns what p does along one direction as one kernel, with
// weights from -radius to radius that add up to 1.
func (p Plan) Weights() []float32 {
	if p.Kernel != nil {
		return p.Kernel
	}
	// The three boxes in one, counted in whole numbers, which keeps it
	// symmetric.
	count, all := []float64{1}, 1.0
	for _, b := range p.Boxes {
		n := b[0] + b[1] + 1
		next := make([]float64, len(count)+n-1)
		sum := 0.0
		for i := range next {
			if i < len(count) {
				sum += count[i]
			}
			if i >= n {
				sum -= count[i-n]
			}
			next[i] = sum
		}
		count, all = next, all*float64(n)
	}
	weights := make([]float32, len(count))
	for i, v := range count {
		weights[i] = float32(v / all)
	}
	return weights
}

// Kernel tells how a graphics card blurs with a Gaussian of standard
// deviation sigma, to look as gfx does: it averages blocks of f x f
// pixels (1, 2, 4 or 8), convolves them with the weights along the rows
// and then along the columns, and scales the result back up bilinearly.
// The weights are symmetric, of odd number, and add up to 1. They are nil
// when sigma does not blur.
//
// The blur is as wide as gfx's: with mask as BlurMask's, which blurs the
// shapes of shadows at full size, and else as that of colour pixels (see
// Shrunk). A card pays for each weight at every pixel, so it shrinks
// earlier than gfx does, and mixes two box widths to get the width exactly.
func Kernel(sigma float64, mask bool) (f int, weights []float32) {
	p, ok := New(sigma)
	if !ok {
		return 1, nil
	}
	f = 1
	for f < 8 && min(sigma, MaxSigma)/float64(2*f) >= 3 {
		f *= 2
	}
	if f == 8 && sigma < 28 {
		f = 4 // the first eighths are too coarse: a shadow is 4 levels off
	}
	if f == 1 {
		return 1, p.Weights()
	}
	want := BoxVar(p.width())
	if g, q, _ := Shrunk(sigma); g > 1 && !mask {
		want = float64(g*g)*BoxVar(q.width()) + blockVar(g)
	}
	// What is missing at the small size, between two boxes.
	want = (want - blockVar(f)) / float64(f*f)
	d := 1
	for BoxVar(d+1) <= want {
		d++
	}
	t := float32((want - BoxVar(d)) / (BoxVar(d+1) - BoxVar(d)))
	short, long := Box(d).Weights(), Box(d+1).Weights()
	for i := range long {
		long[i] *= t
	}
	for i, v := range short {
		long[(len(long)-len(short))/2+i] += (1 - t) * v
	}
	return f, long
}

// Exact is Kernel with the blocks and boxes of gfx itself: it costs more
// just above the sigmas at which Kernel begins to shrink, but the pixels are
// gfx's to a level, however much a later step makes of a difference.
func Exact(sigma float64) (f int, weights []float32) {
	f, p, ok := Shrunk(sigma)
	if !ok {
		return 1, nil
	}
	return f, p.Weights()
}

// blockVar is the variance that averaging blocks of f x f pixels and
// scaling them back up bilinearly add.
func blockVar(f int) float64 {
	ff := float64(f * f)
	return (ff-1)/12 + ff/6
}
