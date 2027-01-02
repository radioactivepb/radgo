//go:build linux && (amd64 || arm64)

package vaapi

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

// h265Codec tells VA-API what package h265 finds in a stream.
type h265Codec struct {
	hwpic.H265Steps[picture]
	color media.ColorInfo // of the track, for streams that don't say
	looks hwpic.Looks[*h265.SPS]
}

func newH265(t media.Track) (codec, error) {
	d, err := h265.NewDecoder(t.CodecPrivate)
	if err != nil {
		return nil, wrong(err, h265.ErrUnsupported)
	}
	return &h265Codec{H265Steps: hwpic.H265Steps[picture]{D: d}, color: t.Color}, nil
}

func (c *h265Codec) reset() { c.Reset() }

func (c *h265Codec) stream() (stream, bool) {
	for _, s := range c.D.Sets().SPS {
		if s != nil {
			return h265Stream(s), true
		}
	}
	return stream{profiles: [3]uint32{profileHEVCMain, profileHEVCMain10}, bits: 8}, false
}

func h265Stream(s *h265.SPS) stream {
	luma, chroma := s.BitDepth()
	v := stream{bits: max(luma, chroma), size: image.Pt(int(s.PicWidthInLumaSamples), int(s.PicHeightInLumaSamples)), slots: s.DPBSize()}
	switch {
	case s.SPSSCCExtensionFlag, s.SPSRangeExtensionFlag, s.ChromaFormatIDC != 1, v.bits > 10, luma != chroma:
		// The profiles for these take other parameters, which hardly any
		// card has without Vulkan Video.
	case v.bits > 8:
		v.bits = 10
		v.profiles = [3]uint32{profileHEVCMain10}
	default:
		v.profiles = [3]uint32{profileHEVCMain, profileHEVCMain10}
	}
	return v
}

func (c *h265Codec) next(p media.Packet) ([]step, error) {
	steps, err := c.Next(p, c.picture)
	return steps, wrong(err, h265.ErrUnsupported)
}

func (c *h265Codec) drain() []step { return c.Drain() }

func (c *h265Codec) picture(p *h265.Picture, frame uint64, data []byte) *picture {
	v := &picture{
		stream: h265Stream(p.SPS), look: c.looks.Of(p.SPS, func() *hwpic.Look { return hwpic.H265(p.SPS, c.color) }),
		frame: frame, slot: p.Slot, scan: scan{p.Interlaced, p.TopFirst},
		write: func(w *writer) { h265Write(w, p, data) },
	}
	if p.PPS.PPSRangeExtensionFlag || p.PPS.PPSSCCExtensionFlag {
		v.stream.profiles = [3]uint32{}
	}
	for _, r := range p.References {
		v.refs = append(v.refs, reference{r.Slot, true})
	}
	return v
}

