// Package av1 is a pure-Go AV1 video decoder.
//
// It is a port of the decoding process in the AV1 Bitstream & Decoding
// Process Specification (version 1.0.0 with Errata 1): every function
// follows the specification's pseudocode, keeping its variable names
// where that helps checking one against the other. Output is bit-exact
// with the specification, and so with libaom and dav1d.
//
// The decoder takes temporal units in the low-overhead bitstream format
// (Section 5 of the specification), as stored in ISOBMFF/MP4, Matroska and
// AVIF, and returns the frames they show. Annex B streams need their
// length fields removed first.
//
// # Quick start
//
//	var d av1.Decoder
//	frames, err := d.Decode(packet) // one temporal unit, or more
//	if err != nil { ... }
//	for _, f := range frames {
//		// f.Width, f.Height, and the samples in f.Y, f.U, f.V
//	}
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package av1

import (
	"errors"
	"fmt"
	"runtime"

	"git.radon.win/radon/radlib-go/v2/media"
)

// Frame is one decoded, shown frame. Samples are stored in uint16 for every
// bit depth; chroma planes are absent for monochrome streams.
type Frame struct {
	Width, Height             int // decoded size (after superres upscaling)
	RenderWidth, RenderHeight int // intended display size
	BitDepth                  int
	SubsamplingX              int
	SubsamplingY              int
	Monochrome                bool

	// Y, U and V hold the planes, row by row, with the given strides.
	Y, U, V          []uint16
	YStride, CStride int

	// Colour description from the sequence header.
	ColorPrimaries          int
	TransferCharacteristics int
	MatrixCoefficients      int
	FullRange               bool
	ChromaSamplePosition    int

	// Color holds the same colour description (ITU-T H.273 code points)
	// and BitDepth in the form media.Track.Color uses, so a frame can be
	// compared with, or converted using, its container track's colour.
	// As in media.ColorInfo, zero means unspecified: the sequence
	// header's 2 (unspecified) for primaries, transfer or matrix is
	// reported here as 0. A Matrix of 0 is therefore either unspecified
	// or Identity (H.273 code point 0, as used for sRGB); the fields above
	// keep the exact code points.
	Color media.ColorInfo

	FrameType int  // KeyFrame, InterFrame, IntraOnlyFrame or SwitchFrame
	Existing  bool // output by show_existing_frame
}

// Frame types, the values of Frame.FrameType (frame_type in the
// specification).
const (
	KeyFrame       = 0
	InterFrame     = 1
	IntraOnlyFrame = 2
	SwitchFrame    = 3
)

// Decoder decodes an AV1 stream. The zero value is ready to use. A
// Decoder is for one goroutine at a time; the Frames Decode returns do
// not share memory with it or with each other's later results.
type Decoder struct {
	// MaxPixels bounds the area of a frame; a larger frame gives an error
	// wrapping ErrTooLarge. Zero means DefaultMaxPixels (1<<28). A negative
	// value means no limit (beyond the pixels whose padded planes an int
	// can count; on 64-bit platforms every frame AV1 can code fits), for
	// trusted input only: a few bytes of sequence and frame header can
	// then declare 65536x65536 frames, up to 24 GiB of sample planes per
	// frame before reference frames and per-block state.
	MaxPixels int
	// OperatingPoint selects the operating point (choose_operating_point
	// in the specification); 0, the default, is the highest quality. Out
	// of range values mean 0.
	OperatingPoint int

	seq    *SequenceHeader
	seqRaw []byte
	fh     frameHeader
	ref    [numRefFrames]refSlot

	seenFrameHeader bool
	tileNum         int
	frameHdrRaw     []byte // for frame_header_copy checks (unused)

	cdf      cdfContext // the frame CDFs
	savedCdf cdfContext // CDFs saved at the end of context_update_tile_id

	prevGmParams        [totalRefsPerFrame][6]int
	prevSegmentIDs      []uint8
	prevSegmentIDsValid bool

	cur *frameState // the frame being decoded

	predScratch *interPredState

	out []*Frame
}

// refSlot is one entry of the reference frame store (section 7.20).
type refSlot struct {
	valid                     bool
	frameID                   int
	upscaledWidth, frameWidth int
	frameHeight               int
	renderWidth, renderHeight int
	miCols, miRows            int
	frameType                 int
	subX, subY, bitDepth      int
	orderHint                 int
	savedOrderHints           [totalRefsPerFrame]int
	frame                     *picture
	savedRefFrames            []int8
	savedMvs                  []mv
	gmParams                  [totalRefsPerFrame][6]int
	segmentIDs                []uint8
	cdfs                      *cdfContext
	grain                     filmGrainParams
	lfRefDeltas               [totalRefsPerFrame]int
	lfModeDeltas              [2]int
	featureEnabled            [maxSegments][segLvlMax]bool
	featureData               [maxSegments][segLvlMax]int
	showable                  bool
}

