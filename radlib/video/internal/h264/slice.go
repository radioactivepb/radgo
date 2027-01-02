package h264

import "fmt"

// The types of NAL units that matter here.
const (
	nalSlice      = 1
	nalPartitionA = 2
	nalPartitionC = 4
	nalIDR        = 5
	nalSEI        = 6
	nalSPS        = 7
	nalPPS        = 8
	nalEndOfSeq   = 10
	nalEndStream  = 11
)

// The values of SliceType.
const (
	SliceP = iota
	SliceB
	SliceI
	SliceSP
	SliceSI
)

// SliceHeader is a slice's header, 7.3.3.
type SliceHeader struct {
	NalRefIdc uint8
	IDR       bool // nal_unit_type is 5

	FirstMb                uint32
	SliceType              uint8 // 0 to 4
	PPSID                  uint8
	ColourPlane            uint8
	FrameNum               uint16
	FieldPic, BottomField  bool
	IdrPicID               uint16
	PicOrderCntLsb         uint32
	DeltaPicOrderCntBottom int32
	DeltaPicOrderCnt       [2]int32
	RedundantPicCnt        uint8
	DirectSpatialMvPred    bool
	NumRefIdxL0            uint8 // the active ones; 0 if the slice has none
	NumRefIdxL1            uint8

	NoOutputOfPriorPics bool
	LongTermReference   bool // of an IDR picture
	Adaptive            bool // adaptive_ref_pic_marking_mode_flag
	MMCO                []MMCO

	// What follows only decoders ask for that don't read the header themselves.

	// Changes are the operations of ref_pic_list_modification for both lists.
	Changes [2][]ListChange
	Weights *Weights // nil without pred_weight_table

	CabacInitIdc      uint8
	QpDelta           int8
	SwitchingP        bool // sp_for_switch_flag
	QsDelta           int8
	DisableDeblocking uint8 // disable_deblocking_filter_idc
	AlphaC0OffsetDiv2 int8
	BetaOffsetDiv2    int8
	// Bits is the size of the NAL unit's first byte and of the header, without
	// emulation prevention bytes.
	Bits int
}

// ListChange is an operation of ref_pic_list_modification, 7.4.3.1.
type ListChange struct {
	Op    uint8  // modification_of_pic_nums_idc: 0 to 2
	Value uint32 // abs_diff_pic_num_minus1 or long_term_pic_num
}

// Weights is pred_weight_table, 7.4.3.2. The first index is the list. Where the
// stream has no weight it is the one that changes nothing.
type Weights struct {
	LumaLog2Denom, ChromaLog2Denom uint8
	// Luma and Chroma say that a list has such weights.
	Luma, Chroma [2]bool
	LumaWeight   [2][32]int16
	LumaOffset   [2][32]int16
	ChromaWeight [2][32][2]int16
	ChromaOffset [2][32][2]int16
}

// MMCO is a memory management control operation, 7.4.3.3.
type MMCO struct {
	Op                       uint8  // 1 to 6
	DifferenceOfPicNums      uint32 // that is, the minus1 field plus 1
	LongTermPicNum           uint32
	LongTermFrameIdx         uint8
	MaxLongTermFrameIdxPlus1 uint8
}

// headerBytes is more than the headers of a slice can take that are read here.
const headerBytes = 2048

