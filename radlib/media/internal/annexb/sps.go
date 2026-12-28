package annexb

// Info is what a sequence parameter set says of the pictures.
type Info struct {
	Width, Height                int
	Chroma, LumaBits, ChromaBits int
	// SARWidth and SARHeight are the shape of a pixel, 0 if unsaid.
	SARWidth, SARHeight          int
	Primaries, Transfer, Matrix  int
	FullRange                    bool
	FrameRateNum, FrameRateDenom uint32
}

// unescape removes the bytes that keep start codes out of a NAL unit.
func unescape(n []byte) []byte {
	out := make([]byte, 0, len(n))
	zeros := 0
	for _, c := range n {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

type bitReader struct {
	b   []byte
	at  int
	bad bool
}

func (r *bitReader) bits(n int) (v uint32) {
	for range n {
		if r.at >= len(r.b)*8 {
			r.bad = true
			return 0
		}
		v = v<<1 | uint32(r.b[r.at/8]>>(7-r.at%8)&1)
		r.at++
	}
	return v
}

func (r *bitReader) flag() bool { return r.bits(1) != 0 }

// ue reads an Exp-Golomb number.
func (r *bitReader) ue() uint32 {
	zeros := 0
	for !r.flag() {
		if zeros++; zeros > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return 1<<zeros - 1 + r.bits(zeros)
}

func (r *bitReader) se() int32 {
	v := r.ue()
	if v&1 != 0 {
		return int32(v/2 + 1)
	}
	return -int32(v / 2)
}

// maxSide bounds the width and height that are believed.
const maxSide = 1 << 16

var aspectRatios = [...][2]int{{0, 0}, {1, 1}, {12, 11}, {10, 11}, {16, 11}, {40, 33}, {24, 11}, {20, 11}, {32, 11}, {80, 33}, {18, 11}, {15, 11}, {64, 33}, {160, 99}, {4, 3}, {3, 2}, {2, 1}}

// H264SPS reads an H.264 sequence parameter set, the NAL unit with its
// header.
func H264SPS(nal []byte) (in Info, ok bool) {
	if len(nal) < 4 {
		return Info{}, false
	}
	r := &bitReader{b: unescape(nal[1:])}
	profile := r.bits(8)
	r.bits(16) // constraints, level
	r.ue()     // id
	in = Info{Chroma: 1, LumaBits: 8, ChromaBits: 8}
	separate := false
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		in.Chroma = int(min(r.ue(), 3))
		if in.Chroma == 3 {
			separate = r.flag()
		}
		in.LumaBits = 8 + int(min(r.ue(), 6))
		in.ChromaBits = 8 + int(min(r.ue(), 6))
		r.flag()
		if r.flag() { // scaling matrices
			n := 8
			if in.Chroma == 3 {
				n = 12
			}
			for i := range n {
				if !r.flag() {
					continue
				}
				size, last, next := 16, int32(8), int32(8)
				if i >= 6 {
					size = 64
				}
				for range size {
					if next != 0 {
						next = (last + r.se() + 256) % 256
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	}
	r.ue() // log2_max_frame_num
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.flag()
		r.se()
		r.se()
		for range min(r.ue(), 255) {
			r.se()
		}
	}
	r.ue() // reference frames
	r.flag()
	w := (int(min(r.ue(), maxSide/16)) + 1) * 16
	h := (int(min(r.ue(), maxSide/16)) + 1) * 16
	frameOnly := r.flag()
	fields := 1
	if !frameOnly {
		fields = 2
		h *= 2
		r.flag()
	}
	r.flag()
	if r.flag() { // cropping
		left, right := int(min(r.ue(), maxSide)), int(min(r.ue(), maxSide))
		top, bottom := int(min(r.ue(), maxSide)), int(min(r.ue(), maxSide))
		ux, uy := 1, fields
		if !separate {
			if in.Chroma == 1 || in.Chroma == 2 {
				ux = 2
			}
			if in.Chroma == 1 {
				uy *= 2
			}
		}
		w -= (left + right) * ux
		h -= (top + bottom) * uy
	}
	if r.bad || w <= 0 || h <= 0 {
		return in, false
	}
	in.Width, in.Height = w, h
	if r.flag() {
		vui(r, &in)
	}
	return in, true
}

// vui reads the start of the video usability information, which is the same
// in H.264 and H.265.
func vui(r *bitReader, in *Info) {
	if r.flag() { // aspect ratio
		switch idc := r.bits(8); {
		case idc == 255:
			in.SARWidth, in.SARHeight = int(r.bits(16)), int(r.bits(16))
		case int(idc) < len(aspectRatios):
			in.SARWidth, in.SARHeight = aspectRatios[idc][0], aspectRatios[idc][1]
		}
	}
	if r.flag() { // overscan
		r.flag()
	}
	if r.flag() { // video signal type
		r.bits(3)
		full := r.flag()
		if r.flag() {
			p, t, m := r.bits(8), r.bits(8), r.bits(8)
			if !r.bad {
				in.Primaries, in.Transfer, in.Matrix = int(p), int(t), int(m)
			}
		}
		in.FullRange = full && !r.bad
	}
}

// H265SPS reads an H.265 sequence parameter set, the NAL unit with its
// header.
func H265SPS(nal []byte) (in Info, ok bool) {
	if len(nal) < 4 {
		return Info{}, false
	}
	r := &bitReader{b: unescape(nal[2:])}
	r.bits(4)
	layers := int(r.bits(3))
	r.flag()
	// profile_tier_level
	r.bits(8)
	r.bits(32)
	r.bits(32)
	r.bits(16)
	r.bits(8)
	var profile, level [8]bool
	for i := range layers {
		profile[i], level[i] = r.flag(), r.flag()
	}
	if layers > 0 {
		r.bits(2 * (8 - layers))
	}
	for i := range layers {
		if profile[i] {
			r.bits(32)
			r.bits(32)
			r.bits(24)
		}
		if level[i] {
			r.bits(8)
		}
	}
	r.ue() // id
	in = Info{Chroma: int(min(r.ue(), 3))}
	if in.Chroma == 3 {
		r.flag()
	}
	w, h := int(min(r.ue(), maxSide)), int(min(r.ue(), maxSide))
	if r.flag() { // conformance window
		ux, uy := 1, 1
		if in.Chroma == 1 || in.Chroma == 2 {
			ux = 2
		}
		if in.Chroma == 1 {
			uy = 2
		}
		left, right := int(min(r.ue(), maxSide)), int(min(r.ue(), maxSide))
		top, bottom := int(min(r.ue(), maxSide)), int(min(r.ue(), maxSide))
		w -= (left + right) * ux
		h -= (top + bottom) * uy
	}
	in.LumaBits = 8 + int(min(r.ue(), 8))
	in.ChromaBits = 8 + int(min(r.ue(), 8))
	if r.bad || w <= 0 || h <= 0 {
		return in, false
	}
	in.Width, in.Height = w, h
	return in, true
}
