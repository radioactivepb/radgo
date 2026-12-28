package pktdec

import "math"

// maxLevel is the highest sample that is given out, as in media/mp3. Sound at
// full scale is at most about 2, while damaged data that still looks right
// can come out at 1e11 or as no number.
const maxLevel = 64

// TooLoud reports whether a sample of pcm is above 64 or is no number, which
// only damaged data gives.
func TooLoud(pcm []float32) bool {
	// As integers the magnitudes have the same order, and NaN is the highest.
	limit, over := int32(math.Float32bits(maxLevel)), int32(0)
	for _, x := range pcm {
		over |= limit - int32(math.Float32bits(x)&^(1<<31))
	}
	return over < 0
}
