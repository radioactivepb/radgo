package h265

import "fmt"

// The most tiles of a picture, across and down (table A.8).
const (
	MaxTileColumns = 20
	MaxTileRows    = 22
)

// PPS is a picture parameter set (7.3.2.3). The sps_video_parameter_set_id
// of Vulkan's structure is that of the SPS it names.
type PPS struct {
	PPSPicParameterSetID                   uint8
	PPSSeqParameterSetID                   uint8
	DependentSliceSegmentsEnabledFlag      bool
	OutputFlagPresentFlag                  bool
	NumExtraSliceHeaderBits                uint8
	SignDataHidingEnabledFlag              bool
	CabacInitPresentFlag                   bool
	NumRefIdxL0DefaultActiveMinus1         uint8
	NumRefIdxL1DefaultActiveMinus1         uint8
	InitQpMinus26                          int8
	ConstrainedIntraPredFlag               bool
	TransformSkipEnabledFlag               bool
	CuQpDeltaEnabledFlag                   bool
	DiffCuQpDeltaDepth                     uint8
	PPSCbQpOffset                          int8
	PPSCrQpOffset                          int8
	PPSSliceChromaQpOffsetsPresentFlag     bool
	WeightedPredFlag                       bool
	WeightedBipredFlag                     bool
	TransquantBypassEnabledFlag            bool
	TilesEnabledFlag                       bool
	EntropyCodingSyncEnabledFlag           bool
	NumTileColumnsMinus1                   uint8
	NumTileRowsMinus1                      uint8
	UniformSpacingFlag                     bool
	ColumnWidthMinus1                      [MaxTileColumns - 1]uint16 // coded only: see Tiles
	RowHeightMinus1                        [MaxTileRows - 1]uint16
	LoopFilterAcrossTilesEnabledFlag       bool
	PPSLoopFilterAcrossSlicesEnabledFlag   bool
	DeblockingFilterControlPresentFlag     bool
	DeblockingFilterOverrideEnabledFlag    bool
	PPSDeblockingFilterDisabledFlag        bool
	PPSBetaOffsetDiv2                      int8
	PPSTcOffsetDiv2                        int8
	PPSScalingListDataPresentFlag          bool
	ScalingLists                           *ScalingLists // nil: those of the SPS
	ListsModificationPresentFlag           bool
	Log2ParallelMergeLevelMinus2           uint8
	SliceSegmentHeaderExtensionPresentFlag bool
	PPSExtensionPresentFlag                bool
	PPSRangeExtensionFlag                  bool
	PPSMultilayerExtensionFlag             bool
	PPS3DExtensionFlag                     bool
	PPSSCCExtensionFlag                    bool
	PPSExtension4Bits                      uint8

	// pps_range_extension()
	Log2MaxTransformSkipBlockSizeMinus2 uint8
	CrossComponentPredictionEnabledFlag bool
	ChromaQpOffsetListEnabledFlag       bool
	DiffCuChromaQpOffsetDepth           uint8
	ChromaQpOffsetListLenMinus1         uint8
	CbQpOffsetList                      [6]int8
	CrQpOffsetList                      [6]int8
	Log2SaoOffsetScaleLuma              uint8
	Log2SaoOffsetScaleChroma            uint8

	// pps_scc_extension()
	PPSCurrPicRefEnabledFlag                   bool
	ResidualAdaptiveColourTransformEnabledFlag bool
	PPSSliceActQpOffsetsPresentFlag            bool
	PPSActYQpOffsetPlus5                       int8
	PPSActCbQpOffsetPlus5                      int8
	PPSActCrQpOffsetPlus3                      int8
	PPSPalettePredictorInitializersPresentFlag bool
	PPSNumPalettePredictorInitializers         uint8
	MonochromePaletteFlag                      bool
	LumaBitDepthEntryMinus8                    uint8
	ChromaBitDepthEntryMinus8                  uint8
	PredictorPaletteEntries                    *[3][PaletteSize]uint16
}

