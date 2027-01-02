package vp9

import (
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// frame is the state of a frame that is being decoded.
type frame struct {
	d        *Decoder
	hdr      *hdr.Header
	comp     compressedHeader
	intra    bool // FrameIsIntra
	bitDepth int
	subX     int
	subY     int
	miCols   int
	miRows   int

	*modes               // of this frame
	prevModes []modeInfo // of the frame before, nil if they aren't to be used
	sub8x8    [][2][2]mv // the second and third vector of blocks smaller than 8x8

	segMap, prevSegMap []uint8
	abovePartition     []uint8
	aboveSegPred       []uint8
	aboveNonzero       [3][]uint8
	aboveModes         []uint8 // sub_modes at the bottom of the blocks above
	dequants           [8][2][2]int32
	levels             [8][4][2]uint8 // LvlLookup

	refs    [3]reference
	pic     *picture
	result  *decoded
	threads int
	job     *codec.Job
	queue   chan *sbRow // from the first step to the second
	filter  rowFilter
	started bool // the second step, on other goroutines
}

// modes are the mode infos of a frame. The next frame needs them too.
type modes struct {
	mis   []modeInfo
	users int
}

// reference is a reference frame of a frame in work.
type reference struct {
	width, height int
	usable        bool // by blocks
	frame         *decoded
	pic           *picture // of frame, see waitRow
	// The scale of its size to that of the frame, and the steps in
	// sixteenths of a sample.
	xScale, yScale int
	xStep, yStep   int
}

// sized returns s with n elements that are all zero.
func sized[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// startFrame prepares the state for a frame.
func (d *Decoder) startFrame(h *hdr.Header) *frame {
	f := take(&d.pools, &d.pools.frames)
	f.d, f.hdr = d, h
	f.intra = h.FrameType == hdr.KeyFrame || h.IntraOnly
	f.bitDepth = int(h.Color.BitDepth)
	f.subX, f.subY = int(h.Color.SubsamplingX), int(h.Color.SubsamplingY)
	f.miCols, f.miRows = (h.Width+7)>>3, (h.Height+7)>>3
	f.threads = d.threads(h.Width, h.Height)
	f.job, f.queue, f.started = codec.NewJob(), nil, false
	f.result = &decoded{done: make(chan struct{}), users: 2, width: h.Width, height: h.Height, color: h.Color, job: f.job}
	f.pic = d.newPicture(h)
	f.result.pic = f.pic

	n := f.miCols * f.miRows
	f.modes = d.newModes(n)
	if !f.intra {
		if cap(f.sub8x8) < n {
			f.sub8x8 = make([][2][2]mv, n)
		}
		f.sub8x8 = f.sub8x8[:n]
	}
	cols := (f.miCols + 7) &^ 7
	f.abovePartition = sized(f.abovePartition, cols)
	f.aboveSegPred = sized(f.aboveSegPred, cols)
	f.aboveModes = sized(f.aboveModes, 2*cols)
	for i := range f.aboveNonzero {
		f.aboveNonzero[i] = sized(f.aboveNonzero[i], 2*cols)
	}
	f.setQuantizers()
	f.setLevels()
	return f
}

// setQuantizers makes the table of quantizers (8.6.1).
func (f *frame) setQuantizers() {
	q, s := &f.hdr.Quantization, &f.hdr.Segmentation
	depth := (f.bitDepth - 8) >> 1
	clip := func(i int) int { return max(0, min(255, i)) }
	for id := range f.dequants {
		idx := int(q.BaseQIdx)
		if s.Enabled && s.FeatureEnabled[id]>>segLvlAltQ&1 != 0 {
			v := int(s.FeatureData[id][segLvlAltQ])
			if !s.AbsOrDeltaUpdate {
				v += idx
			}
			idx = clip(v)
		}
		f.dequants[id] = [2][2]int32{
			{int32(dcQlookup[depth][clip(idx+int(q.DeltaQYDc))]), int32(acQlookup[depth][idx])},
			{int32(dcQlookup[depth][clip(idx+int(q.DeltaQUVDc))]), int32(acQlookup[depth][clip(idx+int(q.DeltaQUVAc))])},
		}
	}
}

// setLevels is the loop filter frame init process (8.8.1).
func (f *frame) setLevels() {
	l, s := &f.hdr.LoopFilter, &f.hdr.Segmentation
	clip := func(i int) uint8 { return uint8(max(0, min(63, i))) }
	for id := range f.levels {
		level := int(l.Level)
		if s.Enabled && s.FeatureEnabled[id]>>segLvlAltL&1 != 0 {
			v := int(s.FeatureData[id][segLvlAltL])
			if !s.AbsOrDeltaUpdate {
				v += level
			}
			level = int(clip(v))
		}
		shift := level >> 5
		for ref := range f.levels[id] {
			for mode := range f.levels[id][ref] {
				v := level
				if l.DeltaEnabled {
					v += int(l.RefDeltas[ref]) << shift
					if ref != intraFrame {
						v += int(l.ModeDeltas[mode]) << shift
					}
				}
				f.levels[id][ref][mode] = clip(v)
			}
		}
	}
}
