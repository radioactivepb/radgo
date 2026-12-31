//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"image"
	"math/bits"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
)

// av1Codec tells Vulkan what package av1hdr finds in a stream.
type av1Codec struct {
	d      av1hdr.Decoder
	color  media.ColorInfo // of the track, for streams that don't say
	frames slotFrames
}

func newAV1(t media.Track) (codec, error) {
	c := &av1Codec{color: t.Color}
	if len(t.CodecPrivate) > 0 {
		if err := c.d.Configure(t.CodecPrivate); err != nil {
			return nil, wrong(err, av1hdr.ErrUnsupported)
		}
	}
	return c, nil
}

func (c *av1Codec) stream() (stream, bool) {
	s := c.d.Sequence()
	if s == nil {
		return stream{}, false
	}
	return av1Stream(s), true
}

func av1Stream(s *av1hdr.SequenceHeader) stream {
	return stream{
		op: opAV1, profile: uint32(s.Profile), grain: s.FilmGrainParamsPresent, bits: uint32(s.Color.BitDepth),
		chroma: chromaFlag(s.Color.Monochrome, s.Color.SubsamplingX, s.Color.SubsamplingY),
		size:   image.Pt(int(s.MaxFrameWidthMinus1)+1, int(s.MaxFrameHeightMinus1)+1), slots: av1hdr.NumSlots, refs: 7, grows: true,
	}
}

func (c *av1Codec) drain() []step {
	c.reset()
	return nil
}

func (c *av1Codec) reset() {
	c.d.Reset()
	c.frames.clear()
}

func (c *av1Codec) next(p media.Packet) ([]step, error) {
	pics, err := c.d.Decode(p.Data)
	last := -1
	for i := range pics {
		if pics[i].Show {
			last = i // of several layers, the best
		}
	}
	var steps []step
	for i := range pics {
		v := &pics[i]
		var pic *picture
		if v.Slot >= 0 {
			frame, gone := c.frames.put(v.Slot)
			steps = append(steps, step{events: gone})
			pic = c.picture(v, frame, p.Data)
		}
		steps = append(steps, step{pic: pic, events: c.frames.after(v.ShownSlot, i == last, v.Free, p)})
	}
	return steps, wrong(err, av1hdr.ErrUnsupported)
}

func (c *av1Codec) picture(p *av1hdr.Picture, frame uint64, data []byte) *picture {
	h := &p.Header
	v := &picture{
		// The size is that after superres: the card works out the other.
		stream: av1Stream(p.Sequence), coded: image.Pt(p.Width, p.Height), look: c.look(p), params: p.Sequence, makeParams: func(b *chelper.Batch) ptr { return av1Params(b, p.Sequence) },
		frame: frame, slot: p.Slot, ref: h.RefreshFrameFlags != 0, grain: h.FilmGrain.ApplyGrain,
		data: [][]byte{data[p.Offset:][:p.Size]},
	}
	v.info = func(b *chelper.Batch, pieces []uint32, _ func(int) bool) ptr {
		sp, s := chelper.New[stdDecodeAV1PictureInfo](b)
		*s = av1PictureInfo(b, p.Sequence, h, v.grain)
		op, offsets := chelper.Slice[uint32](b, len(p.Tiles))
		zp, sizes := chelper.Slice[uint32](b, len(p.Tiles))
		for k := range offsets[:min(len(offsets), len(sizes))] {
			offsets[k], sizes[k] = pieces[0]+uint32(p.Tiles[k].Offset-p.Offset), uint32(p.Tiles[k].Size)
		}
		ip, i := chelper.New[videoDecodeAV1PictureInfo](b)
		// The first piece begins with the frame header OBU. Tile offsets
		// and the header offset are both relative to SrcBufferOffset.
		*i = videoDecodeAV1PictureInfo{SType: 1000512001, PStdPictureInfo: sp, FrameHeaderOffset: pieces[0], TileCount: uint32(len(p.Tiles)), PTileOffsets: op, PTileSizes: zp}
		for k, slot := range p.RefSlots {
			i.ReferenceNameSlotIndices[k] = int32(slot)
		}
		return ip
	}
	v.setup = func(b *chelper.Batch) ptr { return av1Slot(b, &p.Info) }
	v.refs = namedSlots(p.RefSlots[:], func(name int) func(*chelper.Batch) ptr {
		return func(b *chelper.Batch) ptr { return av1Slot(b, &p.Refs[h.RefFrameIdx[name]].Info) }
	})
	return v
}

