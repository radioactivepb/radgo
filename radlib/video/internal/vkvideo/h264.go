//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
)

// h264Codec tells Vulkan what package h264 finds in a stream.
type h264Codec struct {
	d     *h264.Decoder
	color media.ColorInfo // of the track, for streams that don't say

	params *h264Params
	looks  map[*h264.SPS]*look
}

// h264Params are the parameter sets that a picture may use: its SPS and all
// PPSs of that.
type h264Params struct {
	of  *h264.Params
	sps *h264.SPS
}

func newH264(t media.Track) (codec, error) {
	d, err := h264.New(t.CodecPrivate)
	if err != nil {
		return nil, wrong(err, h264.ErrUnsupported)
	}
	return &h264Codec{d: d, color: t.Color}, nil
}

func (c *h264Codec) reset() { c.d.Reset() }

func (c *h264Codec) stream() (stream, bool) {
	p := c.d.Params()
	if len(p.SPS) == 0 {
		return stream{}, false
	}
	return h264Stream(p.SPS[0]), true
}

func h264Stream(s *h264.SPS) stream {
	w, h := s.CodedSize()
	v := stream{
		op: opH264, profile: h264Profile(s), interlaced: !s.FrameMbsOnly, chroma: 1 << s.ChromaFormatIdc,
		bits: uint32(max(s.BitDepthLuma, s.BitDepthChroma)), size: image.Pt(w, h), slots: s.Slots(), refs: max(int(s.MaxNumRefFrames), 1),
		level: h264Level(s),
	}
	switch {
	case s.ChromaFormatIdc == 0:
		v.bits = uint32(s.BitDepthLuma)
	case s.BitDepthLuma != s.BitDepthChroma:
		v.bits = 0 // no driver has it
	}
	if v.interlaced {
		v.refs *= 2 // each field counts
	}
	return v
}

// h264Profile returns the simplest profile that drivers know and that has all
// of the stream.
func h264Profile(s *h264.SPS) uint32 {
	const main, high, high10, high444 = 77, 100, 110, 244
	switch s.ProfileIdc {
	case 66:
		if s.Constraints&2 == 0 {
			return 66
		}
		return main
	case main, 88:
		return main
	}
	switch {
	case s.QpprimeYZeroTransformBypass || s.ChromaFormatIdc == 3 || s.BitDepthLuma > 10:
		return high444
	case s.ChromaFormatIdc == 2:
		return 122
	case s.BitDepthLuma > 8 || s.BitDepthChroma > 8:
		return high10
	}
	return high
}

// h264Level returns the level as the Std headers count them.
func h264Level(s *h264.SPS) uint32 {
	for i, l := range []uint8{10, 11, 12, 13, 20, 21, 22, 30, 31, 32, 40, 41, 42, 50, 51, 52, 60, 61, 62} {
		if s.LevelIdc <= l {
			return uint32(i)
		}
	}
	return 18
}

func (c *h264Codec) look(s *h264.SPS) *look {
	if l := c.looks[s]; l != nil {
		return l
	}
	x, y, w, h := s.Crop()
	sw, sh := s.SampleAspect()
	l := &look{
		crop: image.Rect(x, y, x+w, y+h), render: aspect(w, h, sw, sh), gray: s.ChromaFormatIdc == 0, color: c.color,
	}
	if v := s.VUI; v != nil {
		if v.VideoSignalTypePresent {
			l.color.FullRange = v.VideoFullRange
		}
		if v.ColourDescriptionPresent {
			l.color.Primaries, l.color.Transfer, l.color.Matrix = int(v.ColourPrimaries), int(v.TransferCharacteristics), int(v.MatrixCoefficients)
		}
		l.chroma = chromaSite(v.ChromaLocInfoPresent, v.ChromaSampleLocTypeTop)
	}
	// Streams have one or two of them at a time.
	if len(c.looks) > 32 || c.looks == nil {
		c.looks = map[*h264.SPS]*look{}
	}
	c.looks[s] = l
	return l
}

