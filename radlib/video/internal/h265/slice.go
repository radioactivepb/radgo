package h265

import (
	"bytes"
	"fmt"
)

// Slice types (7.4.7.1).
const (
	SliceB = 0
	SliceP = 1
	SliceI = 2
)

// MaxRefs is the most entries of a reference picture list.
const MaxRefs = 15

// SliceHeader is slice_segment_header() (7.3.6). Of a dependent slice segment
// only the first fields and the entry points are its own; the others are those
// of the segment before it.
type SliceHeader struct {
	FirstSliceSegmentInPicFlag bool
	NoOutputOfPriorPicsFlag    bool
	SlicePicParameterSetID     uint8
	DependentSliceSegmentFlag  bool
	SliceSegmentAddress        uint32
	DiscardableFlag            bool
	CrossLayerBlaFlag          bool
	SliceType                  uint8
	PicOutputFlag              bool // true when not coded
	ColourPlaneID              uint8
	SlicePicOrderCntLsb        uint32

	ShortTermRefPicSetSPSFlag bool
	ShortTermRefPicSetIdx     uint8
	// StRefPicSet is the set in use, from the SPS or from the header; empty
	// for an IDR picture.
	StRefPicSet ShortTermRefPicSet
	// NumBitsForSTRefPicSetInSlice is the size of st_ref_pic_set() in this
	// header, 0 when the set is one of the SPS.
	NumBitsForSTRefPicSetInSlice uint16
	// NumDeltaPocsOfRefRpsIdx is NumDeltaPocs of the set that the one in
	// this header was predicted from, else 0.
	NumDeltaPocsOfRefRpsIdx uint8

	NumLongTermSPS         uint8
	NumLongTermPics        uint8
	LtIdxSPS               [DPBSize]uint8
	PocLsbLt               [DPBSize]uint32 // PocLsbLt of 7.4.7.1: from the SPS too
	UsedByCurrPicLtFlag    uint16          // likewise
	DeltaPocMsbPresentFlag uint16
	DeltaPocMsbCycleLt     [DPBSize]uint32 // as coded, not yet summed

	SliceTemporalMVPEnabledFlag bool
	SliceSaoLumaFlag            bool
	SliceSaoChromaFlag          bool

	NumRefIdxActiveOverrideFlag  bool
	NumRefIdxL0ActiveMinus1      uint8
	NumRefIdxL1ActiveMinus1      uint8
	RefPicListModificationFlagL0 bool
	RefPicListModificationFlagL1 bool
	ListEntryL0                  [MaxRefs]uint8
	ListEntryL1                  [MaxRefs]uint8
	MvdL1ZeroFlag                bool
	CabacInitFlag                bool
	CollocatedFromL0Flag         bool
	CollocatedRefIdx             uint8
	PredWeightTable              *PredWeightTable // nil without one
	FiveMinusMaxNumMergeCand     uint8
	UseIntegerMvFlag             bool

	SliceQpDelta                           int8
	SliceCbQpOffset                        int8
	SliceCrQpOffset                        int8
	SliceActYQpOffset                      int8
	SliceActCbQpOffset                     int8
	SliceActCrQpOffset                     int8
	CuChromaQpOffsetEnabledFlag            bool
	DeblockingFilterOverrideFlag           bool
	SliceDeblockingFilterDisabledFlag      bool
	SliceBetaOffsetDiv2                    int8
	SliceTcOffsetDiv2                      int8
	SliceLoopFilterAcrossSlicesEnabledFlag bool

	NumEntryPointOffsets              uint32 // the offsets themselves are passed over
	OffsetLenMinus1                   uint8
	SliceSegmentHeaderExtensionLength uint16

	// NumPicTotalCurr is the number of pictures that the lists are made of
	// (7-57).
	NumPicTotalCurr int
	// HeaderSize is the size of the NAL unit header and of this header, in
	// bytes without emulation prevention.
	HeaderSize int
}

// PredWeightTable is pred_weight_table() (7.3.6.3). The first index is the
// list, the second the entry of it, the third Cb or Cr.
type PredWeightTable struct {
	LumaLog2WeightDenom        uint8
	DeltaChromaLog2WeightDenom int8
	LumaWeightFlag             [2]uint16
	ChromaWeightFlag           [2]uint16
	DeltaLumaWeight            [2][MaxRefs]int8
	LumaOffset                 [2][MaxRefs]int32
	DeltaChromaWeight          [2][MaxRefs][2]int8
	DeltaChromaOffset          [2][MaxRefs][2]int32
}