func (c *av1Codec) look(p *av1hdr.Picture) *look {
	k := &p.Sequence.Color
	l := &look{crop: image.Rect(0, 0, p.Width, p.Height), gray: k.Monochrome, color: c.color}
	if p.RenderWidth != p.Width || p.RenderHeight != p.Height {
		l.render = image.Pt(p.RenderWidth, p.RenderHeight)
	}
	l.color.FullRange = k.ColorRange
	if k.ColorDescriptionPresent {
		l.color.Primaries, l.color.Transfer, l.color.Matrix = int(k.ColorPrimaries), int(k.TransferCharacteristics), int(k.MatrixCoefficients)
	}
	l.chroma = [4]video.ChromaSite{video.ChromaUnknown, video.ChromaLeft, video.ChromaTopLeft, video.ChromaUnknown}[k.ChromaSamplePosition&3]
	return l
}

func av1Slot(b *chelper.Batch, r *av1hdr.ReferenceInfo) ptr {
	sp, v := chelper.New[stdDecodeAV1ReferenceInfo](b)
	*v = av1ReferenceInfo(r)
	ip, i := chelper.New[videoDecodeAV1DpbSlotInfo](b)
	*i = videoDecodeAV1DpbSlotInfo{SType: 1000512005, PStdReferenceInfo: sp}
	return ip
}

func av1ReferenceInfo(r *av1hdr.ReferenceInfo) stdDecodeAV1ReferenceInfo {
	return stdDecodeAV1ReferenceInfo{
		Flags: flags(r.DisableFrameEndUpdateCdf, r.SegmentationEnabled), FrameType: r.FrameType, RefFrameSignBias: r.RefFrameSignBias,
		OrderHint: r.OrderHint, SavedOrderHints: r.SavedOrderHints,
	}
}

// av1Params writes the sequence header for Vulkan. The timing is left out: it
// is nothing to a decoder.
func av1Params(b *chelper.Batch, s *av1hdr.SequenceHeader) ptr {
	sp, v := chelper.New[stdAV1SequenceHeader](b)
	*v = av1SequenceHeader(b, s)
	ip, i := chelper.New[videoDecodeAV1SessionParametersCreateInfo](b)
	*i = videoDecodeAV1SessionParametersCreateInfo{SType: 1000512004, PStdSequenceHeader: sp}
	return ip
}

func av1SequenceHeader(b *chelper.Batch, s *av1hdr.SequenceHeader) stdAV1SequenceHeader {
	cp, c := chelper.New[stdAV1ColorConfig](b)
	*c = av1ColorConfig(&s.Color)
	return stdAV1SequenceHeader{
		Flags: flags(s.StillPicture, s.ReducedStillPictureHeader, s.Use128x128Superblock, s.EnableFilterIntra, s.EnableIntraEdgeFilter,
			s.EnableInterintraCompound, s.EnableMaskedCompound, s.EnableWarpedMotion, s.EnableDualFilter, s.EnableOrderHint, s.EnableJntComp,
			s.EnableRefFrameMVs, s.FrameIDNumbersPresent, s.EnableSuperres, s.EnableCdef, s.EnableRestoration, s.FilmGrainParamsPresent, false,
			s.InitialDisplayDelayPresent),
		SeqProfile: uint32(s.Profile), FrameWidthBitsMinus1: s.FrameWidthBitsMinus1, FrameHeightBitsMinus1: s.FrameHeightBitsMinus1,
		MaxFrameWidthMinus1: s.MaxFrameWidthMinus1, MaxFrameHeightMinus1: s.MaxFrameHeightMinus1, DeltaFrameIdLengthMinus2: s.DeltaFrameIDLengthMinus2,
		AdditionalFrameIdLengthMinus1: s.AdditionalFrameIDLengthMinus1, OrderHintBitsMinus1: s.OrderHintBitsMinus1,
		SeqForceIntegerMv: s.SeqForceIntegerMV, SeqForceScreenContentTools: s.SeqForceScreenContentTools, PColorConfig: cp,
	}
}

