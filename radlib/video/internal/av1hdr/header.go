package av1hdr

// Frame types (frame_type).
const (
	KeyFrame       = 0
	InterFrame     = 1
	IntraOnlyFrame = 2
	SwitchFrame    = 3
)

// Reference names (ref_frame).
const (
	IntraFrame   = 0
	LastFrame    = 1
	Last2Frame   = 2
	Last3Frame   = 3
	GoldenFrame  = 4
	BwdRefFrame  = 5
	AltRef2Frame = 6
	AltRefFrame  = 7
)

// Interpolation filters (interpolation_filter).
const (
	EightTap       = 0
	EightTapSmooth = 1
	EightTapSharp  = 2
	Bilinear       = 3
	Switchable     = 4
)

// Transform modes (TxMode).
const (
	Only4x4      = 0
	TxLargest    = 1
	TxModeSelect = 2
)

// Loop restoration types (FrameRestorationType).
const (
	RestoreNone       = 0
	RestoreWiener     = 1
	RestoreSgrproj    = 2
	RestoreSwitchable = 3
)

// Warp model types (GmType).
const (
	Identity    = 0
	Translation = 1
	RotZoom     = 2
	Affine      = 3
)

// PrimaryRefNone is primary_ref_frame for a frame that starts from defaults.
const PrimaryRefNone = 7

const (
	numRefFrames        = 8
	refsPerFrame        = 7
	totalRefsPerFrame   = 8
	maxSegments         = 8
	segLvlMax           = 8
	segLvlRefFrame      = 5
	maxTileWidth        = 4096
	maxTileArea         = 4096 * 2304
	maxTileCols         = 64
	maxTileRows         = 64
	allFrames           = 1<<numRefFrames - 1
	superresNum         = 8
	superresDenomMin    = 9
	warpedModelPrecBits = 16
	restorationTileMax  = 256
	gmAbsTransBits      = 12
	gmAbsTransOnlyBits  = 9
	gmAbsAlphaBits      = 12
	gmAlphaPrecBits     = 15
	gmTransPrecBits     = 6
	gmTransOnlyPrecBits = 3
)

var (
	remapLrType   = [4]uint8{RestoreNone, RestoreSwitchable, RestoreWiener, RestoreSgrproj}
	featureBits   = [segLvlMax]int{8, 6, 6, 6, 6, 3, 0, 0}
	featureSigned = [segLvlMax]bool{true, true, true, true, true, false, false, false}
	featureMax    = [segLvlMax]int{255, 63, 63, 63, 63, 7, 0, 0}
	refFrameList  = [refsPerFrame - 2]int{Last2Frame, Last3Frame, BwdRefFrame, AltRef2Frame, AltRefFrame}

	defaultRefDeltas = [totalRefsPerFrame]int8{1, 0, 0, 0, -1, 0, -1, -1}
)

// TileInfo is tile_info.
type TileInfo struct {
	UniformTileSpacing         bool
	TileCols, TileRows         int
	TileColsLog2, TileRowsLog2 uint8
	// MiColStarts and MiRowStarts are in units of 4 luma samples and have
	// one element more than there are columns and rows.
	MiColStarts, MiRowStarts []uint16
	// The sizes of the columns and rows in superblocks, less one.
	WidthInSbsMinus1, HeightInSbsMinus1 []uint16
	ContextUpdateTileID                 uint16
	TileSizeBytes                       uint8 // 1 to 4, or 0 with one tile
}

// Quantization is quantization_params.
type Quantization struct {
	BaseQIdx             uint8
	DeltaQYDc            int8
	DiffUVDelta          bool
	DeltaQUDc, DeltaQUAc int8
	DeltaQVDc, DeltaQVAc int8
	UsingQMatrix         bool
	QMY, QMU, QMV        uint8
}

// Segmentation is segmentation_params.
type Segmentation struct {
	Enabled        bool
	UpdateMap      bool
	TemporalUpdate bool
	UpdateData     bool
	// FeatureEnabled has bit j of element i set where feature j is on in
	// segment i.
	FeatureEnabled  [maxSegments]uint8
	FeatureData     [maxSegments][segLvlMax]int16
	SegIDPreSkip    bool
	LastActiveSegID uint8
}

// LoopFilter is loop_filter_params.
type LoopFilter struct {
	Level        [4]uint8
	Sharpness    uint8
	DeltaEnabled bool
	DeltaUpdate  bool
	// UpdateRefDelta and UpdateModeDelta have a bit for each delta this
	// frame coded.
	UpdateRefDelta  uint8
	RefDeltas       [totalRefsPerFrame]int8
	UpdateModeDelta uint8
	ModeDeltas      [2]int8
}

// CDEF is cdef_params. The secondary strengths are as derived: a coded 3
// is 4.
type CDEF struct {
	DampingMinus3 uint8
	Bits          uint8
	YPriStrength  [8]uint8
	YSecStrength  [8]uint8
	UVPriStrength [8]uint8
	UVSecStrength [8]uint8
}