func (c *h264Codec) next(p media.Packet) ([]step, error) {
	pics, show, err := c.d.Decode(p.Data)
	var steps []step
	for i := range pics {
		steps = append(steps, step{pic: c.picture(&pics[i])})
	}
	return append(steps, h264Events(show)...), wrong(err, h264.ErrUnsupported)
}

func (c *h264Codec) drain() []step { return h264Events(c.d.Drain()) }

func h264Events(show []h264.Output) []step {
	if len(show) == 0 {
		return nil
	}
	var s step
	for _, o := range show {
		s.events = append(s.events, event{frame: o.Frame + 1, show: !o.Hidden, last: true})
	}
	return []step{s}
}

func (c *h264Codec) picture(p *h264.Picture) *picture {
	if c.params == nil || c.params.of != p.Params || c.params.sps != p.SPS {
		c.params = &h264Params{p.Params, p.SPS}
	}
	w, h := p.SPS.CodedSize()
	v := &picture{
		stream: h264Stream(p.SPS), coded: image.Pt(w, h), look: c.look(p.SPS),
		params: c.params, makeParams: c.params.write,
		frame: p.Frame + 1, more: !p.Complete, slot: p.Slot, ref: p.Header.NalRefIdc != 0,
		data: p.Slices, startCodes: true, scan: scan{p.Scan.Interlaced, p.Scan.TopFirst},
	}
	if p.Header.FieldPic {
		v.fields = p.Fields
	}
	v.info = func(b *chelper.Batch, offsets []uint32, _ func(int) bool) ptr {
		op, o := chelper.Slice[uint32](b, len(offsets))
		copy(o, offsets)
		sp, s := chelper.New[stdDecodeH264PictureInfo](b)
		*s = h264PictureInfo(p)
		ip, i := chelper.New[videoDecodeH264PictureInfo](b)
		*i = videoDecodeH264PictureInfo{SType: 1000040001, PStdPictureInfo: sp, SliceCount: uint32(len(o)), PSliceOffsets: op}
		return ip
	}
	v.setup = func(b *chelper.Batch) ptr {
		s := stdDecodeH264ReferenceInfo{FrameNum: p.Header.FrameNum, PicOrderCnt: p.POC}
		if p.Header.FieldPic {
			s.Flags = flags(p.Fields&h264.Top != 0, p.Fields&h264.Bottom != 0)
		}
		return h264Slot(b, s)
	}
	for _, r := range p.Refs {
		n := 1
		if r.CodedFields && r.Fields == h264.Both {
			n = 2
		}
		v.refs = append(v.refs, reference{slot: r.Slot, n: n, optional: r.NonExisting, info: func(b *chelper.Batch) ptr {
			return h264Slot(b, h264ReferenceInfo(r))
		}})
	}
	return v
}

func h264Slot(b *chelper.Batch, s stdDecodeH264ReferenceInfo) ptr {
	sp, v := chelper.New[stdDecodeH264ReferenceInfo](b)
	*v = s
	ip, i := chelper.New[videoDecodeH264DpbSlotInfo](b)
	*i = videoDecodeH264DpbSlotInfo{SType: 1000040006, PStdReferenceInfo: sp}
	return ip
}

func h264PictureInfo(p *h264.Picture) stdDecodeH264PictureInfo {
	h := p.Header
	return stdDecodeH264PictureInfo{
		Flags: flags(h.FieldPic, p.Intra, h.IDR, h.BottomField, h.NalRefIdc != 0,
			h.FieldPic && (p.Second || !p.Complete)),
		SeqParameterSetId: p.SPS.ID, PicParameterSetId: p.PPS.ID, FrameNum: h.FrameNum, IdrPicId: h.IdrPicID, PicOrderCnt: p.POC,
	}
}

