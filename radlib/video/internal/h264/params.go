package h264

import (
	"fmt"
	"math"
)

// SPS is a sequence parameter set. The fields have the names of the
// standard, 7.3.2.1.1.
type SPS struct {
	ProfileIdc uint8
	// Constraints has constraint_set0_flag in bit 0, and so on.
	Constraints uint8
	LevelIdc    uint8
	ID          uint8

	ChromaFormatIdc              uint8 // 0 is monochrome, 1 is 4:2:0
	SeparateColourPlane          bool
	BitDepthLuma, BitDepthChroma uint8
	QpprimeYZeroTransformBypass  bool
	ScalingMatrix                *ScalingLists // nil if not present
	Log2MaxFrameNum              uint8
	PicOrderCntType              uint8
	Log2MaxPicOrderCntLsb        uint8 // of type 0
	DeltaPicOrderAlwaysZero      bool  // of type 1, as the next three
	OffsetForNonRefPic           int32
	OffsetForTopToBottomField    int32
	OffsetForRefFrame            []int32
	MaxNumRefFrames              uint8
	GapsInFrameNumAllowed        bool
	PicWidthInMbs                uint32
	PicHeightInMapUnits          uint32
	FrameMbsOnly                 bool
	MbAdaptiveFrameField         bool
	Direct8x8Inference           bool
	FrameCropping                bool
	CropLeft, CropRight          uint32 // in the standard's units
	CropTop, CropBottom          uint32
	VUI                          *VUI // nil if not present
}

// VUI is the video usability information, E.1.1.
type VUI struct {
	AspectRatioInfoPresent     bool
	AspectRatioIdc             uint8
	SarWidth, SarHeight        uint16
	OverscanInfoPresent        bool
	OverscanAppropriate        bool
	VideoSignalTypePresent     bool
	VideoFormat                uint8
	VideoFullRange             bool
	ColourDescriptionPresent   bool
	ColourPrimaries            uint8
	TransferCharacteristics    uint8
	MatrixCoefficients         uint8
	ChromaLocInfoPresent       bool
	ChromaSampleLocTypeTop     uint8
	ChromaSampleLocTypeBottom  uint8
	TimingInfoPresent          bool
	NumUnitsInTick, TimeScale  uint32
	FixedFrameRate             bool
	NalHRD, VclHRD             *HRD // nil if not present
	LowDelayHRD                bool
	PicStructPresent           bool
	BitstreamRestriction       bool
	MotionVectorsOverPicBounds bool
	MaxBytesPerPicDenom        uint32
	MaxBitsPerMbDenom          uint32
	Log2MaxMvLengthHorizontal  uint32
	Log2MaxMvLengthVertical    uint32
	MaxNumReorderFrames        uint32
	MaxDecFrameBuffering       uint32
}

// HRD has the hypothetical reference decoder's parameters, E.1.2.
type HRD struct {
	BitRateScale, CpbSizeScale         uint8
	BitRateValueMinus1                 []uint32 // one for each of up to 32 buffers
	CpbSizeValueMinus1                 []uint32
	CbrFlag                            []bool
	InitialCpbRemovalDelayLengthMinus1 uint8
	CpbRemovalDelayLengthMinus1        uint8
	DpbOutputDelayLengthMinus1         uint8
	TimeOffsetLength                   uint8
}

// ScalingLists are the lists of a parameter set. The lists that it doesn't
// have are filled in by the standard's rules (table 7-2), so L4x4 and L8x8
// are what is used.
type ScalingLists struct {
	Present    uint16 // bit i: list i is in the stream; 0 to 5 are 4x4, 6 to 11 8x8
	UseDefault uint16 // bit i: the stream says that list i is the default
	L4x4       [6][16]uint8
	L8x8       [6][64]uint8
}

// PPS is a picture parameter set, 7.3.2.2.
type PPS struct {
	ID, SPSID                         uint8
	EntropyCodingMode                 bool
	BottomFieldPicOrderInFramePresent bool
	SliceGroups                       int // more than 1 can't be decoded, and then the rest is missing
	NumRefIdxL0Default                uint8
	NumRefIdxL1Default                uint8
	WeightedPred                      bool
	WeightedBipredIdc                 uint8
	PicInitQpMinus26                  int8
	PicInitQsMinus26                  int8
	ChromaQpIndexOffset               int8
	DeblockingFilterControlPresent    bool
	ConstrainedIntraPred              bool
	RedundantPicCntPresent            bool
	Transform8x8Mode                  bool
	ScalingMatrix                     *ScalingLists // nil if not present
	SecondChromaQpIndexOffset         int8
}