// h265Write writes the buffers of a picture.
func h265Write(w *writer, p *h265.Picture, packet []byte) {
	s, q, i := p.SPS, p.PPS, &p.Info
	v := param[pictureParameterBufferHEVC](w, bufferPictureParameter)
	v.CurrPic = pictureHEVC{PictureId: w.current, PicOrderCnt: i.PicOrderCntVal}
	index := h265References(w, p, v)

	v.PicWidthInLumaSamples, v.PicHeightInLumaSamples = uint16(s.PicWidthInLumaSamples), uint16(s.PicHeightInLumaSamples)
	v.PicFields = new(bits).num(uint32(s.ChromaFormatIDC), 2).flag(s.SeparateColourPlaneFlag, s.PCMEnabledFlag, s.ScalingListEnabledFlag,
		q.TransformSkipEnabledFlag, s.AMPEnabledFlag, s.StrongIntraSmoothingEnabledFlag, q.SignDataHidingEnabledFlag, q.ConstrainedIntraPredFlag,
		q.CuQpDeltaEnabledFlag, q.WeightedPredFlag, q.WeightedBipredFlag, q.TransquantBypassEnabledFlag, q.TilesEnabledFlag,
		q.EntropyCodingSyncEnabledFlag, q.PPSLoopFilterAcrossSlicesEnabledFlag, q.LoopFilterAcrossTilesEnabledFlag, s.PCMLoopFilterDisabledFlag).v
	v.SpsMaxDecPicBufferingMinus1 = s.DecPicBufMgr.MaxDecPicBufferingMinus1[s.SPSMaxSubLayersMinus1]
	v.BitDepthLumaMinus8, v.BitDepthChromaMinus8 = s.BitDepthLumaMinus8, s.BitDepthChromaMinus8
	v.PcmSampleBitDepthLumaMinus1, v.PcmSampleBitDepthChromaMinus1 = s.PCMSampleBitDepthLumaMinus1, s.PCMSampleBitDepthChromaMinus1
	v.Log2MinLumaCodingBlockSizeMinus3, v.Log2DiffMaxMinLumaCodingBlockSize = s.Log2MinLumaCodingBlockSizeMinus3, s.Log2DiffMaxMinLumaCodingBlockSize
	v.Log2MinTransformBlockSizeMinus2 = s.Log2MinLumaTransformBlockSizeMinus2
	v.Log2DiffMaxMinTransformBlockSize = s.Log2DiffMaxMinLumaTransformBlockSize
	v.Log2MinPcmLumaCodingBlockSizeMinus3 = s.Log2MinPCMLumaCodingBlockSizeMinus3
	v.Log2DiffMaxMinPcmLumaCodingBlockSize = s.Log2DiffMaxMinPCMLumaCodingBlockSize
	v.MaxTransformHierarchyDepthIntra, v.MaxTransformHierarchyDepthInter = s.MaxTransformHierarchyDepthIntra, s.MaxTransformHierarchyDepthInter
	v.InitQpMinus26, v.DiffCuQpDeltaDepth, v.PpsCbQpOffset, v.PpsCrQpOffset = q.InitQpMinus26, q.DiffCuQpDeltaDepth, q.PPSCbQpOffset, q.PPSCrQpOffset
	v.Log2ParallelMergeLevelMinus2 = q.Log2ParallelMergeLevelMinus2
	if widths, heights, err := q.Tiles(s); err != nil {
		w.err = wrong(err, h265.ErrUnsupported)
	} else if q.TilesEnabledFlag {
		v.NumTileColumnsMinus1, v.NumTileRowsMinus1 = uint8(len(widths)-1), uint8(len(heights)-1)
		for k := range min(len(widths), len(v.ColumnWidthMinus1)) {
			v.ColumnWidthMinus1[k] = uint16(widths[k] - 1)
		}
		for k := range min(len(heights), len(v.RowHeightMinus1)) {
			v.RowHeightMinus1[k] = uint16(heights[k] - 1)
		}
	}
	v.SliceParsingFields = new(bits).flag(q.ListsModificationPresentFlag, s.LongTermRefPicsPresentFlag, s.SPSTemporalMVPEnabledFlag,
		q.CabacInitPresentFlag, q.OutputFlagPresentFlag, q.DependentSliceSegmentsEnabledFlag, q.PPSSliceChromaQpOffsetsPresentFlag,
		s.SampleAdaptiveOffsetEnabledFlag, q.DeblockingFilterOverrideEnabledFlag, q.PPSDeblockingFilterDisabledFlag,
		q.SliceSegmentHeaderExtensionPresentFlag, i.IrapPicFlag, i.IdrPicFlag, i.IrapPicFlag).v
	v.Log2MaxPicOrderCntLsbMinus4 = s.Log2MaxPicOrderCntLsbMinus4
	v.NumShortTermRefPicSets, v.NumLongTermRefPicSps = s.NumShortTermRefPicSets, s.NumLongTermRefPicsSPS
	v.NumRefIdxL0DefaultActiveMinus1, v.NumRefIdxL1DefaultActiveMinus1 = q.NumRefIdxL0DefaultActiveMinus1, q.NumRefIdxL1DefaultActiveMinus1
	v.PpsBetaOffsetDiv2, v.PpsTcOffsetDiv2, v.NumExtraSliceHeaderBits = q.PPSBetaOffsetDiv2, q.PPSTcOffsetDiv2, q.NumExtraSliceHeaderBits
	v.StRpsBits = uint32(i.NumBitsForSTRefPicSetInSlice)

	if s.ScalingListEnabledFlag {
		l := q.ScalingLists
		if l == nil {
			l = s.ScalingLists
		}
		h265Scaling(param[iqMatrixBufferHEVC](w, bufferIQMatrix), l)
	}
	for k, n := range p.Slices {
		h265Slice(w, p, n.Header, index, packet[n.Offset:][:n.Size], k == len(p.Slices)-1)
	}
}

