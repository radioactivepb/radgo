//go:build linux && (amd64 || arm64)

package vkvideo

// What Vulkan is told of H.265: the structs of VK_KHR_video_decode_h265 and of the
// Video Std headers.
type (
	videoDecodeH265ProfileInfo struct {
		SType         uint32
		PNext         ptr
		StdProfileIdc uint32
	}
	videoDecodeH265Capabilities struct {
		SType       uint32
		PNext       ptr
		MaxLevelIdc uint32
	}
	videoDecodeH265SessionParametersAddInfo struct {
		SType       uint32
		PNext       ptr
		StdVPSCount uint32
		PStdVPSs    ptr
		StdSPSCount uint32
		PStdSPSs    ptr
		StdPPSCount uint32
		PStdPPSs    ptr
	}
	videoDecodeH265SessionParametersCreateInfo struct {
		SType              uint32
		PNext              ptr
		MaxStdVPSCount     uint32
		MaxStdSPSCount     uint32
		MaxStdPPSCount     uint32
		PParametersAddInfo ptr
	}
	videoDecodeH265PictureInfo struct {
		SType                uint32
		PNext                ptr
		PStdPictureInfo      ptr
		SliceSegmentCount    uint32
		PSliceSegmentOffsets ptr
	}
	videoDecodeH265DpbSlotInfo struct {
		SType             uint32
		PNext             ptr
		PStdReferenceInfo ptr
	}
	stdH265VideoParameterSet struct {
		Flags                       uint32
		VpsVideoParameterSetId      uint8
		VpsMaxSubLayersMinus1       uint8
		_                           uint8
		_                           uint8
		VpsNumUnitsInTick           uint32
		VpsTimeScale                uint32
		VpsNumTicksPocDiffOneMinus1 uint32
		_                           uint32
		PDecPicBufMgr               ptr
		PHrdParameters              ptr
		PProfileTierLevel           ptr
	}
	stdH265SequenceParameterSet struct {
		Flags                                    uint32
		ChromaFormatIdc                          uint32
		PicWidthInLumaSamples                    uint32
		PicHeightInLumaSamples                   uint32
		SpsVideoParameterSetId                   uint8
		SpsMaxSubLayersMinus1                    uint8
		SpsSeqParameterSetId                     uint8
		BitDepthLumaMinus8                       uint8
		BitDepthChromaMinus8                     uint8
		Log2MaxPicOrderCntLsbMinus4              uint8
		Log2MinLumaCodingBlockSizeMinus3         uint8
		Log2DiffMaxMinLumaCodingBlockSize        uint8
		Log2MinLumaTransformBlockSizeMinus2      uint8
		Log2DiffMaxMinLumaTransformBlockSize     uint8
		MaxTransformHierarchyDepthInter          uint8
		MaxTransformHierarchyDepthIntra          uint8
		NumShortTermRefPicSets                   uint8
		NumLongTermRefPicsSps                    uint8
		PcmSampleBitDepthLumaMinus1              uint8
		PcmSampleBitDepthChromaMinus1            uint8
		Log2MinPcmLumaCodingBlockSizeMinus3      uint8
		Log2DiffMaxMinPcmLumaCodingBlockSize     uint8
		_                                        uint8
		_                                        uint8
		PaletteMaxSize                           uint8
		DeltaPaletteMaxPredictorSize             uint8
		MotionVectorResolutionControlIdc         uint8
		SpsNumPalettePredictorInitializersMinus1 uint8
		ConfWinLeftOffset                        uint32
		ConfWinRightOffset                       uint32
		ConfWinTopOffset                         uint32
		ConfWinBottomOffset                      uint32
		PProfileTierLevel                        ptr
		PDecPicBufMgr                            ptr
		PScalingLists                            ptr
		PShortTermRefPicSet                      ptr
		PLongTermRefPicsSps                      ptr
		PSequenceParameterSetVui                 ptr
		PPredictorPaletteEntries                 ptr
	}
	stdH265PictureParameterSet struct {
		Flags                               uint32
		PpsPicParameterSetId                uint8
		PpsSeqParameterSetId                uint8
		SpsVideoParameterSetId              uint8
		NumExtraSliceHeaderBits             uint8
		NumRefIdxL0DefaultActiveMinus1      uint8
		NumRefIdxL1DefaultActiveMinus1      uint8
		InitQpMinus26                       int8
		DiffCuQpDeltaDepth                  uint8
		PpsCbQpOffset                       int8
		PpsCrQpOffset                       int8
		PpsBetaOffsetDiv2                   int8
		PpsTcOffsetDiv2                     int8
		Log2ParallelMergeLevelMinus2        uint8
		Log2MaxTransformSkipBlockSizeMinus2 uint8
		DiffCuChromaQpOffsetDepth           uint8
		ChromaQpOffsetListLenMinus1         uint8
		CbQpOffsetList                      [6]int8
		CrQpOffsetList                      [6]int8
		Log2SaoOffsetScaleLuma              uint8
		Log2SaoOffsetScaleChroma            uint8
		PpsActYQpOffsetPlus5                int8
		PpsActCbQpOffsetPlus5               int8
		PpsActCrQpOffsetPlus3               int8
		PpsNumPalettePredictorInitializers  uint8
		LumaBitDepthEntryMinus8             uint8
		ChromaBitDepthEntryMinus8           uint8
		NumTileColumnsMinus1                uint8
		NumTileRowsMinus1                   uint8
		_                                   uint8
		_                                   uint8
		ColumnWidthMinus1                   [19]uint16
		RowHeightMinus1                     [21]uint16
		_                                   uint32
		PScalingLists                       ptr
		PPredictorPaletteEntries            ptr
	}
	stdDecodeH265PictureInfo struct {
		Flags                        uint32
		SpsVideoParameterSetId       uint8
		PpsSeqParameterSetId         uint8
		PpsPicParameterSetId         uint8
		NumDeltaPocsOfRefRpsIdx      uint8
		PicOrderCntVal               int32
		NumBitsForSTRefPicSetInSlice uint16
		_                            uint16
		RefPicSetStCurrBefore        [8]uint8
		RefPicSetStCurrAfter         [8]uint8
		RefPicSetLtCurr              [8]uint8
	}
	stdDecodeH265ReferenceInfo struct {
		Flags          uint32
		PicOrderCntVal int32
	}
	stdH265ScalingLists struct {
		ScalingList4x4         [6][16]uint8
		ScalingList8x8         [6][64]uint8
		ScalingList16x16       [6][64]uint8
		ScalingList32x32       [2][64]uint8
		ScalingListDCCoef16x16 [6]uint8
		ScalingListDCCoef32x32 [2]uint8
	}
	stdH265DecPicBufMgr struct {
		MaxLatencyIncreasePlus1  [7]uint32
		MaxDecPicBufferingMinus1 [7]uint8
		MaxNumReorderPics        [7]uint8
	}
	stdH265ProfileTierLevel struct {
		Flags             uint32
		GeneralProfileIdc uint32
		GeneralLevelIdc   uint32
	}
	stdH265ShortTermRefPicSet struct {
		Flags               uint32
		DeltaIdxMinus1      uint32
		UseDeltaFlag        uint16
		AbsDeltaRpsMinus1   uint16
		UsedByCurrPicFlag   uint16
		UsedByCurrPicS0Flag uint16
		UsedByCurrPicS1Flag uint16
		_                   uint16
		_                   uint8
		_                   uint8
		NumNegativePics     uint8
		NumPositivePics     uint8
		DeltaPocS0Minus1    [16]uint16
		DeltaPocS1Minus1    [16]uint16
	}
	stdH265LongTermRefPicsSps struct {
		UsedByCurrPicLtSpsFlag uint32
		LtRefPicPocLsbSps      [32]uint32
	}
	stdH265PredictorPaletteEntries struct {
		PredictorPaletteEntries [3][128]uint16
	}
)
