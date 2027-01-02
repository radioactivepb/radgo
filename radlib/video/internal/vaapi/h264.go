//go:build linux && (amd64 || arm64)

package vaapi

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

// h264Codec tells VA-API what package h264 finds in a stream.
type h264Codec struct {
	hwpic.H264Steps[picture]
	color media.ColorInfo // of the track, for streams that don't say
	looks hwpic.Looks[*h264.SPS]
}

func newH264(t media.Track) (codec, error) {
	d, err := h264.New(t.CodecPrivate)
	if err != nil {
		return nil, wrong(err, h264.ErrUnsupported)
	}
	return &h264Codec{H264Steps: hwpic.H264Steps[picture]{D: d}, color: t.Color}, nil
}

func (c *h264Codec) reset() { c.Reset() }

func (c *h264Codec) stream() (stream, bool) {
	p := c.D.Params()
	if len(p.SPS) == 0 {
		return stream{profiles: [3]uint32{profileH264High, profileH264Main, profileH264ConstrainedBaseline}, bits: 8}, false
	}
	return h264Stream(p.SPS[0]), true
}

func h264Stream(s *h264.SPS) stream {
	w, h := s.CodedSize()
	v := stream{bits: int(max(s.BitDepthLuma, s.BitDepthChroma)), size: image.Pt(w, h), slots: s.Slots()}
	if s.ChromaFormatIdc == 0 {
		v.bits = int(s.BitDepthLuma)
	}
	switch {
	case s.ChromaFormatIdc > 1, s.ChromaFormatIdc == 1 && s.BitDepthLuma != s.BitDepthChroma, s.QpprimeYZeroTransformBypass, v.bits > 10:
		// No profile of VA-API has it.
	case v.bits > 8:
		v.bits = 10
		v.profiles = [3]uint32{profileH264High10}
	case s.ProfileIdc == 66 && s.Constraints&2 != 0:
		v.profiles = [3]uint32{profileH264ConstrainedBaseline, profileH264Main, profileH264High}
	case s.ProfileIdc == 77 || s.ProfileIdc == 66 || s.ProfileIdc == 88:
		v.profiles = [3]uint32{profileH264Main, profileH264High}
	default:
		v.profiles = [3]uint32{profileH264High}
	}
	return v
}

func (c *h264Codec) next(p media.Packet) ([]step, error) {
	steps, err := c.Next(p, c.picture)
	return steps, wrong(err, h264.ErrUnsupported)
}

func (c *h264Codec) drain() []step { return c.Drain() }

func (c *h264Codec) picture(p *h264.Picture) *picture {
	v := &picture{
		stream: h264Stream(p.SPS), look: c.looks.Of(p.SPS, func() *hwpic.Look { return hwpic.H264(p.SPS, c.color) }),
		frame: hwpic.H264Frame(p), slot: p.Slot, scan: scan{p.Scan.Interlaced, p.Scan.TopFirst},
		write: func(w *writer) { h264Write(w, p) },
	}
	if p.Header.FieldPic {
		v.fields = p.Fields
	}
	for _, r := range p.Refs {
		v.refs = append(v.refs, reference{r.Slot, r.NonExisting})
	}
	return v
}