// h265References writes the reference pictures of v, and returns the place there
// of each. One that isn't there is replaced by the one next to the picture in
// time, so that the card always has a picture to look at.
func h265References(w *writer, p *h265.Picture, v *pictureParameterBufferHEVC) func(h265.Ref) uint8 {
	for k := range v.ReferenceFrames {
		v.ReferenceFrames[k] = pictureHEVC{PictureId: invalidID, Flags: pictureInvalid}
	}
	there := func(r h265.Ref) bool { return !r.Missing && w.surface(r.Slot) != invalidID }
	instead, gap := uint32(invalidID), int64(0)
	for _, r := range p.References {
		if !there(r) {
			continue
		}
		g := int64(r.POC) - int64(p.Info.PicOrderCntVal)
		if g = max(g, -g); instead == invalidID || g < gap {
			instead, gap = w.surface(r.Slot), g
		}
	}
	places := map[int]uint8{} // by slot
	used := func(list []h265.Ref, slot int) bool {
		for _, r := range list {
			if r.Slot == slot {
				return true
			}
		}
		return false
	}
	n := 0
	for _, r := range p.References {
		f := pictureHEVC{PictureId: w.surface(r.Slot), PicOrderCnt: r.POC}
		switch {
		case used(p.StCurrBefore, r.Slot):
			f.Flags = hevcStCurrBefore
		case used(p.StCurrAfter, r.Slot):
			f.Flags = hevcStCurrAfter
		case used(p.LtCurr, r.Slot):
			f.Flags = hevcLtCurr
		case !there(r):
			continue // only later pictures use it
		}
		if !there(r) {
			if instead == invalidID {
				instead = w.spare()
			}
			f.PictureId = instead
		}
		if r.LongTerm {
			f.Flags |= hevcLongTerm
		}
		if n < len(v.ReferenceFrames) {
			v.ReferenceFrames[n], places[r.Slot] = f, uint8(n)
			n++
		}
	}
	return func(r h265.Ref) uint8 {
		if k, ok := places[r.Slot]; ok {
			return k
		}
		return h265.NoReference
	}
}

