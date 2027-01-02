//go:build linux && (amd64 || arm64)

package vaapi

import (
	"image"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/av1hdr"
	"git.radon.win/radon/radgo/radlib/video/internal/hwpic"
)

// av1Codec tells VA-API what package av1hdr finds in a stream.
type av1Codec struct {
	hwpic.AV1Steps[picture]
	color media.ColorInfo // of the track, for streams that don't say
}

func newAV1(t media.Track) (codec, error) {
	c := &av1Codec{color: t.Color}
	if len(t.CodecPrivate) > 0 {
		if err := c.D.Configure(t.CodecPrivate); err != nil {
			return nil, wrong(err, av1hdr.ErrUnsupported)
		}
	}
	return c, nil
}

func (c *av1Codec) stream() (stream, bool) {
	if s := c.D.Sequence(); s != nil {
		return av1Stream(s, image.Pt(int(s.MaxFrameWidthMinus1)+1, int(s.MaxFrameHeightMinus1)+1)), true
	}
	return stream{profiles: [3]uint32{profileAV1Profile0}, bits: 8}, false
}

func av1Stream(s *av1hdr.SequenceHeader, size image.Point) stream {
	v := stream{
		bits: int(s.Color.BitDepth), size: size, slots: av1hdr.NumSlots, grows: true,
	}
	if s.Profile == 0 && v.bits <= 10 {
		v.profiles = [3]uint32{profileAV1Profile0}
	}
	return v
}

func (c *av1Codec) drain() []step {
	c.Reset()
	return nil
}

func (c *av1Codec) reset() { c.Reset() }

func (c *av1Codec) next(p media.Packet) ([]step, error) {
	steps, err := c.Next(p, c.picture)
	return steps, wrong(err, av1hdr.ErrUnsupported)
}

func (c *av1Codec) picture(p *av1hdr.Picture, frame uint64, data []byte) *picture {
	v := &picture{
		stream: av1Stream(p.Sequence, c.Size(p)), look: hwpic.AV1(p, c.color), frame: frame, slot: p.Slot, grain: p.Header.FilmGrain.ApplyGrain,
		write: func(w *writer) { av1Write(w, p, data) },
	}
	for _, slot := range p.RefSlots {
		if slot >= 0 {
			v.refs = append(v.refs, reference{slot: slot})
		}
	}
	return v
}