// Tiles returns the width of each column of tiles and the height of each row,
// in coding tree blocks (6.5.1). The last of each is what is left.
func (p *PPS) Tiles(s *SPS) (widths, heights []int, err error) {
	w, h := s.SizeInCtbs()
	split := func(total, n int, coded []uint16) ([]int, error) {
		if n > total {
			return nil, fmt.Errorf("%w: %d tiles in %d blocks", ErrData, n, total)
		}
		out := make([]int, n)
		left := total
		for i := range n {
			switch {
			case i == n-1:
				out[i] = left
			case p.UniformSpacingFlag:
				out[i] = (i+1)*total/n - i*total/n
			default:
				out[i] = int(coded[i]) + 1
			}
			if left -= out[i]; left < 0 || out[i] <= 0 {
				return nil, fmt.Errorf("%w: tiles larger than the picture", ErrData)
			}
		}
		return out, nil
	}
	cols, rows := 1, 1
	if p.TilesEnabledFlag {
		cols, rows = int(p.NumTileColumnsMinus1)+1, int(p.NumTileRowsMinus1)+1
	}
	if widths, err = split(w, cols, p.ColumnWidthMinus1[:]); err != nil {
		return nil, nil, err
	}
	if heights, err = split(h, rows, p.RowHeightMinus1[:]); err != nil {
		return nil, nil, err
	}
	return widths, heights, nil
}

// ParsePPS reads a picture parameter set from its NAL unit, header included.
func ParsePPS(nal []byte) (*PPS, error) {
	r, err := newReader(nal, PPSNUT)
	if err != nil {
		return nil, err
	}
	if _, layer, _, _ := nalHeader(nal); layer != 0 {
		return nil, fmt.Errorf("%w: a picture parameter set of layer %d", ErrUnsupported, layer)
	}
	p := &PPS{LoopFilterAcrossTilesEnabledFlag: true, UniformSpacingFlag: true}
	r.pps(p)
	if r.err != nil {
		return nil, fmt.Errorf("PPS: %w", r.err)
	}
	return p, nil
}

func (r *reader) pps(p *PPS) {
	p.PPSPicParameterSetID = uint8(r.uev("pps_pic_parameter_set_id", 63))
	p.PPSSeqParameterSetID = uint8(r.uev("pps_seq_parameter_set_id", 15))
	p.DependentSliceSegmentsEnabledFlag = r.flag()
	p.OutputFlagPresentFlag = r.flag()
	p.NumExtraSliceHeaderBits = uint8(r.u(3))
	p.SignDataHidingEnabledFlag = r.flag()
	p.CabacInitPresentFlag = r.flag()
	p.NumRefIdxL0DefaultActiveMinus1 = uint8(r.uev("num_ref_idx_l0_default_active_minus1", 14))
	p.NumRefIdxL1DefaultActiveMinus1 = uint8(r.uev("num_ref_idx_l1_default_active_minus1", 14))
	p.InitQpMinus26 = int8(r.sev("init_qp_minus26", -74, 25))
	p.ConstrainedIntraPredFlag = r.flag()
	p.TransformSkipEnabledFlag = r.flag()
	if p.CuQpDeltaEnabledFlag = r.flag(); p.CuQpDeltaEnabledFlag {
		p.DiffCuQpDeltaDepth = uint8(r.uev("diff_cu_qp_delta_depth", 3))
	}
	p.PPSCbQpOffset = int8(r.sev("pps_cb_qp_offset", -12, 12))
	p.PPSCrQpOffset = int8(r.sev("pps_cr_qp_offset", -12, 12))
	p.PPSSliceChromaQpOffsetsPresentFlag = r.flag()
	p.WeightedPredFlag = r.flag()
	p.WeightedBipredFlag = r.flag()
	p.TransquantBypassEnabledFlag = r.flag()
	p.TilesEnabledFlag = r.flag()
	p.EntropyCodingSyncEnabledFlag = r.flag()
	if p.TilesEnabledFlag {
		p.NumTileColumnsMinus1 = uint8(r.uev("num_tile_columns_minus1", MaxTileColumns-1))
		p.NumTileRowsMinus1 = uint8(r.uev("num_tile_rows_minus1", MaxTileRows-1))
		if p.UniformSpacingFlag = r.flag(); !p.UniformSpacingFlag {
			for i := range int(p.NumTileColumnsMinus1) {
				p.ColumnWidthMinus1[i] = uint16(r.uev("column_width_minus1", maxSide/8))
			}
			for i := range int(p.NumTileRowsMinus1) {
				p.RowHeightMinus1[i] = uint16(r.uev("row_height_minus1", maxSide/8))
			}
		}
		p.LoopFilterAcrossTilesEnabledFlag = r.flag()
	}
	p.PPSLoopFilterAcrossSlicesEnabledFlag = r.flag()
	if p.DeblockingFilterControlPresentFlag = r.flag(); p.DeblockingFilterControlPresentFlag {
		p.DeblockingFilterOverrideEnabledFlag = r.flag()
		if p.PPSDeblockingFilterDisabledFlag = r.flag(); !p.PPSDeblockingFilterDisabledFlag {
			p.PPSBetaOffsetDiv2 = int8(r.sev("pps_beta_offset_div2", -6, 6))
			p.PPSTcOffsetDiv2 = int8(r.sev("pps_tc_offset_div2", -6, 6))
		}
	}
	if p.PPSScalingListDataPresentFlag = r.flag(); p.PPSScalingListDataPresentFlag {
		p.ScalingLists = r.scalingListData()
	}
	p.ListsModificationPresentFlag = r.flag()
	p.Log2ParallelMergeLevelMinus2 = uint8(r.uev("log2_parallel_merge_level_minus2", 4))
	p.SliceSegmentHeaderExtensionPresentFlag = r.flag()
	if p.PPSExtensionPresentFlag = r.flag(); p.PPSExtensionPresentFlag {
		p.PPSRangeExtensionFlag = r.flag()
		p.PPSMultilayerExtensionFlag = r.flag()
		p.PPS3DExtensionFlag = r.flag()
		p.PPSSCCExtensionFlag = r.flag()
		p.PPSExtension4Bits = uint8(r.u(4))
	}
	if p.PPSRangeExtensionFlag {
		if p.TransformSkipEnabledFlag {
			p.Log2MaxTransformSkipBlockSizeMinus2 = uint8(r.uev("log2_max_transform_skip_block_size_minus2", 3))
		}
		p.CrossComponentPredictionEnabledFlag = r.flag()
		if p.ChromaQpOffsetListEnabledFlag = r.flag(); p.ChromaQpOffsetListEnabledFlag {
			p.DiffCuChromaQpOffsetDepth = uint8(r.uev("diff_cu_chroma_qp_offset_depth", 3))
			p.ChromaQpOffsetListLenMinus1 = uint8(r.uev("chroma_qp_offset_list_len_minus1", 5))
			for i := range int(p.ChromaQpOffsetListLenMinus1) + 1 {
				p.CbQpOffsetList[i] = int8(r.sev("cb_qp_offset_list", -12, 12))
				p.CrQpOffsetList[i] = int8(r.sev("cr_qp_offset_list", -12, 12))
			}
		}
		p.Log2SaoOffsetScaleLuma = uint8(r.uev("log2_sao_offset_scale_luma", 6))
		p.Log2SaoOffsetScaleChroma = uint8(r.uev("log2_sao_offset_scale_chroma", 6))
	}
	if p.PPSMultilayerExtensionFlag || p.PPS3DExtensionFlag {
		// For layers above the base, which are not decoded: what follows
		// cannot be found without reading them.
		if p.PPSSCCExtensionFlag {
			r.fail("a PPS with layer and screen content extensions")
		}
		return
	}
	if p.PPSSCCExtensionFlag {
		r.ppsSCC(p)
	}
}