// LoopRestoration is lr_params.
type LoopRestoration struct {
	Type         [3]uint8 // FrameRestorationType
	Size         [3]uint16
	UnitShift    uint8 // lr_unit_shift with lr_unit_extra_shift
	UVShift      uint8
	UsesLr       bool
	UsesChromaLr bool
}

// GlobalMotion is global_motion_params, indexed by reference name.
type GlobalMotion struct {
	Type   [totalRefsPerFrame]uint8
	Params [totalRefsPerFrame][6]int32
}

// FrameHeader is uncompressed_header, with the values the specification
// derives from it and from the frames before.
type FrameHeader struct {
	TemporalID, SpatialID uint8

	ShowExistingFrame     bool
	FrameToShowMapIdx     uint8
	FramePresentationTime uint32
	DisplayFrameID        uint32

	FrameType                uint8
	ShowFrame                bool
	ShowableFrame            bool
	ErrorResilientMode       bool
	DisableCdfUpdate         bool
	AllowScreenContentTools  bool
	ForceIntegerMV           bool
	CurrentFrameID           uint32
	FrameSizeOverride        bool
	OrderHint                uint8
	PrimaryRefFrame          uint8
	BufferRemovalTimePresent bool
	BufferRemovalTime        []uint32 // by operating point
	RefreshFrameFlags        uint8
	RefOrderHint             [numRefFrames]uint8 // coded in error resilient frames
	AllowIntrabc             bool

	FrameRefsShortSignaling bool
	LastFrameIdx            uint8
	GoldFrameIdx            uint8
	RefFrameIdx             [refsPerFrame]uint8 // LAST to ALTREF
	DeltaFrameIDMinus1      [refsPerFrame]uint32
	ExpectedFrameID         [refsPerFrame]uint32

	FrameWidth, FrameHeight   int // the size decoded
	UpscaledWidth             int // the width after superres
	RenderWidth, RenderHeight int
	MiCols, MiRows            int
	UseSuperres               bool
	CodedDenom                uint8
	SuperresDenom             uint8
	// SizeRef is the i of the found_ref that gave the frame its size, or -1.
	SizeRef                     int8
	RenderAndFrameSizeDifferent bool

	AllowHighPrecisionMV   bool
	IsFilterSwitchable     bool
	InterpolationFilter    uint8
	IsMotionModeSwitchable bool
	UseRefFrameMVs         bool
	// OrderHints and the bits of RefFrameSignBias are by reference name.
	OrderHints               [totalRefsPerFrame]uint8
	RefFrameSignBias         uint8
	DisableFrameEndUpdateCdf bool

	TileInfo     TileInfo
	Quantization Quantization
	Segmentation Segmentation

	DeltaQPresent  bool
	DeltaQRes      uint8
	DeltaLfPresent bool
	DeltaLfRes     uint8
	DeltaLfMulti   bool

	CodedLossless bool
	AllLossless   bool

	LoopFilter      LoopFilter
	CDEF            CDEF
	LoopRestoration LoopRestoration

	TxMode            uint8
	ReferenceSelect   bool
	SkipModePresent   bool
	SkipModeFrame     [2]uint8
	AllowWarpedMotion bool
	ReducedTxSet      bool

	GlobalMotion GlobalMotion
	FilmGrain    FilmGrain
}

// Intra reports whether the frame predicts from itself alone (FrameIsIntra).
func (h *FrameHeader) Intra() bool {
	return h.FrameType == KeyFrame || h.FrameType == IntraOnlyFrame
}

// frameParser is the state one frame header reads and changes. It works on
// copies, so that a bad frame leaves the decoder as it was.
type frameParser struct {
	seq        *SequenceHeader
	refs       [numRefFrames]refState
	orderHints [totalRefsPerFrame]uint8
	prevGm     [totalRefsPerFrame][6]int32
	r          bitReader
	h          FrameHeader
}

// relativeDist is get_relative_dist.
func (p *frameParser) relativeDist(a, b uint8) int {
	if !p.seq.EnableOrderHint {
		return 0
	}
	diff := int(a) - int(b)
	m := 1 << p.seq.OrderHintBitsMinus1
	return (diff & (m - 1)) - (diff & m)
}

// ref is the state behind a reference index, which must hold a frame.
func (p *frameParser) ref(idx uint8) (*refState, error) {
	s := &p.refs[idx]
	if !s.valid {
		return nil, invalid("reference %d is empty (decoding must start at a key frame)", idx)
	}
	return s, nil
}

