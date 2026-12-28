package h265

// SubLayers is the most temporal sub-layers that a stream has.
const SubLayers = 7

// ProfileTierLevel is profile_tier_level() (7.3.3). Vulkan's level is not
// general_level_idc: see StdLevelIDC.
type ProfileTierLevel struct {
	GeneralProfileSpace                 uint8
	GeneralTierFlag                     bool
	GeneralProfileIDC                   uint8
	GeneralProfileCompatibilityFlag     uint32 // bit j is flag j
	GeneralProgressiveSourceFlag        bool
	GeneralInterlacedSourceFlag         bool
	GeneralNonPackedConstraintFlag      bool
	GeneralFrameOnlyConstraintFlag      bool
	GeneralConstraintIndicatorFlags     uint64 // the 44 bits that follow, the first one highest
	GeneralMax12BitConstraintFlag       bool   // these nine are for the range extension profiles (A.3.5)
	GeneralMax10BitConstraintFlag       bool
	GeneralMax8BitConstraintFlag        bool
	GeneralMax422ChromaConstraintFlag   bool
	GeneralMax420ChromaConstraintFlag   bool
	GeneralMaxMonochromeConstraintFlag  bool
	GeneralIntraConstraintFlag          bool
	GeneralOnePictureOnlyConstraintFlag bool
	GeneralLowerBitRateConstraintFlag   bool
	GeneralLevelIDC                     uint8 // 30 times the level number

	SubLayerProfilePresentFlag uint8 // bit i for sub-layer i
	SubLayerLevelPresentFlag   uint8
	SubLayerLevelIDC           [SubLayers]uint8
}

// Level returns the level as its number times ten, such as 51 for 5.1.
func (p *ProfileTierLevel) Level() int { return int(p.GeneralLevelIDC) / 3 }

// StdLevelIDC returns the level as Vulkan's StdVideoH265LevelIdc counts it,
// from 0 for level 1 to 12 for level 6.2; a level between two of those gives
// the higher one.
func (p *ProfileTierLevel) StdLevelIDC() int {
	levels := [...]int{10, 20, 21, 30, 31, 40, 41, 50, 51, 52, 60, 61, 62}
	for i, l := range levels {
		if p.Level() <= l {
			return i
		}
	}
	return len(levels) - 1
}

func (r *reader) profileTierLevel(p *ProfileTierLevel, profilePresent bool, maxSub int) {
	if profilePresent {
		p.GeneralProfileSpace = uint8(r.u(2))
		p.GeneralTierFlag = r.flag()
		p.GeneralProfileIDC = uint8(r.u(5))
		for j := range 32 {
			p.GeneralProfileCompatibilityFlag |= bit[uint32](r.flag(), j)
		}
		p.GeneralProgressiveSourceFlag = r.flag()
		p.GeneralInterlacedSourceFlag = r.flag()
		p.GeneralNonPackedConstraintFlag = r.flag()
		p.GeneralFrameOnlyConstraintFlag = r.flag()
		c := r.u(44)
		p.GeneralConstraintIndicatorFlags = c
		at := func(i int) bool { return c>>(43-i)&1 != 0 }
		p.GeneralMax12BitConstraintFlag = at(0)
		p.GeneralMax10BitConstraintFlag = at(1)
		p.GeneralMax8BitConstraintFlag = at(2)
		p.GeneralMax422ChromaConstraintFlag = at(3)
		p.GeneralMax420ChromaConstraintFlag = at(4)
		p.GeneralMaxMonochromeConstraintFlag = at(5)
		p.GeneralIntraConstraintFlag = at(6)
		p.GeneralOnePictureOnlyConstraintFlag = at(7)
		p.GeneralLowerBitRateConstraintFlag = at(8)
	}
	p.GeneralLevelIDC = uint8(r.u(8))
	for i := range maxSub {
		p.SubLayerProfilePresentFlag |= bit[uint8](r.flag(), i)
		p.SubLayerLevelPresentFlag |= bit[uint8](r.flag(), i)
	}
	if maxSub > 0 {
		for i := maxSub; i < 8; i++ {
			r.u(2) // reserved_zero_2bits
		}
	}
	for i := range maxSub {
		if p.SubLayerProfilePresentFlag&(1<<i) != 0 {
			r.skip(88)
		}
		if p.SubLayerLevelPresentFlag&(1<<i) != 0 {
			p.SubLayerLevelIDC[i] = uint8(r.u(8))
		}
	}
}

// DecPicBufMgr has the sizes of the picture buffer for each sub-layer, from a
// VPS or an SPS (their names begin with vps_ and sps_). The values of the
// sub-layers that the stream does not give are those of the highest.
type DecPicBufMgr struct {
	MaxDecPicBufferingMinus1 [SubLayers]uint8
	MaxNumReorderPics        [SubLayers]uint8
	MaxLatencyIncreasePlus1  [SubLayers]uint32
}

// DPBSize is the most pictures that a picture buffer holds.
const DPBSize = 16

func (r *reader) decPicBufMgr(m *DecPicBufMgr, present bool, maxSub int) {
	first := maxSub
	if present {
		first = 0
	}
	for i := first; i <= maxSub; i++ {
		m.MaxDecPicBufferingMinus1[i] = uint8(r.uev("max_dec_pic_buffering_minus1", DPBSize-1))
		// More than the buffer holds is against 7.4.3.2.1, and harmless once cut.
		m.MaxNumReorderPics[i] = min(uint8(r.uev("max_num_reorder_pics", DPBSize-1)), m.MaxDecPicBufferingMinus1[i])
		m.MaxLatencyIncreasePlus1[i] = r.ue()
	}
	for i := range first {
		m.MaxDecPicBufferingMinus1[i] = m.MaxDecPicBufferingMinus1[maxSub]
		m.MaxNumReorderPics[i] = m.MaxNumReorderPics[maxSub]
		m.MaxLatencyIncreasePlus1[i] = m.MaxLatencyIncreasePlus1[maxSub]
	}
}