// Sets are the parameter sets that a slice header can refer to.
type Sets struct {
	VPS [16]*VPS
	SPS [16]*SPS
	PPS [64]*PPS
}

// slicePrefix is how much of a slice is unescaped at first. A header is rarely
// longer; those with many entry points take another try.
const slicePrefix = 256

// ParseSliceHeader reads the header of a slice segment from its NAL unit.
// prev is the header of the picture's segment before it, nil for the first.
func ParseSliceHeader(nal []byte, sets *Sets, prev *SliceHeader) (*SliceHeader, error) {
	t, _, _, ok := nalHeader(nal)
	if !ok || !t.slice() {
		return nil, fmt.Errorf("%w: not a slice segment", ErrData)
	}
	var buf []byte
	for n := slicePrefix; ; n *= 8 {
		n = min(n, len(nal)-2)
		buf = unescape(buf[:0], nal[2:2+n])
		r := &reader{data: buf}
		h := &SliceHeader{}
		r.sliceHeader(h, t, sets, prev)
		if r.err == nil {
			if data := bytes.TrimRight(buf[r.pos/8:], "\x00"); n == len(nal)-2 && (len(data) == 0 || len(data) == 1 && data[0] == 0x80) {
				return nil, fmt.Errorf("%w: a slice without data", ErrData)
			}
			h.HeaderSize = 2 + r.pos/8
			return h, nil
		}
		if !r.short || n == len(nal)-2 {
			return nil, fmt.Errorf("slice header: %w", r.err)
		}
	}
}

func (r *reader) sliceHeader(h *SliceHeader, t NALType, sets *Sets, prev *SliceHeader) {
	first := r.flag()
	noPrior := false
	if t.IRAP() {
		noPrior = r.flag()
	}
	id := r.uev("slice_pic_parameter_set_id", 63)
	if r.err != nil {
		return
	}
	pps := sets.PPS[id]
	if pps == nil {
		r.fail("no picture parameter set %d", id)
		return
	}
	sps := sets.SPS[pps.PPSSeqParameterSetID]
	if sps == nil {
		r.fail("no sequence parameter set %d", pps.PPSSeqParameterSetID)
		return
	}
	cw, ch := sps.SizeInCtbs()
	dependent := false
	address := 0
	if !first {
		if pps.DependentSliceSegmentsEnabledFlag {
			dependent = r.flag()
		}
		address = int(r.u(ceilLog2(cw * ch)))
		if address >= cw*ch || address == 0 {
			r.fail("slice_segment_address is %d", address)
			return
		}
	}
	if dependent {
		if prev == nil {
			r.fail("a dependent slice segment without the one before it")
			return
		}
		*h = *prev
		h.NumEntryPointOffsets, h.OffsetLenMinus1, h.SliceSegmentHeaderExtensionLength = 0, 0, 0
	}
	h.FirstSliceSegmentInPicFlag = first
	h.NoOutputOfPriorPicsFlag = noPrior
	h.SlicePicParameterSetID = uint8(id)
	h.DependentSliceSegmentFlag = dependent
	h.SliceSegmentAddress = uint32(address)
	if !dependent {
		r.independent(h, t, sps, pps)
	}
	if pps.TilesEnabledFlag || pps.EntropyCodingSyncEnabledFlag {
		// At most one for each coding tree block but the first.
		n := r.uev("num_entry_point_offsets", uint32(cw*ch))
		h.NumEntryPointOffsets = n
		if n > 0 && r.err == nil {
			h.OffsetLenMinus1 = uint8(r.uev("offset_len_minus1", 31))
			width := int(h.OffsetLenMinus1) + 1
			r.skip(int(n) * width)
		}
	}
	if pps.SliceSegmentHeaderExtensionPresentFlag {
		h.SliceSegmentHeaderExtensionLength = uint16(r.uev("slice_segment_header_extension_length", 256))
		r.skip(8 * int(h.SliceSegmentHeaderExtensionLength))
	}
	// byte_alignment()
	if !r.flag() {
		r.fail("no alignment bit at the end of the header")
	}
	r.skip(-r.pos & 7)
}