// uncompressedHeader is uncompressed_header.
func (p *frameParser) uncompressedHeader() error {
	s, h, r := p.seq, &p.h, &p.r
	h.SizeRef = -1
	if s.ReducedStillPictureHeader {
		h.FrameType = KeyFrame
		h.ShowFrame = true
		h.ErrorResilientMode = true
	} else {
		h.ShowExistingFrame = r.flag()
		if h.ShowExistingFrame {
			return p.showExisting()
		}
		h.FrameType = r.u8(2)
		h.ShowFrame = r.flag()
		if h.ShowFrame {
			p.temporalPoint()
			h.ShowableFrame = h.FrameType != KeyFrame
		} else {
			h.ShowableFrame = r.flag()
		}
		if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
			h.ErrorResilientMode = true
		} else {
			h.ErrorResilientMode = r.flag()
		}
	}
	intra := h.Intra()
	if h.FrameType == KeyFrame && h.ShowFrame {
		for i := range p.refs {
			p.refs[i].valid = false
			p.refs[i].orderHint = 0
		}
		clear(p.orderHints[:])
	}
	h.DisableCdfUpdate = r.flag()
	if s.SeqForceScreenContentTools == SelectScreenContentTools {
		h.AllowScreenContentTools = r.flag()
	} else {
		h.AllowScreenContentTools = s.SeqForceScreenContentTools != 0
	}
	if h.AllowScreenContentTools {
		if s.SeqForceIntegerMV == SelectIntegerMV {
			h.ForceIntegerMV = r.flag()
		} else {
			h.ForceIntegerMV = s.SeqForceIntegerMV != 0
		}
	}
	if intra {
		h.ForceIntegerMV = true
	}
	if s.FrameIDNumbersPresent {
		h.CurrentFrameID = r.f(s.idLen())
		p.markRefFrames()
	}
	switch {
	case h.FrameType == SwitchFrame:
		h.FrameSizeOverride = true
	case !s.ReducedStillPictureHeader:
		h.FrameSizeOverride = r.flag()
	}
	h.OrderHint = r.u8(s.OrderHintBits())
	if intra || h.ErrorResilientMode {
		h.PrimaryRefFrame = PrimaryRefNone
	} else {
		h.PrimaryRefFrame = r.u8(3)
	}
	if s.DecoderModelInfoPresent {
		p.bufferRemovalTimes()
	}
	if h.FrameType == SwitchFrame || (h.FrameType == KeyFrame && h.ShowFrame) {
		h.RefreshFrameFlags = allFrames
	} else {
		h.RefreshFrameFlags = r.u8(8)
	}
	if h.FrameType == IntraOnlyFrame && h.RefreshFrameFlags == allFrames {
		return invalid("intra_only frame refreshing every reference")
	}
	if (!intra || h.RefreshFrameFlags != allFrames) && h.ErrorResilientMode && s.EnableOrderHint {
		for i := range p.refs {
			h.RefOrderHint[i] = r.u8(s.OrderHintBits())
			if h.RefOrderHint[i] != p.refs[i].orderHint {
				p.refs[i].valid = false
				p.refs[i].orderHint = h.RefOrderHint[i]
			}
		}
	}
	if intra {
		if err := p.frameSize(); err != nil {
			return err
		}
		p.renderSize()
		if h.AllowScreenContentTools && h.UpscaledWidth == h.FrameWidth {
			h.AllowIntrabc = r.flag()
		}
	} else if err := p.interRefs(); err != nil {
		return err
	}
	h.OrderHints = p.orderHints // an intra frame keeps the last ones
	if s.ReducedStillPictureHeader || h.DisableCdfUpdate {
		h.DisableFrameEndUpdateCdf = true
	} else {
		h.DisableFrameEndUpdateCdf = r.flag()
	}

	// setup_past_independence, or load_previous.
	lf := &h.LoopFilter
	var seg Segmentation
	if h.PrimaryRefFrame == PrimaryRefNone {
		lf.DeltaEnabled = true
		lf.RefDeltas = defaultRefDeltas
		for ref := range p.prevGm {
			p.prevGm[ref] = defaultWarp
		}
	} else {
		prev, err := p.ref(h.RefFrameIdx[h.PrimaryRefFrame])
		if err != nil {
			return err
		}
		p.prevGm = prev.gm
		lf.RefDeltas, lf.ModeDeltas = prev.refDeltas, prev.modeDeltas
		seg.FeatureEnabled, seg.FeatureData = prev.featureEnabled, prev.featureData
	}
	if err := p.tileInfo(); err != nil {
		return err
	}
	p.quantization()
	p.segmentation(seg)
	if h.Quantization.BaseQIdx > 0 {
		h.DeltaQPresent = r.flag()
	}
	if h.DeltaQPresent {
		h.DeltaQRes = r.u8(2)
		if !h.AllowIntrabc {
			h.DeltaLfPresent = r.flag()
		}
		if h.DeltaLfPresent {
			h.DeltaLfRes = r.u8(2)
			h.DeltaLfMulti = r.flag()
		}
	}
	p.lossless()
	p.loopFilter()
	p.cdef()
	p.loopRestoration()
	switch {
	case h.CodedLossless:
		h.TxMode = Only4x4
	case r.flag():
		h.TxMode = TxModeSelect
	default:
		h.TxMode = TxLargest
	}
	if !intra {
		h.ReferenceSelect = r.flag()
	}
	p.skipMode()
	if !intra && !h.ErrorResilientMode && s.EnableWarpedMotion {
		h.AllowWarpedMotion = r.flag()
	}
	h.ReducedTxSet = r.flag()
	p.globalMotion()
	if err := p.filmGrain(); err != nil {
		return err
	}
	return r.err
}