// picture is a set of planes. Planes are padded so that whole superblocks
// fit; w and h give the visible size of each plane.
type picture struct {
	planes   [3]planeBuf
	nplanes  int
	bitDepth int
	subX     int
	subY     int
}

type planeBuf struct {
	pix    []uint16
	stride int
	w, h   int // valid area
}

func (p *planeBuf) at(x, y int) uint16 { return p.pix[y*p.stride+x] }

func newPicture(w, h, padW, padH, subX, subY, nplanes, bitDepth int) *picture {
	pic := &picture{nplanes: nplanes, bitDepth: bitDepth, subX: subX, subY: subY}
	for i := 0; i < nplanes; i++ {
		sx, sy := 0, 0
		if i > 0 {
			sx, sy = subX, subY
		}
		pw := (padW + sx) >> sx
		ph := (padH + sy) >> sy
		pic.planes[i] = planeBuf{
			pix:    make([]uint16, pw*ph),
			stride: pw,
			w:      (w + sx) >> sx,
			h:      (h + sy) >> sy,
		}
	}
	return pic
}

// decodeError carries an error out of the deeply nested tile decoder.
type decodeError struct{ err error }

func (d *Decoder) fail(err error) {
	panic(decodeError{err})
}

func (d *Decoder) failf(format string, args ...any) {
	panic(decodeError{invalid(format, args...)})
}

// debugPanics makes internal errors panic (set by tests to get a trace).
var debugPanics = false

// Decode decodes one temporal unit: a sequence of OBUs in the low-overhead
// format, each with obu_has_size_field set (the last OBU may omit its size).
// It returns the frames shown by the temporal unit, usually one.
//
// Corrupt or hostile data gives an error, never a panic.
func (d *Decoder) Decode(data []byte) (frames []*Frame, err error) {
	defer func() {
		if r := recover(); r != nil {
			switch e := r.(type) {
			case decodeError:
				err = e.err
			case runtime.Error:
				if debugPanics {
					panic(r)
				}
				err = fmt.Errorf("av1: internal error: %v", e)
			default:
				panic(r)
			}
			d.seenFrameHeader = false
			d.cur = nil
		}
	}()
	d.out = d.out[:0]
	for len(data) > 0 {
		n, err := d.obu(data)
		if err != nil {
			d.seenFrameHeader = false
			return nil, err
		}
		data = data[n:]
	}
	frames = append([]*Frame(nil), d.out...)
	return frames, nil
}

// obu decodes one OBU and returns its length.
func (d *Decoder) obu(data []byte) (int, error) {
	r := &bitReader{b: data}
	if r.f(1) != 0 {
		return 0, invalid("obu_forbidden_bit set")
	}
	obuType := r.f(4)
	ext := r.flag()
	hasSize := r.flag()
	r.f(1)
	temporalID, spatialID := 0, 0
	if ext {
		temporalID = r.f(3)
		spatialID = r.f(2)
		r.f(3)
	}
	if r.err != nil {
		return 0, r.err
	}
	hdr := r.pos / 8
	size := len(data) - hdr
	if hasSize {
		v, n, err := leb128(data[hdr:])
		if err != nil {
			return 0, err
		}
		hdr += n
		if v > uint64(len(data)-hdr) {
			return 0, invalid("obu_size %d exceeds the data", v)
		}
		size = int(v)
	}
	payload := data[hdr : hdr+size]
	total := hdr + size
	if obuType != obuSequenceHeader && obuType != obuTemporalDelimiter && d.seq != nil && d.seq.opIdc != 0 && ext {
		inT := (d.seq.opIdc >> temporalID) & 1
		inS := (d.seq.opIdc >> (spatialID + 8)) & 1
		if inT == 0 || inS == 0 {
			return total, nil
		}
	}
	switch obuType {
	case obuSequenceHeader:
		s, err := ParseSequenceHeader(payload)
		if err != nil {
			return 0, err
		}
		if op := d.OperatingPoint; op > 0 && op < s.operatingPoints {
			s.opIdc = s.operatingPointIdc[op]
		}
		if d.seq != nil && !sameSequence(d.seq, s) {
			// A new coded video sequence: references are dropped.
			for i := range d.ref {
				d.ref[i] = refSlot{}
			}
		}
		d.seq = s
	case obuTemporalDelimiter:
		d.seenFrameHeader = false
	case obuFrameHeader, obuRedundantFrameHeader, obuFrame:
		if d.seq == nil {
			return 0, invalid("frame header before sequence header")
		}
		if d.seenFrameHeader {
			if obuType != obuRedundantFrameHeader {
				return 0, invalid("frame header while a frame is in progress")
			}
			// frame_header_copy: identical to the first copy.
			return total, nil
		}
		if obuType == obuRedundantFrameHeader {
			return total, nil
		}
		d.fh.temporalID, d.fh.spatialID = temporalID, spatialID
		br := &bitReader{b: payload}
		if err := d.uncompressedHeader(br); err != nil {
			return 0, err
		}
		if br.err != nil {
			return 0, br.err
		}
		d.seenFrameHeader = true
		if d.fh.showExistingFrame {
			if err := d.showExisting(); err != nil {
				return 0, err
			}
			d.seenFrameHeader = false
			return total, nil
		}
		d.tileNum = 0
		d.startFrame()
		if obuType == obuFrame {
			br.byteAlign()
			off := br.pos / 8
			if off > len(payload) {
				return 0, errTruncated
			}
			if err := d.tileGroup(payload[off:]); err != nil {
				return 0, err
			}
		}
	case obuTileGroup:
		if !d.seenFrameHeader || d.cur == nil {
			return 0, invalid("tile group without a frame header")
		}
		if err := d.tileGroup(payload); err != nil {
			return 0, err
		}
	case obuTileList:
		return 0, fmt.Errorf("%w: large scale tile", ErrUnsupported)
	default:
		// Metadata, padding and reserved OBUs are ignored.
	}
	return total, nil
}