// independent reads the part that dependent segments leave out.
func (r *reader) independent(h *SliceHeader, t NALType, sps *SPS, pps *PPS) {
	extra := int(pps.NumExtraSliceHeaderBits)
	if extra > 0 {
		h.DiscardableFlag = r.flag()
	}
	if extra > 1 {
		h.CrossLayerBlaFlag = r.flag()
	}
	if extra > 2 {
		r.skip(extra - 2)
	}
	h.SliceType = uint8(r.uev("slice_type", SliceI))
	h.PicOutputFlag = true
	if pps.OutputFlagPresentFlag {
		h.PicOutputFlag = r.flag()
	}
	if sps.SeparateColourPlaneFlag {
		h.ColourPlaneID = uint8(r.u(2))
	}
	if !t.IDR() {
		r.sliceRefs(h, sps)
	}
	if r.err != nil {
		return
	}
	s := &h.StRefPicSet
	for i := range int(s.NumNegativePics) {
		h.NumPicTotalCurr += int(s.UsedByCurrPicS0Flag >> i & 1)
	}
	for i := range int(s.NumPositivePics) {
		h.NumPicTotalCurr += int(s.UsedByCurrPicS1Flag >> i & 1)
	}
	for i := range int(h.NumLongTermSPS) + int(h.NumLongTermPics) {
		h.NumPicTotalCurr += int(h.UsedByCurrPicLtFlag >> i & 1)
	}
	if pps.PPSCurrPicRefEnabledFlag {
		h.NumPicTotalCurr++
	}

	chroma := sps.ChromaArrayType() != 0
	if sps.SampleAdaptiveOffsetEnabledFlag {
		h.SliceSaoLumaFlag = r.flag()
		if chroma {
			h.SliceSaoChromaFlag = r.flag()
		}
	}
	h.CollocatedFromL0Flag = true
	if h.SliceType != SliceI {
		b := h.SliceType == SliceB
		h.NumRefIdxL0ActiveMinus1 = pps.NumRefIdxL0DefaultActiveMinus1
		if b {
			h.NumRefIdxL1ActiveMinus1 = pps.NumRefIdxL1DefaultActiveMinus1
		}
		if h.NumRefIdxActiveOverrideFlag = r.flag(); h.NumRefIdxActiveOverrideFlag {
			h.NumRefIdxL0ActiveMinus1 = uint8(r.uev("num_ref_idx_l0_active_minus1", MaxRefs-1))
			if b {
				h.NumRefIdxL1ActiveMinus1 = uint8(r.uev("num_ref_idx_l1_active_minus1", MaxRefs-1))
			}
		}
		total := h.NumPicTotalCurr
		if total == 0 || total > 8 {
			r.fail("a predicted slice with %d reference pictures", total)
			return
		}
		if pps.ListsModificationPresentFlag && total > 1 {
			n := ceilLog2(total)
			entries := func(list []uint8, count int) {
				for i := range count {
					v := int(r.u(n))
					if v >= total {
						r.fail("a list entry of %d among %d", v, total)
					}
					list[i] = uint8(v)
				}
			}
			if h.RefPicListModificationFlagL0 = r.flag(); h.RefPicListModificationFlagL0 {
				entries(h.ListEntryL0[:], int(h.NumRefIdxL0ActiveMinus1)+1)
			}
			if b {
				if h.RefPicListModificationFlagL1 = r.flag(); h.RefPicListModificationFlagL1 {
					entries(h.ListEntryL1[:], int(h.NumRefIdxL1ActiveMinus1)+1)
				}
			}
		}
		if b {
			h.MvdL1ZeroFlag = r.flag()
		}
		if pps.CabacInitPresentFlag {
			h.CabacInitFlag = r.flag()
		}
		if h.SliceTemporalMVPEnabledFlag {
			if b {
				h.CollocatedFromL0Flag = r.flag()
			}
			n := h.NumRefIdxL0ActiveMinus1
			if !h.CollocatedFromL0Flag {
				n = h.NumRefIdxL1ActiveMinus1
			}
			if n > 0 {
				h.CollocatedRefIdx = uint8(r.uev("collocated_ref_idx", uint32(n)))
			}
		}
		if pps.WeightedPredFlag && !b || pps.WeightedBipredFlag && b {
			h.PredWeightTable = r.predWeightTable(h, sps, pps)
		}
		h.FiveMinusMaxNumMergeCand = uint8(r.uev("five_minus_max_num_merge_cand", 4))
		if sps.MotionVectorResolutionControlIDC == 2 {
			h.UseIntegerMvFlag = r.flag()
		} else {
			h.UseIntegerMvFlag = sps.MotionVectorResolutionControlIDC != 0
		}
	}
	qp := 26 + int32(pps.InitQpMinus26)
	h.SliceQpDelta = int8(r.sev("slice_qp_delta", -6*int32(sps.BitDepthLumaMinus8)-qp, 51-qp))
	if pps.PPSSliceChromaQpOffsetsPresentFlag {
		h.SliceCbQpOffset = int8(r.sev("slice_cb_qp_offset", -12, 12))
		h.SliceCrQpOffset = int8(r.sev("slice_cr_qp_offset", -12, 12))
	}
	if pps.PPSSliceActQpOffsetsPresentFlag {
		h.SliceActYQpOffset = int8(r.sev("slice_act_y_qp_offset", -12, 12))
		h.SliceActCbQpOffset = int8(r.sev("slice_act_cb_qp_offset", -12, 12))
		h.SliceActCrQpOffset = int8(r.sev("slice_act_cr_qp_offset", -12, 12))
	}
	if pps.ChromaQpOffsetListEnabledFlag {
		h.CuChromaQpOffsetEnabledFlag = r.flag()
	}
	if pps.DeblockingFilterOverrideEnabledFlag {
		h.DeblockingFilterOverrideFlag = r.flag()
	}
	h.SliceDeblockingFilterDisabledFlag = pps.PPSDeblockingFilterDisabledFlag
	h.SliceBetaOffsetDiv2, h.SliceTcOffsetDiv2 = pps.PPSBetaOffsetDiv2, pps.PPSTcOffsetDiv2
	if h.DeblockingFilterOverrideFlag {
		if h.SliceDeblockingFilterDisabledFlag = r.flag(); !h.SliceDeblockingFilterDisabledFlag {
			h.SliceBetaOffsetDiv2 = int8(r.sev("slice_beta_offset_div2", -6, 6))
			h.SliceTcOffsetDiv2 = int8(r.sev("slice_tc_offset_div2", -6, 6))
		}
	}
	h.SliceLoopFilterAcrossSlicesEnabledFlag = pps.PPSLoopFilterAcrossSlicesEnabledFlag
	if pps.PPSLoopFilterAcrossSlicesEnabledFlag &&
		(h.SliceSaoLumaFlag || h.SliceSaoChromaFlag || !h.SliceDeblockingFilterDisabledFlag) {
		h.SliceLoopFilterAcrossSlicesEnabledFlag = r.flag()
	}
}