// h264Write writes the buffers of a picture.
func h264Write(w *writer, p *h264.Picture) {
	s, q, h := p.SPS, p.PPS, p.Header
	v := param[pictureParameterBufferH264](w, bufferPictureParameter)
	v.CurrPic = pictureH264{PictureId: w.current, FrameIdx: uint32(h.FrameNum)}
	v.CurrPic.setField(p.Fields, p.POC)
	if h.NalRefIdc != 0 {
		v.CurrPic.Flags |= h264ShortTerm
	}
	for i := range v.ReferenceFrames {
		v.ReferenceFrames[i] = h264None
	}
	refs := h264References(w, p)
	n := 0
	for i := range refs {
		if r := &refs[i]; r.PictureId != invalidID && n < len(v.ReferenceFrames) {
			v.ReferenceFrames[n] = *r
			n++
		}
	}
	instead := h264None // for what the stream refers to and doesn't have
	if n == 0 && !p.Intra {
		instead = pictureH264{PictureId: w.spare(), Flags: h264ShortTerm}
		v.ReferenceFrames[0] = instead
	}

	v.PictureWidthInMbsMinus1 = uint16(s.PicWidthInMbs - 1)
	_, height := s.CodedSize()
	v.PictureHeightInMbsMinus1 = uint16(height/16 - 1)
	v.BitDepthLumaMinus8, v.BitDepthChromaMinus8, v.NumRefFrames = s.BitDepthLuma-8, s.BitDepthChroma-8, s.MaxNumRefFrames
	if s.ChromaFormatIdc == 0 {
		v.BitDepthChromaMinus8 = v.BitDepthLumaMinus8
	}
	lsb := uint32(0)
	if s.PicOrderCntType == 0 {
		lsb = uint32(s.Log2MaxPicOrderCntLsb) - 4
	}
	v.SeqFields = new(bits).num(uint32(s.ChromaFormatIdc), 2).flag(s.SeparateColourPlane, s.GapsInFrameNumAllowed, s.FrameMbsOnly,
		s.MbAdaptiveFrameField, s.Direct8x8Inference, s.LevelIdc >= 31).num(uint32(s.Log2MaxFrameNum)-4, 4).num(uint32(s.PicOrderCntType), 2).
		num(lsb, 4).flag(s.DeltaPicOrderAlwaysZero).v
	v.PicInitQpMinus26, v.PicInitQsMinus26 = q.PicInitQpMinus26, q.PicInitQsMinus26
	v.ChromaQpIndexOffset, v.SecondChromaQpIndexOffset = q.ChromaQpIndexOffset, q.SecondChromaQpIndexOffset
	v.PicFields = new(bits).flag(q.EntropyCodingMode, q.WeightedPred).num(uint32(q.WeightedBipredIdc), 2).flag(q.Transform8x8Mode, h.FieldPic,
		q.ConstrainedIntraPred, q.BottomFieldPicOrderInFramePresent, q.DeblockingFilterControlPresent, q.RedundantPicCntPresent, h.NalRefIdc != 0).v
	v.FrameNum = h.FrameNum

	h264Scaling(param[iqMatrixBufferH264](w, bufferIQMatrix), s, q)
	for i, data := range p.Slices {
		h264Slice(w, p, p.Headers[i], refs, instead, data)
	}
}

var h264None = pictureH264{PictureId: invalidID, Flags: pictureInvalid}

// setField gives r the fields that it stands for.
func (r *pictureH264) setField(fields uint8, poc [2]int32) {
	r.TopFieldOrderCnt, r.BottomFieldOrderCnt = poc[0], poc[1]
	switch fields {
	case h264.Top:
		r.Flags |= h264TopField
	case h264.Bottom:
		r.Flags |= h264BottomField
	}
}

// h264Ref describes some fields of a reference.
func h264Ref(id uint32, r *h264.Ref, fields uint8, long bool) pictureH264 {
	v := pictureH264{PictureId: id, FrameIdx: uint32(r.ShortNum), Flags: h264ShortTerm}
	if long {
		v.FrameIdx, v.Flags = uint32(r.FrameNum), h264LongTerm
	}
	v.setField(fields, r.POC)
	return v
}

// h264References returns p.Refs for VA-API. One that isn't there is replaced by
// the one nearest to it in time, so that the card always has a picture to look
// at, or is invalid if there is none at all.
func h264References(w *writer, p *h264.Picture) []pictureH264 {
	out := make([]pictureH264, len(p.Refs))
	for i := range p.Refs {
		r := &p.Refs[i]
		id := uint32(invalidID)
		if !r.NonExisting {
			id = w.surface(r.Slot)
		}
		out[i] = h264Ref(id, r, r.Fields, r.LongTerm)
	}
	for i := range out {
		if out[i].PictureId != invalidID {
			continue
		}
		best := int64(-1)
		for k := range p.Refs {
			if p.Refs[k].NonExisting || w.surface(p.Refs[k].Slot) == invalidID {
				continue
			}
			gap := int64(p.Refs[k].POC[0]) - int64(p.Refs[i].POC[0])
			if gap = max(gap, -gap); best < 0 || gap < best {
				best, out[i].PictureId = gap, w.surface(p.Refs[k].Slot)
			}
		}
		if best < 0 {
			out[i] = h264None
		}
	}
	return out
}

