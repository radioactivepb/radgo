//go:build linux && (amd64 || arm64)

package vkvideo

import (
	"image"

	"git.radon.win/radon/radgo/internal/chelper"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video/internal/h264"
	"git.radon.win/radon/radgo/radlib/video/internal/h265"
)

// h265Codec tells Vulkan what package h265 finds in a stream.
type h265Codec struct {
	d      *h265.Decoder
	color  media.ColorInfo // of the track, for streams that don't say
	frames slotFrames

	params *h265Params
	looks  map[*h265.SPS]*look
}

// h265Params are the parameter sets that a picture may use: its VPS and SPS,
// and all PPSs of that.
type h265Params struct {
	vps *h265.VPS // nil if the stream has none
	sps *h265.SPS
	pps [64]*h265.PPS
}

func newH265(t media.Track) (codec, error) {
	d, err := h265.NewDecoder(t.CodecPrivate)
	if err != nil {
		return nil, wrong(err, h265.ErrUnsupported)
	}
	return &h265Codec{d: d, color: t.Color}, nil
}

func (c *h265Codec) reset() {
	c.d.Reset()
	c.frames.clear()
}

func (c *h265Codec) stream() (stream, bool) {
	for _, s := range c.d.Sets().SPS {
		if s != nil {
			return h265Stream(s), true
		}
	}
	return stream{}, false
}

func h265Stream(s *h265.SPS) stream {
	luma, chroma := s.BitDepth()
	v := stream{
		op: opH265, chroma: 1 << s.ChromaFormatIDC, bits: uint32(luma), size: image.Pt(int(s.PicWidthInLumaSamples), int(s.PicHeightInLumaSamples)),
		slots: s.DPBSize(), refs: max(s.DPBSize()-1, 1), level: uint32(s.ProfileTierLevel.StdLevelIDC()),
	}
	if s.ChromaFormatIDC != 0 && luma != chroma {
		v.bits = 0 // no driver has it
	}
	// The simplest profile that has all of the stream: more drivers have it.
	const main, main10, extended, screen = 1, 2, 4, 9
	switch {
	case s.SPSSCCExtensionFlag:
		v.profile = screen
	case s.SPSRangeExtensionFlag || s.ChromaFormatIDC != 1 || luma > 10 || chroma > 10 || s.ProfileTierLevel.GeneralProfileIDC > 3:
		v.profile = extended
	case luma > 8 || chroma > 8:
		v.profile = main10
	default:
		v.profile = main
	}
	return v
}

func (c *h265Codec) look(s *h265.SPS) *look {
	if l := c.looks[s]; l != nil {
		return l
	}
	x, y, w, h := s.Crop()
	l := &look{crop: image.Rect(x, y, x+w, y+h), gray: s.ChromaFormatIDC == 0, color: c.color}
	if v := s.VUI; v != nil {
		if v.AspectRatioInfoPresentFlag {
			sw, sh := h264.SampleAspect(v.AspectRatioIDC, v.SARWidth, v.SARHeight)
			l.render = aspect(w, h, sw, sh)
		}
		if v.VideoSignalTypePresentFlag {
			l.color.FullRange = v.VideoFullRangeFlag
		}
		if v.ColourDescriptionPresentFlag {
			l.color.Primaries, l.color.Transfer, l.color.Matrix = int(v.ColourPrimaries), int(v.TransferCharacteristics), int(v.MatrixCoeffs)
		}
		l.chroma = chromaSite(v.ChromaLocInfoPresentFlag, v.ChromaSampleLocTypeTopField)
	}
	if len(c.looks) > 32 || c.looks == nil {
		c.looks = map[*h265.SPS]*look{}
	}
	c.looks[s] = l
	return l
}

func (c *h265Codec) next(p media.Packet) ([]step, error) {
	pics, err := c.d.Decode(p)
	var steps []step
	for i := range pics {
		v := &pics[i]
		before := c.show(v.Before)
		frame, gone := c.frames.put(v.Slot)
		steps = append(steps, step{events: append(before, gone...)}, step{pic: c.picture(v, frame, p.Data), events: c.show(v.After)})
	}
	return steps, wrong(err, h265.ErrUnsupported)
}

