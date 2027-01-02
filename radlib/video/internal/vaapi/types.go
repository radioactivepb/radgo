//go:build linux && (amd64 || arm64)

package vaapi

import "git.radon.win/radon/radgo/internal/chelper"

// The structs of libva's headers. Unions of bit fields are numbers here, made
// with bits. TestLayout compares all of them with the headers.

type ptr = chelper.Ptr

// bits packs bit fields as C does on all systems with a driver: the first is at
// the lowest bit.
type bits struct {
	v  uint32
	at int
}

func (b *bits) flag(set ...bool) *bits {
	for _, s := range set {
		if s {
			b.v |= 1 << b.at
		}
		b.at++
	}
	return b
}

// num adds a field of width bits.
func (b *bits) num(v uint32, width int) *bits {
	b.v |= v & (1<<width - 1) << b.at
	b.at += width
	return b
}

type configAttrib struct{ Type, Value uint32 }

type surfaceAttrib struct {
	Type, Flags uint32
	Value       genericValue
}

// genericValue is VAGenericValue, whose union has an int32 or a pointer.
type genericValue struct {
	Type  uint32
	Value uint64
}

type imageFormat struct {
	Fourcc, ByteOrder, BitsPerPixel, Depth uint32
	RedMask, GreenMask, BlueMask           uint32
	AlphaMask                              uint32
	VaReserved                             [4]uint32
}

type imageInfo struct {
	ImageId           uint32
	Format            imageFormat
	Buf               uint32
	Width, Height     uint16
	DataSize          uint32
	NumPlanes         uint32
	Pitches, Offsets  [3]uint32
	NumPaletteEntries int32
	EntryBytes        int32
	ComponentOrder    [4]int8
	VaReserved        [4]uint32
}

type primeObject struct {
	Fd                int32
	Size              uint32
	DrmFormatModifier uint64
}

type primeLayer struct {
	DrmFormat, NumPlanes       uint32
	ObjectIndex, Offset, Pitch [4]uint32
}

type primeDescriptor struct {
	Fourcc, Width, Height uint32
	NumObjects            uint32
	Objects               [4]primeObject
	NumLayers             uint32
	Layers                [4]primeLayer
}

type pictureH264 struct {
	PictureId                             uint32
	FrameIdx                              uint32
	Flags                                 uint32
	TopFieldOrderCnt, BottomFieldOrderCnt int32
	VaReserved                            [4]uint32
}

type pictureParameterBufferH264 struct {
	CurrPic                                                pictureH264
	ReferenceFrames                                        [16]pictureH264
	PictureWidthInMbsMinus1, PictureHeightInMbsMinus1      uint16
	BitDepthLumaMinus8, BitDepthChromaMinus8, NumRefFrames uint8
	SeqFields                                              uint32
	NumSliceGroupsMinus1, SliceGroupMapType                uint8
	SliceGroupChangeRateMinus1                             uint16
	PicInitQpMinus26, PicInitQsMinus26                     int8
	ChromaQpIndexOffset, SecondChromaQpIndexOffset         int8
	PicFields                                              uint32
	FrameNum                                               uint16
	VaReserved                                             [8]uint32
}

type iqMatrixBufferH264 struct {
	ScalingList4x4 [6][16]uint8
	ScalingList8x8 [2][64]uint8
	VaReserved     [4]uint32
}

// slicePart is what every slice parameter buffer begins with.
type slicePart struct{ SliceDataSize, SliceDataOffset, SliceDataFlag uint32 }

type sliceParameterBufferH264 struct {
	slicePart
	SliceDataBitOffset, FirstMbInSlice               uint16
	SliceType, DirectSpatialMvPredFlag               uint8
	NumRefIdxL0ActiveMinus1, NumRefIdxL1ActiveMinus1 uint8
	CabacInitIdc                                     uint8
	SliceQpDelta                                     int8
	DisableDeblockingFilterIdc                       uint8
	SliceAlphaC0OffsetDiv2, SliceBetaOffsetDiv2      int8
	RefPicList0, RefPicList1                         [32]pictureH264
	LumaLog2WeightDenom, ChromaLog2WeightDenom       uint8
	LumaWeightL0Flag                                 uint8
	LumaWeightL0, LumaOffsetL0                       [32]int16
	ChromaWeightL0Flag                               uint8
	ChromaWeightL0, ChromaOffsetL0                   [32][2]int16
	LumaWeightL1Flag                                 uint8
	LumaWeightL1, LumaOffsetL1                       [32]int16
	ChromaWeightL1Flag                               uint8
	ChromaWeightL1, ChromaOffsetL1                   [32][2]int16
	VaReserved                                       [4]uint32
}