// sliceRefs reads what the header of a picture other than IDR says of its
// reference pictures.
func (r *reader) sliceRefs(h *SliceHeader, sps *SPS) {
	lsbBits := int(sps.Log2MaxPicOrderCntLsbMinus4) + 4
	h.SlicePicOrderCntLsb = uint32(r.u(lsbBits))
	num := int(sps.NumShortTermRefPicSets)
	if h.ShortTermRefPicSetSPSFlag = r.flag(); !h.ShortTermRefPicSetSPSFlag {
		start := r.pos
		h.NumDeltaPocsOfRefRpsIdx = uint8(r.stRefPicSet(&h.StRefPicSet, sps.ShortTermRefPicSets, num, num))
		h.NumBitsForSTRefPicSetInSlice = uint16(r.pos - start)
	} else {
		if num > 1 {
			h.ShortTermRefPicSetIdx = uint8(r.u(ceilLog2(num)))
		}
		if int(h.ShortTermRefPicSetIdx) >= num {
			r.fail("short_term_ref_pic_set_idx %d of %d", h.ShortTermRefPicSetIdx, num)
			return
		}
		h.StRefPicSet = sps.ShortTermRefPicSets[h.ShortTermRefPicSetIdx]
	}
	if sps.LongTermRefPicsPresentFlag {
		n := int(sps.NumLongTermRefPicsSPS)
		if n > 0 {
			h.NumLongTermSPS = uint8(r.uev("num_long_term_sps", uint32(min(n, DPBSize))))
		}
		h.NumLongTermPics = uint8(r.uev("num_long_term_pics", DPBSize-uint32(h.NumLongTermSPS)))
		if r.err != nil {
			return
		}
		for i := range int(h.NumLongTermSPS) + int(h.NumLongTermPics) {
			used := false
			if i < int(h.NumLongTermSPS) {
				idx := 0
				if n > 1 {
					idx = int(r.u(ceilLog2(n)))
				}
				if idx >= n {
					r.fail("lt_idx_sps %d of %d", idx, n)
					return
				}
				h.LtIdxSPS[i] = uint8(idx)
				h.PocLsbLt[i] = sps.LtRefPicPocLsbSPS[idx]
				used = sps.UsedByCurrPicLtSPSFlag>>idx&1 != 0
			} else {
				h.PocLsbLt[i] = uint32(r.u(lsbBits))
				used = r.flag()
			}
			h.UsedByCurrPicLtFlag |= bit[uint16](used, i)
			if r.flag() {
				h.DeltaPocMsbPresentFlag |= 1 << i
				h.DeltaPocMsbCycleLt[i] = r.ue()
			}
		}
	}
	if sps.SPSTemporalMVPEnabledFlag {
		h.SliceTemporalMVPEnabledFlag = r.flag()
	}
}