func (c *h265Codec) drain() []step {
	s := step{events: c.show(c.d.Drain())}
	c.frames.clear()
	return []step{s}
}

func (c *h265Codec) show(out []h265.Output) (e []event) {
	for _, o := range out {
		e = append(e, event{frame: c.frames.in[o.Slot], show: true})
	}
	return e
}

func (c *h265Codec) picture(p *h265.Picture, frame uint64, data []byte) *picture {
	now := h265Params{vps: p.VPS, sps: p.SPS}
	for i, s := range c.d.Sets().PPS {
		if s != nil && s.PPSSeqParameterSetID == p.SPS.SPSSeqParameterSetID {
			now.pps[i] = s
		}
	}
	now.pps[p.PPS.PPSPicParameterSetID] = p.PPS // a later picture of the packet may have changed it
	if c.params == nil || *c.params != now {
		c.params = &now
	}
	s := h265Stream(p.SPS)
	v := &picture{
		stream: s, coded: s.size, look: c.look(p.SPS), params: c.params, makeParams: c.params.write,
		frame: frame, slot: p.Slot, ref: p.Info.IsReference, startCodes: true,
		scan: scan{p.Interlaced, p.TopFirst},
	}
	for _, n := range p.Slices {
		v.data = append(v.data, data[n.Offset:][:n.Size])
	}
	v.info = func(b *chelper.Batch, offsets []uint32, known func(int) bool) ptr {
		op, o := chelper.Slice[uint32](b, len(offsets))
		copy(o, offsets)
		sp, s := chelper.New[stdDecodeH265PictureInfo](b)
		*s = h265PictureInfo(p, known)
		ip, i := chelper.New[videoDecodeH265PictureInfo](b)
		*i = videoDecodeH265PictureInfo{SType: 1000187004, PStdPictureInfo: sp, SliceSegmentCount: uint32(len(o)), PSliceSegmentOffsets: op}
		return ip
	}
	v.setup = func(b *chelper.Batch) ptr {
		return h265Slot(b, h265.ReferenceInfo{PicOrderCntVal: p.Info.PicOrderCntVal})
	}
	for _, r := range p.References {
		if !r.Missing { // nothing was decoded there
			v.refs = append(v.refs, reference{slot: r.Slot, n: 1, optional: true, info: func(b *chelper.Batch) ptr { return h265Slot(b, r.Info()) }})
		}
	}
	return v
}

func h265Slot(b *chelper.Batch, r h265.ReferenceInfo) ptr {
	sp, v := chelper.New[stdDecodeH265ReferenceInfo](b)
	*v = h265ReferenceInfo(r)
	ip, i := chelper.New[videoDecodeH265DpbSlotInfo](b)
	*i = videoDecodeH265DpbSlotInfo{SType: 1000187005, PStdReferenceInfo: sp}
	return ip
}

func h265ReferenceInfo(r h265.ReferenceInfo) stdDecodeH265ReferenceInfo {
	return stdDecodeH265ReferenceInfo{Flags: flags(r.UsedForLongTermReference, r.UnusedForReference), PicOrderCntVal: r.PicOrderCntVal}
}

// h265PictureInfo writes the picture info. A reference that isn't there is
// replaced by the one next to it in time, so that the card always has a
// picture to look at.
func h265PictureInfo(p *h265.Picture, known func(int) bool) stdDecodeH265PictureInfo {
	i := &p.Info
	v := stdDecodeH265PictureInfo{
		Flags:                  flags(i.IrapPicFlag, i.IdrPicFlag, i.IsReference, i.ShortTermRefPicSetSPSFlag),
		SpsVideoParameterSetId: i.SPSVideoParameterSetID, PpsSeqParameterSetId: i.PPSSeqParameterSetID, PpsPicParameterSetId: i.PPSPicParameterSetID,
		NumDeltaPocsOfRefRpsIdx: i.NumDeltaPocsOfRefRpsIdx, PicOrderCntVal: i.PicOrderCntVal, NumBitsForSTRefPicSetInSlice: i.NumBitsForSTRefPicSetInSlice,
		RefPicSetStCurrBefore: i.RefPicSetStCurrBefore, RefPicSetStCurrAfter: i.RefPicSetStCurrAfter, RefPicSetLtCurr: i.RefPicSetLtCurr,
	}
	there := func(slot uint8) bool {
		for _, r := range p.References {
			if r.Slot == int(slot) {
				return !r.Missing && known(r.Slot)
			}
		}
		return false
	}
	instead := uint8(h265.NoReference)
	var gap int64
	for _, r := range p.References {
		if !there(uint8(r.Slot)) {
			continue
		}
		if g := max(int64(r.POC)-int64(i.PicOrderCntVal), int64(i.PicOrderCntVal)-int64(r.POC)); instead == h265.NoReference || g < gap {
			instead, gap = uint8(r.Slot), g
		}
	}
	for _, l := range []*[h265.MaxCurrRefs]uint8{&v.RefPicSetStCurrBefore, &v.RefPicSetStCurrAfter, &v.RefPicSetLtCurr} {
		for k, slot := range l {
			if slot != h265.NoReference && !there(slot) {
				l[k] = instead
			}
		}
	}
	return v
}