type pictureHEVC struct {
	PictureId   uint32
	PicOrderCnt int32
	Flags       uint32
	VaReserved  [4]uint32
}

type pictureParameterBufferHEVC struct {
	CurrPic                                                    pictureHEVC
	ReferenceFrames                                            [15]pictureHEVC
	PicWidthInLumaSamples, PicHeightInLumaSamples              uint16
	PicFields                                                  uint32
	SpsMaxDecPicBufferingMinus1                                uint8
	BitDepthLumaMinus8, BitDepthChromaMinus8                   uint8
	PcmSampleBitDepthLumaMinus1, PcmSampleBitDepthChromaMinus1 uint8
	Log2MinLumaCodingBlockSizeMinus3                           uint8
	Log2DiffMaxMinLumaCodingBlockSize                          uint8
	Log2MinTransformBlockSizeMinus2                            uint8
	Log2DiffMaxMinTransformBlockSize                           uint8
	Log2MinPcmLumaCodingBlockSizeMinus3                        uint8
	Log2DiffMaxMinPcmLumaCodingBlockSize                       uint8
	MaxTransformHierarchyDepthIntra                            uint8
	MaxTransformHierarchyDepthInter                            uint8
	InitQpMinus26                                              int8
	DiffCuQpDeltaDepth                                         uint8
	PpsCbQpOffset, PpsCrQpOffset                               int8
	Log2ParallelMergeLevelMinus2                               uint8
	NumTileColumnsMinus1, NumTileRowsMinus1                    uint8
	ColumnWidthMinus1                                          [19]uint16
	RowHeightMinus1                                            [21]uint16
	SliceParsingFields                                         uint32
	Log2MaxPicOrderCntLsbMinus4                                uint8
	NumShortTermRefPicSets, NumLongTermRefPicSps               uint8
	NumRefIdxL0DefaultActiveMinus1                             uint8
	NumRefIdxL1DefaultActiveMinus1                             uint8
	PpsBetaOffsetDiv2, PpsTcOffsetDiv2                         int8
	NumExtraSliceHeaderBits                                    uint8
	StRpsBits                                                  uint32
	VaReserved                                                 [8]uint32
}

type iqMatrixBufferHEVC struct {
	ScalingList4x4     [6][16]uint8
	ScalingList8x8     [6][64]uint8
	ScalingList16x16   [6][64]uint8
	ScalingList32x32   [2][64]uint8
	ScalingListDC16x16 [6]uint8
	ScalingListDC32x32 [2]uint8
	VaReserved         [4]uint32
}

type sliceParameterBufferHEVC struct {
	slicePart
	SliceDataByteOffset, SliceSegmentAddress         uint32
	RefPicList                                       [2][15]uint8
	LongSliceFlags                                   uint32
	CollocatedRefIdx                                 uint8
	NumRefIdxL0ActiveMinus1, NumRefIdxL1ActiveMinus1 uint8
	SliceQpDelta, SliceCbQpOffset, SliceCrQpOffset   int8
	SliceBetaOffsetDiv2, SliceTcOffsetDiv2           int8
	LumaLog2WeightDenom                              uint8
	DeltaChromaLog2WeightDenom                       int8
	DeltaLumaWeightL0, LumaOffsetL0                  [15]int8
	DeltaChromaWeightL0, ChromaOffsetL0              [15][2]int8
	DeltaLumaWeightL1, LumaOffsetL1                  [15]int8
	DeltaChromaWeightL1, ChromaOffsetL1              [15][2]int8
	FiveMinusMaxNumMergeCand                         uint8
	NumEntryPointOffsets, EntryOffsetToSubsetArray   uint16
	SliceDataNumEmuPrevnBytes                        uint16
	VaReserved                                       [2]uint32
}

