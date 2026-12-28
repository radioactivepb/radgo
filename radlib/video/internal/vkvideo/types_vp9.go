//go:build linux && (amd64 || arm64)

package vkvideo

// What Vulkan is told of VP9: the structs of VK_KHR_video_decode_vp9 and of the
// Video Std headers.
type (
	videoDecodeVP9ProfileInfo struct {
		SType      uint32
		PNext      ptr
		StdProfile uint32
	}
	videoDecodeVP9Capabilities struct {
		SType    uint32
		PNext    ptr
		MaxLevel uint32
	}
	videoDecodeVP9PictureInfo struct {
		SType                    uint32
		PNext                    ptr
		PStdPictureInfo          ptr
		ReferenceNameSlotIndices [3]int32
		UncompressedHeaderOffset uint32
		CompressedHeaderOffset   uint32
		TilesOffset              uint32
	}
	stdDecodeVP9PictureInfo struct {
		Flags                uint32
		Profile              uint32
		FrameType            uint32
		FrameContextIdx      uint8
		ResetFrameContext    uint8
		RefreshFrameFlags    uint8
		RefFrameSignBiasMask uint8
		InterpolationFilter  uint32
		BaseQIdx             uint8
		DeltaQYDc            int8
		DeltaQUvDc           int8
		DeltaQUvAc           int8
		TileColsLog2         uint8
		TileRowsLog2         uint8
		_                    [3]uint16
		PColorConfig         ptr
		PLoopFilter          ptr
		PSegmentation        ptr
	}
	stdVP9ColorConfig struct {
		Flags        uint32
		BitDepth     uint8
		SubsamplingX uint8
		SubsamplingY uint8
		_            uint8
		ColorSpace   uint32
	}
	stdVP9LoopFilter struct {
		Flags                uint32
		LoopFilterLevel      uint8
		LoopFilterSharpness  uint8
		UpdateRefDelta       uint8
		LoopFilterRefDeltas  [4]int8
		UpdateModeDelta      uint8
		LoopFilterModeDeltas [2]int8
	}
	stdVP9Segmentation struct {
		Flags                 uint32
		SegmentationTreeProbs [7]uint8
		SegmentationPredProb  [3]uint8
		FeatureEnabled        [8]uint8
		FeatureData           [8][4]int16
	}
)
