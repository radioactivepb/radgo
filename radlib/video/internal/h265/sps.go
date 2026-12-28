package h265

import "fmt"

// Limits of the picture size. Level 6.2, the highest, has 35 651 584 luma
// samples and 16 888 to a side (A.4).
const (
	maxSide = 16888
	maxArea = 1 << 26
)

// VUI is vui_parameters() (E.2.1).
type VUI struct {
	AspectRatioInfoPresentFlag         bool
	AspectRatioIDC                     uint8
	SARWidth, SARHeight                uint16
	OverscanInfoPresentFlag            bool
	OverscanAppropriateFlag            bool
	VideoSignalTypePresentFlag         bool
	VideoFormat                        uint8
	VideoFullRangeFlag                 bool
	ColourDescriptionPresentFlag       bool
	ColourPrimaries                    uint8 // 2, unspecified, when not given; as the next two
	TransferCharacteristics            uint8
	MatrixCoeffs                       uint8
	ChromaLocInfoPresentFlag           bool
	ChromaSampleLocTypeTopField        uint8
	ChromaSampleLocTypeBottomField     uint8
	NeutralChromaIndicationFlag        bool
	FieldSeqFlag                       bool // each picture is one field
	FrameFieldInfoPresentFlag          bool
	DefaultDisplayWindowFlag           bool
	DefDispWinLeftOffset               uint32
	DefDispWinRightOffset              uint32
	DefDispWinTopOffset                uint32
	DefDispWinBottomOffset             uint32
	VUITimingInfoPresentFlag           bool
	VUINumUnitsInTick                  uint32
	VUITimeScale                       uint32
	VUIPocProportionalToTimingFlag     bool
	VUINumTicksPocDiffOneMinus1        uint32
	VUIHRDParametersPresentFlag        bool
	HRD                                *HRDParameters
	BitstreamRestrictionFlag           bool
	TilesFixedStructureFlag            bool
	MotionVectorsOverPicBoundariesFlag bool
	RestrictedRefPicListsFlag          bool
	MinSpatialSegmentationIDC          uint16
	MaxBytesPerPicDenom                uint8
	MaxBitsPerMinCuDenom               uint8
	Log2MaxMvLengthHorizontal          uint8
	Log2MaxMvLengthVertical            uint8
}

// PaletteSize is the most entries of a palette predictor.
const PaletteSize = 128

// MaxLongTermRefPicsSPS is the most long-term pictures that an SPS lists.
const MaxLongTermRefPicsSPS = 32