type decPictureParameterBufferVP9 struct {
	FrameWidth, FrameHeight       uint16
	ReferenceFrames               [8]uint32
	PicFields                     uint32
	FilterLevel, SharpnessLevel   uint8
	Log2TileRows, Log2TileColumns uint8
	FrameHeaderLengthInBytes      uint8
	FirstPartitionSize            uint16
	MbSegmentTreeProbs            [7]uint8
	SegmentPredProbs              [3]uint8
	Profile, BitDepth             uint8
	VaReserved                    [8]uint32
}

type segmentParameterVP9 struct {
	SegmentFlags                           uint16
	FilterLevel                            [4][2]uint8
	LumaAcQuantScale, LumaDcQuantScale     int16
	ChromaAcQuantScale, ChromaDcQuantScale int16
	VaReserved                             [4]uint32
}

type sliceParameterBufferVP9 struct {
	slicePart
	SegParam   [8]segmentParameterVP9
	VaReserved [4]uint32
}

type segmentationStructAV1 struct {
	SegmentInfoFields uint32
	FeatureData       [8][8]int16
	FeatureMask       [8]uint8
	VaReserved        [4]uint32
}

type filmGrainStructAV1 struct {
	FilmGrainInfoFields        uint32
	GrainSeed                  uint16
	NumYPoints                 uint8
	PointYValue, PointYScaling [14]uint8
	NumCbPoints                uint8
	PointCbValue               [10]uint8
	PointCbScaling             [10]uint8
	NumCrPoints                uint8
	PointCrValue               [10]uint8
	PointCrScaling             [10]uint8
	ArCoeffsY                  [24]int8
	ArCoeffsCb, ArCoeffsCr     [25]int8
	CbMult, CbLumaMult         uint8
	CbOffset                   uint16
	CrMult, CrLumaMult         uint8
	CrOffset                   uint16
	VaReserved                 [4]uint32
}

type warpedMotionParamsAV1 struct {
	Wmtype     uint32
	Wmmat      [8]int32
	Invalid    uint8
	VaReserved [4]uint32
}

type decPictureParameterBufferAV1 struct {
	Profile, OrderHintBitsMinus1, BitDepthIdx, MatrixCoefficients uint8
	SeqInfoFields                                                 uint32
	CurrentFrame, CurrentDisplayPicture                           uint32
	AnchorFramesNum                                               uint8
	AnchorFramesList                                              ptr
	FrameWidthMinus1, FrameHeightMinus1                           uint16
	OutputFrameWidthInTilesMinus1, OutputFrameHeightInTilesMinus1 uint16
	RefFrameMap                                                   [8]uint32
	RefFrameIdx                                                   [7]uint8
	PrimaryRefFrame, OrderHint                                    uint8
	SegInfo                                                       segmentationStructAV1
	FilmGrainInfo                                                 filmGrainStructAV1
	TileCols, TileRows                                            uint8
	WidthInSbsMinus1, HeightInSbsMinus1                           [63]uint16
	TileCountMinus1, ContextUpdateTileId                          uint16
	PicInfoFields                                                 uint32
	SuperresScaleDenominator, InterpFilter                        uint8
	FilterLevel                                                   [2]uint8
	FilterLevelU, FilterLevelV, LoopFilterInfoFields              uint8
	RefDeltas                                                     [8]int8
	ModeDeltas                                                    [2]int8
	BaseQindex                                                    uint8
	YDcDeltaQ, UDcDeltaQ, UAcDeltaQ, VDcDeltaQ, VAcDeltaQ         int8
	QmatrixFields                                                 uint16
	ModeControlFields                                             uint32
	CdefDampingMinus3, CdefBits                                   uint8
	CdefYStrengths, CdefUvStrengths                               [8]uint8
	LoopRestorationFields                                         uint16
	Wm                                                            [7]warpedMotionParamsAV1
	VaReserved                                                    [8]uint32
}

type sliceParameterBufferAV1 struct {
	slicePart
	TileRow, TileColumn uint16
	TgStart, TgEnd      uint16
	AnchorFrameIdx      uint8
	TileIdxInTileList   uint16
	VaReserved          [4]uint32
}
