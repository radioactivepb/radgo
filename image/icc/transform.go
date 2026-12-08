package icc

import (
	"errors"
	"fmt"
)

// Flags adjust NewTransform.
type Flags uint32

const (
	// BlackPointCompensation scales the source's black point to the
	// destination's, as LittleCMS's cmsFLAGS_BLACKPOINTCOMPENSATION.
	// It is always on for version 4 profiles in the perceptual and
	// saturation intents.
	BlackPointCompensation Flags = 1 << iota
)

// Transform converts colours from one profile to another. It is safe for
// concurrent use.
type Transform struct {
	lut      *pipeline
	src, dst Signature
	nIn      int
	nOut     int
	fast     *fast8
}

// NewTransform links src to dst with the given rendering intent. When a
// profile lacks a table for the intent, LittleCMS's fallbacks apply: the
// perceptual table, then the matrix/TRC model.
func NewTransform(src, dst *Profile, intent Intent, flags Flags) (*Transform, error) {
	if src == nil || dst == nil {
		return nil, errors.New("icc: nil profile")
	}
	if intent > AbsoluteColorimetric {
		return nil, fmt.Errorf("%w: intent %d", ErrUnsupported, intent)
	}
	bpc := flags&BlackPointCompensation != 0
	l, in, out, err := link([]*Profile{src, dst}, []Intent{intent, intent}, []bool{bpc, bpc}, 0)
	if err != nil {
		return nil, err
	}
	// LittleCMS checks the input format against GetXFormColorSpaces, which
	// enters a first profile whose colour space is XYZ or Lab through its
	// PCS (unless it is a device link), while the link itself still reads
	// the profile in the device-to-PCS direction. Values are decoded as
	// that PCS, so do the same.
	if isPCS(src.ColorSpace) && src.Class != ClassLink {
		in = src.PCS
	}
	t := &Transform{lut: l, src: in, dst: out, nIn: l.nIn, nOut: l.nOut}
	t.fast = newFast8(t)
	return t, nil
}

// SrcSpace returns the colour space the transform converts from.
func (t *Transform) SrcSpace() Signature { return t.src }

// DstSpace returns the colour space the transform converts to.
func (t *Transform) DstSpace() Signature { return t.dst }

// SrcChannels returns the number of channels of a source pixel.
func (t *Transform) SrcChannels() int { return t.nIn }

// DstChannels returns the number of channels of a destination pixel.
func (t *Transform) DstChannels() int { return t.nOut }

// Float converts interleaved pixels from src to dst, which hold
// SrcChannels and DstChannels values per pixel. Device values are 0..1
// (CMYK included, unlike LittleCMS's 0..100), Lab is L* 0..100 with a* and
// b* around 0, and XYZ is relative to a D50 white of Y = 1. Results are
// not clipped. It returns the number of pixels converted.
func (t *Transform) Float(dst, src []float64) int {
	n := len(src) / t.nIn
	if m := len(dst) / t.nOut; m < n {
		n = m
	}
	var in, out [maxStageChannels]float64
	for i := 0; i < n; i++ {
		s := src[i*t.nIn : (i+1)*t.nIn]
		for c, v := range s {
			in[c] = v
		}
		encode(t.src, in[:t.nIn])
		t.lut.eval(in[:t.nIn], out[:])
		decode(t.dst, out[:t.nOut])
		copy(dst[i*t.nOut:], out[:t.nOut])
	}
	return n
}

func encode(s Signature, v []float64) {
	switch s {
	case SpaceLab:
		v[0] /= 100
		v[1] = (v[1] + 128) / 255
		v[2] = (v[2] + 128) / 255
	case SpaceXYZ:
		for i := range v {
			v[i] /= maxEncodableXYZ
		}
	}
	// LittleCMS's formatters hand the pipeline float32 values.
	for i := range v {
		v[i] = float64(float32(v[i]))
	}
}

func decode(s Signature, v []float64) {
	switch s {
	case SpaceLab:
		v[0] *= 100
		v[1] = v[1]*255 - 128
		v[2] = v[2]*255 - 128
	case SpaceXYZ:
		for i := range v {
			v[i] *= maxEncodableXYZ
		}
	}
}