var (
	default4x4 = [2][16]uint8{
		{6, 13, 13, 20, 20, 20, 28, 28, 28, 28, 32, 32, 32, 37, 37, 42},
		{10, 14, 14, 20, 20, 20, 24, 24, 24, 24, 27, 27, 27, 30, 30, 34},
	}
	default8x8 = [2][64]uint8{
		{
			6, 10, 10, 13, 11, 13, 16, 16, 16, 16, 18, 18, 18, 18, 18, 23,
			23, 23, 23, 23, 23, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27,
			27, 27, 27, 27, 29, 29, 29, 29, 29, 29, 29, 31, 31, 31, 31, 31,
			31, 33, 33, 33, 33, 33, 36, 36, 36, 36, 38, 38, 38, 40, 40, 42,
		},
		{
			9, 13, 13, 15, 13, 15, 17, 17, 17, 17, 19, 19, 19, 19, 19, 21,
			21, 21, 21, 21, 21, 22, 22, 22, 22, 22, 22, 22, 24, 24, 24, 24,
			24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27, 27,
			27, 28, 28, 28, 28, 28, 30, 30, 30, 30, 32, 32, 32, 33, 33, 35,
		},
	}
)

func (r *bitReader) scalingList(l []uint8) (useDefault bool) {
	last, next := int32(8), int32(8)
	for j := range l {
		if next != 0 {
			next = (last + r.seIn(-128, 127) + 256) % 256
			useDefault = j == 0 && next == 0
			if useDefault {
				return true
			}
		}
		if next != 0 {
			last = next
		}
		l[j] = uint8(last)
	}
	return false
}

// scalingLists reads n lists. The first of a kind that is missing comes from
// base, or without one from the defaults; the others from the list of the same
// kind before.
func (r *bitReader) scalingLists(n int, base *ScalingLists) *ScalingLists {
	s := new(ScalingLists)
	for i := range 12 {
		present := i < n && r.flag()
		inter := i / 3
		if i >= 6 {
			inter = i & 1
		}
		if present {
			s.Present |= 1 << i
			var def bool
			if i < 6 {
				def = r.scalingList(s.L4x4[i][:])
			} else {
				def = r.scalingList(s.L8x8[i-6][:])
			}
			if !def {
				continue
			}
			s.UseDefault |= 1 << i
		}
		switch {
		case i < 6 && (present || i%3 == 0 && base == nil):
			s.L4x4[i] = default4x4[inter]
		case i < 6 && i%3 == 0:
			s.L4x4[i] = base.L4x4[i]
		case i < 6:
			s.L4x4[i] = s.L4x4[i-1]
		case present || i < 8 && base == nil:
			s.L8x8[i-6] = default8x8[inter]
		case i < 8:
			s.L8x8[i-6] = base.L8x8[i-6]
		default:
			s.L8x8[i-6] = s.L8x8[i-8]
		}
	}
	return s
}