// showExisting reads the rest of a header with show_existing_frame.
func (p *frameParser) showExisting() error {
	s, h, r := p.seq, &p.h, &p.r
	h.FrameToShowMapIdx = r.u8(3)
	p.temporalPoint()
	if s.FrameIDNumbersPresent {
		h.DisplayFrameID = r.f(s.idLen())
	}
	if r.err != nil {
		return r.err
	}
	ref, err := p.ref(h.FrameToShowMapIdx)
	if err != nil {
		return err
	}
	h.FrameType = ref.info.FrameType
	if h.FrameType == KeyFrame {
		h.RefreshFrameFlags = allFrames
	}
	if s.FilmGrainParamsPresent {
		h.FilmGrain = ref.grain
	}
	return nil
}

func (p *frameParser) temporalPoint() {
	s := p.seq
	if s.DecoderModelInfoPresent && !s.Timing.EqualPictureInterval {
		p.h.FramePresentationTime = p.r.f(int(s.DecoderModel.FramePresentationTimeLengthMinus1) + 1)
	}
}

func (p *frameParser) bufferRemovalTimes() {
	s, h, r := p.seq, &p.h, &p.r
	h.BufferRemovalTimePresent = r.flag()
	if !h.BufferRemovalTimePresent {
		return
	}
	h.BufferRemovalTime = make([]uint32, len(s.OperatingPoints))
	for i, op := range s.OperatingPoints {
		if !op.DecoderModelPresent {
			continue
		}
		if op.Idc == 0 || (op.Idc>>h.TemporalID&1 != 0 && op.Idc>>(h.SpatialID+8)&1 != 0) {
			h.BufferRemovalTime[i] = r.f(int(s.DecoderModel.BufferRemovalTimeLengthMinus1) + 1)
		}
	}
}

// markRefFrames is the process of the same name: references whose id is too
// far behind are forgotten.
func (p *frameParser) markRefFrames() {
	s := p.seq
	diff := uint32(1) << (s.DeltaFrameIDLengthMinus2 + 2)
	cur, limit := p.h.CurrentFrameID, uint32(1)<<s.idLen()
	for i := range p.refs {
		id := p.refs[i].frameID
		if cur > diff {
			if id > cur || id < cur-diff {
				p.refs[i].valid = false
			}
		} else if id > cur && id < limit+cur-diff {
			p.refs[i].valid = false
		}
	}
}

// interRefs reads what an inter or switch frame says of its references and
// its size.
func (p *frameParser) interRefs() error {
	s, h, r := p.seq, &p.h, &p.r
	if s.EnableOrderHint {
		h.FrameRefsShortSignaling = r.flag()
		if h.FrameRefsShortSignaling {
			h.LastFrameIdx = r.u8(3)
			h.GoldFrameIdx = r.u8(3)
			p.setFrameRefs()
		}
	}
	for i := range refsPerFrame {
		if !h.FrameRefsShortSignaling {
			h.RefFrameIdx[i] = r.u8(3)
		}
		if s.FrameIDNumbersPresent {
			h.DeltaFrameIDMinus1[i] = r.f(int(s.DeltaFrameIDLengthMinus2) + 2)
			m := uint32(1) << s.idLen()
			h.ExpectedFrameID[i] = (h.CurrentFrameID + m - (h.DeltaFrameIDMinus1[i] + 1)) % m
		}
	}
	if r.err != nil {
		return r.err
	}
	for _, idx := range h.RefFrameIdx {
		if _, err := p.ref(idx); err != nil {
			return err
		}
	}
	if h.FrameSizeOverride && !h.ErrorResilientMode {
		if err := p.frameSizeWithRefs(); err != nil {
			return err
		}
	} else {
		if err := p.frameSize(); err != nil {
			return err
		}
		p.renderSize()
	}
	if !h.ForceIntegerMV {
		h.AllowHighPrecisionMV = r.flag()
	}
	h.IsFilterSwitchable = r.flag()
	if h.IsFilterSwitchable {
		h.InterpolationFilter = Switchable
	} else {
		h.InterpolationFilter = r.u8(2)
	}
	h.IsMotionModeSwitchable = r.flag()
	if !h.ErrorResilientMode && s.EnableRefFrameMVs {
		h.UseRefFrameMVs = r.flag()
	}
	for i := range refsPerFrame {
		name := LastFrame + i
		ref := &p.refs[h.RefFrameIdx[i]]
		p.orderHints[name] = ref.orderHint
		if s.EnableOrderHint && p.relativeDist(ref.orderHint, h.OrderHint) > 0 {
			h.RefFrameSignBias |= 1 << name
		}
		// A reference may be at most twice as large and 16 times smaller.
		if 2*h.FrameWidth < ref.upscaledWidth || 2*h.FrameHeight < ref.frameHeight ||
			h.FrameWidth > 16*ref.upscaledWidth || h.FrameHeight > 16*ref.frameHeight {
			return invalid("reference %d of %dx%d is out of scaling range for %dx%d",
				h.RefFrameIdx[i], ref.upscaledWidth, ref.frameHeight, h.FrameWidth, h.FrameHeight)
		}
		if ref.bitDepth != s.Color.BitDepth || ref.subX != s.Color.SubsamplingX || ref.subY != s.Color.SubsamplingY {
			return invalid("reference %d has another sample format", h.RefFrameIdx[i])
		}
	}
	return r.err
}