// h264Slice writes the buffers of a slice.
func h264Slice(w *writer, p *h264.Picture, h *h264.SliceHeader, refs []pictureH264, instead pictureH264, data []byte) {
	v := slice[sliceParameterBufferH264](w, data)
	v.SliceDataSize = uint32(len(data))
	v.SliceDataBitOffset, v.FirstMbInSlice = uint16(h.Bits), uint16(h.FirstMb)
	v.SliceType, v.DirectSpatialMvPredFlag = h.SliceType, one(h.DirectSpatialMvPred)
	v.NumRefIdxL0ActiveMinus1, v.NumRefIdxL1ActiveMinus1 = max(h.NumRefIdxL0, 1)-1, max(h.NumRefIdxL1, 1)-1
	v.CabacInitIdc, v.SliceQpDelta = h.CabacInitIdc, h.QpDelta
	v.DisableDeblockingFilterIdc, v.SliceAlphaC0OffsetDiv2, v.SliceBetaOffsetDiv2 = h.DisableDeblocking, h.AlphaC0OffsetDiv2, h.BetaOffsetDiv2
	lists := p.Lists(h)
	for l, to := range [2]*[32]pictureH264{&v.RefPicList0, &v.RefPicList1} {
		for i := range to {
			to[i] = h264None
		}
		first := instead
		for _, e := range lists[l] { // the first that is there, for those that aren't
			if e.Ref >= 0 && refs[e.Ref].PictureId != invalidID {
				first = h264Ref(refs[e.Ref].PictureId, &p.Refs[e.Ref], e.Fields, e.Long)
				break
			}
		}
		if first.PictureId == invalidID {
			for i := range refs {
				if refs[i].PictureId != invalidID {
					first = refs[i]
					break
				}
			}
		}
		for i, e := range lists[l] {
			if to[i] = first; e.Ref >= 0 && refs[e.Ref].PictureId != invalidID {
				to[i] = h264Ref(refs[e.Ref].PictureId, &p.Refs[e.Ref], e.Fields, e.Long)
			}
		}
	}
	if t := h.Weights; t != nil {
		v.LumaLog2WeightDenom, v.ChromaLog2WeightDenom = t.LumaLog2Denom, t.ChromaLog2Denom
		v.LumaWeightL0Flag, v.LumaWeightL0, v.LumaOffsetL0 = one(t.Luma[0]), t.LumaWeight[0], t.LumaOffset[0]
		v.LumaWeightL1Flag, v.LumaWeightL1, v.LumaOffsetL1 = one(t.Luma[1]), t.LumaWeight[1], t.LumaOffset[1]
		v.ChromaWeightL0Flag, v.ChromaWeightL0, v.ChromaOffsetL0 = one(t.Chroma[0]), t.ChromaWeight[0], t.ChromaOffset[0]
		v.ChromaWeightL1Flag, v.ChromaWeightL1, v.ChromaOffsetL1 = one(t.Chroma[1]), t.ChromaWeight[1], t.ChromaOffset[1]
	}
}

func one(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// h264Scaling writes the scaling lists, which VA-API wants row by row.
func h264Scaling(v *iqMatrixBufferH264, s *h264.SPS, q *h264.PPS) {
	l := q.ScalingMatrix
	if l == nil {
		l = s.ScalingMatrix
	}
	for i := range v.ScalingList4x4 {
		for k, at := range zigzag4x4 {
			v.ScalingList4x4[i][at] = 16
			if l != nil {
				v.ScalingList4x4[i][at] = l.L4x4[i][k]
			}
		}
	}
	for i := range v.ScalingList8x8 {
		for k, at := range zigzag8x8 {
			v.ScalingList8x8[i][at] = 16
			if l != nil {
				v.ScalingList8x8[i][at] = l.L8x8[i][k] // luma of intra and of inter blocks
			}
		}
	}
}

// The place, row by row, of each number of a list: along the diagonals, in turns
// down and up (8.5.6 and 8.5.7).
var zigzag4x4, zigzag8x8 = zigzag(4), zigzag(8)

func zigzag(n int) []uint8 {
	var out []uint8
	for d := range 2*n - 1 {
		for i := max(0, d-n+1); i <= min(d, n-1); i++ {
			x, y := i, d-i // up
			if d%2 == 1 {
				x, y = y, x
			}
			out = append(out, uint8(y*n+x))
		}
	}
	return out
}