func av1ColorConfig(c *av1hdr.ColorConfig) stdAV1ColorConfig {
	return stdAV1ColorConfig{
		Flags:    flags(c.Monochrome, c.ColorRange, c.SeparateUVDeltaQ, c.ColorDescriptionPresent),
		BitDepth: c.BitDepth, SubsamplingX: c.SubsamplingX, SubsamplingY: c.SubsamplingY, ColorPrimaries: uint32(c.ColorPrimaries),
		TransferCharacteristics: uint32(c.TransferCharacteristics), MatrixCoefficients: uint32(c.MatrixCoefficients), ChromaSamplePosition: uint32(c.ChromaSamplePosition),
	}
}

// av1PictureInfo writes the picture info. grain says that the driver is to add
// the film grain.
func av1PictureInfo(b *chelper.Batch, q *av1hdr.SequenceHeader, h *av1hdr.FrameHeader, grain bool) stdDecodeAV1PictureInfo {
	v := stdDecodeAV1PictureInfo{
		Flags: flags(h.ErrorResilientMode, h.DisableCdfUpdate, h.UseSuperres, h.RenderAndFrameSizeDifferent, h.AllowScreenContentTools,
			h.IsFilterSwitchable, h.ForceIntegerMV, h.FrameSizeOverride, h.BufferRemovalTimePresent, h.AllowIntrabc, h.FrameRefsShortSignaling,
			h.AllowHighPrecisionMV, h.IsMotionModeSwitchable, h.UseRefFrameMVs, h.DisableFrameEndUpdateCdf, h.AllowWarpedMotion, h.ReducedTxSet,
			h.ReferenceSelect, h.SkipModePresent, h.DeltaQPresent, h.DeltaLfPresent, h.DeltaLfMulti, h.Segmentation.Enabled, h.Segmentation.UpdateMap,
			h.Segmentation.TemporalUpdate, h.Segmentation.UpdateData, h.LoopRestoration.UsesLr, h.LoopRestoration.UsesChromaLr, grain),
		FrameType: uint32(h.FrameType), CurrentFrameId: h.CurrentFrameID, OrderHint: h.OrderHint, PrimaryRefFrame: h.PrimaryRefFrame,
		RefreshFrameFlags: h.RefreshFrameFlags, InterpolationFilter: uint32(h.InterpolationFilter), TxMode: uint32(h.TxMode), DeltaQRes: h.DeltaQRes,
		DeltaLfRes: h.DeltaLfRes, SkipModeFrame: h.SkipModeFrame, CodedDenom: h.CodedDenom, OrderHints: h.OrderHints,
	}
	copy(v.ExpectedFrameId[:], h.ExpectedFrameID[:])

	tp, t := chelper.New[stdAV1TileInfo](b)
	*t = stdAV1TileInfo{
		Flags: flags(h.TileInfo.UniformTileSpacing), TileCols: uint8(h.TileInfo.TileCols), TileRows: uint8(h.TileInfo.TileRows),
		ContextUpdateTileId: h.TileInfo.ContextUpdateTileID, TileSizeBytesMinus1: max(h.TileInfo.TileSizeBytes, 1) - 1,
		PMiColStarts: numbers(b, h.TileInfo.MiColStarts), PMiRowStarts: numbers(b, h.TileInfo.MiRowStarts),
		PWidthInSbsMinus1: numbers(b, h.TileInfo.WidthInSbsMinus1), PHeightInSbsMinus1: numbers(b, h.TileInfo.HeightInSbsMinus1),
	}
	qp, k := chelper.New[stdAV1Quantization](b)
	*k = av1Quantization(&h.Quantization)
	sp, s := chelper.New[stdAV1Segmentation](b)
	*s = stdAV1Segmentation{FeatureEnabled: h.Segmentation.FeatureEnabled, FeatureData: h.Segmentation.FeatureData}
	lp, l := chelper.New[stdAV1LoopFilter](b)
	*l = av1LoopFilter(&h.LoopFilter)
	cp, c := chelper.New[stdAV1CDEF](b)
	*c = av1CDEF(&h.CDEF)
	rp, r := chelper.New[stdAV1LoopRestoration](b)
	*r = av1LoopRestoration(&h.LoopRestoration)
	gp, g := chelper.New[stdAV1GlobalMotion](b)
	*g = stdAV1GlobalMotion{GmType: h.GlobalMotion.Type, GmParams: h.GlobalMotion.Params}
	v.PTileInfo, v.PQuantization, v.PSegmentation, v.PLoopFilter, v.PCDEF, v.PLoopRestoration, v.PGlobalMotion = tp, qp, sp, lp, cp, rp, gp
	if q.FilmGrainParamsPresent {
		var f *stdAV1FilmGrain
		v.PFilmGrain, f = chelper.New[stdAV1FilmGrain](b)
		*f = av1FilmGrain(&h.FilmGrain)
	}
	return v
}

