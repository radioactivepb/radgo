//go:build linux && (amd64 || arm64)

package vkvideo

// What Vulkan is told of AV1: the structs of VK_KHR_video_decode_av1 and of the
// Video Std headers.
type (
	videoDecodeAV1ProfileInfo struct {
		SType            uint32
		PNext            ptr
		StdProfile       uint32
		FilmGrainSupport uint32
	}
	videoDecodeAV1Capabilities struct {
		SType    uint32
		PNext    ptr
		MaxLevel uint32
	}
	videoDecodeAV1SessionParametersCreateInfo struct {
		SType              uint32
		PNext              ptr
		PStdSequenceHeader ptr
	}
	videoDecodeAV1PictureInfo struct {
		SType                    uint32
		PNext                    ptr
		PStdPictureInfo          ptr
		ReferenceNameSlotIndices [7]int32
		FrameHeaderOffset        uint32
		TileCount                uint32
		PTileOffsets             ptr
		PTileSizes               ptr
	}
	videoDecodeAV1DpbSlotInfo struct {
		SType             uint32
		PNext             ptr
		PStdReferenceInfo ptr
	}
	stdAV1SequenceHeader struct {
		Flags                         uint32
		SeqProfile                    uint32
		FrameWidthBitsMinus1          uint8
		FrameHeightBitsMinus1         uint8
		MaxFrameWidthMinus1           uint16
		MaxFrameHeightMinus1          uint16
		DeltaFrameIdLengthMinus2      uint8
		AdditionalFrameIdLengthMinus1 uint8
		OrderHintBitsMinus1           uint8
		SeqForceIntegerMv             uint8
		SeqForceScreenContentTools    uint8
		_                             [5]uint8
		PColorConfig                  ptr
		PTimingInfo                   ptr
	}
	stdAV1ColorConfig struct {
		Flags                   uint32
		BitDepth                uint8
		SubsamplingX            uint8
		SubsamplingY            uint8
		_                       uint8
		ColorPrimaries          uint32
		TransferCharacteristics uint32
		MatrixCoefficients      uint32
		ChromaSamplePosition    uint32
	}
	stdDecodeAV1PictureInfo struct {
		Flags               uint32
		FrameType           uint32
		CurrentFrameId      uint32
		OrderHint           uint8
		PrimaryRefFrame     uint8
		RefreshFrameFlags   uint8
		_                   uint8
		InterpolationFilter uint32
		TxMode              uint32
		DeltaQRes           uint8
		DeltaLfRes          uint8
		SkipModeFrame       [2]uint8
		CodedDenom          uint8
		_                   [3]uint8
		OrderHints          [8]uint8
		ExpectedFrameId     [8]uint32
		PTileInfo           ptr
		PQuantization       ptr
		PSegmentation       ptr
		PLoopFilter         ptr
		PCDEF               ptr
		PLoopRestoration    ptr
		PGlobalMotion       ptr
		PFilmGrain          ptr
	}
	stdDecodeAV1ReferenceInfo struct {
		Flags            uint32
		FrameType        uint8
		RefFrameSignBias uint8
		OrderHint        uint8
		SavedOrderHints  [8]uint8
	}
	stdAV1TileInfo struct {
		Flags               uint32
		TileCols            uint8
		TileRows            uint8
		ContextUpdateTileId uint16
		TileSizeBytesMinus1 uint8
		_                   [7]uint8
		PMiColStarts        ptr
		PMiRowStarts        ptr
		PWidthInSbsMinus1   ptr
		PHeightInSbsMinus1  ptr
	}
	stdAV1Quantization struct {
		Flags     uint32
		BaseQIdx  uint8
		DeltaQYDc int8
		DeltaQUDc int8
		DeltaQUAc int8
		DeltaQVDc int8
		DeltaQVAc int8
		QmY       uint8
		QmU       uint8
		QmV       uint8
	}
	stdAV1Segmentation struct {
		FeatureEnabled [8]uint8
		FeatureData    [8][8]int16
	}
	stdAV1LoopFilter struct {
		Flags                uint32
		LoopFilterLevel      [4]uint8
		LoopFilterSharpness  uint8
		UpdateRefDelta       uint8
		LoopFilterRefDeltas  [8]int8
		UpdateModeDelta      uint8
		LoopFilterModeDeltas [2]int8
	}
	stdAV1CDEF struct {
		CdefDampingMinus3 uint8
		CdefBits          uint8
		CdefYPriStrength  [8]uint8
		CdefYSecStrength  [8]uint8
		CdefUvPriStrength [8]uint8
		CdefUvSecStrength [8]uint8
	}
	stdAV1LoopRestoration struct {
		FrameRestorationType [3]uint32
		LoopRestorationSize  [3]uint16
	}
	stdAV1GlobalMotion struct {
		GmType   [8]uint8
		GmParams [8][6]int32
	}
	stdAV1FilmGrain struct {
		Flags                 uint32
		GrainScalingMinus8    uint8
		ArCoeffLag            uint8
		ArCoeffShiftMinus6    uint8
		GrainScaleShift       uint8
		GrainSeed             uint16
		FilmGrainParamsRefIdx uint8
		NumYPoints            uint8
		PointYValue           [14]uint8
		PointYScaling         [14]uint8
		NumCbPoints           uint8
		PointCbValue          [10]uint8
		PointCbScaling        [10]uint8
		NumCrPoints           uint8
		PointCrValue          [10]uint8
		PointCrScaling        [10]uint8
		ArCoeffsYPlus128      [24]int8
		ArCoeffsCbPlus128     [25]int8
		ArCoeffsCrPlus128     [25]int8
		CbMult                uint8
		CbLumaMult            uint8
		CbOffset              uint16
		CrMult                uint8
		CrLumaMult            uint8
		CrOffset              uint16
	}
)