// SPS is a sequence parameter set (7.3.2.2).
type SPS struct {
	SPSVideoParameterSetID               uint8
	SPSMaxSubLayersMinus1                uint8
	SPSTemporalIDNestingFlag             bool
	ProfileTierLevel                     ProfileTierLevel
	SPSSeqParameterSetID                 uint8
	ChromaFormatIDC                      uint8
	SeparateColourPlaneFlag              bool
	PicWidthInLumaSamples                uint32
	PicHeightInLumaSamples               uint32
	ConformanceWindowFlag                bool
	ConfWinLeftOffset                    uint32 // in chroma samples: see Crop
	ConfWinRightOffset                   uint32
	ConfWinTopOffset                     uint32
	ConfWinBottomOffset                  uint32
	BitDepthLumaMinus8                   uint8
	BitDepthChromaMinus8                 uint8
	Log2MaxPicOrderCntLsbMinus4          uint8
	SPSSubLayerOrderingInfoPresentFlag   bool
	DecPicBufMgr                         DecPicBufMgr
	Log2MinLumaCodingBlockSizeMinus3     uint8
	Log2DiffMaxMinLumaCodingBlockSize    uint8
	Log2MinLumaTransformBlockSizeMinus2  uint8
	Log2DiffMaxMinLumaTransformBlockSize uint8
	MaxTransformHierarchyDepthInter      uint8
	MaxTransformHierarchyDepthIntra      uint8
	ScalingListEnabledFlag               bool
	SPSScalingListDataPresentFlag        bool
	// ScalingLists are the coded ones, or the default ones when scaling is
	// on without them; nil when scaling is off.
	ScalingLists                         *ScalingLists
	AMPEnabledFlag                       bool
	SampleAdaptiveOffsetEnabledFlag      bool
	PCMEnabledFlag                       bool
	PCMSampleBitDepthLumaMinus1          uint8
	PCMSampleBitDepthChromaMinus1        uint8
	Log2MinPCMLumaCodingBlockSizeMinus3  uint8
	Log2DiffMaxMinPCMLumaCodingBlockSize uint8
	PCMLoopFilterDisabledFlag            bool
	NumShortTermRefPicSets               uint8
	ShortTermRefPicSets                  []ShortTermRefPicSet
	LongTermRefPicsPresentFlag           bool
	NumLongTermRefPicsSPS                uint8
	LtRefPicPocLsbSPS                    [MaxLongTermRefPicsSPS]uint32
	UsedByCurrPicLtSPSFlag               uint32
	SPSTemporalMVPEnabledFlag            bool
	StrongIntraSmoothingEnabledFlag      bool
	VUIParametersPresentFlag             bool
	VUI                                  *VUI // nil without one
	SPSExtensionPresentFlag              bool
	SPSRangeExtensionFlag                bool
	SPSMultilayerExtensionFlag           bool
	SPS3DExtensionFlag                   bool
	SPSSCCExtensionFlag                  bool
	SPSExtension4Bits                    uint8

	// sps_range_extension()
	TransformSkipRotationEnabledFlag    bool
	TransformSkipContextEnabledFlag     bool
	ImplicitRDPCMEnabledFlag            bool
	ExplicitRDPCMEnabledFlag            bool
	ExtendedPrecisionProcessingFlag     bool
	IntraSmoothingDisabledFlag          bool
	HighPrecisionOffsetsEnabledFlag     bool
	PersistentRiceAdaptationEnabledFlag bool
	CabacBypassAlignmentEnabledFlag     bool

	// sps_multilayer_extension()
	InterViewMvVertConstraintFlag bool

	// sps_scc_extension()
	SPSCurrPicRefEnabledFlag                   bool
	PaletteModeEnabledFlag                     bool
	PaletteMaxSize                             uint8
	DeltaPaletteMaxPredictorSize               uint8
	SPSPalettePredictorInitializersPresentFlag bool
	SPSNumPalettePredictorInitializersMinus1   uint8
	PredictorPaletteEntries                    *[3][PaletteSize]uint16
	MotionVectorResolutionControlIDC           uint8
	IntraBoundaryFilteringDisabledFlag         bool
}

// ChromaArrayType is 0 for monochrome and for separate colour planes (7.4.3.2).
func (s *SPS) ChromaArrayType() int {
	if s.SeparateColourPlaneFlag {
		return 0
	}
	return int(s.ChromaFormatIDC)
}

// Crop returns the conformance window in luma samples: what is to be shown of
// the decoded picture.
func (s *SPS) Crop() (x, y, width, height int) {
	sw, sh := 1, 1
	switch s.ChromaFormatIDC {
	case 1:
		sw, sh = 2, 2
	case 2:
		sw = 2
	}
	x, y = sw*int(s.ConfWinLeftOffset), sh*int(s.ConfWinTopOffset)
	return x, y, int(s.PicWidthInLumaSamples) - x - sw*int(s.ConfWinRightOffset),
		int(s.PicHeightInLumaSamples) - y - sh*int(s.ConfWinBottomOffset)
}

// BitDepth returns the bits of a luma and of a chroma sample.
func (s *SPS) BitDepth() (luma, chroma int) {
	return int(s.BitDepthLumaMinus8) + 8, int(s.BitDepthChromaMinus8) + 8
}

// CtbSize is the size of a coding tree block in luma samples.
func (s *SPS) CtbSize() int {
	return 1 << (s.Log2MinLumaCodingBlockSizeMinus3 + 3 + s.Log2DiffMaxMinLumaCodingBlockSize)
}

// SizeInCtbs returns the picture's size in coding tree blocks.
func (s *SPS) SizeInCtbs() (width, height int) {
	c := s.CtbSize()
	return (int(s.PicWidthInLumaSamples) + c - 1) / c, (int(s.PicHeightInLumaSamples) + c - 1) / c
}

// highest returns the sub-layer whose buffer sizes count when all are decoded.
func (s *SPS) highest() int { return int(s.SPSMaxSubLayersMinus1) }

