package stream

import "fmt"

// A small reader of sequence parameter sets, for the fields of Info. The
// packages in radlib/video/internal/h264 and h265 read all of them and can
// take its place.

// maxSPS is more than the longest sequence parameter set takes.
const maxSPS = 4096

// h264SPS reads an SPS NAL unit of H.264 (ITU-T H.264, 7.3.2.1 and E.1).
func h264SPS(nal []byte) (id int, in Info, err error) {
	bad := fmt.Errorf("%w: H.264 sequence parameter set", ErrBad)
	if len(nal) < 4 {
		return 0, in, bad
	}
	r := &bits{b: unescape(nal[1:], maxSPS)}
	profile, constraints, level := r.u(8), r.u(8), r.u(8)
	sid := r.ue()
	if sid > 31 {
		return 0, in, bad
	}
	in.Chroma, in.BitDepth = 1, 8
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		c := r.ue()
		if c > 3 {
			return 0, in, bad
		}
		in.Chroma = int(c)
		if c == 3 {
			r.bit() // separate_colour_plane_flag
		}
		depth := r.ue()
		if depth > 6 {
			return 0, in, bad
		}
		in.BitDepth = 8 + int(depth)
		r.ue()        // bit_depth_chroma_minus8
		r.bit()       // qpprime_y_zero_transform_bypass_flag
		if r.flag() { // seq_scaling_matrix_present_flag
			n := 8
			if c == 3 {
				n = 12
			}
			for i := range n {
				if !r.flag() {
					continue
				}
				size := 16
				if i >= 6 {
					size = 64
				}
				last, next := int32(8), int32(8)
				for range size {
					if next != 0 {
						next = (last + r.se() + 256) & 255
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	}
	r.ue() // log2_max_frame_num_minus4
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.bit()
		r.se()
		r.se()
		n := r.ue()
		if n > 255 {
			return 0, in, bad
		}
		for range n {
			r.se()
		}
	}
	r.ue()  // max_num_ref_frames
	r.bit() // gaps_in_frame_num_value_allowed_flag
	w, h := r.ue(), r.ue()
	if w >= maxSide/16 || h >= maxSide/16 {
		return 0, in, bad
	}
	mbw, mbh := int(w)+1, int(h)+1
	framesOnly := int(r.bit())
	if framesOnly == 0 {
		r.bit() // mb_adaptive_frame_field_flag
		mbh *= 2
	}
	r.bit() // direct_8x8_inference_flag
	in.Width, in.Height = 16*mbw, 16*mbh
	if r.flag() { // frame_cropping_flag
		ux, uy := 1, 2-framesOnly
		if in.Chroma == 1 || in.Chroma == 2 {
			ux = 2
		}
		if in.Chroma == 1 {
			uy *= 2
		}
		left, right, top, bottom := r.ue(), r.ue(), r.ue(), r.ue()
		if max(left, right, top, bottom) >= maxSide {
			return 0, in, bad
		}
		in.Width -= ux * int(left+right)
		in.Height -= uy * int(top+bottom)
		if in.Width <= 0 || in.Height <= 0 {
			return 0, in, bad
		}
	}
	if r.bad {
		return 0, in, bad
	}
	// Without the number in the VUI, a stream may have as many frames out
	// of order as its level lets the decoder hold.
	in.Reorder = h264DPBFrames(level, profile, constraints, mbw*mbh)
	if r.flag() { // vui_parameters_present_flag
		h264VUI(r, &in)
	}
	return int(sid), in, nil
}

// h264DPBFrames is MaxDpbFrames of table A-1.
func h264DPBFrames(level, profile, constraints uint32, mbs int) int {
	most := 0
	switch level {
	case 9, 10:
		most = 396
	case 11:
		most = 900
		if constraints&0x10 != 0 && profile != 100 { // level 1b
			most = 396
		}
	case 12, 13, 20:
		most = 2376
	case 21:
		most = 4752
	case 22, 30:
		most = 8100
	case 31:
		most = 18000
	case 32:
		most = 20480
	case 40, 41:
		most = 32768
	case 42:
		most = 34816
	case 50:
		most = 110400
	case 51, 52:
		most = 184320
	case 60, 61, 62:
		most = 696320
	default:
		return 16
	}
	// A stream that claims a level too low for its size is given the 16
	// that there can be at most.
	if n := most / max(mbs, 1); n >= 1 {
		return min(n, 16)
	}
	return 16
}

// h264VUI reads the parts of the VUI up to max_num_reorder_frames. What is
// damaged leaves in as it was.
func h264VUI(r *bits, in *Info) {
	if r.flag() { // aspect_ratio_info_present_flag
		if r.u(8) == 255 {
			r.skip(32)
		}
	}
	if r.flag() { // overscan_info_present_flag
		r.bit()
	}
	if r.flag() { // video_signal_type_present_flag
		r.u(3)
		full := r.flag()
		var p, t, m uint32 = 2, 2, 2
		if r.flag() {
			p, t, m = r.u(8), r.u(8), r.u(8)
		}
		if !r.bad {
			in.FullRange, in.Primaries, in.Transfer, in.Matrix = full, int(p), int(t), int(m)
		}
	}
	if r.flag() { // chroma_loc_info_present_flag
		r.ue()
		r.ue()
	}
	if r.flag() { // timing_info_present_flag
		r.skip(65)
	}
	hrd := func() {
		n := r.ue()
		if n > 31 {
			r.bad = true
			return
		}
		r.skip(8)
		for range n + 1 {
			r.ue()
			r.ue()
			r.bit()
		}
		r.skip(20)
	}
	nalHRD := r.flag()
	if nalHRD {
		hrd()
	}
	vclHRD := r.flag()
	if vclHRD {
		hrd()
	}
	if nalHRD || vclHRD {
		r.bit() // low_delay_hrd_flag
	}
	r.bit() // pic_struct_present_flag
	if !r.flag() {
		return
	}
	r.bit()
	for range 4 {
		r.ue()
	}
	if n := r.ue(); !r.bad && n <= 16 {
		in.Reorder = int(n)
	}
}

// h265SPS reads an SPS NAL unit of H.265 (ITU-T H.265, 7.3.2.2) as far as
// sps_max_num_reorder_pics.
func h265SPS(nal []byte) (id, vps int, in Info, err error) {
	bad := fmt.Errorf("%w: H.265 sequence parameter set", ErrBad)
	if len(nal) < 4 {
		return 0, 0, in, bad
	}
	r := &bits{b: unescape(nal[2:], maxSPS)}
	vps = int(r.u(4))
	layers := int(r.u(3)) // sps_max_sub_layers_minus1
	if layers > 6 {
		return 0, 0, in, bad
	}
	r.bit()
	// profile_tier_level
	r.skip(96)
	var profile, level [6]bool
	for i := range layers {
		profile[i], level[i] = r.flag(), r.flag()
	}
	if layers > 0 {
		r.skip(2 * (8 - layers))
	}
	for i := range layers {
		if profile[i] {
			r.skip(88)
		}
		if level[i] {
			r.skip(8)
		}
	}
	sid := r.ue()
	c := r.ue()
	if sid > 15 || c > 3 {
		return 0, 0, in, bad
	}
	in.Chroma = int(c)
	if c == 3 {
		r.bit()
	}
	w, h := r.ue(), r.ue()
	if w == 0 || h == 0 || w > maxSide || h > maxSide {
		return 0, 0, in, bad
	}
	in.Width, in.Height = int(w), int(h)
	if r.flag() { // conformance_window_flag
		ux, uy := 1, 1
		if c == 1 || c == 2 {
			ux = 2
		}
		if c == 1 {
			uy = 2
		}
		left, right, top, bottom := r.ue(), r.ue(), r.ue(), r.ue()
		if max(left, right, top, bottom) >= maxSide {
			return 0, 0, in, bad
		}
		in.Width -= ux * int(left+right)
		in.Height -= uy * int(top+bottom)
		if in.Width <= 0 || in.Height <= 0 {
			return 0, 0, in, bad
		}
	}
	depth := r.ue()
	if depth > 8 {
		return 0, 0, in, bad
	}
	in.BitDepth = 8 + int(depth)
	r.ue() // bit_depth_chroma_minus8
	r.ue() // log2_max_pic_order_cnt_lsb_minus4
	first := layers
	if r.flag() { // sps_sub_layer_ordering_info_present_flag
		first = 0
	}
	n := uint32(0)
	for i := first; i <= layers; i++ {
		r.ue()
		n = r.ue() // of the highest layer, the last one
		r.ue()
	}
	if r.bad || n > 16 {
		return 0, 0, in, bad
	}
	in.Reorder = int(n)
	return int(sid), vps, in, nil
}
