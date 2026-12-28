//go:build linux && (amd64 || arm64)

package vkvideo

// What Vulkan is told of H.264: the structs of VK_KHR_video_decode_h264 and of the
// Video Std headers.
type (
	videoDecodeH264ProfileInfo struct {
		SType         uint32
		PNext         ptr
		StdProfileIdc uint32
		PictureLayout uint32
	}
	videoDecodeH264Capabilities struct {
		SType                  uint32
		PNext                  ptr
		MaxLevelIdc            uint32
		FieldOffsetGranularity offset2D
	}
	videoDecodeH264SessionParametersAddInfo struct {
		SType       uint32
		PNext       ptr
		StdSPSCount uint32
		PStdSPSs    ptr
		StdPPSCount uint32
		PStdPPSs    ptr
	}
	videoDecodeH264SessionParametersCreateInfo struct {
		SType              uint32
		PNext              ptr
		MaxStdSPSCount     uint32
		MaxStdPPSCount     uint32
		PParametersAddInfo ptr
	}
	videoDecodeH264PictureInfo struct {
		SType           uint32
		PNext           ptr
		PStdPictureInfo ptr
		SliceCount      uint32
		PSliceOffsets   ptr
	}
	videoDecodeH264DpbSlotInfo struct {
		SType             uint32
		PNext             ptr
		PStdReferenceInfo ptr
	}
	stdH264SequenceParameterSet struct {
		Flags                          uint32
		ProfileIdc                     uint32
		LevelIdc                       uint32
		ChromaFormatIdc                uint32
		SeqParameterSetId              uint8
		BitDepthLumaMinus8             uint8
		BitDepthChromaMinus8           uint8
		Log2MaxFrameNumMinus4          uint8
		PicOrderCntType                uint32
		OffsetForNonRefPic             int32
		OffsetForTopToBottomField      int32
		Log2MaxPicOrderCntLsbMinus4    uint8
		NumRefFramesInPicOrderCntCycle uint8
		MaxNumRefFrames                uint8
		_                              uint8
		PicWidthInMbsMinus1            uint32
		PicHeightInMapUnitsMinus1      uint32
		FrameCropLeftOffset            uint32
		FrameCropRightOffset           uint32
		FrameCropTopOffset             uint32
		FrameCropBottomOffset          uint32
		_                              uint32
		POffsetForRefFrame             ptr
		PScalingLists                  ptr
		PSequenceParameterSetVui       ptr
	}
	stdH264PictureParameterSet struct {
		Flags                          uint32
		SeqParameterSetId              uint8
		PicParameterSetId              uint8
		NumRefIdxL0DefaultActiveMinus1 uint8
		NumRefIdxL1DefaultActiveMinus1 uint8
		WeightedBipredIdc              uint32
		PicInitQpMinus26               int8
		PicInitQsMinus26               int8
		ChromaQpIndexOffset            int8
		SecondChromaQpIndexOffset      int8
		PScalingLists                  ptr
	}
	stdDecodeH264PictureInfo struct {
		Flags             uint32
		SeqParameterSetId uint8
		PicParameterSetId uint8
		_                 uint8
		_                 uint8
		FrameNum          uint16
		IdrPicId          uint16
		PicOrderCnt       [2]int32
	}
	stdDecodeH264ReferenceInfo struct {
		Flags       uint32
		FrameNum    uint16
		_           uint16
		PicOrderCnt [2]int32
	}
	stdH264ScalingLists struct {
		ScalingListPresentMask      uint16
		UseDefaultScalingMatrixMask uint16
		ScalingList4x4              [6][16]uint8
		ScalingList8x8              [6][64]uint8
	}
	stdH264SequenceParameterSetVui struct {
		Flags                          uint32
		AspectRatioIdc                 uint32
		SarWidth                       uint16
		SarHeight                      uint16
		VideoFormat                    uint8
		ColourPrimaries                uint8
		TransferCharacteristics        uint8
		MatrixCoefficients             uint8
		NumUnitsInTick                 uint32
		TimeScale                      uint32
		MaxNumReorderFrames            uint8
		MaxDecFrameBuffering           uint8
		ChromaSampleLocTypeTopField    uint8
		ChromaSampleLocTypeBottomField uint8
		_                              uint32
		PHrdParameters                 ptr
	}
)