// ParseSPS reads a sequence parameter set from its NAL unit, header included.
func ParseSPS(nal []byte) (*SPS, error) {
	r, err := newReader(nal, SPSNUT)
	if err != nil {
		return nil, err
	}
	if _, layer, _, _ := nalHeader(nal); layer != 0 {
		return nil, fmt.Errorf("%w: a sequence parameter set of layer %d", ErrUnsupported, layer)
	}
	s := &SPS{}
	r.sps(s)
	if r.err != nil {
		return nil, fmt.Errorf("SPS: %w", r.err)
	}
	return s, nil
}

func (r *reader) sps(s *SPS) {
	s.SPSVideoParameterSetID = uint8(r.u(4))
	s.SPSMaxSubLayersMinus1 = uint8(r.u(3))
	maxSub := int(s.SPSMaxSubLayersMinus1)
	if maxSub >= SubLayers {
		r.fail("sps_max_sub_layers_minus1 is %d", maxSub)
		return
	}
	s.SPSTemporalIDNestingFlag = r.flag()
	r.profileTierLevel(&s.ProfileTierLevel, true, maxSub)
	s.SPSSeqParameterSetID = uint8(r.uev("sps_seq_parameter_set_id", 15))
	s.ChromaFormatIDC = uint8(r.uev("chroma_format_idc", 3))
	if s.ChromaFormatIDC == 3 {
		s.SeparateColourPlaneFlag = r.flag()
	}
	s.PicWidthInLumaSamples = r.uev("pic_width_in_luma_samples", maxSide)
	s.PicHeightInLumaSamples = r.uev("pic_height_in_luma_samples", maxSide)
	w, h := s.PicWidthInLumaSamples, s.PicHeightInLumaSamples
	if w == 0 || h == 0 || uint64(w)*uint64(h) > maxArea {
		r.fail("a picture of %dx%d", w, h)
		return
	}
	if s.ConformanceWindowFlag = r.flag(); s.ConformanceWindowFlag {
		s.ConfWinLeftOffset = r.uev("conf_win_left_offset", maxSide)
		s.ConfWinRightOffset = r.uev("conf_win_right_offset", maxSide)
		s.ConfWinTopOffset = r.uev("conf_win_top_offset", maxSide)
		s.ConfWinBottomOffset = r.uev("conf_win_bottom_offset", maxSide)
		if _, _, cw, ch := s.Crop(); cw <= 0 || ch <= 0 {
			r.fail("a conformance window that leaves nothing")
		}
	}
	s.BitDepthLumaMinus8 = uint8(r.uev("bit_depth_luma_minus8", 8))
	s.BitDepthChromaMinus8 = uint8(r.uev("bit_depth_chroma_minus8", 8))
	s.Log2MaxPicOrderCntLsbMinus4 = uint8(r.uev("log2_max_pic_order_cnt_lsb_minus4", 12))
	s.SPSSubLayerOrderingInfoPresentFlag = r.flag()
	r.decPicBufMgr(&s.DecPicBufMgr, s.SPSSubLayerOrderingInfoPresentFlag, maxSub)
	s.Log2MinLumaCodingBlockSizeMinus3 = uint8(r.uev("log2_min_luma_coding_block_size_minus3", 3))
	s.Log2DiffMaxMinLumaCodingBlockSize = uint8(r.uev("log2_diff_max_min_luma_coding_block_size", 3))
	if c := s.CtbSize(); c > 64 || c < 8 {
		r.fail("coding tree blocks of %d", c)
		return
	}
	s.Log2MinLumaTransformBlockSizeMinus2 = uint8(r.uev("log2_min_luma_transform_block_size_minus2", 3))
	s.Log2DiffMaxMinLumaTransformBlockSize = uint8(r.uev("log2_diff_max_min_luma_transform_block_size", 3))
	s.MaxTransformHierarchyDepthInter = uint8(r.uev("max_transform_hierarchy_depth_inter", 4))
	s.MaxTransformHierarchyDepthIntra = uint8(r.uev("max_transform_hierarchy_depth_intra", 4))
	if s.ScalingListEnabledFlag = r.flag(); s.ScalingListEnabledFlag {
		if s.SPSScalingListDataPresentFlag = r.flag(); s.SPSScalingListDataPresentFlag {
			s.ScalingLists = r.scalingListData()
		} else {
			l := defaultLists
			s.ScalingLists = &l
		}
	}
	s.AMPEnabledFlag = r.flag()
	s.SampleAdaptiveOffsetEnabledFlag = r.flag()
	if s.PCMEnabledFlag = r.flag(); s.PCMEnabledFlag {
		s.PCMSampleBitDepthLumaMinus1 = uint8(r.u(4))
		s.PCMSampleBitDepthChromaMinus1 = uint8(r.u(4))
		s.Log2MinPCMLumaCodingBlockSizeMinus3 = uint8(r.uev("log2_min_pcm_luma_coding_block_size_minus3", 2))
		s.Log2DiffMaxMinPCMLumaCodingBlockSize = uint8(r.uev("log2_diff_max_min_pcm_luma_coding_block_size", 2))
		s.PCMLoopFilterDisabledFlag = r.flag()
	}
	s.NumShortTermRefPicSets = uint8(r.uev("num_short_term_ref_pic_sets", 64))
	if r.err != nil {
		return
	}
	num := int(s.NumShortTermRefPicSets)
	s.ShortTermRefPicSets = make([]ShortTermRefPicSet, num)
	for i := 0; i < num && r.err == nil; i++ {
		r.stRefPicSet(&s.ShortTermRefPicSets[i], s.ShortTermRefPicSets[:i], i, num)
	}
	if s.LongTermRefPicsPresentFlag = r.flag(); s.LongTermRefPicsPresentFlag {
		s.NumLongTermRefPicsSPS = uint8(r.uev("num_long_term_ref_pics_sps", MaxLongTermRefPicsSPS))
		for i := range int(s.NumLongTermRefPicsSPS) {
			s.LtRefPicPocLsbSPS[i] = uint32(r.u(int(s.Log2MaxPicOrderCntLsbMinus4) + 4))
			s.UsedByCurrPicLtSPSFlag |= bit[uint32](r.flag(), i)
		}
	}
	s.SPSTemporalMVPEnabledFlag = r.flag()
	s.StrongIntraSmoothingEnabledFlag = r.flag()
	if s.VUIParametersPresentFlag = r.flag(); s.VUIParametersPresentFlag {
		s.VUI = r.vui(maxSub)
	}
	if s.SPSExtensionPresentFlag = r.flag(); s.SPSExtensionPresentFlag {
		s.SPSRangeExtensionFlag = r.flag()
		s.SPSMultilayerExtensionFlag = r.flag()
		s.SPS3DExtensionFlag = r.flag()
		s.SPSSCCExtensionFlag = r.flag()
		s.SPSExtension4Bits = uint8(r.u(4))
	}
	if s.SPSRangeExtensionFlag {
		s.TransformSkipRotationEnabledFlag = r.flag()
		s.TransformSkipContextEnabledFlag = r.flag()
		s.ImplicitRDPCMEnabledFlag = r.flag()
		s.ExplicitRDPCMEnabledFlag = r.flag()
		s.ExtendedPrecisionProcessingFlag = r.flag()
		s.IntraSmoothingDisabledFlag = r.flag()
		s.HighPrecisionOffsetsEnabledFlag = r.flag()
		s.PersistentRiceAdaptationEnabledFlag = r.flag()
		s.CabacBypassAlignmentEnabledFlag = r.flag()
	}
	if s.SPSMultilayerExtensionFlag {
		s.InterViewMvVertConstraintFlag = r.flag()
	}
	if s.SPS3DExtensionFlag {
		// 3D-HEVC only: what follows cannot be found without reading it.
		if s.SPSSCCExtensionFlag {
			r.fail("an SPS with both 3D and screen content extensions")
		}
		return
	}
	if s.SPSSCCExtensionFlag {
		r.spsSCC(s)
	}
}