// write writes the parameter sets for Vulkan.
func (c *h265Params) write(b *chelper.Batch) ptr {
	var pps []*h265.PPS
	for _, p := range c.pps {
		if p != nil {
			if p.Check(c.sps) == nil { // the others can't be used
				pps = append(pps, p)
			}
		}
	}
	vp, v := chelper.New[stdH265VideoParameterSet](b)
	*v = h265VPS(b, c.vps, c.sps)
	sp, s := chelper.New[stdH265SequenceParameterSet](b)
	*s = h265SPS(b, c.sps)
	pp, list := chelper.Slice[stdH265PictureParameterSet](b, len(pps))
	for i, p := range pps {
		list[i] = h265PPS(b, p, c.sps)
	}
	ap, a := chelper.New[videoDecodeH265SessionParametersAddInfo](b)
	*a = videoDecodeH265SessionParametersAddInfo{
		SType: 1000187002, StdVPSCount: 1, PStdVPSs: vp, StdSPSCount: 1, PStdSPSs: sp, StdPPSCount: uint32(len(pps)), PStdPPSs: pp,
	}
	ip, i := chelper.New[videoDecodeH265SessionParametersCreateInfo](b)
	*i = videoDecodeH265SessionParametersCreateInfo{SType: 1000187001, MaxStdVPSCount: 1, MaxStdSPSCount: 1, MaxStdPPSCount: uint32(len(pps)), PParametersAddInfo: ap}
	return ip
}

// h265VPS makes one up from the SPS if the stream has none: decoding doesn't
// need it.
func h265VPS(b *chelper.Batch, v *h265.VPS, s *h265.SPS) stdH265VideoParameterSet {
	if v == nil {
		return stdH265VideoParameterSet{
			Flags: flags(s.SPSTemporalIDNestingFlag), VpsVideoParameterSetId: s.SPSVideoParameterSetID, VpsMaxSubLayersMinus1: s.SPSMaxSubLayersMinus1,
			PDecPicBufMgr: h265Buffers(b, &s.DecPicBufMgr), PProfileTierLevel: h265Level(b, &s.ProfileTierLevel),
		}
	}
	return stdH265VideoParameterSet{
		Flags:                  flags(v.VPSTemporalIDNestingFlag, v.VPSSubLayerOrderingInfoPresentFlag, v.VPSTimingInfoPresentFlag, v.VPSPocProportionalToTimingFlag),
		VpsVideoParameterSetId: v.VPSVideoParameterSetID, VpsMaxSubLayersMinus1: v.VPSMaxSubLayersMinus1, VpsNumUnitsInTick: v.VPSNumUnitsInTick,
		VpsTimeScale: v.VPSTimeScale, VpsNumTicksPocDiffOneMinus1: v.VPSNumTicksPocDiffOneMinus1,
		PDecPicBufMgr: h265Buffers(b, &v.DecPicBufMgr), PProfileTierLevel: h265Level(b, &v.ProfileTierLevel),
	}
}

func h265Buffers(b *chelper.Batch, m *h265.DecPicBufMgr) ptr {
	p, v := chelper.New[stdH265DecPicBufMgr](b)
	*v = stdH265DecPicBufMgr{MaxLatencyIncreasePlus1: m.MaxLatencyIncreasePlus1, MaxDecPicBufferingMinus1: m.MaxDecPicBufferingMinus1, MaxNumReorderPics: m.MaxNumReorderPics}
	return p
}

