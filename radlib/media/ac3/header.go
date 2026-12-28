package ac3

import (
	"errors"
	"fmt"

	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
)

// The kinds of E-AC-3 frames.
const (
	independent = 0
	dependent   = 1 // adds channels to the independent frame before it
	converted   = 2 // independent, once AC-3
)

// The speakers of a frame are those of audio.Layout, with the surround
// channels at the sides; layoutOf names them for the user.
const (
	left   = audio.FrontLeft
	right  = audio.FrontRight
	center = audio.FrontCenter
	lfe    = audio.LowFrequency
	sideL  = audio.SideLeft
	sideR  = audio.SideRight
	back   = audio.BackCenter
)

// modes has the speakers of each audio coding mode in the order of the
// channels. Two separate programs, mode 0, are left and right.
var modes = [8][]audio.Layout{
	{left, right}, {center}, {left, right}, {left, center, right},
	{left, right, back}, {left, center, right, back},
	{left, right, sideL, sideR}, {left, center, right, sideL, sideR},
}

// mapped has the speakers of each bit of a channel map, from the top. Those
// that audio.Layout has no place for are 0.
var mapped = [16][]audio.Layout{
	{left}, {center}, {right}, {sideL}, {sideR},
	{audio.FrontLeftOfCenter, audio.FrontRightOfCenter},
	{audio.BackLeft, audio.BackRight}, {back}, {audio.TopCenter},
	{0, 0}, // side direct
	{0, 0}, // wide
	{audio.TopFrontLeft, audio.TopFrontRight}, {audio.TopFrontCenter},
	{audio.TopBackLeft, audio.TopBackRight}, // top surround
	{0}, {lfe},
}

const (
	maxFull   = 5 // channels of full bandwidth
	maxCoded  = maxFull + 1
	maxBlocks = 6
	blockSize = 256
)

// header is the start of a frame.
type header struct {
	size     int // of the frame in bytes
	enhanced bool
	kind     int
	id       int // of the substream
	blocks   int
	rate     int
	rateCode int
	halvings int // of the rate of rateCode, in AC-3
	mode     int
	lfe      bool
	full     int // channels of full bandwidth
	speakers [maxCoded]audio.Layout
	// How loud the center and the surround channels are in stereo.
	center, surround float32
	at               int // bits up to its end
}

func (h *header) coded() int {
	if h.lfe {
		return h.full + 1
	}
	return h.full
}

var (
	errHeader = errors.New("no frame begins here")
	errCut    = errors.New("the frame is cut off")
	errMap    = errors.New("the channel map does not fit the channels")
)

// parseHeader reads the start of the frame in b.
func parseHeader(b []byte) (h header, err error) {
	f, _, ok := frames.AC3(b)
	if !ok {
		if len(b) >= 6 && b[0] == 0x0b && b[1] == 0x77 && b[5]>>3 > 16 {
			return h, fmt.Errorf("%w: version %d of the format", ErrUnsupported, b[5]>>3)
		}
		return h, errHeader
	}
	h.size, h.rate, h.blocks = f.Size, f.Rate, f.Samples/blockSize
	h.enhanced = b[5]>>3 > 10
	h.rateCode = int(b[4] >> 6)
	if h.enhanced && h.rateCode == 3 {
		// The specification only hints at these, and no file and no decoder
		// for them could be found to compare with.
		return h, fmt.Errorf("%w: Enhanced AC-3 at %d Hz", ErrUnsupported, h.rate)
	}
	if !h.enhanced {
		h.halvings = max(int(b[5]>>3)-8, 0)
	}
	h.center, h.surround = 0.595, 0.5
	r := bitReader{b: b[:min(len(b), h.size)], end: 8 * min(len(b), h.size)}
	channels := 0 // the channel map
	if h.enhanced {
		channels = h.enhancedInfo(&r)
	} else {
		h.info(&r)
	}
	h.at = r.pos
	// The last bits come without padding, but no header ends there.
	if r.pos > r.end-64 && h.size > len(b) || r.over() {
		return h, errCut
	}
	return h, h.place(channels)
}