// h265Slice writes the buffers of a slice segment.
func h265Slice(w *writer, p *h265.Picture, h *h265.SliceHeader, index func(h265.Ref) uint8, data []byte, last bool) {
	v := slice[sliceParameterBufferHEVC](w, data)
	v.SliceDataSize, v.SliceDataByteOffset, v.SliceSegmentAddress = uint32(len(data)), uint32(h.HeaderSize), h.SliceSegmentAddress
	lists := p.Lists(h)
	for l := range v.RefPicList {
		for i := range v.RefPicList[l] {
			v.RefPicList[l][i] = h265.NoReference
		}
		for i, r := range lists[l] {
			v.RefPicList[l][i] = index(r)
		}
	}
	v.LongSliceFlags = new(bits).flag(last, h.DependentSliceSegmentFlag).num(uint32(h.SliceType), 2).num(uint32(h.ColourPlaneID), 2).
		flag(h.SliceSaoLumaFlag, h.SliceSaoChromaFlag, h.MvdL1ZeroFlag, h.CabacInitFlag, h.SliceTemporalMVPEnabledFlag,
			h.SliceDeblockingFilterDisabledFlag, h.CollocatedFromL0Flag, h.SliceLoopFilterAcrossSlicesEnabledFlag).v
	v.CollocatedRefIdx = h265.NoReference
	if h.SliceType != h265.SliceI {
		if h.SliceTemporalMVPEnabledFlag {
			v.CollocatedRefIdx = h.CollocatedRefIdx
		}
		v.NumRefIdxL0ActiveMinus1 = h.NumRefIdxL0ActiveMinus1
		v.FiveMinusMaxNumMergeCand = h.FiveMinusMaxNumMergeCand
		if h.SliceType == h265.SliceB {
			v.NumRefIdxL1ActiveMinus1 = h.NumRefIdxL1ActiveMinus1
		}
	}
	v.SliceQpDelta, v.SliceCbQpOffset, v.SliceCrQpOffset = h.SliceQpDelta, h.SliceCbQpOffset, h.SliceCrQpOffset
	v.SliceBetaOffsetDiv2, v.SliceTcOffsetDiv2 = h.SliceBetaOffsetDiv2, h.SliceTcOffsetDiv2
	if t := h.PredWeightTable; t != nil {
		v.LumaLog2WeightDenom, v.DeltaChromaLog2WeightDenom = t.LumaLog2WeightDenom, t.DeltaChromaLog2WeightDenom
		v.DeltaLumaWeightL0, v.DeltaLumaWeightL1 = t.DeltaLumaWeight[0], t.DeltaLumaWeight[1]
		v.DeltaChromaWeightL0, v.DeltaChromaWeightL1 = t.DeltaChromaWeight[0], t.DeltaChromaWeight[1]
		for i := range h265.MaxRefs {
			v.LumaOffsetL0[i], v.LumaOffsetL1[i] = int8(t.LumaOffset[0][i]), int8(t.LumaOffset[1][i])
			for c := range 2 {
				v.ChromaOffsetL0[i][c], v.ChromaOffsetL1[i][c] = h265ChromaOffset(t, 0, i, c), h265ChromaOffset(t, 1, i, c)
			}
		}
	}
}

// h265ChromaOffset is ChromaOffsetL0 or L1 (7-56), which VA-API wants in place
// of the coded difference.
func h265ChromaOffset(t *h265.PredWeightTable, list, i, c int) int8 {
	if t.ChromaWeightFlag[list]>>i&1 == 0 {
		return 0
	}
	const half = 128
	denom := int(t.LumaLog2WeightDenom) + int(t.DeltaChromaLog2WeightDenom)
	weight := 1<<denom + int(t.DeltaChromaWeight[list][i][c])
	return int8(min(max(half+int(t.DeltaChromaOffset[list][i][c])-half*weight>>denom, -half), half-1))
}

// h265Scaling writes the scaling lists, which VA-API wants row by row.
func h265Scaling(v *iqMatrixBufferHEVC, l *h265.ScalingLists) {
	if l == nil {
		return
	}
	for i := range l.ScalingList4x4 {
		for k, at := range diagonal4x4 {
			v.ScalingList4x4[i][at] = l.ScalingList4x4[i][k]
		}
		for k, at := range diagonal8x8 {
			v.ScalingList8x8[i][at], v.ScalingList16x16[i][at] = l.ScalingList8x8[i][k], l.ScalingList16x16[i][k]
		}
	}
	for i := range l.ScalingList32x32 {
		for k, at := range diagonal8x8 {
			v.ScalingList32x32[i][at] = l.ScalingList32x32[i][k]
		}
	}
	v.ScalingListDC16x16, v.ScalingListDC32x32 = l.ScalingListDCCoef16x16, l.ScalingListDCCoef32x32
}

// The place, row by row, of each number of a list: up along the diagonals
// (6.5.3).
var diagonal4x4, diagonal8x8 = diagonal(4), diagonal(8)

func diagonal(n int) []uint8 {
	var out []uint8
	for d := range 2*n - 1 {
		for x := max(0, d-n+1); x <= min(d, n-1); x++ {
			out = append(out, uint8((d-x)*n+x))
		}
	}
	return out
}