func (r *reader) spsSCC(s *SPS) {
	s.SPSCurrPicRefEnabledFlag = r.flag()
	if s.PaletteModeEnabledFlag = r.flag(); s.PaletteModeEnabledFlag {
		s.PaletteMaxSize = uint8(r.uev("palette_max_size", 64))
		s.DeltaPaletteMaxPredictorSize = uint8(r.uev("delta_palette_max_predictor_size", PaletteSize-uint32(s.PaletteMaxSize)))
		if s.SPSPalettePredictorInitializersPresentFlag = r.flag(); s.SPSPalettePredictorInitializersPresentFlag {
			s.SPSNumPalettePredictorInitializersMinus1 = uint8(r.uev("sps_num_palette_predictor_initializers_minus1", PaletteSize-1))
			comps := 3
			if s.ChromaFormatIDC == 0 {
				comps = 1
			}
			e := new([3][PaletteSize]uint16)
			for c := range comps {
				n, chroma := s.BitDepth()
				if c > 0 {
					n = chroma
				}
				for i := range int(s.SPSNumPalettePredictorInitializersMinus1) + 1 {
					e[c][i] = uint16(r.u(n))
				}
			}
			s.PredictorPaletteEntries = e
		}
	}
	if s.MotionVectorResolutionControlIDC = uint8(r.u(2)); s.MotionVectorResolutionControlIDC == 3 {
		r.fail("motion_vector_resolution_control_idc is 3, which is reserved")
	}
	s.IntraBoundaryFilteringDisabledFlag = r.flag()
}