// setFrameRefs is the set_frame_refs process (7.8).
func (p *frameParser) setFrameRefs() {
	h := &p.h
	var idx [refsPerFrame]int
	for i := range idx {
		idx[i] = -1
	}
	last, gold := int(h.LastFrameIdx), int(h.GoldFrameIdx)
	idx[LastFrame-LastFrame] = last
	idx[GoldenFrame-LastFrame] = gold
	var used [numRefFrames]bool
	used[last], used[gold] = true, true
	cur := 1 << (p.seq.OrderHintBits() - 1)
	var hints [numRefFrames]int
	for i := range hints {
		hints[i] = cur + p.relativeDist(p.refs[i].orderHint, h.OrderHint)
	}
	// find picks among the unused references: the latest or earliest one
	// on the given side of the current frame.
	find := func(backward, latest bool) int {
		ref, best := -1, 0
		for i, hint := range hints {
			if used[i] || (hint >= cur) != backward {
				continue
			}
			if ref < 0 || (latest && hint >= best) || (!latest && hint < best) {
				ref, best = i, hint
			}
		}
		return ref
	}
	set := func(name, ref int) {
		if ref >= 0 {
			idx[name-LastFrame] = ref
			used[ref] = true
		}
	}
	set(AltRefFrame, find(true, true))
	set(BwdRefFrame, find(true, false))
	set(AltRef2Frame, find(true, false))
	for _, name := range refFrameList {
		if idx[name-LastFrame] < 0 {
			set(name, find(false, true))
		}
	}
	earliest := 0
	for i, hint := range hints {
		if hint < hints[earliest] {
			earliest = i
		}
	}
	for i, v := range idx {
		if v < 0 {
			v = earliest
		}
		h.RefFrameIdx[i] = uint8(v)
	}
}

func (p *frameParser) frameSize() error {
	s, h, r := p.seq, &p.h, &p.r
	if h.FrameSizeOverride {
		h.FrameWidth = int(r.f(int(s.FrameWidthBitsMinus1)+1)) + 1
		h.FrameHeight = int(r.f(int(s.FrameHeightBitsMinus1)+1)) + 1
	} else {
		h.FrameWidth = int(s.MaxFrameWidthMinus1) + 1
		h.FrameHeight = int(s.MaxFrameHeightMinus1) + 1
	}
	p.superres()
	return p.imageSize()
}

func (p *frameParser) renderSize() {
	h, r := &p.h, &p.r
	h.RenderAndFrameSizeDifferent = r.flag()
	h.RenderWidth, h.RenderHeight = h.UpscaledWidth, h.FrameHeight
	if h.RenderAndFrameSizeDifferent {
		h.RenderWidth = int(r.f(16)) + 1
		h.RenderHeight = int(r.f(16)) + 1
	}
}

func (p *frameParser) frameSizeWithRefs() error {
	h, r := &p.h, &p.r
	for i := range refsPerFrame {
		if r.flag() { // found_ref
			ref := &p.refs[h.RefFrameIdx[i]]
			h.SizeRef = int8(i)
			h.FrameWidth, h.FrameHeight = ref.upscaledWidth, ref.frameHeight
			h.RenderWidth, h.RenderHeight = ref.renderWidth, ref.renderHeight
			p.superres()
			return p.imageSize()
		}
	}
	if err := p.frameSize(); err != nil {
		return err
	}
	p.renderSize()
	return nil
}

func (p *frameParser) superres() {
	h, r := &p.h, &p.r
	if p.seq.EnableSuperres {
		h.UseSuperres = r.flag()
	}
	h.SuperresDenom = superresNum
	if h.UseSuperres {
		h.CodedDenom = r.u8(3)
		h.SuperresDenom = h.CodedDenom + superresDenomMin
	}
	h.UpscaledWidth = h.FrameWidth
	d := int(h.SuperresDenom)
	h.FrameWidth = (h.UpscaledWidth*superresNum + d/2) / d
}

func (p *frameParser) imageSize() error {
	s, h := p.seq, &p.h
	if h.UpscaledWidth > int(s.MaxFrameWidthMinus1)+1 || h.FrameHeight > int(s.MaxFrameHeightMinus1)+1 {
		return invalid("frame size %dx%d exceeds the sequence maximum", h.UpscaledWidth, h.FrameHeight)
	}
	h.MiCols = 2 * ((h.FrameWidth + 7) >> 3)
	h.MiRows = 2 * ((h.FrameHeight + 7) >> 3)
	return nil
}

