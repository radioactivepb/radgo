// Package codec holds what the video decoders of radlib share: the inner loops
// over samples, in Go and in vector code, and the goroutines of a frame.
//
// Every buffer of samples is []uint16. Samples have at most 12 bits;
// intermediate values are signed 16-bit numbers kept in the same type.
package codec

import "unsafe"

// ReadMargin is the number of samples that follow each plane in memory, as
// vector code may read past the last one that it needs.
const ReadMargin = 16

// filterHGo computes, for w x h samples,
//
//	dst[x] = clip(lo, hi, (sum of f[k]*src[x+k] + rnd) >> shift)
//
// where the samples of src are signed 16-bit numbers.
func filterHGo(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	shift &= 31
	f0, f1, f2, f3 := int32(f[0]), int32(f[1]), int32(f[2]), int32(f[3])
	f4, f5, f6, f7 := int32(f[4]), int32(f[5]), int32(f[6]), int32(f[7])
	for y := 0; y < h; y++ {
		s := src[y*ss : y*ss+w+7]
		d := dst[y*ds : y*ds+w]
		for x := range d {
			q := s[x : x+8 : x+8]
			v := f0*int32(int16(q[0])) + f1*int32(int16(q[1])) + f2*int32(int16(q[2])) + f3*int32(int16(q[3])) +
				f4*int32(int16(q[4])) + f5*int32(int16(q[5])) + f6*int32(int16(q[6])) + f7*int32(int16(q[7]))
			d[x] = uint16(max(lo, min(hi, (v+rnd)>>shift)))
		}
	}
}

// filterVGo is filterHGo down the columns: tap k reads src[k*ss+x].
func filterVGo(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	shift &= 31
	f0, f1, f2, f3 := int32(f[0]), int32(f[1]), int32(f[2]), int32(f[3])
	f4, f5, f6, f7 := int32(f[4]), int32(f[5]), int32(f[6]), int32(f[7])
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		s0 := src[(y+0)*ss:][:len(d)]
		s1 := src[(y+1)*ss:][:len(d)]
		s2 := src[(y+2)*ss:][:len(d)]
		s3 := src[(y+3)*ss:][:len(d)]
		s4 := src[(y+4)*ss:][:len(d)]
		s5 := src[(y+5)*ss:][:len(d)]
		s6 := src[(y+6)*ss:][:len(d)]
		s7 := src[(y+7)*ss:][:len(d)]
		for x := range d {
			v := f0*int32(int16(s0[x])) + f1*int32(int16(s1[x])) + f2*int32(int16(s2[x])) + f3*int32(int16(s3[x])) +
				f4*int32(int16(s4[x])) + f5*int32(int16(s5[x])) + f6*int32(int16(s6[x])) + f7*int32(int16(s7[x]))
			d[x] = uint16(max(lo, min(hi, (v+rnd)>>shift)))
		}
	}
}

// weighGo computes dst = clip(0, hi, (w0*a + w1*b + rnd) >> shift) for w x h
// samples; a and b have rows of as and bs signed 16-bit numbers.
func weighGo(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	shift &= 31
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		p := a[y*as:][:len(d)]
		q := b[y*bs:][:len(d)]
		for x := range d {
			v := w0*int32(int16(p[x])) + w1*int32(int16(q[x]))
			d[x] = uint16(max(0, min(hi, (v+rnd)>>shift)))
		}
	}
}

// blendGo computes dst = clip(0, hi, (m*a + (64-m)*b + rnd) >> shift) for
// w x h samples; the mask m has rows of ms samples.
func blendGo(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	shift &= 31
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		p := a[y*as:][:len(d)]
		q := b[y*bs:][:len(d)]
		k := m[y*ms:][:len(d)]
		for x := range d {
			c := int32(k[x])
			v := c*int32(int16(p[x])) + (64-c)*int32(int16(q[x]))
			d[x] = uint16(max(0, min(hi, (v+rnd)>>shift)))
		}
	}
}

// CdefOutside marks samples outside the frame. As a signed number it is
// below every sample, as an unsigned number above, so the largest and the
// smallest sample ignore it when compared that way.
const CdefOutside = 0x8000

// CdefPad is how far the samples around a block have to be there.
const CdefPad = 2 // the filter reaches two samples in every direction

// CdefParams are the inputs of Cdef.
type CdefParams struct {
	Pri, Sec           int16 // strengths
	PriShift, SecShift int16 // damping shifts
	PriTap0, PriTap1   int16
	Off                [6]int32 // offsets in samples: primary 0, 1, then secondary 0, 1 of each side
}

func cdefGo(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *CdefParams) {
	pri, sec := int32(p.Pri), int32(p.Sec)
	ps, sh := uint(p.PriShift)&15, uint(p.SecShift)&15
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		at := pos + y*ss
		for j := range d {
			x := int32(src[at+j])
			mx, mn := int16(x), uint16(x)
			sum := int32(0)
			tap := int32(p.PriTap0)
			// A strength of zero has no effect: the sum stays within the
			// range of the samples it is made of.
			first, last := 0, 6
			if pri == 0 {
				first = 2
			}
			if sec == 0 {
				last = 2
			}
			for k := first; k < last; k++ {
				str, shift := sec, sh
				switch k {
				case 0:
					str, shift = pri, ps
				case 1:
					str, shift, tap = pri, ps, int32(p.PriTap1)
				case 2, 4:
					tap = 2
				default:
					tap = 1
				}
				o := int(p.Off[k&7%6])
				for _, v := range [2]uint16{src[at+j+o], src[at+j-o]} {
					mx = max(mx, int16(v))
					mn = min(mn, v)
					diff := int32(v) - x
					m := diff >> 31
					a := (diff ^ m) - m
					a = min(a, max(0, str-a>>shift))
					sum += tap * ((a ^ m) - m)
				}
			}
			v := x + (8+sum+sum>>31)>>4
			d[j] = uint16(max(int32(mn), min(int32(mx), v)))
		}
	}
}

// packBytesGo sets dst to the samples of src, which have 8 bits.
func packBytesGo(dst []byte, src []uint16) {
	src = src[:len(dst)]
	for i, v := range src {
		dst[i] = byte(v)
	}
}

var BigEndian = *(*byte)(unsafe.Pointer(&[1]uint16{1})) == 0

func AsBytes(s []uint16) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), 2*len(s))
}
