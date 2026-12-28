package h265

// Streams written bit by bit for what no encoder here makes: tiles, long-term
// references, predicted reference picture sets, the range and screen content
// extensions, dependent slice segments and more. TestFFmpegSynth has ffmpeg
// parse the same bytes. Only the headers are real; the slice data is filler.

import (
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

type writer struct {
	b []byte
	n int // bits used of the last byte
}

func (w *writer) u(n int, v uint64) {
	for i := n - 1; i >= 0; i-- {
		if w.n == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n)
		w.n = (w.n + 1) & 7
	}
}

func (w *writer) f(vs ...int) {
	for _, v := range vs {
		w.u(1, uint64(v))
	}
}

func (w *writer) ue(vs ...int) {
	for _, v := range vs {
		n := 0
		for (v+1)>>n > 1 {
			n++
		}
		w.u(n, 0)
		w.u(n+1, uint64(v+1))
	}
}

func (w *writer) se(vs ...int) {
	for _, v := range vs {
		if v > 0 {
			w.ue(2*v - 1)
		} else {
			w.ue(-2 * v)
		}
	}
}

// trailing is rbsp_trailing_bits and byte_alignment, which look the same.
func (w *writer) trailing() {
	w.f(1)
	for w.n != 0 {
		w.f(0)
	}
}