func (p *frameParser) tileInfo() error {
	h, r := &p.h, &p.r
	t := &h.TileInfo
	sbShift := 4
	if p.seq.Use128x128Superblock {
		sbShift = 5
	}
	sbCols := (h.MiCols + 1<<sbShift - 1) >> sbShift
	sbRows := (h.MiRows + 1<<sbShift - 1) >> sbShift
	sbSize := sbShift + 2
	maxWidthSb := maxTileWidth >> sbSize
	maxAreaSb := maxTileArea >> (2 * sbSize)
	minLog2Cols := tileLog2(maxWidthSb, sbCols)
	maxLog2Cols := tileLog2(1, min(sbCols, maxTileCols))
	maxLog2Rows := tileLog2(1, min(sbRows, maxTileRows))
	minLog2Tiles := max(minLog2Cols, tileLog2(maxAreaSb, sbRows*sbCols))

	// add appends a column or row of size superblocks starting at start.
	add := func(starts, sizes *[]uint16, start, size int) {
		*starts = append(*starts, uint16(start<<sbShift))
		*sizes = append(*sizes, uint16(size-1))
	}
	t.UniformTileSpacing = r.flag()
	if t.UniformTileSpacing {
		log2 := minLog2Cols
		for log2 < maxLog2Cols && r.flag() {
			log2++
		}
		if log2 > 6 {
			return invalid("too many tile columns")
		}
		width := (sbCols + 1<<log2 - 1) >> log2
		for start := 0; start < sbCols; start += width {
			add(&t.MiColStarts, &t.WidthInSbsMinus1, start, min(width, sbCols-start))
		}
		t.TileColsLog2 = uint8(log2)
		log2 = max(minLog2Tiles-log2, 0)
		for log2 < maxLog2Rows && r.flag() {
			log2++
		}
		if log2 > 6 {
			return invalid("too many tile rows")
		}
		height := (sbRows + 1<<log2 - 1) >> log2
		for start := 0; start < sbRows; start += height {
			add(&t.MiRowStarts, &t.HeightInSbsMinus1, start, min(height, sbRows-start))
		}
		t.TileRowsLog2 = uint8(log2)
	} else {
		widest := 0
		for start := 0; start < sbCols; {
			if len(t.MiColStarts) >= maxTileCols {
				return invalid("too many tile columns")
			}
			size := r.ns(min(sbCols-start, maxWidthSb)) + 1
			add(&t.MiColStarts, &t.WidthInSbsMinus1, start, size)
			widest = max(size, widest)
			start += size
		}
		t.TileColsLog2 = uint8(tileLog2(1, len(t.MiColStarts)))
		if minLog2Tiles > 0 {
			maxAreaSb = (sbRows * sbCols) >> (minLog2Tiles + 1)
		} else {
			maxAreaSb = sbRows * sbCols
		}
		maxHeightSb := max(maxAreaSb/widest, 1)
		for start := 0; start < sbRows; {
			if len(t.MiRowStarts) >= maxTileRows {
				return invalid("too many tile rows")
			}
			size := r.ns(min(sbRows-start, maxHeightSb)) + 1
			add(&t.MiRowStarts, &t.HeightInSbsMinus1, start, size)
			start += size
		}
		t.TileRowsLog2 = uint8(tileLog2(1, len(t.MiRowStarts)))
	}
	t.TileCols, t.TileRows = len(t.MiColStarts), len(t.MiRowStarts)
	t.MiColStarts = append(t.MiColStarts, uint16(h.MiCols))
	t.MiRowStarts = append(t.MiRowStarts, uint16(h.MiRows))
	if t.TileColsLog2 > 0 || t.TileRowsLog2 > 0 {
		t.ContextUpdateTileID = uint16(r.f(int(t.TileColsLog2 + t.TileRowsLog2)))
		t.TileSizeBytes = r.u8(2) + 1
		if int(t.ContextUpdateTileID) >= t.TileCols*t.TileRows {
			return invalid("context_update_tile_id out of range")
		}
	}
	return nil
}

func (p *frameParser) deltaQ() int8 {
	if p.r.flag() {
		return int8(p.r.su(7))
	}
	return 0
}

func (p *frameParser) quantization() {
	s, r := p.seq, &p.r
	q := &p.h.Quantization
	q.BaseQIdx = r.u8(8)
	q.DeltaQYDc = p.deltaQ()
	if s.NumPlanes() > 1 {
		if s.Color.SeparateUVDeltaQ {
			q.DiffUVDelta = r.flag()
		}
		q.DeltaQUDc = p.deltaQ()
		q.DeltaQUAc = p.deltaQ()
		if q.DiffUVDelta {
			q.DeltaQVDc = p.deltaQ()
			q.DeltaQVAc = p.deltaQ()
		} else {
			q.DeltaQVDc, q.DeltaQVAc = q.DeltaQUDc, q.DeltaQUAc
		}
	}
	q.UsingQMatrix = r.flag()
	if q.UsingQMatrix {
		q.QMY = r.u8(4)
		q.QMU = r.u8(4)
		q.QMV = q.QMU
		if s.Color.SeparateUVDeltaQ {
			q.QMV = r.u8(4)
		}
	}
}