func (r *reader) ppsSCC(p *PPS) {
	p.PPSCurrPicRefEnabledFlag = r.flag()
	if p.ResidualAdaptiveColourTransformEnabledFlag = r.flag(); p.ResidualAdaptiveColourTransformEnabledFlag {
		p.PPSSliceActQpOffsetsPresentFlag = r.flag()
		p.PPSActYQpOffsetPlus5 = int8(r.sev("pps_act_y_qp_offset_plus5", -7, 17))
		p.PPSActCbQpOffsetPlus5 = int8(r.sev("pps_act_cb_qp_offset_plus5", -7, 17))
		p.PPSActCrQpOffsetPlus3 = int8(r.sev("pps_act_cr_qp_offset_plus3", -9, 15))
	}
	if p.PPSPalettePredictorInitializersPresentFlag = r.flag(); !p.PPSPalettePredictorInitializersPresentFlag {
		return
	}
	p.PPSNumPalettePredictorInitializers = uint8(r.uev("pps_num_palette_predictor_initializers", PaletteSize))
	if p.PPSNumPalettePredictorInitializers == 0 {
		return
	}
	p.MonochromePaletteFlag = r.flag()
	p.LumaBitDepthEntryMinus8 = uint8(r.uev("luma_bit_depth_entry_minus8", 8))
	comps := 1
	if !p.MonochromePaletteFlag {
		p.ChromaBitDepthEntryMinus8 = uint8(r.uev("chroma_bit_depth_entry_minus8", 8))
		comps = 3
	}
	e := new([3][PaletteSize]uint16)
	for c := range comps {
		n := int(p.LumaBitDepthEntryMinus8) + 8
		if c > 0 {
			n = int(p.ChromaBitDepthEntryMinus8) + 8
		}
		for i := range int(p.PPSNumPalettePredictorInitializers) {
			e[c][i] = uint16(r.u(n))
		}
	}
	p.PredictorPaletteEntries = e
}
