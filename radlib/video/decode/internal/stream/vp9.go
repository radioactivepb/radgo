package stream

import "fmt"

// VP9 is what the header of a VP9 key frame says (VP9 bitstream
// specification, 6.2).
type VP9 struct {
	Profile    int
	BitDepth   int
	Width      int
	Height     int
	SubX, SubY int
	FullRange  bool
	Matrix     int // H.273, 0 if unknown
}

// VP9KeyFrame reads the start of a packet. key is false for other frames.
func VP9KeyFrame(data []byte) (h VP9, key bool, err error) {
	bad := fmt.Errorf("%w: VP9 frame header", ErrBad)
	r := &bits{b: data[:min(len(data), 16)]}
	if r.u(2) != 2 {
		return h, false, bad
	}
	low := r.bit()
	h.Profile = int(r.bit()<<1 | low)
	if h.Profile == 3 {
		r.bit()
	}
	if r.flag() { // show_existing_frame
		return h, false, nil
	}
	if r.flag() { // not a key frame
		return h, false, nil
	}
	r.bit() // show_frame
	r.bit() // error_resilient_mode
	if r.u(24) != 0x498342 {
		return h, false, bad
	}
	h.BitDepth = 8
	if h.Profile >= 2 {
		h.BitDepth = 10 + 2*int(r.bit())
	}
	space := r.u(3)
	h.SubX, h.SubY = 1, 1
	if space != 7 {
		h.FullRange = r.flag()
		if h.Profile&1 == 1 {
			h.SubX, h.SubY = int(r.bit()), int(r.bit())
			r.bit()
		}
	} else { // RGB
		h.FullRange = true
		if h.Profile&1 == 1 {
			h.SubX, h.SubY = 0, 0
			r.bit()
		}
	}
	// color_space: unknown, BT.601, BT.709, SMPTE 170, SMPTE 240, BT.2020.
	h.Matrix = [8]int{0, 6, 1, 6, 7, 9, 0, 0}[space]
	h.Width, h.Height = int(r.u(16))+1, int(r.u(16))+1
	if r.bad || h.Width > maxSide || h.Height > maxSide {
		return h, false, bad
	}
	return h, true, nil
}

// VPCC returns the payload of a vpcC box ("VP Codec ISO Media File Format
// Binding") for a stream. The code points are H.273's; 2 is unspecified.
func VPCC(h VP9, level, primaries, transfer, matrix int) []byte {
	if level == 0 {
		// The level that the picture size asks for at least.
		size := h.Width * h.Height
		for _, l := range [...]struct{ level, size int }{
			{10, 36864}, {11, 73728}, {20, 122880}, {21, 245760}, {30, 552960},
			{31, 983040}, {40, 2228224}, {50, 8912896}, {60, 35651584},
		} {
			if level = l.level; size <= l.size {
				break
			}
		}
	}
	chroma := 1 // 4:2:0
	switch {
	case h.SubX == 0:
		chroma = 3
	case h.SubY == 0:
		chroma = 2
	}
	full := 0
	if h.FullRange {
		full = 1
	}
	return []byte{1, 0, 0, 0, // version and flags
		byte(h.Profile), byte(level), byte(h.BitDepth<<4 | chroma<<1 | full),
		byte(primaries), byte(transfer), byte(matrix), 0, 0}
}