func numbers(b *chelper.Batch, from []uint16) ptr {
	p, to := chelper.Slice[uint16](b, len(from))
	copy(to, from)
	return p
}

func av1Quantization(q *av1hdr.Quantization) stdAV1Quantization {
	return stdAV1Quantization{
		Flags: flags(q.UsingQMatrix, q.DiffUVDelta), BaseQIdx: q.BaseQIdx, DeltaQYDc: q.DeltaQYDc, DeltaQUDc: q.DeltaQUDc, DeltaQUAc: q.DeltaQUAc,
		DeltaQVDc: q.DeltaQVDc, DeltaQVAc: q.DeltaQVAc, QmY: q.QMY, QmU: q.QMU, QmV: q.QMV,
	}
}

func av1LoopFilter(l *av1hdr.LoopFilter) stdAV1LoopFilter {
	return stdAV1LoopFilter{
		Flags: flags(l.DeltaEnabled, l.DeltaUpdate), LoopFilterLevel: l.Level, LoopFilterSharpness: l.Sharpness, UpdateRefDelta: l.UpdateRefDelta,
		LoopFilterRefDeltas: l.RefDeltas, UpdateModeDelta: l.UpdateModeDelta, LoopFilterModeDeltas: l.ModeDeltas,
	}
}

func av1CDEF(c *av1hdr.CDEF) stdAV1CDEF {
	v := stdAV1CDEF{
		CdefDampingMinus3: c.DampingMinus3, CdefBits: c.Bits, CdefYPriStrength: c.YPriStrength, CdefYSecStrength: c.YSecStrength,
		CdefUvPriStrength: c.UVPriStrength, CdefUvSecStrength: c.UVSecStrength,
	}
	// Vulkan wants these as they are coded, where 3 stands for 4.
	for _, l := range []*[8]uint8{&v.CdefYSecStrength, &v.CdefUvSecStrength} {
		for i, s := range l {
			l[i] = min(s, 3)
		}
	}
	return v
}

func av1LoopRestoration(l *av1hdr.LoopRestoration) stdAV1LoopRestoration {
	var v stdAV1LoopRestoration
	for i := range l.Type {
		v.FrameRestorationType[i] = uint32(l.Type[i])
		if l.Size[i] >= 32 {
			v.LoopRestorationSize[i] = uint16(bits.Len16(l.Size[i]) - 1 - 5) // Vulkan wants log2(size) - 5
		}
	}
	return v
}

func av1FilmGrain(f *av1hdr.FilmGrain) stdAV1FilmGrain {
	v := stdAV1FilmGrain{
		Flags:              flags(f.ChromaScalingFromLuma, f.OverlapFlag, f.ClipToRestrictedRange, f.UpdateGrain),
		GrainScalingMinus8: f.GrainScalingMinus8, ArCoeffLag: f.ArCoeffLag, ArCoeffShiftMinus6: f.ArCoeffShiftMinus6, GrainScaleShift: f.GrainScaleShift,
		GrainSeed: f.GrainSeed, FilmGrainParamsRefIdx: f.ParamsRefIdx, NumYPoints: f.NumYPoints, PointYValue: f.PointYValue, PointYScaling: f.PointYScaling,
		NumCbPoints: f.NumCbPoints, PointCbValue: f.PointCbValue, PointCbScaling: f.PointCbScaling, NumCrPoints: f.NumCrPoints, PointCrValue: f.PointCrValue,
		PointCrScaling: f.PointCrScaling, CbMult: f.CbMult, CbLumaMult: f.CbLumaMult, CbOffset: f.CbOffset, CrMult: f.CrMult, CrLumaMult: f.CrLumaMult, CrOffset: f.CrOffset,
	}
	// The type is signed though 128 was added: the bits are what counts.
	for i, c := range f.ArCoeffsYPlus128 {
		v.ArCoeffsYPlus128[i] = int8(c)
	}
	for i := range f.ArCoeffsCbPlus128 {
		v.ArCoeffsCbPlus128[i], v.ArCoeffsCrPlus128[i] = int8(f.ArCoeffsCbPlus128[i]), int8(f.ArCoeffsCrPlus128[i])
	}
	return v
}