func sameSequence(a, b *SequenceHeader) bool {
	return a.Profile == b.Profile && a.MaxWidth == b.MaxWidth && a.MaxHeight == b.MaxHeight &&
		a.BitDepth == b.BitDepth && a.SubsamplingX == b.SubsamplingX && a.SubsamplingY == b.SubsamplingY &&
		a.Monochrome == b.Monochrome && a.use128 == b.use128 && a.ReducedStillPicture == b.ReducedStillPicture
}

// tileGroup is tile_group_obu.
func (d *Decoder) tileGroup(data []byte) error {
	h := &d.fh
	r := &bitReader{b: data}
	numTiles := h.tileCols * h.tileRows
	tgStart, tgEnd := 0, numTiles-1
	if numTiles > 1 && r.flag() {
		bits := h.tileColsLog2 + h.tileRowsLog2
		tgStart = r.f(bits)
		tgEnd = r.f(bits)
	}
	r.byteAlign()
	if r.err != nil {
		return r.err
	}
	if tgStart != d.tileNum || tgEnd < tgStart || tgEnd >= numTiles {
		return invalid("tile group %d..%d out of order", tgStart, tgEnd)
	}
	pos := r.pos / 8
	for d.tileNum = tgStart; d.tileNum <= tgEnd; d.tileNum++ {
		tileRow := d.tileNum / h.tileCols
		tileCol := d.tileNum % h.tileCols
		var size int
		if d.tileNum == tgEnd {
			size = len(data) - pos
		} else {
			if pos+h.tileSizeBytes > len(data) {
				return errTruncated
			}
			// In uint64: four size bytes overflow an int on 32-bit targets.
			var sz uint64
			for i := 0; i < h.tileSizeBytes; i++ {
				sz |= uint64(data[pos+i]) << (8 * i)
			}
			sz++
			pos += h.tileSizeBytes
			if sz > uint64(len(data)-pos) {
				return errTruncated
			}
			size = int(sz)
		}
		t := d.cur
		t.miRowStart = h.miRowStarts[tileRow]
		t.miRowEnd = h.miRowStarts[tileRow+1]
		t.miColStart = h.miColStarts[tileCol]
		t.miColEnd = h.miColStarts[tileCol+1]
		t.currentQIndex = h.baseQIdx
		t.cdf = d.cdf
		t.sd.init(data[pos:pos+size], h.disableCdfUpdate)
		t.intraFrameYModeCdf = defaultIntraFrameYModeCdf
		d.decodeTile()
		if d.tileNum == h.contextUpdateTileID {
			d.savedCdf = t.cdf
		}
		pos += size
	}
	d.tileNum = tgEnd + 1
	if tgEnd == numTiles-1 {
		if !h.disableFrameEndCdf {
			d.savedCdf.resetCounts()
			d.cdf = d.savedCdf
		}
		d.decodeFrameWrapup()
		d.seenFrameHeader = false
	}
	return nil
}

// showExisting handles show_existing_frame.
func (d *Decoder) showExisting() error {
	h := &d.fh
	slot := &d.ref[h.frameToShowMapIdx]
	pic := slot.frame
	if pic == nil {
		return invalid("show_existing_frame of an empty slot")
	}
	if h.frameType == keyFrame {
		// The reference frame loading process (7.21) followed by the
		// update process (7.20) with refresh_frame_flags = allFrames
		// copies the slot into every slot. The loaded CDFs have their
		// counters reset; the next frame resets them again anyway.
		h.orderHint = slot.orderHint
		saved := *slot
		for i := range d.ref {
			d.ref[i] = saved
		}
	}
	d.output(pic, slot.upscaledWidth, slot.frameHeight, slot.renderWidth, slot.renderHeight, slot.frameType, true, h.grain)
	return nil
}