// segmentation is segmentation_params; prev holds the features of the
// primary reference frame.
func (p *frameParser) segmentation(prev Segmentation) {
	h, r := &p.h, &p.r
	g := &h.Segmentation
	g.Enabled = r.flag()
	if !g.Enabled {
		return
	}
	g.FeatureEnabled, g.FeatureData = prev.FeatureEnabled, prev.FeatureData
	if h.PrimaryRefFrame == PrimaryRefNone {
		g.UpdateMap, g.UpdateData = true, true
	} else {
		g.UpdateMap = r.flag()
		if g.UpdateMap {
			g.TemporalUpdate = r.flag()
		}
		g.UpdateData = r.flag()
	}
	if g.UpdateData {
		for i := range maxSegments {
			g.FeatureEnabled[i] = 0
			for j := range segLvlMax {
				v := 0
				if r.flag() {
					g.FeatureEnabled[i] |= 1 << j
					limit := featureMax[j]
					if featureSigned[j] {
						v = min(max(r.su(1+featureBits[j]), -limit), limit)
					} else {
						v = min(int(r.f(featureBits[j])), limit)
					}
				}
				g.FeatureData[i][j] = int16(v)
			}
		}
	}
	for i, m := range g.FeatureEnabled {
		if m != 0 {
			g.LastActiveSegID = uint8(i)
		}
		if m>>segLvlRefFrame != 0 {
			g.SegIDPreSkip = true
		}
	}
}

// lossless finds CodedLossless and AllLossless.
func (p *frameParser) lossless() {
	h := &p.h
	q, g := &h.Quantization, &h.Segmentation
	h.CodedLossless = q.DeltaQYDc == 0 && q.DeltaQUDc == 0 && q.DeltaQUAc == 0 && q.DeltaQVDc == 0 && q.DeltaQVAc == 0
	for seg := range maxSegments {
		// get_qindex with ignoreDeltaQ.
		idx := int(q.BaseQIdx)
		if g.FeatureEnabled[seg]&1 != 0 {
			idx = min(max(idx+int(g.FeatureData[seg][0]), 0), 255)
		}
		if idx != 0 {
			h.CodedLossless = false
		}
	}
	h.AllLossless = h.CodedLossless && h.FrameWidth == h.UpscaledWidth
}

func (p *frameParser) loopFilter() {
	h, r := &p.h, &p.r
	l := &h.LoopFilter
	if h.CodedLossless || h.AllowIntrabc {
		l.RefDeltas, l.ModeDeltas = defaultRefDeltas, [2]int8{}
		return
	}
	l.Level[0] = r.u8(6)
	l.Level[1] = r.u8(6)
	if p.seq.NumPlanes() > 1 && (l.Level[0] != 0 || l.Level[1] != 0) {
		l.Level[2] = r.u8(6)
		l.Level[3] = r.u8(6)
	}
	l.Sharpness = r.u8(3)
	l.DeltaEnabled = r.flag()
	if !l.DeltaEnabled {
		return
	}
	l.DeltaUpdate = r.flag()
	if !l.DeltaUpdate {
		return
	}
	for i := range l.RefDeltas {
		if r.flag() {
			l.UpdateRefDelta |= 1 << i
			l.RefDeltas[i] = int8(r.su(7))
		}
	}
	for i := range l.ModeDeltas {
		if r.flag() {
			l.UpdateModeDelta |= 1 << i
			l.ModeDeltas[i] = int8(r.su(7))
		}
	}
}

func (p *frameParser) cdef() {
	s, h, r := p.seq, &p.h, &p.r
	c := &h.CDEF
	if h.CodedLossless || h.AllowIntrabc || !s.EnableCdef {
		return
	}
	c.DampingMinus3 = r.u8(2)
	c.Bits = r.u8(2)
	secondary := func() uint8 {
		v := r.u8(2)
		if v == 3 {
			v++
		}
		return v
	}
	for i := range 1 << c.Bits {
		c.YPriStrength[i] = r.u8(4)
		c.YSecStrength[i] = secondary()
		if s.NumPlanes() > 1 {
			c.UVPriStrength[i] = r.u8(4)
			c.UVSecStrength[i] = secondary()
		}
	}
}

func (p *frameParser) loopRestoration() {
	s, h, r := p.seq, &p.h, &p.r
	l := &h.LoopRestoration
	if h.AllLossless || h.AllowIntrabc || !s.EnableRestoration {
		return
	}
	for i := range s.NumPlanes() {
		l.Type[i] = remapLrType[r.f(2)]
		if l.Type[i] != RestoreNone {
			l.UsesLr = true
			if i > 0 {
				l.UsesChromaLr = true
			}
		}
	}
	if !l.UsesLr {
		return
	}
	if s.Use128x128Superblock {
		l.UnitShift = r.u8(1) + 1
	} else {
		l.UnitShift = r.u8(1)
		if l.UnitShift != 0 {
			l.UnitShift += r.u8(1)
		}
	}
	l.Size[0] = restorationTileMax >> (2 - l.UnitShift)
	if s.Color.SubsamplingX != 0 && s.Color.SubsamplingY != 0 && l.UsesChromaLr {
		l.UVShift = r.u8(1)
	}
	l.Size[1] = l.Size[0] >> l.UVShift
	l.Size[2] = l.Size[1]
}