// parseSlice reads the header of a slice. The bytes in buf are overwritten.
func parseSlice(nal, buf []byte, params func(pps uint8) (*SPS, *PPS, error)) (*SliceHeader, *SPS, *PPS, []byte, error) {
	typ := nal[0] & 31
	h := &SliceHeader{NalRefIdc: nal[0] >> 5 & 3, IDR: typ == nalIDR}
	buf = unescape(buf[:0], nal[1:], headerBytes)
	r := &bitReader{b: buf}
	h.FirstMb = r.ue()
	h.SliceType = uint8(r.ueMax(9)) % 5
	h.PPSID = uint8(r.ueMax(255))
	bad := fmt.Errorf("%w: slice header", ErrData)
	if r.bad {
		return nil, nil, nil, buf, bad
	}
	sps, pps, err := params(h.PPSID)
	if err != nil {
		return nil, nil, nil, buf, err
	}
	if sps.SeparateColourPlane {
		h.ColourPlane = uint8(r.u(2))
	}
	h.FrameNum = uint16(r.u(int(sps.Log2MaxFrameNum)))
	if !sps.FrameMbsOnly {
		if h.FieldPic = r.flag(); h.FieldPic {
			h.BottomField = r.flag()
		}
	}
	first := uint64(h.FirstMb)
	if sps.MbAdaptiveFrameField && !h.FieldPic {
		first *= 2 // it counts pairs then
	}
	if first >= uint64(sps.pictureMbs(h)) {
		return nil, nil, nil, buf, fmt.Errorf("%w: a slice that begins at macroblock %d of %d", ErrData, first, sps.pictureMbs(h))
	}
	if h.IDR {
		h.IdrPicID = uint16(r.ueMax(65535))
	}
	if sps.PicOrderCntType == 0 {
		h.PicOrderCntLsb = r.u(int(sps.Log2MaxPicOrderCntLsb))
		if pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
			h.DeltaPicOrderCntBottom = r.se()
		}
	}
	if sps.PicOrderCntType == 1 && !sps.DeltaPicOrderAlwaysZero {
		h.DeltaPicOrderCnt[0] = r.se()
		if pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
			h.DeltaPicOrderCnt[1] = r.se()
		}
	}
	if pps.RedundantPicCntPresent {
		h.RedundantPicCnt = uint8(r.ueMax(127))
	}
	if h.SliceType == SliceB {
		h.DirectSpatialMvPred = r.flag()
	}
	inter := h.SliceType != SliceI && h.SliceType != SliceSI
	if inter {
		h.NumRefIdxL0 = pps.NumRefIdxL0Default
		if h.SliceType == SliceB {
			h.NumRefIdxL1 = pps.NumRefIdxL1Default
		}
		if r.flag() {
			h.NumRefIdxL0 = uint8(r.ueMax(31)) + 1
			if h.SliceType == SliceB {
				h.NumRefIdxL1 = uint8(r.ueMax(31)) + 1
			}
		}
		if !h.FieldPic && max(h.NumRefIdxL0, h.NumRefIdxL1) > 16 {
			return nil, nil, nil, buf, bad
		}
		h.Changes[0] = r.listModification()
		if h.SliceType == SliceB {
			h.Changes[1] = r.listModification()
		}
		if h.SliceType == SliceB && pps.WeightedBipredIdc == 1 || h.SliceType != SliceB && pps.WeightedPred {
			r.weights(h, sps)
		}
	}
	if h.NalRefIdc != 0 {
		r.marking(h)
	}
	if pps.EntropyCodingMode && inter {
		h.CabacInitIdc = uint8(r.ueMax(2))
	}
	qp := 26 + int32(pps.PicInitQpMinus26)
	h.QpDelta = int8(r.seIn(-6*int32(sps.BitDepthLuma-8)-qp, 51-qp))
	if h.SliceType == SliceSP || h.SliceType == SliceSI {
		if h.SliceType == SliceSP {
			h.SwitchingP = r.flag()
		}
		qs := 26 + int32(pps.PicInitQsMinus26)
		h.QsDelta = int8(r.seIn(-qs, 51-qs))
	}
	if pps.DeblockingFilterControlPresent {
		if h.DisableDeblocking = uint8(r.ueMax(2)); h.DisableDeblocking != 1 {
			h.AlphaC0OffsetDiv2, h.BetaOffsetDiv2 = int8(r.seIn(-6, 6)), int8(r.seIn(-6, 6))
		}
	}
	h.Bits = 8 + r.pos
	if r.bad {
		return nil, nil, nil, buf, bad
	}
	if pps.EntropyCodingMode {
		r.pos = (r.pos + 7) &^ 7 // where the data begins
	}
	if len(buf) < headerBytes && !r.more() { // else there is more than buf
		return nil, nil, nil, buf, fmt.Errorf("%w: a slice without data", ErrData)
	}
	return h, sps, pps, buf, nil
}

// listModification reads ref_pic_list_modification for one list.
func (r *bitReader) listModification() (ops []ListChange) {
	if !r.flag() {
		return nil
	}
	for range 67 { // twice the fields that a list has, and the end
		op := r.ue()
		if op == 3 || r.bad {
			return ops
		}
		if op > 5 {
			break
		}
		if v := r.ue(); op <= 2 { // 4 and 5 are for other views
			ops = append(ops, ListChange{uint8(op), v})
		}
	}
	r.bad = true
	return nil
}

