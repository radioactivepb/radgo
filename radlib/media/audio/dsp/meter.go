package dsp

import "math"

// Floor is the lowest level in dB that Levels and a Spectrum report. It
// stands for silence.
const Floor = -120

// ChannelLevel is how loud one channel is, in dB relative to full scale:
// 0 is the largest sample that plays without clipping.
type ChannelLevel struct {
	// Peak is the largest sample, which tells how near to clipping the
	// sound is.
	Peak float32
	// RMS is the root mean square, which is nearer to how loud it sounds.
	// A sine at full scale has -3 dB.
	RMS float32
}

// Levels measures interleaved samples with len(dst) channels, one entry of
// dst for each, for a level meter. Samples that are not numbers count as
// silence. Without any whole frame all entries are Floor.
//
// It measures the slice as a whole and holds nothing between calls. A
// meter usually takes the last 50 ms or so from a Tap and lets its bar fall
// slowly:
//
//	dsp.Levels(levels, window)
//	for i, l := range levels {
//		shown[i] = max(l.Peak, shown[i]-fall) // fall: dB since the last frame
//	}
func Levels(dst []ChannelLevel, samples []float32) {
	ch := len(dst)
	if ch == 0 {
		return
	}
	frames := len(samples) / ch
	for c := range dst {
		var peak float32
		sum := 0.0
		for i := c; i < frames*ch; i += ch {
			v := samples[i]
			if v != v {
				continue
			}
			peak = max(peak, v, -v)
			sum += float64(v) * float64(v)
		}
		dst[c] = ChannelLevel{
			Peak: decibels(float64(peak) * float64(peak)),
			RMS:  decibels(sum / float64(max(frames, 1))),
		}
	}
}

// decibels turns a power relative to full scale into dB, not below Floor.
func decibels(power float64) float32 {
	if !(power > 1e-12) {
		return Floor
	}
	return float32(10 * math.Log10(power))
}