// ParseSPS reads a NAL unit with a sequence parameter set, its header
// included.
func ParseSPS(nal []byte) (*SPS, error) {
	if len(nal) < 5 || nal[0]&31 != nalSPS {
		return nil, fmt.Errorf("%w: no sequence parameter set", ErrData)
	}
	r := bitReader{b: unescape(nil, nal[1:], math.MaxInt)}
	s := &SPS{ProfileIdc: uint8(r.u(8)), ChromaFormatIdc: 1, BitDepthLuma: 8, BitDepthChroma: 8}
	for i := range 8 {
		s.Constraints |= uint8(r.u(1)) << i
	}
	s.LevelIdc = uint8(r.u(8))
	s.ID = uint8(r.ueMax(31))
	switch s.ProfileIdc {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		if s.ChromaFormatIdc = uint8(r.ueMax(3)); s.ChromaFormatIdc == 3 {
			s.SeparateColourPlane = r.flag()
		}
		s.BitDepthLuma = 8 + uint8(r.ueMax(6))
		s.BitDepthChroma = 8 + uint8(r.ueMax(6))
		s.QpprimeYZeroTransformBypass = r.flag()
		if r.flag() {
			n := 8
			if s.ChromaFormatIdc == 3 {
				n = 12
			}
			s.ScalingMatrix = r.scalingLists(n, nil)
		}
	}
	s.Log2MaxFrameNum = 4 + uint8(r.ueMax(12))
	switch s.PicOrderCntType = uint8(r.ueMax(2)); s.PicOrderCntType {
	case 0:
		s.Log2MaxPicOrderCntLsb = 4 + uint8(r.ueMax(12))
	case 1:
		s.DeltaPicOrderAlwaysZero = r.flag()
		s.OffsetForNonRefPic = r.se()
		s.OffsetForTopToBottomField = r.se()
		s.OffsetForRefFrame = make([]int32, r.ueMax(255))
		for i := range s.OffsetForRefFrame {
			s.OffsetForRefFrame[i] = r.se()
		}
	}
	s.MaxNumRefFrames = uint8(r.ueMax(16))
	s.GapsInFrameNumAllowed = r.flag()
	s.PicWidthInMbs = r.ueMax(1<<12-1) + 1
	s.PicHeightInMapUnits = r.ueMax(1<<12-1) + 1
	if s.FrameMbsOnly = r.flag(); !s.FrameMbsOnly {
		s.MbAdaptiveFrameField = r.flag()
	}
	s.Direct8x8Inference = r.flag()
	if s.FrameCropping = r.flag(); s.FrameCropping {
		s.CropLeft, s.CropRight, s.CropTop, s.CropBottom = r.ue(), r.ue(), r.ue(), r.ue()
	}
	if r.bad {
		return nil, fmt.Errorf("%w: sequence parameter set", ErrData)
	}
	w, h := s.CodedSize()
	if x, y, cw, ch := s.Crop(); x < 0 || y < 0 || cw <= 0 || ch <= 0 || x+cw > w || y+ch > h {
		return nil, fmt.Errorf("%w: the sequence parameter set crops all of the picture", ErrData)
	}
	if r.flag() {
		// Some encoders write it wrongly. The picture doesn't depend on it.
		if v := r.vui(); !r.bad {
			s.VUI = v
		}
	}
	return s, nil
}

func (r *bitReader) vui() *VUI {
	v := new(VUI)
	if v.AspectRatioInfoPresent = r.flag(); v.AspectRatioInfoPresent {
		if v.AspectRatioIdc = uint8(r.u(8)); v.AspectRatioIdc == 255 {
			v.SarWidth, v.SarHeight = uint16(r.u(16)), uint16(r.u(16))
		}
	}
	if v.OverscanInfoPresent = r.flag(); v.OverscanInfoPresent {
		v.OverscanAppropriate = r.flag()
	}
	v.VideoFormat, v.ColourPrimaries, v.TransferCharacteristics, v.MatrixCoefficients = 5, 2, 2, 2
	if v.VideoSignalTypePresent = r.flag(); v.VideoSignalTypePresent {
		v.VideoFormat = uint8(r.u(3))
		v.VideoFullRange = r.flag()
		if v.ColourDescriptionPresent = r.flag(); v.ColourDescriptionPresent {
			v.ColourPrimaries, v.TransferCharacteristics, v.MatrixCoefficients = uint8(r.u(8)), uint8(r.u(8)), uint8(r.u(8))
		}
	}
	if v.ChromaLocInfoPresent = r.flag(); v.ChromaLocInfoPresent {
		v.ChromaSampleLocTypeTop, v.ChromaSampleLocTypeBottom = uint8(r.ueMax(5)), uint8(r.ueMax(5))
	}
	if v.TimingInfoPresent = r.flag(); v.TimingInfoPresent {
		v.NumUnitsInTick, v.TimeScale = r.u(32), r.u(32)
		v.FixedFrameRate = r.flag()
	}
	if r.flag() {
		v.NalHRD = r.hrd()
	}
	if r.flag() {
		v.VclHRD = r.hrd()
	}
	if v.NalHRD != nil || v.VclHRD != nil {
		v.LowDelayHRD = r.flag()
	}
	v.PicStructPresent = r.flag()
	if v.BitstreamRestriction = r.flag(); v.BitstreamRestriction {
		v.MotionVectorsOverPicBounds = r.flag()
		v.MaxBytesPerPicDenom, v.MaxBitsPerMbDenom = r.ueMax(16), r.ueMax(16)
		v.Log2MaxMvLengthHorizontal, v.Log2MaxMvLengthVertical = r.ueMax(32), r.ueMax(32)
		v.MaxNumReorderFrames, v.MaxDecFrameBuffering = r.ueMax(16), r.ueMax(16)
		if v.MaxNumReorderFrames > v.MaxDecFrameBuffering {
			r.bad = true
		}
	}
	return v
}