// weights reads pred_weight_table.
func (r *bitReader) weights(h *SliceHeader, sps *SPS) {
	w := &Weights{}
	h.Weights = w
	chroma := sps.ChromaFormatIdc != 0 && !sps.SeparateColourPlane
	w.LumaLog2Denom = uint8(r.ueMax(7))
	if chroma {
		w.ChromaLog2Denom = uint8(r.ueMax(7))
	}
	weight := func(offset *int16) int16 {
		v := r.seIn(-128, 127)
		*offset = int16(r.seIn(-128, 127))
		return int16(v)
	}
	for l, n := range [2]uint8{h.NumRefIdxL0, h.NumRefIdxL1} {
		for i := range n {
			w.LumaWeight[l][i] = 1 << w.LumaLog2Denom
			if r.flag() {
				w.Luma[l] = true
				w.LumaWeight[l][i] = weight(&w.LumaOffset[l][i])
			}
			if !chroma {
				continue
			}
			w.ChromaWeight[l][i] = [2]int16{1 << w.ChromaLog2Denom, 1 << w.ChromaLog2Denom}
			if r.flag() {
				w.Chroma[l] = true
				for j := range 2 {
					w.ChromaWeight[l][i][j] = weight(&w.ChromaOffset[l][i][j])
				}
			}
		}
	}
}

// marking reads dec_ref_pic_marking.
func (r *bitReader) marking(h *SliceHeader) {
	if h.IDR {
		h.NoOutputOfPriorPics, h.LongTermReference = r.flag(), r.flag()
		return
	}
	if h.Adaptive = r.flag(); !h.Adaptive {
		return
	}
	for range 67 {
		m := MMCO{Op: uint8(r.ueMax(6))}
		if m.Op == 0 {
			return
		}
		if m.Op == 1 || m.Op == 3 {
			m.DifferenceOfPicNums = r.ueMax(1<<17) + 1
		}
		if m.Op == 2 {
			m.LongTermPicNum = r.ueMax(31)
		}
		if m.Op == 3 || m.Op == 6 {
			m.LongTermFrameIdx = uint8(r.ueMax(15))
		}
		if m.Op == 4 {
			m.MaxLongTermFrameIdxPlus1 = uint8(r.ueMax(16))
		}
		h.MMCO = append(h.MMCO, m)
	}
	r.bad = true
}

// newPicture reports whether slice b belongs to another picture than a, the
// one before it, 7.4.1.2.4.
func newPicture(a, b *SliceHeader) bool {
	return a.FrameNum != b.FrameNum || a.PPSID != b.PPSID ||
		a.FieldPic != b.FieldPic || a.BottomField != b.BottomField ||
		(a.NalRefIdc == 0) != (b.NalRefIdc == 0) || a.IDR != b.IDR || a.IdrPicID != b.IdrPicID ||
		a.PicOrderCntLsb != b.PicOrderCntLsb || a.DeltaPicOrderCntBottom != b.DeltaPicOrderCntBottom ||
		a.DeltaPicOrderCnt != b.DeltaPicOrderCnt
}

// messages returns what the package needs of an SEI NAL unit: recovery_frame_cnt
// of a recovery point message, D.1.8, or -1 if it has none, and the payload of a
// pic_timing message, D.1.3, or nil.
func messages(nal []byte) (recovery int, timing []byte) {
	recovery = -1
	b := unescape(nil, nal[1:], 1<<16)
	for len(b) > 2 { // the last byte has the trailing bits
		var v [2]int // type and size
		for i := range v {
			for len(b) > 0 && b[0] == 255 {
				v[i], b = v[i]+255, b[1:]
			}
			if len(b) == 0 {
				return recovery, timing
			}
			v[i], b = v[i]+int(b[0]), b[1:]
		}
		if v[1] > len(b) {
			return recovery, timing
		}
		switch v[0] {
		case 1:
			timing = b[:v[1]]
		case 6:
			r := bitReader{b: b[:v[1]]}
			if n := r.ueMax(1<<16 - 1); !r.bad {
				recovery = int(n)
			}
		}
		b = b[v[1]:]
	}
	return recovery, timing
}