func h264ReferenceInfo(r h264.Ref) stdDecodeH264ReferenceInfo {
	// A frame that was decoded as one has no field flags. If only one of its
	// fields is still a reference, the flag says which: only fields can refer
	// to it then.
	fields := r.CodedFields || r.Fields != h264.Both
	return stdDecodeH264ReferenceInfo{
		Flags:    flags(fields && r.Fields&h264.Top != 0, fields && r.Fields&h264.Bottom != 0, r.LongTerm, r.NonExisting),
		FrameNum: r.FrameNum, PicOrderCnt: r.POC,
	}
}

// write writes the parameter sets for Vulkan.
func (c *h264Params) write(b *chelper.Batch) ptr {
	var pps []*h264.PPS
	for _, p := range c.of.PPS {
		if p.SPSID == c.sps.ID && p.SliceGroups <= 1 { // the others can't be used
			pps = append(pps, p)
		}
	}
	sp, s := chelper.New[stdH264SequenceParameterSet](b)
	*s = h264SPS(b, c.sps)
	pp, list := chelper.Slice[stdH264PictureParameterSet](b, len(pps))
	for i, p := range pps {
		list[i] = h264PPS(b, p, c.sps)
	}
	ap, a := chelper.New[videoDecodeH264SessionParametersAddInfo](b)
	*a = videoDecodeH264SessionParametersAddInfo{SType: 1000040005, StdSPSCount: 1, PStdSPSs: sp, StdPPSCount: uint32(len(pps)), PStdPPSs: pp}
	ip, i := chelper.New[videoDecodeH264SessionParametersCreateInfo](b)
	*i = videoDecodeH264SessionParametersCreateInfo{SType: 1000040004, MaxStdSPSCount: 1, MaxStdPPSCount: uint32(len(pps)), PParametersAddInfo: ap}
	return ip
}

func bit(b uint8, i int) bool { return b>>i&1 != 0 }

func h264SPS(b *chelper.Batch, s *h264.SPS) stdH264SequenceParameterSet {
	v := stdH264SequenceParameterSet{
		Flags: flags(bit(s.Constraints, 0), bit(s.Constraints, 1), bit(s.Constraints, 2), bit(s.Constraints, 3), bit(s.Constraints, 4), bit(s.Constraints, 5),
			s.Direct8x8Inference, s.MbAdaptiveFrameField, s.FrameMbsOnly, s.DeltaPicOrderAlwaysZero, s.SeparateColourPlane, s.GapsInFrameNumAllowed,
			s.QpprimeYZeroTransformBypass, s.FrameCropping, s.ScalingMatrix != nil, s.VUI != nil),
		ProfileIdc: h264Profile(s), LevelIdc: h264Level(s), ChromaFormatIdc: uint32(s.ChromaFormatIdc), SeqParameterSetId: s.ID,
		BitDepthLumaMinus8: s.BitDepthLuma - 8, BitDepthChromaMinus8: s.BitDepthChroma - 8, Log2MaxFrameNumMinus4: s.Log2MaxFrameNum - 4,
		PicOrderCntType: uint32(s.PicOrderCntType), OffsetForNonRefPic: s.OffsetForNonRefPic, OffsetForTopToBottomField: s.OffsetForTopToBottomField,
		NumRefFramesInPicOrderCntCycle: uint8(len(s.OffsetForRefFrame)), MaxNumRefFrames: s.MaxNumRefFrames,
		PicWidthInMbsMinus1: s.PicWidthInMbs - 1, PicHeightInMapUnitsMinus1: s.PicHeightInMapUnits - 1,
		FrameCropLeftOffset: s.CropLeft, FrameCropRightOffset: s.CropRight, FrameCropTopOffset: s.CropTop, FrameCropBottomOffset: s.CropBottom,
		PScalingLists: h264Lists(b, s.ScalingMatrix, s),
	}
	if s.ChromaFormatIdc == 0 { // it means nothing, but the session is for one depth
		v.BitDepthChromaMinus8 = v.BitDepthLumaMinus8
	}
	if s.PicOrderCntType == 0 {
		v.Log2MaxPicOrderCntLsbMinus4 = s.Log2MaxPicOrderCntLsb - 4
	}
	if n := len(s.OffsetForRefFrame); n > 0 {
		var o []int32
		v.POffsetForRefFrame, o = chelper.Slice[int32](b, n)
		copy(o, s.OffsetForRefFrame)
	}
	if u := s.VUI; u != nil {
		var x *stdH264SequenceParameterSetVui
		v.PSequenceParameterSetVui, x = chelper.New[stdH264SequenceParameterSetVui](b)
		*x = h264VUI(u)
	}
	return v
}