func (r *reader) predWeightTable(h *SliceHeader, sps *SPS, pps *PPS) *PredWeightTable {
	p := &PredWeightTable{}
	chroma := sps.ChromaArrayType() != 0
	p.LumaLog2WeightDenom = uint8(r.uev("luma_log2_weight_denom", 7))
	if chroma {
		d := int32(p.LumaLog2WeightDenom)
		p.DeltaChromaLog2WeightDenom = int8(r.sev("delta_chroma_log2_weight_denom", -d, 7-d))
	}
	// The offsets are wider with high precision.
	luma, cbcr := sps.BitDepth()
	half := func(depth int) int32 {
		if sps.HighPrecisionOffsetsEnabledFlag {
			return 1 << (depth - 1)
		}
		return 128
	}
	lists := 1
	if h.SliceType == SliceB {
		lists = 2
	}
	for l := range lists {
		count := int(h.NumRefIdxL0ActiveMinus1) + 1
		mod, entry := h.RefPicListModificationFlagL0, &h.ListEntryL0
		if l == 1 {
			count = int(h.NumRefIdxL1ActiveMinus1) + 1
			mod, entry = h.RefPicListModificationFlagL1, &h.ListEntryL1
		}
		// The entry that is the current picture itself has no flags. It is
		// the last of each round of the lists (8.3.4).
		current := func(i int) bool {
			if !pps.PPSCurrPicRefEnabledFlag {
				return false
			}
			n := h.NumPicTotalCurr
			if mod {
				i = int(entry[i])
			} else if l == 0 && i == count-1 && max(count, n) > count {
				return true
			}
			// List 1 takes StCurrAfter before StCurrBefore, and the
			// current picture last all the same.
			return i%n == n-1
		}
		for i := range count {
			if !current(i) {
				p.LumaWeightFlag[l] |= bit[uint16](r.flag(), i)
			}
		}
		if chroma {
			for i := range count {
				if !current(i) {
					p.ChromaWeightFlag[l] |= bit[uint16](r.flag(), i)
				}
			}
		}
		for i := range count {
			if p.LumaWeightFlag[l]>>i&1 != 0 {
				p.DeltaLumaWeight[l][i] = int8(r.sev("delta_luma_weight", -128, 127))
				p.LumaOffset[l][i] = r.sev("luma_offset", -half(luma), half(luma)-1)
			}
			if p.ChromaWeightFlag[l]>>i&1 != 0 {
				for j := range 2 {
					p.DeltaChromaWeight[l][i][j] = int8(r.sev("delta_chroma_weight", -128, 127))
					p.DeltaChromaOffset[l][i][j] = r.sev("delta_chroma_offset", -4*half(cbcr), 4*half(cbcr)-1)
				}
			}
		}
	}
	return p
}