// decodeFrameWrapup is the decode frame wrapup process (7.4) for a decoded
// (not show-existing) frame.
func (d *Decoder) decodeFrameWrapup() {
	h := &d.fh
	t := d.cur
	if h.loopFilterLevel[0] != 0 || h.loopFilterLevel[1] != 0 {
		d.loopFilterFrame()
	}
	lr := d.postFilter()
	d.motionFieldStorage()
	if h.segmentationEnabled && !h.segmentationUpdateMap {
		if d.prevSegmentIDsValid {
			copy(t.segmentIDs, d.prevSegmentIDs)
		} else {
			clear(t.segmentIDs)
		}
	}
	// Reference frame update process (7.20).
	var cdfs *cdfContext
	for i := 0; i < numRefFrames; i++ {
		if (h.refreshFrameFlags>>i)&1 == 0 {
			continue
		}
		if cdfs == nil {
			c := d.cdf
			cdfs = &c
		}
		d.ref[i] = refSlot{
			valid:           true,
			frameID:         h.currentFrameID,
			upscaledWidth:   h.upscaledWidth,
			frameWidth:      h.frameWidth,
			frameHeight:     h.frameHeight,
			renderWidth:     h.renderWidth,
			renderHeight:    h.renderHeight,
			miCols:          h.miCols,
			miRows:          h.miRows,
			frameType:       h.frameType,
			subX:            d.seq.SubsamplingX,
			subY:            d.seq.SubsamplingY,
			bitDepth:        d.seq.BitDepth,
			orderHint:       h.orderHint,
			savedOrderHints: h.orderHints,
			frame:           lr,
			savedRefFrames:  t.mfRefFrames,
			savedMvs:        t.mfMvs,
			gmParams:        h.gmParams,
			segmentIDs:      t.segmentIDs,
			cdfs:            cdfs,
			grain:           h.grain,
			lfRefDeltas:     h.loopFilterRefDeltas,
			lfModeDeltas:    h.loopFilterModeDeltas,
			featureEnabled:  h.featureEnabled,
			featureData:     h.featureData,
			showable:        h.showableFrame,
		}
	}
	if h.showFrame {
		d.output(lr, h.upscaledWidth, h.frameHeight, h.renderWidth, h.renderHeight, h.frameType, false, h.grain)
	}
	d.cur = nil
}

// output is the output process (7.18).
func (d *Decoder) output(pic *picture, w, h, rw, rh, frameType int, existing bool, grain filmGrainParams) {
	s := d.seq
	f := &Frame{
		Width: w, Height: h, RenderWidth: rw, RenderHeight: rh,
		BitDepth:                pic.bitDepth,
		SubsamplingX:            pic.subX,
		SubsamplingY:            pic.subY,
		Monochrome:              pic.nplanes == 1,
		ColorPrimaries:          s.ColorPrimaries,
		TransferCharacteristics: s.TransferCharacteristics,
		MatrixCoefficients:      s.MatrixCoefficients,
		FullRange:               s.FullRange,
		ChromaSamplePosition:    s.ChromaSamplePosition,
		FrameType:               frameType,
		Existing:                existing,
		Color: media.ColorInfo{
			Primaries: unspecifiedZero(s.ColorPrimaries),
			Transfer:  unspecifiedZero(s.TransferCharacteristics),
			Matrix:    unspecifiedZero(s.MatrixCoefficients),
			FullRange: s.FullRange,
			BitDepth:  pic.bitDepth,
		},
	}
	f.YStride = w
	f.Y = copyPlane(&pic.planes[0], w, h)
	if pic.nplanes > 1 {
		cw := (w + pic.subX) >> pic.subX
		ch := (h + pic.subY) >> pic.subY
		f.CStride = cw
		f.U = copyPlane(&pic.planes[1], cw, ch)
		f.V = copyPlane(&pic.planes[2], cw, ch)
	}
	if s.FilmGrainPresent && grain.applyGrain {
		filmGrain(f, &grain, s)
	}
	d.out = append(d.out, f)
}

func copyPlane(p *planeBuf, w, h int) []uint16 {
	out := make([]uint16, w*h)
	for y := 0; y < h; y++ {
		copy(out[y*w:(y+1)*w], p.pix[y*p.stride:y*p.stride+w])
	}
	return out
}

var errNoFrame = errors.New("av1: no frame decoded")

// unspecifiedZero maps the H.273 "unspecified" code point (2, the same
// for primaries, transfer and matrix) to 0, media.ColorInfo's unspecified.
func unspecifiedZero(v int) int {
	if v == cpUnspecified {
		return 0
	}
	return v
}