// nal makes a NAL unit of the payload, with emulation prevention.
func (w *writer) nal(t NALType, tid int) []byte {
	out := []byte{byte(t) << 1, byte(tid + 1)}
	zeros := 0
	for _, b := range w.b {
		if zeros == 2 && b <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, b)
		if b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

func byteStream(nals ...[]byte) []byte {
	var out []byte
	for _, n := range nals {
		out = append(append(out, 0, 0, 0, 1), n...)
	}
	return out
}

// ptl writes profile_tier_level of a range extension profile.
func (w *writer) ptl(profile, maxSub int) {
	w.u(2, 0)
	w.f(1) // tier
	w.u(5, uint64(profile))
	for j := range 32 {
		w.f(b2i(j == profile))
	}
	w.f(1, 0, 1, 1)                // progressive, interlaced, non packed, frame only
	w.f(1, 1, 0, 1, 0, 0, 0, 0, 1) // the nine constraint flags
	w.u(34, 0)
	w.f(0)      // inbld
	w.u(8, 153) // level 5.1
	for i := range maxSub {
		w.f(0, b2i(i == 0)) // profile, level present
	}
	if maxSub > 0 {
		for i := maxSub; i < 8; i++ {
			w.u(2, 0)
		}
	}
	if maxSub > 0 {
		w.u(8, 90)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// hrd writes hrd_parameters with NAL and VCL sets and sub-picture values.
func (w *writer) hrd(common bool, maxSub int) {
	if common {
		w.f(1, 1, 1) // nal, vcl, sub pic
		w.u(8, 9)
		w.u(5, 7)
		w.f(1)
		w.u(5, 11)
		w.u(4, 2)
		w.u(4, 3)
		w.u(4, 4)
		w.u(5, 23)
		w.u(5, 22)
		w.u(5, 21)
	}
	for i := 0; i <= maxSub; i++ {
		cpbs := 1
		switch i {
		case 0:
			w.f(1) // fixed rate, so within the sequence too
			w.ue(5)
			cpbs = 2
			w.ue(cpbs - 1)
		case 1:
			w.f(0, 0, 1) // not fixed, low delay: one buffer
		default:
			w.f(0, 1)
			w.ue(7)
			cpbs = 3
			w.ue(cpbs - 1)
		}
		for set := range 2 {
			for j := range cpbs {
				w.ue(1000*set+100*i+j, 50+j, 60+j, 70+j)
				w.f(j & 1)
			}
		}
	}
}

// synthVPS has two sets of HRD parameters. The second takes the common part
// of the first when common is false, which ffmpeg does not follow.
func synthVPS(common bool) []byte {
	w := &writer{}
	w.u(4, 2)
	w.f(1, 1)
	w.u(6, 0)
	w.u(3, 2)
	w.f(1)
	w.u(16, 0xffff)
	w.ptl(4, 2)
	w.f(1)
	for i := range 3 {
		w.ue(5+i, 2, i)
	}
	w.u(6, 1) // vps_max_layer_id
	w.ue(2)   // layer sets
	w.f(1, 1, 1, 0)
	w.f(1) // timing
	w.u(32, 1001)
	w.u(32, 60000)
	w.f(1)
	w.ue(1)
	w.ue(2) // HRD parameters
	w.ue(0)
	w.hrd(true, 2)
	w.ue(1)
	w.f(b2i(common))
	w.hrd(common, 2)
	w.f(1) // extension
	w.trailing()
	return w.nal(VPSNUT, 0)
}

// rpsSets writes the four reference picture sets of the SPS: one as it is and
// three predicted.
func (w *writer) rpsSets() {
	// Set 0: -1, -3 (not used), +2.
	w.ue(2, 1)
	w.ue(0)
	w.f(1)
	w.ue(1)
	w.f(0)
	w.ue(1)
	w.f(1)
	// Set 1: from set 0 with deltaRps -1; all kept and the source itself.
	w.f(1)
	w.f(1) // sign
	w.ue(0)
	w.f(1, 1, 0, 1, 1) // j = 0..3: used, used, not used but kept, used
	// Set 2: from set 1 with deltaRps +3, dropping one.
	w.f(1)
	w.f(0)
	w.ue(2)
	w.f(1, 0, 0, 1, 1, 1)
	// Set 3: from set 2 with deltaRps -2.
	w.f(1)
	w.f(1)
	w.ue(1)
	w.f(1, 1, 1, 0, 1, 1)
}

// synthSPS is 4:2:0 at 10 bits, 256x192 with coding tree blocks of 16.
func synthSPS() []byte {
	w := &writer{}
	w.u(4, 2)
	w.u(3, 2)
	w.f(1)
	w.ptl(4, 2)
	w.ue(5, 1)     // id, chroma format
	w.ue(256, 192) // size
	w.f(1)         // conformance window
	w.ue(2, 4, 1, 3)
	w.ue(4, 4, 4) // bit depths, log2_max_poc_lsb_minus4
	w.f(1)
	for i := range 3 {
		w.ue(6+i, 3, 2*i)
	}
	w.ue(0, 1, 0, 2, 2, 1)
	w.f(1, 1) // scaling lists, with data
	for sizeID := range 4 {
		step := 1
		if sizeID == 3 {
			step = 3
		}
		for m := 0; m < 6; m += step {
			switch {
			case sizeID == 0 && m == 2, sizeID == 1 && m == 0: // the default
				w.f(0)
				w.ue(0)
			case sizeID == 2 && m == 4: // a copy of two lists back
				w.f(0)
				w.ue(2)
			case sizeID == 3 && m == 3: // a copy of list 0
				w.f(0)
				w.ue(1)
			default:
				w.f(1)
				if sizeID > 1 {
					w.se(5 + m - sizeID) // dc - 8
				}
				n := 16
				if sizeID > 0 {
					n = 64
				}
				for i := range n {
					d := 1
					if i == 0 {
						d = -3 + m
					}
					w.se(d)
				}
			}
		}
	}
	w.f(1, 1, 1) // amp, sao, pcm
	w.u(4, 9)
	w.u(4, 9)
	w.ue(0, 1)
	w.f(1)
	w.ue(4) // num_short_term_ref_pic_sets
	w.rpsSets()
	w.f(1) // long term
	w.ue(3)
	for i, lsb := range []int{4, 100, 200} {
		w.u(8, uint64(lsb))
		w.f(b2i(i != 1))
	}
	w.f(1, 1) // temporal mvp, strong intra
	w.f(1)    // VUI
	w.f(1)
	w.u(8, 255)
	w.u(16, 40)
	w.u(16, 33)
	w.f(1, 1) // overscan
	w.f(1)    // video signal
	w.u(3, 2)
	w.f(1, 1)
	w.u(8, 9)
	w.u(8, 18)
	w.u(8, 9)
	w.f(1) // chroma loc
	w.ue(2, 2)
	w.f(0, 0, 0) // neutral chroma, field seq, frame field info
	w.f(1)
	w.ue(1, 2, 3, 4)
	w.f(1)
	w.u(32, 1001)
	w.u(32, 60000)
	w.f(1)
	w.ue(0)
	w.f(1)
	w.hrd(true, 2)
	w.f(1) // bitstream restriction
	w.f(1, 0, 1)
	w.ue(100, 3, 2, 14, 13)
	w.f(1) // extension
	w.f(1, 0, 0, 0)
	w.u(4, 0)
	w.f(1, 0, 1, 0, 0, 1, 1, 0, 1) // range extension
	w.trailing()
	return w.nal(SPSNUT, 0)
}

// synthPPS id 7 has uneven tiles and most of what a slice header depends on.
func synthPPS() []byte {
	w := &writer{}
	w.ue(7, 5)
	w.f(1, 1) // dependent slices, output flag
	w.u(3, 3) // extra slice header bits
	w.f(1, 1) // sign hiding, cabac init
	w.ue(1, 2)
	w.se(-5)
	w.f(1, 1) // constrained intra, transform skip
	w.f(1)
	w.ue(1)
	w.se(3, -4)
	w.f(1, 1, 1) // slice chroma offsets, weighted pred and bipred
	w.f(1, 1, 0) // transquant bypass, tiles, no wavefront
	w.ue(2, 1)   // 3 columns, 2 rows
	w.f(0)
	w.ue(3, 4) // widths
	w.ue(4)    // height
	w.f(0)     // loop filter across tiles
	w.f(1)     // across slices
	w.f(1, 1, 0)
	w.se(2, -2)
	w.f(0) // no scaling list
	w.f(1) // lists modification
	w.ue(1)
	w.f(1) // header extension
	w.f(1) // extension
	w.f(1, 0, 0, 0)
	w.u(4, 0)
	w.ue(1)    // log2_max_transform_skip - 2
	w.f(1, 1)  // cross component, chroma qp offset list
	w.ue(1, 2) // depth, length - 1
	w.se(1, -1, 2, -2, 12, -12)
	w.ue(1, 2) // sao offset scales
	w.trailing()
	return w.nal(PPSNUT, 0)
}

// synthPPS2 id 8 has even tiles, wavefront and scaling lists.
func synthPPS2() []byte {
	w := &writer{}
	w.ue(8, 5)
	w.f(0, 0)
	w.u(3, 0)
	w.f(0, 0)
	w.ue(0, 0)
	w.se(0)
	w.f(0, 0, 0)
	w.se(0, 0)
	w.f(0, 0, 0, 0, 1, 1)
	w.ue(3, 2)
	w.f(1, 1) // uniform, across
	w.f(0, 0)
	w.f(1) // scaling list data: all default but the first
	w.f(1)
	for i := range 16 {
		w.se(b2i(i < 4) * 2)
	}
	for range 5 + 6 + 6 + 2 {
		w.f(0)
		w.ue(0)
	}
	w.f(0)
	w.ue(0)
	w.f(0, 0)
	w.trailing()
	return w.nal(PPSNUT, 0)
}

type ltRef struct {
	idx  int // into the SPS list, -1 for one of the header
	lsb  int
	used int
	msb  int // delta_poc_msb_cycle_lt, -1 for none
}

// synthSlice is a slice segment with synthSPS and synthPPS.
type synthSlice struct {
	t         NALType
	tid       int
	address   int
	dependent bool
	sliceType int
	lsb       int
	noOutput  int // pic_output_flag = 0
	noPrior   int // no_output_of_prior_pics_flag
	set       int // of the SPS; -1: inSlice writes the set
	inSlice   func(w *writer)
	lt        []ltRef
	total     int // NumPicTotalCurr
	refs      [2]int
	mod       [2][]int
}

func (s synthSlice) nal() []byte {
	w := &writer{}
	w.f(b2i(s.address == 0 && !s.dependent))
	if s.t.IRAP() {
		w.f(s.noPrior)
	}
	w.ue(7)
	if s.address > 0 || s.dependent {
		w.f(b2i(s.dependent))
		w.u(8, uint64(s.address)) // 192 blocks
	}
	if !s.dependent {
		w.f(1, 0, 1) // discardable, cross layer BLA, reserved
		w.ue(s.sliceType)
		w.f(1 - s.noOutput)
		if !s.t.IDR() {
			w.u(8, uint64(s.lsb))
			if s.set >= 0 {
				w.f(1)
				w.u(2, uint64(s.set))
			} else {
				w.f(0)
				s.inSlice(w)
			}
			nsps := 0
			for _, l := range s.lt {
				if l.idx >= 0 {
					nsps++
				}
			}
			w.ue(nsps, len(s.lt)-nsps)
			for _, l := range s.lt {
				if l.idx >= 0 {
					w.u(2, uint64(l.idx))
				} else {
					w.u(8, uint64(l.lsb))
					w.f(l.used)
				}
				w.f(b2i(l.msb >= 0))
				if l.msb >= 0 {
					w.ue(l.msb)
				}
			}
			w.f(1) // slice_temporal_mvp_enabled_flag
		}
		w.f(1, 1) // sao
		if s.sliceType != SliceI {
			b := s.sliceType == SliceB
			w.f(1) // override
			w.ue(s.refs[0] - 1)
			if b {
				w.ue(s.refs[1] - 1)
			}
			if s.total > 1 {
				for l := range 2 {
					if l == 1 && !b {
						break
					}
					w.f(b2i(s.mod[l] != nil))
					for _, v := range s.mod[l] {
						w.u(ceilLog2(s.total), uint64(v))
					}
				}
			}
			if b {
				w.f(1) // mvd_l1_zero_flag
			}
			w.f(1) // cabac_init_flag
			if !s.t.IDR() {
				if b {
					w.f(0) // collocated_from_l0_flag
				}
				n := s.refs[0]
				if b {
					n = s.refs[1]
				}
				if n > 1 {
					w.ue(n - 1)
				}
			}
			// pred_weight_table
			w.ue(6)
			w.se(-2)
			lists := 1
			if b {
				lists = 2
			}
			for l := range lists {
				for i := range s.refs[l] {
					w.f(i & 1)
				}
				for i := range s.refs[l] {
					w.f(b2i(i%3 == 0))
				}
				for i := range s.refs[l] {
					if i&1 != 0 {
						w.se(-7+l, 100-i)
					}
					if i%3 == 0 {
						w.se(5, -300, -6, 511)
					}
				}
			}
			w.ue(2) // five_minus_max_num_merge_cand
		}
		w.se(-3, 2, -1) // qp delta, cb, cr
		w.f(1)          // cu_chroma_qp_offset_enabled_flag
		w.f(1, 0)       // deblocking override, not disabled
		w.se(-1, 1)
		w.f(0) // across slices
	}
	w.ue(2) // entry points
	w.ue(9)
	w.u(10, 17)
	w.u(10, 1023)
	w.ue(3) // header extension
	w.u(24, 0xabcdef)
	w.trailing()
	w.u(32, 0x0000_0301) // slice data
	w.f(1)
	w.trailing()
	return w.nal(s.t, s.tid)
}

// headerSets are the parameter sets before synthetic slices.
func headerSets() [][]byte { return [][]byte{synthVPS(true), synthSPS(), synthPPS(), synthPPS2()} }

// synthSlices has one picture of each kind of header.
func synthSlices() [][]byte {
	// A set written in the header, predicted from set 1 of the SPS.
	predicted := func(w *writer) {
		w.f(1)  // inter_ref_pic_set_prediction_flag
		w.ue(2) // delta_idx_minus1: from set 4-3 = 1
		w.f(1)
		w.ue(0)
		w.f(1, 0, 1, 1, 0, 0, 1) // set 1 has four pictures: five entries
	}
	explicit := func(w *writer) {
		w.f(0)
		w.ue(2, 2)
		w.ue(0)
		w.f(1)
		w.ue(3)
		w.f(1)
		w.ue(1)
		w.f(1)
		w.ue(5)
		w.f(0)
	}
	long := []ltRef{{idx: 2, msb: -1}, {idx: 0, msb: 1}, {idx: -1, lsb: 33, used: 1, msb: 2}, {idx: -1, lsb: 44, used: 0, msb: -1}}
	return [][]byte{
		synthSlice{t: IDRNLP, sliceType: SliceI, noPrior: 1}.nal(),
		synthSlice{t: IDRNLP, address: 16, dependent: true}.nal(),
		synthSlice{t: IDRNLP, address: 32, sliceType: SliceI}.nal(),
		// Set 0 of the SPS has 2 pictures in use.
		synthSlice{t: TrailR, sliceType: SliceP, lsb: 3, set: 0, total: 2, refs: [2]int{3}, mod: [2][]int{{1, 0, 1}}}.nal(),
		synthSlice{t: TrailR, sliceType: SliceB, lsb: 8, set: -1, inSlice: predicted, lt: long, total: 6,
			refs: [2]int{4, 3}, mod: [2][]int{{5, 4, 0, 1}, {2, 2, 3}}}.nal(),
		synthSlice{t: TrailN, tid: 1, sliceType: SliceB, lsb: 6, noOutput: 1, set: -1, inSlice: explicit, total: 3,
			refs: [2]int{2, 2}}.nal(),
		synthSlice{t: CRA, sliceType: SliceI, lsb: 16, set: 0}.nal(),
		synthSlice{t: BLAWLP, sliceType: SliceI, lsb: 2, set: 3}.nal(),
	}
}

// sccSets are a picture of the screen content coding extensions, 4:4:4. With
// weighted prediction its slice has a table without flags for its only
// reference, the picture itself, which ffmpeg reads otherwise.
func sccSets(weighted bool) [][]byte {
	s := &writer{}
	s.u(4, 2)
	s.u(3, 2) // as the VPS: FFmpeg 6.1 takes no smaller one
	s.f(1)
	s.ptl(9, 2)
	s.ue(0, 3)
	s.f(0)
	s.ue(64, 64)
	s.f(0)
	s.ue(0, 0, 4)
	s.f(0)
	s.ue(1, 0, 0)
	s.ue(0, 1, 0, 2, 0, 0)
	s.f(0, 0, 0, 0)
	s.ue(0)
	s.f(0, 0, 0, 0)
	s.f(1) // extension
	s.f(0, 0, 0, 1)
	s.u(4, 0)
	s.f(1, 1) // curr pic ref, palette
	s.ue(63, 65)
	s.f(1)
	s.ue(2)
	for c := range 3 {
		for i := range 3 {
			s.u(8, uint64(10*c+i))
		}
	}
	s.u(2, 2) // motion vector resolution control
	s.f(1)
	s.trailing()

	p := &writer{}
	p.ue(0, 0)
	p.f(0, 0)
	p.u(3, 0)
	p.f(0, 0)
	p.ue(0, 0)
	p.se(0)
	p.f(0, 0, 0)
	p.se(0, 0)
	p.f(0, b2i(weighted), 0, 0, 0, 0) // weighted prediction of P slices
	p.f(0, 0, 0, 0)
	p.ue(0)
	p.f(0)
	p.f(1) // extension
	p.f(0, 0, 0, 1)
	p.u(4, 0)
	p.f(1, 1, 1) // curr pic ref, adaptive colour transform, slice offsets
	p.se(1, -2, 3)
	p.f(1) // palette initializers
	p.ue(2)
	p.f(0)
	p.ue(0, 0)
	for c := range 3 {
		for i := range 2 {
			p.u(8, uint64(20*c+i))
		}
	}
	p.trailing()

	// A P slice of the first picture, which predicts from itself only.
	h := &writer{}
	h.f(1, 0)
	h.ue(0)
	h.ue(SliceP)
	h.f(0) // ref_idx override
	// No collocated picture, and no weights for the current one.
	if weighted {
		h.ue(7)
		h.se(0)
	}
	h.ue(0) // five_minus_max_num_merge_cand
	h.f(1)  // use_integer_mv_flag
	h.se(0) // qp delta
	h.se(1, -1, 2)
	h.trailing()
	h.f(1)
	h.trailing()
	return [][]byte{synthVPS(true), s.nal(SPSNUT, 0), p.nal(PPSNUT, 0), h.nal(IDRNLP, 0)}
}

// The second HRD parameters of a VPS take the common part of the first, so the
// sub-layers that follow are read with it: else the last flag is in the wrong
// place.
func TestVPSInheritedHRD(t *testing.T) {
	v, err := ParseVPS(synthVPS(false))
	if err != nil {
		t.Fatal(err)
	}
	if v.VPSNumHRDParameters != 2 || !v.VPSExtensionFlag || v.HRD == nil || len(v.HRD.NAL) != 3 ||
		v.HRD.VCL[2].BitRateValueMinus1[1] != 1201 {
		t.Errorf("VPS %+v", v)
	}
}

// The entry of a list that is the current picture has no weights (7.3.6.3).
func TestWeightsOfCurrentPicture(t *testing.T) {
	nals := sccSets(true)
	d, err := NewDecoder(nil)
	if err != nil {
		t.Fatal(err)
	}
	pics, err := d.Decode(media.Packet{Data: byteStream(nals...)})
	if err != nil || len(pics) != 1 {
		t.Fatal(len(pics), err)
	}
	h := pics[0].Slices[0].Header
	if h.NumPicTotalCurr != 1 || h.PredWeightTable == nil || h.PredWeightTable.LumaLog2WeightDenom != 7 ||
		h.PredWeightTable.LumaWeightFlag[0] != 0 || h.SliceActCbQpOffset != -1 {
		t.Errorf("header %+v, weights %+v", h, h.PredWeightTable)
	}
}

func TestFFmpegSynth(t *testing.T) {
	needFFmpeg(t)
	for name, nals := range map[string][][]byte{
		"headers": append(headerSets(), synthSlices()...),
		"scc":     sccSets(false),
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), name+".hevc")
			if err := os.WriteFile(file, byteStream(nals...), 0o644); err != nil {
				t.Fatal(err)
			}
			compareStream(t, packetsOnly(ffmpegTrace(t, file)), nals)
		})
	}
}