// skipMode is skip_mode_params.
func (p *frameParser) skipMode() {
	s, h, r := p.seq, &p.h, &p.r
	if h.Intra() || !h.ReferenceSelect || !s.EnableOrderHint {
		return
	}
	// The nearest reference before this frame and the nearest after it.
	fwd, bwd := -1, -1
	var fwdHint, bwdHint uint8
	for i, idx := range h.RefFrameIdx {
		hint := p.refs[idx].orderHint
		switch d := p.relativeDist(hint, h.OrderHint); {
		case d < 0:
			if fwd < 0 || p.relativeDist(hint, fwdHint) > 0 {
				fwd, fwdHint = i, hint
			}
		case d > 0:
			if bwd < 0 || p.relativeDist(hint, bwdHint) < 0 {
				bwd, bwdHint = i, hint
			}
		}
	}
	if fwd < 0 {
		return
	}
	second := bwd
	if second < 0 {
		// Or the two nearest before it.
		var secondHint uint8
		for i, idx := range h.RefFrameIdx {
			hint := p.refs[idx].orderHint
			if p.relativeDist(hint, fwdHint) < 0 && (second < 0 || p.relativeDist(hint, secondHint) > 0) {
				second, secondHint = i, hint
			}
		}
		if second < 0 {
			return
		}
	}
	h.SkipModePresent = r.flag()
	// SkipModeFrame is derived whether or not the frame uses skip mode.
	h.SkipModeFrame = [2]uint8{uint8(LastFrame + min(fwd, second)), uint8(LastFrame + max(fwd, second))}
}

var defaultWarp = [6]int32{2: 1 << warpedModelPrecBits, 5: 1 << warpedModelPrecBits}

// globalMotion is global_motion_params.
func (p *frameParser) globalMotion() {
	h, r := &p.h, &p.r
	g := &h.GlobalMotion
	for ref := range g.Params {
		g.Params[ref] = defaultWarp
	}
	if h.Intra() {
		return
	}
	for ref := LastFrame; ref <= AltRefFrame; ref++ {
		typ := uint8(Identity)
		if r.flag() { // is_global
			switch {
			case r.flag(): // is_rot_zoom
				typ = RotZoom
			case r.flag(): // is_translation
				typ = Translation
			default:
				typ = Affine
			}
		}
		g.Type[ref] = typ
		if typ >= RotZoom {
			p.globalParam(typ, ref, 2)
			p.globalParam(typ, ref, 3)
			if typ == Affine {
				p.globalParam(typ, ref, 4)
				p.globalParam(typ, ref, 5)
			} else {
				g.Params[ref][4] = -g.Params[ref][3]
				g.Params[ref][5] = g.Params[ref][2]
			}
		}
		if typ >= Translation {
			p.globalParam(typ, ref, 0)
			p.globalParam(typ, ref, 1)
		}
	}
}

func (p *frameParser) globalParam(typ uint8, ref, idx int) {
	absBits, precBits := gmAbsAlphaBits, gmAlphaPrecBits
	if idx < 2 {
		absBits, precBits = gmAbsTransBits, gmTransPrecBits
		if typ == Translation {
			low := 0
			if !p.h.AllowHighPrecisionMV {
				low = 1
			}
			absBits, precBits = gmAbsTransOnlyBits-low, gmTransOnlyPrecBits-low
		}
	}
	precDiff := warpedModelPrecBits - precBits
	round, sub := 0, 0
	if idx%3 == 2 {
		round, sub = 1<<warpedModelPrecBits, 1<<precBits
	}
	mx := 1 << absBits
	prev := int(p.prevGm[ref][idx]>>precDiff) - sub
	v := p.unsignedSubexpWithRef(2*mx+1, prev+mx) - mx
	p.h.GlobalMotion.Params[ref][idx] = int32(v<<precDiff + round)
}

// unsignedSubexpWithRef is decode_unsigned_subexp_with_ref.
func (p *frameParser) unsignedSubexpWithRef(mx, ref int) int {
	v := p.subexp(mx)
	if ref<<1 <= mx {
		return inverseRecenter(ref, v)
	}
	return mx - 1 - inverseRecenter(mx-1-ref, v)
}

// subexp is decode_subexp. numSyms is small, so the loop is short whatever
// the data says.
func (p *frameParser) subexp(numSyms int) int {
	i, mk, k := 0, 0, 3
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return p.r.ns(numSyms-mk) + mk
		}
		if !p.r.flag() {
			return int(p.r.f(b2)) + mk
		}
		i++
		mk += a
	}
}

func inverseRecenter(r, v int) int {
	switch {
	case v > 2*r:
		return v
	case v&1 != 0:
		return r - (v+1)>>1
	}
	return r + v>>1
}