// av1Write writes the buffers of a picture.
func av1Write(w *writer, p *av1hdr.Picture, packet []byte) {
	q, h := p.Sequence, &p.Header
	v := param[decPictureParameterBufferAV1](w, bufferPictureParameter)
	v.Profile, v.OrderHintBitsMinus1, v.MatrixCoefficients = q.Profile, q.OrderHintBitsMinus1, q.Color.MatrixCoefficients
	v.BitDepthIdx = (q.Color.BitDepth - 8) / 2
	v.SeqInfoFields = new(bits).flag(q.StillPicture, q.Use128x128Superblock, q.EnableFilterIntra, q.EnableIntraEdgeFilter,
		q.EnableInterintraCompound, q.EnableMaskedCompound, q.EnableDualFilter, q.EnableOrderHint, q.EnableJntComp, q.EnableCdef,
		q.Color.Monochrome, q.Color.ColorRange, q.Color.SubsamplingX != 0, q.Color.SubsamplingY != 0, false,
		q.FilmGrainParamsPresent).v
	v.CurrentFrame, v.CurrentDisplayPicture = w.current, w.shown
	v.FrameWidthMinus1, v.FrameHeightMinus1 = uint16(h.UpscaledWidth-1), uint16(h.FrameHeight-1)
	for i, r := range p.Refs {
		if v.RefFrameMap[i] = invalidID; r.Slot >= 0 {
			v.RefFrameMap[i] = w.surface(r.Slot)
		}
	}
	v.RefFrameIdx, v.PrimaryRefFrame, v.OrderHint = h.RefFrameIdx, h.PrimaryRefFrame, h.OrderHint

	s := &h.Segmentation
	v.SegInfo.SegmentInfoFields = new(bits).flag(s.Enabled, s.UpdateMap, s.TemporalUpdate, s.UpdateData).v
	v.SegInfo.FeatureData, v.SegInfo.FeatureMask = s.FeatureData, s.FeatureEnabled
	if h.FilmGrain.ApplyGrain {
		av1Grain(&v.FilmGrainInfo, &h.FilmGrain)
	}

	t := &h.TileInfo
	v.TileCols, v.TileRows, v.ContextUpdateTileId = uint8(t.TileCols), uint8(t.TileRows), t.ContextUpdateTileID
	copy(v.WidthInSbsMinus1[:], t.WidthInSbsMinus1)
	copy(v.HeightInSbsMinus1[:], t.HeightInSbsMinus1)
	v.PicInfoFields = new(bits).num(uint32(h.FrameType), 2).flag(h.ShowFrame, h.ShowableFrame, h.ErrorResilientMode, h.DisableCdfUpdate,
		h.AllowScreenContentTools, h.ForceIntegerMV, h.AllowIntrabc, h.UseSuperres, h.AllowHighPrecisionMV, h.IsMotionModeSwitchable,
		h.UseRefFrameMVs, h.DisableFrameEndUpdateCdf, t.UniformTileSpacing, h.AllowWarpedMotion).v
	v.SuperresScaleDenominator, v.InterpFilter = 8, h.InterpolationFilter
	if h.UseSuperres {
		v.SuperresScaleDenominator = h.SuperresDenom
	}

	l := &h.LoopFilter
	v.FilterLevel, v.FilterLevelU, v.FilterLevelV = [2]uint8(l.Level[:2]), l.Level[2], l.Level[3]
	v.LoopFilterInfoFields = uint8(new(bits).num(uint32(l.Sharpness), 3).flag(l.DeltaEnabled, l.DeltaUpdate).v)
	v.RefDeltas, v.ModeDeltas = l.RefDeltas, l.ModeDeltas
	z := &h.Quantization
	v.BaseQindex, v.YDcDeltaQ, v.UDcDeltaQ, v.UAcDeltaQ, v.VDcDeltaQ, v.VAcDeltaQ = z.BaseQIdx, z.DeltaQYDc, z.DeltaQUDc, z.DeltaQUAc, z.DeltaQVDc, z.DeltaQVAc
	if z.UsingQMatrix {
		v.QmatrixFields = uint16(new(bits).flag(true).num(uint32(z.QMY), 4).num(uint32(z.QMU), 4).num(uint32(z.QMV), 4).v)
	}
	v.ModeControlFields = new(bits).flag(h.DeltaQPresent).num(uint32(h.DeltaQRes), 2).flag(h.DeltaLfPresent).num(uint32(h.DeltaLfRes), 2).
		flag(h.DeltaLfMulti).num(uint32(h.TxMode), 2).flag(h.ReferenceSelect, h.ReducedTxSet, h.SkipModePresent).v

	c := &h.CDEF
	v.CdefDampingMinus3, v.CdefBits = c.DampingMinus3, c.Bits
	for i := range v.CdefYStrengths {
		// The secondary strength is as it is coded, where 3 stands for 4.
		v.CdefYStrengths[i] = c.YPriStrength[i]<<2 | min(c.YSecStrength[i], 3)
		v.CdefUvStrengths[i] = c.UVPriStrength[i]<<2 | min(c.UVSecStrength[i], 3)
	}
	r := &h.LoopRestoration
	v.LoopRestorationFields = uint16(new(bits).num(uint32(r.Type[0]), 2).num(uint32(r.Type[1]), 2).num(uint32(r.Type[2]), 2).
		num(uint32(r.UnitShift), 2).num(uint32(r.UVShift), 1).v)
	for i := range v.Wm {
		g := &h.GlobalMotion.Params[i+1]
		v.Wm[i].Wmtype, v.Wm[i].Invalid = uint32(h.GlobalMotion.Type[i+1]), one(!av1hdr.WarpValid(g))
		copy(v.Wm[i].Wmmat[:], g[:])
	}

	for _, t := range p.Tiles {
		v := slice[sliceParameterBufferAV1](w, packet[t.Offset:][:t.Size])
		v.SliceDataSize = uint32(t.Size)
		v.TileRow, v.TileColumn = uint16(t.Row), uint16(t.Col)
	}
}

func av1Grain(v *filmGrainStructAV1, f *av1hdr.FilmGrain) {
	v.FilmGrainInfoFields = new(bits).flag(true, f.ChromaScalingFromLuma).num(uint32(f.GrainScalingMinus8), 2).num(uint32(f.ArCoeffLag), 2).
		num(uint32(f.ArCoeffShiftMinus6), 2).num(uint32(f.GrainScaleShift), 2).flag(f.OverlapFlag, f.ClipToRestrictedRange).v
	v.GrainSeed = f.GrainSeed
	v.NumYPoints, v.PointYValue, v.PointYScaling = f.NumYPoints, f.PointYValue, f.PointYScaling
	v.NumCbPoints, v.PointCbValue, v.PointCbScaling = f.NumCbPoints, f.PointCbValue, f.PointCbScaling
	v.NumCrPoints, v.PointCrValue, v.PointCrScaling = f.NumCrPoints, f.PointCrValue, f.PointCrScaling
	for i, c := range f.ArCoeffsYPlus128 {
		v.ArCoeffsY[i] = int8(int(c) - 128)
	}
	for i := range f.ArCoeffsCbPlus128 {
		v.ArCoeffsCb[i], v.ArCoeffsCr[i] = int8(int(f.ArCoeffsCbPlus128[i])-128), int8(int(f.ArCoeffsCrPlus128[i])-128)
	}
	v.CbMult, v.CbLumaMult, v.CbOffset = f.CbMult, f.CbLumaMult, f.CbOffset
	v.CrMult, v.CrLumaMult, v.CrOffset = f.CrMult, f.CrLumaMult, f.CrOffset
}