func (r *bitReader) hrd() *HRD {
	h := new(HRD)
	n := r.ueMax(31) + 1
	h.BitRateScale, h.CpbSizeScale = uint8(r.u(4)), uint8(r.u(4))
	for range n {
		h.BitRateValueMinus1 = append(h.BitRateValueMinus1, r.ue())
		h.CpbSizeValueMinus1 = append(h.CpbSizeValueMinus1, r.ue())
		h.CbrFlag = append(h.CbrFlag, r.flag())
	}
	h.InitialCpbRemovalDelayLengthMinus1 = uint8(r.u(5))
	h.CpbRemovalDelayLengthMinus1 = uint8(r.u(5))
	h.DpbOutputDelayLengthMinus1 = uint8(r.u(5))
	h.TimeOffsetLength = uint8(r.u(5))
	return h
}

// ParsePPS reads a NAL unit with a picture parameter set. sps returns the
// sequence parameter set with an ID, or nil.
func ParsePPS(nal []byte, sps func(id uint8) *SPS) (*PPS, error) {
	if len(nal) < 2 || nal[0]&31 != nalPPS {
		return nil, fmt.Errorf("%w: no picture parameter set", ErrData)
	}
	r := bitReader{b: unescape(nil, nal[1:], math.MaxInt)}
	p := &PPS{ID: uint8(r.ueMax(255)), SPSID: uint8(r.ueMax(31))}
	s := sps(p.SPSID)
	if s == nil || r.bad {
		return nil, fmt.Errorf("%w: picture parameter set %d without a sequence parameter set %d", ErrData, p.ID, p.SPSID)
	}
	p.EntropyCodingMode = r.flag()
	p.BottomFieldPicOrderInFramePresent = r.flag()
	if p.SliceGroups = int(r.ueMax(7)) + 1; p.SliceGroups > 1 {
		return p, nil
	}
	p.NumRefIdxL0Default, p.NumRefIdxL1Default = uint8(r.ueMax(31))+1, uint8(r.ueMax(31))+1
	p.WeightedPred = r.flag()
	p.WeightedBipredIdc = uint8(r.u(2))
	p.PicInitQpMinus26 = int8(r.seIn(-26-6*int32(s.BitDepthLuma-8), 25))
	p.PicInitQsMinus26 = int8(r.seIn(-26, 25))
	p.ChromaQpIndexOffset = int8(r.seIn(-12, 12))
	p.SecondChromaQpIndexOffset = p.ChromaQpIndexOffset
	p.DeblockingFilterControlPresent = r.flag()
	p.ConstrainedIntraPred = r.flag()
	p.RedundantPicCntPresent = r.flag()
	if r.more() {
		p.Transform8x8Mode = r.flag()
		if r.flag() {
			n := 6
			if p.Transform8x8Mode {
				if n = 8; s.ChromaFormatIdc == 3 {
					n = 12
				}
			}
			p.ScalingMatrix = r.scalingLists(n, s.ScalingMatrix)
		}
		p.SecondChromaQpIndexOffset = int8(r.seIn(-12, 12))
	}
	if r.bad || p.WeightedBipredIdc == 3 {
		return nil, fmt.Errorf("%w: picture parameter set %d", ErrData, p.ID)
	}
	return p, nil
}

// CodedSize returns the size of the decoded picture, before cropping.
func (s *SPS) CodedSize() (w, h int) {
	w, h = int(s.PicWidthInMbs)*16, int(s.PicHeightInMapUnits)*16
	if !s.FrameMbsOnly {
		h *= 2
	}
	return w, h
}