func (r *reader) vui(maxSub int) *VUI {
	v := &VUI{VideoFormat: 5, ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoeffs: 2,
		MotionVectorsOverPicBoundariesFlag: true, MaxBytesPerPicDenom: 2, MaxBitsPerMinCuDenom: 1,
		Log2MaxMvLengthHorizontal: 15, Log2MaxMvLengthVertical: 15}
	if v.AspectRatioInfoPresentFlag = r.flag(); v.AspectRatioInfoPresentFlag {
		if v.AspectRatioIDC = uint8(r.u(8)); v.AspectRatioIDC == 255 {
			v.SARWidth = uint16(r.u(16))
			v.SARHeight = uint16(r.u(16))
		}
	}
	if v.OverscanInfoPresentFlag = r.flag(); v.OverscanInfoPresentFlag {
		v.OverscanAppropriateFlag = r.flag()
	}
	if v.VideoSignalTypePresentFlag = r.flag(); v.VideoSignalTypePresentFlag {
		v.VideoFormat = uint8(r.u(3))
		v.VideoFullRangeFlag = r.flag()
		if v.ColourDescriptionPresentFlag = r.flag(); v.ColourDescriptionPresentFlag {
			v.ColourPrimaries = uint8(r.u(8))
			v.TransferCharacteristics = uint8(r.u(8))
			v.MatrixCoeffs = uint8(r.u(8))
		}
	}
	if v.ChromaLocInfoPresentFlag = r.flag(); v.ChromaLocInfoPresentFlag {
		v.ChromaSampleLocTypeTopField = uint8(r.uev("chroma_sample_loc_type_top_field", 5))
		v.ChromaSampleLocTypeBottomField = uint8(r.uev("chroma_sample_loc_type_bottom_field", 5))
	}
	v.NeutralChromaIndicationFlag = r.flag()
	v.FieldSeqFlag = r.flag()
	v.FrameFieldInfoPresentFlag = r.flag()
	if v.DefaultDisplayWindowFlag = r.flag(); v.DefaultDisplayWindowFlag {
		v.DefDispWinLeftOffset = r.ue()
		v.DefDispWinRightOffset = r.ue()
		v.DefDispWinTopOffset = r.ue()
		v.DefDispWinBottomOffset = r.ue()
	}
	if v.VUITimingInfoPresentFlag = r.flag(); v.VUITimingInfoPresentFlag {
		v.VUINumUnitsInTick = uint32(r.u(32))
		v.VUITimeScale = uint32(r.u(32))
		if v.VUIPocProportionalToTimingFlag = r.flag(); v.VUIPocProportionalToTimingFlag {
			v.VUINumTicksPocDiffOneMinus1 = r.ue()
		}
		if v.VUIHRDParametersPresentFlag = r.flag(); v.VUIHRDParametersPresentFlag {
			v.HRD = new(HRDParameters)
			r.hrdParameters(v.HRD, true, maxSub)
		}
	}
	if v.BitstreamRestrictionFlag = r.flag(); v.BitstreamRestrictionFlag {
		v.TilesFixedStructureFlag = r.flag()
		v.MotionVectorsOverPicBoundariesFlag = r.flag()
		v.RestrictedRefPicListsFlag = r.flag()
		v.MinSpatialSegmentationIDC = uint16(r.uev("min_spatial_segmentation_idc", 4095))
		v.MaxBytesPerPicDenom = uint8(r.uev("max_bytes_per_pic_denom", 16))
		v.MaxBitsPerMinCuDenom = uint8(r.uev("max_bits_per_min_cu_denom", 16))
		v.Log2MaxMvLengthHorizontal = uint8(r.uev("log2_max_mv_length_horizontal", 16))
		v.Log2MaxMvLengthVertical = uint8(r.uev("log2_max_mv_length_vertical", 15))
	}
	return v
}