// place finds the speakers of the channels.
func (h *header) place(channels int) error {
	if channels == 0 {
		copy(h.speakers[:], modes[h.mode])
		if h.lfe {
			h.speakers[h.full] = lfe
		}
		return nil
	}
	n := 0
	for i, s := range mapped {
		if channels&(1<<(15-i)) == 0 {
			continue
		}
		for _, s := range s {
			if n == h.coded() {
				return errMap
			}
			h.speakers[n] = s
			n++
		}
	}
	if n != h.coded() {
		return errMap
	}
	return nil
}

// info reads the bit stream information of AC-3, clause 4.3.2.
func (h *header) info(r *bitReader) {
	r.pos = 48
	h.mode = r.read(3)
	h.full = len(modes[h.mode])
	if h.mode&1 != 0 && h.mode != 1 {
		h.center = [4]float32{0.707, 0.595, 0.5, 0.595}[r.read(2)]
	}
	if h.mode&4 != 0 {
		h.surround = [4]float32{0.707, 0.5, 0, 0.5}[r.read(2)]
	}
	if h.mode == 2 {
		r.pos += 2 // Dolby Surround
	}
	h.lfe = r.bit()
	programs := 1
	if h.mode == 0 {
		programs = 2
	}
	for range programs {
		r.pos += 5  // dialogue level
		r.skipIf(8) // compression
		r.skipIf(8) // language
		r.skipIf(7) // production
	}
	r.pos += 2 // copyright, original
	r.skipIf(14)
	r.skipIf(14)
	h.additional(r)
}

func (h *header) additional(r *bitReader) {
	if r.bit() {
		r.pos += 8 * (r.read(6) + 1)
	}
}

// enhancedInfo reads the bit stream information of E-AC-3, clause E.1.2.2,
// and returns the channel map or 0.
func (h *header) enhancedInfo(r *bitReader) (channels int) {
	r.pos = 16
	h.kind = r.read(2)
	h.id = r.read(3)
	r.pos += 11
	r.pos += 4 // the rate and the number of blocks
	h.mode = r.read(3)
	h.full = len(modes[h.mode])
	h.lfe = r.bit()
	r.pos += 5 // the version
	dual := h.mode == 0
	r.pos += 5
	r.skipIf(8)
	if dual {
		r.pos += 5
		r.skipIf(8)
	}
	if h.kind == dependent && r.bit() {
		channels = r.read(16)
	}
	if r.bit() {
		h.mixing(r)
	}
	if r.bit() { // informational metadata
		r.pos += 5
		if h.mode == 2 {
			r.pos += 4
		}
		if h.mode >= 6 {
			r.pos += 2
		}
		r.skipIf(8)
		if dual {
			r.skipIf(8)
		}
		r.pos++
	}
	if h.kind == independent && h.blocks != maxBlocks {
		r.pos++ // for a converter to AC-3
	}
	if h.kind == converted && (h.blocks == maxBlocks || r.bit()) {
		r.pos += 6
	}
	h.additional(r)
	return channels
}

// mixing reads the metadata for a mix.
func (h *header) mixing(r *bitReader) {
	levels := [8]float32{1.414, 1.189, 1, 0.841, 0.707, 0.595, 0.5, 0}
	if h.mode > 2 {
		r.pos += 2
	}
	if h.mode&1 != 0 && h.mode > 2 {
		r.pos += 3
		h.center = levels[r.read(3)]
	}
	if h.mode&4 != 0 {
		r.pos += 3
		h.surround = levels[max(r.read(3), 3)] // the first three are reserved
	}
	if h.lfe {
		r.skipIf(5)
	}
	if h.kind != independent {
		return
	}
	r.skipIf(6)
	if h.mode == 0 {
		r.skipIf(6)
	}
	r.skipIf(6)
	switch r.read(2) {
	case 1:
		r.pos += 5
	case 2:
		r.pos += 12
	case 3:
		n := r.read(5) + 2
		r.pos += 8 * n
	}
	if h.mode < 2 {
		r.skipIf(14)
		if h.mode == 0 {
			r.skipIf(14)
		}
	}
	if r.bit() {
		if h.blocks == 1 {
			r.pos += 5
		} else {
			for range h.blocks {
				r.skipIf(5)
			}
		}
	}
}