// Crop returns the part of the decoded picture that is to be shown.
func (s *SPS) Crop() (x, y, w, h int) {
	w, h = s.CodedSize()
	ux, uy := 1, 1
	if !s.SeparateColourPlane {
		if s.ChromaFormatIdc == 1 || s.ChromaFormatIdc == 2 {
			ux = 2
		}
		if s.ChromaFormatIdc == 1 {
			uy = 2
		}
	}
	if !s.FrameMbsOnly {
		uy *= 2
	}
	// More than the picture is an error, and all the same how much.
	cut := func(v uint32, unit int) int { return int(min(v, 1<<17)) * unit }
	x, y = cut(s.CropLeft, ux), cut(s.CropTop, uy)
	return x, y, w - x - cut(s.CropRight, ux), h - y - cut(s.CropBottom, uy)
}

var aspectRatios = [...][2]uint16{
	{}, {1, 1}, {12, 11}, {10, 11}, {16, 11}, {40, 33}, {24, 11}, {20, 11}, {32, 11},
	{80, 33}, {18, 11}, {15, 11}, {64, 33}, {160, 99}, {4, 3}, {3, 2}, {2, 1},
}

// SampleAspect returns the shape of a pixel, or 0, 0 if it isn't known.
func (s *SPS) SampleAspect() (w, h int) {
	v := s.VUI
	if v == nil || !v.AspectRatioInfoPresent {
		return 0, 0
	}
	return SampleAspect(uint8(v.AspectRatioIdc), v.SarWidth, v.SarHeight)
}

// SampleAspect returns the shape that an aspect_ratio_idc stands for, with
// sar_width and sar_height, or zeros if it isn't known (table E-1, which is
// that of H.265 too).
func SampleAspect(idc uint8, width, height uint16) (w, h int) {
	switch {
	case idc == 255 && width != 0 && height != 0:
		return int(width), int(height)
	case int(idc) < len(aspectRatios):
		return int(aspectRatios[idc][0]), int(aspectRatios[idc][1])
	}
	return 0, 0
}

// maxDpbMbs is MaxDpbMbs of table A-1.
func (s *SPS) maxDpbMbs() int {
	switch l := s.LevelIdc; {
	case l == 11 && s.Constraints&8 != 0 && s.ProfileIdc < 100, l <= 10: // 1b, 1
		return 396
	case l == 11:
		return 900
	case l <= 20:
		return 2376
	case l == 21:
		return 4752
	case l <= 30:
		return 8100
	case l == 31:
		return 18000
	case l == 32:
		return 20480
	case l <= 41:
		return 32768
	case l == 42:
		return 34816
	case l <= 50:
		return 110400
	case l <= 52:
		return 184320
	}
	return 696320
}

// intraOnly reports whether the profile has no other pictures.
func (s *SPS) intraOnly() bool {
	switch s.ProfileIdc {
	case 44:
		return true
	case 86, 100, 110, 122, 244:
		return s.Constraints&8 != 0
	}
	return false
}

// buffering returns how many frames the standard's decoder can hold, and how
// many of them can precede one in decoding order that is shown before them.
func (s *SPS) buffering() (dpb, reorder int) {
	w, h := s.CodedSize()
	dpb = min(16, s.maxDpbMbs()/(w/16*(h/16)))
	if s.intraOnly() {
		dpb = 0
	}
	reorder = dpb
	if v := s.VUI; v != nil && v.BitstreamRestriction {
		dpb, reorder = int(v.MaxDecFrameBuffering), int(v.MaxNumReorderFrames)
	}
	if s.PicOrderCntType == 2 {
		reorder = 0 // the standard says so
	}
	return max(dpb, int(s.MaxNumRefFrames), 1), reorder
}

// pictureMbs returns how many macroblocks the picture of a slice has: a frame,
// or a field.
func (s *SPS) pictureMbs(h *SliceHeader) int {
	x, y := s.CodedSize()
	n := x / 16 * (y / 16)
	if h.FieldPic {
		n /= 2
	}
	return n
}

// Slots returns how many pictures a decoder has to hold: those that others
// refer to and the one that it decodes.
func (s *SPS) Slots() int { return max(int(s.MaxNumRefFrames), 1) + 1 }
