package speex

import "math"

// stereo is Speex's intensity stereo: one channel of sound, and now and then
// how loud it is on each side.
type stereo struct {
	balance, ratio float32
	left, right    float32 // the gains, which move smoothly
}

func newStereo() *stereo { return &stereo{1, .5, 1, 1} }

var energyRatios = [4]float32{.25, .315, .397, .5}

func (s *stereo) read(b *bitReader) {
	sign := float32(1)
	if b.get(1) != 0 {
		sign = -1
	}
	exp := float32(b.get(5))
	s.balance = float32(math.Exp(float64(sign) * .25 * float64(exp)))
	s.ratio = energyRatios[b.get(2)]
}

// spread turns the frame of mono samples at the start of pcm into stereo.
func (s *stereo) spread(pcm []float32) {
	right := float32(1) / float32(math.Sqrt(float64(s.ratio)*(1+float64(s.balance))))
	left := sqrt32(s.balance) * right
	for i := len(pcm)/2 - 1; i >= 0; i-- {
		v := pcm[i]
		s.left = float32(s.left*0.98) + float32(left*0.02)
		s.right = float32(s.right*0.98) + float32(right*0.02)
		pcm[2*i] = s.left * v
		pcm[2*i+1] = s.right * v
	}
}