func h265Level(b *chelper.Batch, l *h265.ProfileTierLevel) ptr {
	p, v := chelper.New[stdH265ProfileTierLevel](b)
	*v = stdH265ProfileTierLevel{
		Flags: flags(l.GeneralTierFlag, l.GeneralProgressiveSourceFlag, l.GeneralInterlacedSourceFlag, l.GeneralNonPackedConstraintFlag,
			l.GeneralFrameOnlyConstraintFlag),
		GeneralProfileIdc: uint32(l.GeneralProfileIDC), GeneralLevelIdc: uint32(l.StdLevelIDC()),
	}
	return p
}

// h265SPS leaves out the VUI, which has nothing for decoding. If the stream
// uses the default scaling lists, these are given as if it had them inside.
func h265SPS(b *chelper.Batch, s *h265.SPS) stdH265SequenceParameterSet {
	v := stdH265SequenceParameterSet{
		Flags: flags(s.SPSTemporalIDNestingFlag, s.SeparateColourPlaneFlag, s.ConformanceWindowFlag, s.SPSSubLayerOrderingInfoPresentFlag,
			s.ScalingListEnabledFlag, s.ScalingLists != nil, s.AMPEnabledFlag, s.SampleAdaptiveOffsetEnabledFlag, s.PCMEnabledFlag,
			s.PCMLoopFilterDisabledFlag, s.LongTermRefPicsPresentFlag, s.SPSTemporalMVPEnabledFlag, s.StrongIntraSmoothingEnabledFlag, false,
			s.SPSExtensionPresentFlag, s.SPSRangeExtensionFlag, s.TransformSkipRotationEnabledFlag, s.TransformSkipContextEnabledFlag,
			s.ImplicitRDPCMEnabledFlag, s.ExplicitRDPCMEnabledFlag, s.ExtendedPrecisionProcessingFlag, s.IntraSmoothingDisabledFlag,
			s.HighPrecisionOffsetsEnabledFlag, s.PersistentRiceAdaptationEnabledFlag, s.CabacBypassAlignmentEnabledFlag, s.SPSSCCExtensionFlag,
			s.SPSCurrPicRefEnabledFlag, s.PaletteModeEnabledFlag, s.SPSPalettePredictorInitializersPresentFlag, s.IntraBoundaryFilteringDisabledFlag),
		ChromaFormatIdc: uint32(s.ChromaFormatIDC), PicWidthInLumaSamples: s.PicWidthInLumaSamples, PicHeightInLumaSamples: s.PicHeightInLumaSamples,
		SpsVideoParameterSetId: s.SPSVideoParameterSetID, SpsMaxSubLayersMinus1: s.SPSMaxSubLayersMinus1, SpsSeqParameterSetId: s.SPSSeqParameterSetID,
		BitDepthLumaMinus8: s.BitDepthLumaMinus8, BitDepthChromaMinus8: s.BitDepthChromaMinus8, Log2MaxPicOrderCntLsbMinus4: s.Log2MaxPicOrderCntLsbMinus4,
		Log2MinLumaCodingBlockSizeMinus3: s.Log2MinLumaCodingBlockSizeMinus3, Log2DiffMaxMinLumaCodingBlockSize: s.Log2DiffMaxMinLumaCodingBlockSize,
		Log2MinLumaTransformBlockSizeMinus2: s.Log2MinLumaTransformBlockSizeMinus2, Log2DiffMaxMinLumaTransformBlockSize: s.Log2DiffMaxMinLumaTransformBlockSize,
		MaxTransformHierarchyDepthInter: s.MaxTransformHierarchyDepthInter, MaxTransformHierarchyDepthIntra: s.MaxTransformHierarchyDepthIntra,
		NumShortTermRefPicSets: s.NumShortTermRefPicSets, NumLongTermRefPicsSps: s.NumLongTermRefPicsSPS,
		PcmSampleBitDepthLumaMinus1: s.PCMSampleBitDepthLumaMinus1, PcmSampleBitDepthChromaMinus1: s.PCMSampleBitDepthChromaMinus1,
		Log2MinPcmLumaCodingBlockSizeMinus3: s.Log2MinPCMLumaCodingBlockSizeMinus3, Log2DiffMaxMinPcmLumaCodingBlockSize: s.Log2DiffMaxMinPCMLumaCodingBlockSize,
		PaletteMaxSize: s.PaletteMaxSize, DeltaPaletteMaxPredictorSize: s.DeltaPaletteMaxPredictorSize,
		MotionVectorResolutionControlIdc: s.MotionVectorResolutionControlIDC, SpsNumPalettePredictorInitializersMinus1: s.SPSNumPalettePredictorInitializersMinus1,
		ConfWinLeftOffset: s.ConfWinLeftOffset, ConfWinRightOffset: s.ConfWinRightOffset, ConfWinTopOffset: s.ConfWinTopOffset, ConfWinBottomOffset: s.ConfWinBottomOffset,
		PProfileTierLevel: h265Level(b, &s.ProfileTierLevel), PDecPicBufMgr: h265Buffers(b, &s.DecPicBufMgr), PScalingLists: h265Lists(b, s.ScalingLists),
		PPredictorPaletteEntries: h265Palette(b, s.PredictorPaletteEntries),
	}
	if s.ChromaFormatIDC == 0 { // it means nothing, but the session is for one depth
		v.BitDepthChromaMinus8 = v.BitDepthLumaMinus8
	}
	if n := len(s.ShortTermRefPicSets); n > 0 {
		var sets []stdH265ShortTermRefPicSet
		v.PShortTermRefPicSet, sets = chelper.Slice[stdH265ShortTermRefPicSet](b, n)
		for i := range s.ShortTermRefPicSets[:len(sets)] {
			sets[i] = h265RefPicSet(&s.ShortTermRefPicSets[i])
		}
	}
	if s.LongTermRefPicsPresentFlag {
		var l *stdH265LongTermRefPicsSps
		v.PLongTermRefPicsSps, l = chelper.New[stdH265LongTermRefPicsSps](b)
		*l = stdH265LongTermRefPicsSps{UsedByCurrPicLtSpsFlag: s.UsedByCurrPicLtSPSFlag, LtRefPicPocLsbSps: s.LtRefPicPocLsbSPS}
	}
	return v
}