// CPBCount is the most coded picture buffers that HRD parameters describe.
const CPBCount = 32

// SubLayerHRDParameters is sub_layer_hrd_parameters() (E.2.3).
type SubLayerHRDParameters struct {
	BitRateValueMinus1   [CPBCount]uint32
	CPBSizeValueMinus1   [CPBCount]uint32
	CPBSizeDuValueMinus1 [CPBCount]uint32
	BitRateDuValueMinus1 [CPBCount]uint32
	CBRFlag              uint32
}

// HRDParameters is hrd_parameters() (E.2.2).
type HRDParameters struct {
	NALHRDParametersPresentFlag            bool
	VCLHRDParametersPresentFlag            bool
	SubPicHRDParamsPresentFlag             bool
	TickDivisorMinus2                      uint8
	DuCPBRemovalDelayIncrementLengthMinus1 uint8
	SubPicCPBParamsInPicTimingSEIFlag      bool
	DPBOutputDelayDuLengthMinus1           uint8
	BitRateScale                           uint8
	CPBSizeScale                           uint8
	CPBSizeDuScale                         uint8
	InitialCPBRemovalDelayLengthMinus1     uint8
	AuCPBRemovalDelayLengthMinus1          uint8
	DPBOutputDelayLengthMinus1             uint8
	FixedPicRateGeneralFlag                uint8 // bit i for sub-layer i, as the next two
	FixedPicRateWithinCvsFlag              uint8
	LowDelayHRDFlag                        uint8
	CPBCntMinus1                           [SubLayers]uint8
	ElementalDurationInTcMinus1            [SubLayers]uint16
	// NAL and VCL have one element a sub-layer, or none.
	NAL []SubLayerHRDParameters
	VCL []SubLayerHRDParameters
}

// hrdParameters reads hrd_parameters(). When common is false the common part is
// that of h as given.
func (r *reader) hrdParameters(h *HRDParameters, common bool, maxSub int) {
	if common {
		h.NALHRDParametersPresentFlag = r.flag()
		h.VCLHRDParametersPresentFlag = r.flag()
		if h.NALHRDParametersPresentFlag || h.VCLHRDParametersPresentFlag {
			if h.SubPicHRDParamsPresentFlag = r.flag(); h.SubPicHRDParamsPresentFlag {
				h.TickDivisorMinus2 = uint8(r.u(8))
				h.DuCPBRemovalDelayIncrementLengthMinus1 = uint8(r.u(5))
				h.SubPicCPBParamsInPicTimingSEIFlag = r.flag()
				h.DPBOutputDelayDuLengthMinus1 = uint8(r.u(5))
			}
			h.BitRateScale = uint8(r.u(4))
			h.CPBSizeScale = uint8(r.u(4))
			if h.SubPicHRDParamsPresentFlag {
				h.CPBSizeDuScale = uint8(r.u(4))
			}
			h.InitialCPBRemovalDelayLengthMinus1 = uint8(r.u(5))
			h.AuCPBRemovalDelayLengthMinus1 = uint8(r.u(5))
			h.DPBOutputDelayLengthMinus1 = uint8(r.u(5))
		}
	}
	if h.NALHRDParametersPresentFlag && len(h.NAL) != maxSub+1 {
		h.NAL = make([]SubLayerHRDParameters, maxSub+1)
	}
	if h.VCLHRDParametersPresentFlag && len(h.VCL) != maxSub+1 {
		h.VCL = make([]SubLayerHRDParameters, maxSub+1)
	}
	for i := 0; i <= maxSub && r.err == nil; i++ {
		general := r.flag()
		within := true
		if !general {
			within = r.flag()
		}
		low := false
		if within {
			h.ElementalDurationInTcMinus1[i] = uint16(r.uev("elemental_duration_in_tc_minus1", 2047))
		} else {
			low = r.flag()
		}
		if !low {
			h.CPBCntMinus1[i] = uint8(r.uev("cpb_cnt_minus1", CPBCount-1))
		}
		h.FixedPicRateGeneralFlag |= bit[uint8](general, i)
		h.FixedPicRateWithinCvsFlag |= bit[uint8](within, i)
		h.LowDelayHRDFlag |= bit[uint8](low, i)
		cnt := int(h.CPBCntMinus1[i]) + 1
		if h.NALHRDParametersPresentFlag {
			r.subLayerHRD(&h.NAL[i], cnt, h.SubPicHRDParamsPresentFlag)
		}
		if h.VCLHRDParametersPresentFlag {
			r.subLayerHRD(&h.VCL[i], cnt, h.SubPicHRDParamsPresentFlag)
		}
	}
}

func (r *reader) subLayerHRD(s *SubLayerHRDParameters, cnt int, subPic bool) {
	for i := range cnt {
		s.BitRateValueMinus1[i] = r.ue()
		s.CPBSizeValueMinus1[i] = r.ue()
		if subPic {
			s.CPBSizeDuValueMinus1[i] = r.ue()
			s.BitRateDuValueMinus1[i] = r.ue()
		}
		s.CBRFlag |= bit[uint32](r.flag(), i)
	}
}