// h264VUI leaves out the parameters of the hypothetical decoder: a real one
// has no use for them.
func h264VUI(u *h264.VUI) stdH264SequenceParameterSetVui {
	return stdH264SequenceParameterSetVui{
		Flags: flags(u.AspectRatioInfoPresent, u.OverscanInfoPresent, u.OverscanAppropriate, u.VideoSignalTypePresent, u.VideoFullRange,
			u.ColourDescriptionPresent, u.ChromaLocInfoPresent, u.TimingInfoPresent, u.FixedFrameRate, u.BitstreamRestriction),
		AspectRatioIdc: uint32(u.AspectRatioIdc), SarWidth: u.SarWidth, SarHeight: u.SarHeight, VideoFormat: u.VideoFormat,
		ColourPrimaries: u.ColourPrimaries, TransferCharacteristics: u.TransferCharacteristics, MatrixCoefficients: u.MatrixCoefficients,
		NumUnitsInTick: u.NumUnitsInTick, TimeScale: u.TimeScale, MaxNumReorderFrames: uint8(min(u.MaxNumReorderFrames, 16)),
		MaxDecFrameBuffering: uint8(min(u.MaxDecFrameBuffering, 16)), ChromaSampleLocTypeTopField: u.ChromaSampleLocTypeTop,
		ChromaSampleLocTypeBottomField: u.ChromaSampleLocTypeBottom,
	}
}

func h264PPS(b *chelper.Batch, p *h264.PPS, s *h264.SPS) stdH264PictureParameterSet {
	return stdH264PictureParameterSet{
		Flags: flags(p.Transform8x8Mode, p.RedundantPicCntPresent, p.ConstrainedIntraPred, p.DeblockingFilterControlPresent, p.WeightedPred,
			p.BottomFieldPicOrderInFramePresent, p.EntropyCodingMode, p.ScalingMatrix != nil),
		SeqParameterSetId: p.SPSID, PicParameterSetId: p.ID, NumRefIdxL0DefaultActiveMinus1: p.NumRefIdxL0Default - 1,
		NumRefIdxL1DefaultActiveMinus1: p.NumRefIdxL1Default - 1, WeightedBipredIdc: uint32(p.WeightedBipredIdc), PicInitQpMinus26: p.PicInitQpMinus26,
		PicInitQsMinus26: p.PicInitQsMinus26, ChromaQpIndexOffset: p.ChromaQpIndexOffset, SecondChromaQpIndexOffset: p.SecondChromaQpIndexOffset,
		PScalingLists: h264Lists(b, p.ScalingMatrix, s),
	}
}

// h264Lists writes scaling lists. All of them are given as present, since those
// that the stream leaves out are filled in by its rules already.
func h264Lists(b *chelper.Batch, l *h264.ScalingLists, s *h264.SPS) ptr {
	if l == nil {
		return 0
	}
	p, v := chelper.New[stdH264ScalingLists](b)
	*v = stdH264ScalingLists{ScalingListPresentMask: 0xff, ScalingList4x4: l.L4x4, ScalingList8x8: l.L8x8}
	if s.ChromaFormatIdc == 3 {
		v.ScalingListPresentMask = 0xfff
	}
	return p
}