func h265RefPicSet(r *h265.ShortTermRefPicSet) stdH265ShortTermRefPicSet {
	return stdH265ShortTermRefPicSet{
		Flags: flags(r.InterRefPicSetPredictionFlag, r.DeltaRpsSign), DeltaIdxMinus1: r.DeltaIdxMinus1, UseDeltaFlag: uint16(r.UseDeltaFlag),
		AbsDeltaRpsMinus1: r.AbsDeltaRpsMinus1, UsedByCurrPicFlag: uint16(r.UsedByCurrPicFlag), UsedByCurrPicS0Flag: r.UsedByCurrPicS0Flag,
		UsedByCurrPicS1Flag: r.UsedByCurrPicS1Flag, NumNegativePics: r.NumNegativePics, NumPositivePics: r.NumPositivePics,
		DeltaPocS0Minus1: r.DeltaPocS0Minus1, DeltaPocS1Minus1: r.DeltaPocS1Minus1,
	}
}

func h265PPS(b *chelper.Batch, p *h265.PPS, s *h265.SPS) stdH265PictureParameterSet {
	v := stdH265PictureParameterSet{
		Flags: flags(p.DependentSliceSegmentsEnabledFlag, p.OutputFlagPresentFlag, p.SignDataHidingEnabledFlag, p.CabacInitPresentFlag,
			p.ConstrainedIntraPredFlag, p.TransformSkipEnabledFlag, p.CuQpDeltaEnabledFlag, p.PPSSliceChromaQpOffsetsPresentFlag, p.WeightedPredFlag,
			p.WeightedBipredFlag, p.TransquantBypassEnabledFlag, p.TilesEnabledFlag, p.EntropyCodingSyncEnabledFlag, p.UniformSpacingFlag,
			p.LoopFilterAcrossTilesEnabledFlag, p.PPSLoopFilterAcrossSlicesEnabledFlag, p.DeblockingFilterControlPresentFlag,
			p.DeblockingFilterOverrideEnabledFlag, p.PPSDeblockingFilterDisabledFlag, p.ScalingLists != nil, p.ListsModificationPresentFlag,
			p.SliceSegmentHeaderExtensionPresentFlag, p.PPSExtensionPresentFlag, p.CrossComponentPredictionEnabledFlag, p.ChromaQpOffsetListEnabledFlag,
			p.PPSCurrPicRefEnabledFlag, p.ResidualAdaptiveColourTransformEnabledFlag, p.PPSSliceActQpOffsetsPresentFlag,
			p.PPSPalettePredictorInitializersPresentFlag, p.MonochromePaletteFlag, p.PPSRangeExtensionFlag),
		PpsPicParameterSetId: p.PPSPicParameterSetID, PpsSeqParameterSetId: p.PPSSeqParameterSetID, SpsVideoParameterSetId: s.SPSVideoParameterSetID,
		NumExtraSliceHeaderBits: p.NumExtraSliceHeaderBits, NumRefIdxL0DefaultActiveMinus1: p.NumRefIdxL0DefaultActiveMinus1,
		NumRefIdxL1DefaultActiveMinus1: p.NumRefIdxL1DefaultActiveMinus1, InitQpMinus26: p.InitQpMinus26, DiffCuQpDeltaDepth: p.DiffCuQpDeltaDepth,
		PpsCbQpOffset: p.PPSCbQpOffset, PpsCrQpOffset: p.PPSCrQpOffset, PpsBetaOffsetDiv2: p.PPSBetaOffsetDiv2, PpsTcOffsetDiv2: p.PPSTcOffsetDiv2,
		Log2ParallelMergeLevelMinus2: p.Log2ParallelMergeLevelMinus2, Log2MaxTransformSkipBlockSizeMinus2: p.Log2MaxTransformSkipBlockSizeMinus2,
		DiffCuChromaQpOffsetDepth: p.DiffCuChromaQpOffsetDepth, ChromaQpOffsetListLenMinus1: p.ChromaQpOffsetListLenMinus1,
		CbQpOffsetList: p.CbQpOffsetList, CrQpOffsetList: p.CrQpOffsetList, Log2SaoOffsetScaleLuma: p.Log2SaoOffsetScaleLuma,
		Log2SaoOffsetScaleChroma: p.Log2SaoOffsetScaleChroma, PpsActYQpOffsetPlus5: p.PPSActYQpOffsetPlus5, PpsActCbQpOffsetPlus5: p.PPSActCbQpOffsetPlus5,
		PpsActCrQpOffsetPlus3: p.PPSActCrQpOffsetPlus3, PpsNumPalettePredictorInitializers: p.PPSNumPalettePredictorInitializers,
		LumaBitDepthEntryMinus8: p.LumaBitDepthEntryMinus8, ChromaBitDepthEntryMinus8: p.ChromaBitDepthEntryMinus8,
		NumTileColumnsMinus1: p.NumTileColumnsMinus1, NumTileRowsMinus1: p.NumTileRowsMinus1,
		PScalingLists: h265Lists(b, p.ScalingLists), PPredictorPaletteEntries: h265Palette(b, p.PredictorPaletteEntries),
	}
	// The sizes are given for tiles of one size too, where drivers can work
	// them out themselves.
	if widths, heights, err := p.Tiles(s); err == nil {
		for i, w := range widths[:len(widths)-1] {
			v.ColumnWidthMinus1[i] = uint16(w - 1)
		}
		for i, h := range heights[:len(heights)-1] {
			v.RowHeightMinus1[i] = uint16(h - 1)
		}
	}
	return v
}

func h265Lists(b *chelper.Batch, l *h265.ScalingLists) ptr {
	if l == nil {
		return 0
	}
	p, v := chelper.New[stdH265ScalingLists](b)
	*v = stdH265ScalingLists(*l)
	return p
}

func h265Palette(b *chelper.Batch, l *[3][h265.PaletteSize]uint16) ptr {
	if l == nil {
		return 0
	}
	p, v := chelper.New[stdH265PredictorPaletteEntries](b)
	v.PredictorPaletteEntries = *l
	return p
}
