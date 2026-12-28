package vp9

// Frame types (frame_type).
const (
	KeyFrame    = 0
	NonKeyFrame = 1
)

// Reference names: the values of ref_frame, and the bits of
// Header.RefFrameSignBias.
const (
	IntraFrame  = 0
	LastFrame   = 1
	GoldenFrame = 2
	AltRefFrame = 3
)

// Interpolation filters (interpolation_filter).
const (
	EightTap       = 0
	EightTapSmooth = 1
	EightTapSharp  = 2
	Bilinear       = 3
	Switchable     = 4
)

// Colour spaces (color_space).
const (
	CSUnknown  = 0
	CSBT601    = 1
	CSBT709    = 2
	CSSMPTE170 = 3
	CSSMPTE240 = 4
	CSBT2020   = 5
	CSReserved = 6
	CSRGB      = 7
)

const (
	refsPerFrame = 3
	numRefFrames = 8
	maxSegments  = 8
	segLvlMax    = 4
)

// literalToType maps raw_interpolation_filter to interpolation_filter.
var literalToType = [4]uint8{EightTapSmooth, EightTap, EightTapSharp, Bilinear}

var (
	featureBits   = [segLvlMax]int{8, 6, 2, 0}
	featureSigned = [segLvlMax]bool{true, true, false, false}
)

// ColorConfig is color_config. It is coded in key frames and intra-only
// frames and holds until the next of those.
type ColorConfig struct {
	BitDepth     uint8 // 8, 10 or 12
	SubsamplingX uint8
	SubsamplingY uint8
	ColorSpace   uint8
	ColorRange   bool // full range
}

// LoopFilter is loop_filter_params. RefDeltas and ModeDeltas are the values
// in force for this frame, whether or not this frame coded them.
type LoopFilter struct {
	Level        uint8
	Sharpness    uint8
	DeltaEnabled bool
	DeltaUpdate  bool
	// UpdateRefDelta and UpdateModeDelta have a bit for each delta this
	// frame coded.
	UpdateRefDelta  uint8
	RefDeltas       [4]int8
	UpdateModeDelta uint8
	ModeDeltas      [2]int8
}

// Quantization is quantization_params.
type Quantization struct {
	BaseQIdx   uint8
	DeltaQYDc  int8
	DeltaQUVDc int8
	DeltaQUVAc int8
}

// Segmentation is segmentation_params. The features hold from frame to
// frame until they are coded again or the past is reset.
type Segmentation struct {
	Enabled          bool
	UpdateMap        bool
	TemporalUpdate   bool
	UpdateData       bool
	AbsOrDeltaUpdate bool
	TreeProbs        [7]uint8 // 255 where not coded
	PredProbs        [3]uint8 // 255 where not coded
	// FeatureEnabled has bit j of element i set where feature j is on in
	// segment i.
	FeatureEnabled [maxSegments]uint8
	FeatureData    [maxSegments][segLvlMax]int16
}

// Header is uncompressed_header, with the values the specification derives
// from it and from the frames before.
type Header struct {
	Profile            uint8
	ShowExistingFrame  bool
	FrameToShowMapIdx  uint8
	FrameType          uint8
	ShowFrame          bool
	ErrorResilientMode bool
	IntraOnly          bool
	ResetFrameContext  uint8

	Color             ColorConfig
	RefreshFrameFlags uint8
	RefFrameIdx       [refsPerFrame]uint8 // LAST, GOLDEN, ALTREF
	RefFrameSignBias  uint8               // bit n for reference name n

	Width, Height               int
	RenderWidth, RenderHeight   int
	RenderAndFrameSizeDifferent bool
	// SizeRef is the i of the found_ref[i] that gave the frame its size, or
	// -1 when the size was coded.
	SizeRef int8

	AllowHighPrecisionMV      bool
	IsFilterSwitchable        bool
	InterpolationFilter       uint8
	RefreshFrameContext       bool
	FrameParallelDecodingMode bool
	// FrameContextIdx is frame_context_idx as it applies: 0 after
	// setup_past_independence, whatever was coded.
	FrameContextIdx      uint8
	CodedFrameContextIdx uint8

	LoopFilter   LoopFilter
	Quantization Quantization
	Segmentation Segmentation
	TileColsLog2 uint8
	TileRowsLog2 uint8

	// UncompressedSize is the length of this header in bytes, and
	// CompressedSize is header_size_in_bytes, the length of the compressed
	// header after it. The tiles follow that.
	UncompressedSize int
	CompressedSize   int

	Lossless bool
	// UsePrevFrameMVs is whether the motion vectors of the frame before are
	// candidates for this one (LastUsePrevFrameMvs in some decoders).
	UsePrevFrameMVs bool
}

// parseHeader reads uncompressed_header of one frame. It changes nothing in
// the decoder: the caller commits the state when the whole frame is good.
func (d *Decoder) parseHeader(data []byte) (Header, error) {
	var h Header
	h.SizeRef = -1
	r := &bitReader{b: data}
	if m := r.f(2); m != 2 && r.err == nil {
		return h, invalid("frame_marker %d", m)
	}
	low := r.f(1)
	high := r.f(1)
	h.Profile = uint8(high<<1 | low)
	if h.Profile == 3 && r.flag() {
		return h, unsupported("reserved profile")
	}
	h.ShowExistingFrame = r.flag()
	if h.ShowExistingFrame {
		h.FrameToShowMapIdx = uint8(r.f(3))
		h.UncompressedSize = r.bytes()
		return h, r.err
	}
	h.FrameType = uint8(r.f(1))
	h.ShowFrame = r.flag()
	h.ErrorResilientMode = r.flag()
	h.Color = d.color
	intra := h.FrameType == KeyFrame

	if h.FrameType == KeyFrame {
		if err := syncCode(r); err != nil {
			return h, err
		}
		if err := colorConfig(r, &h); err != nil {
			return h, err
		}
		h.RefreshFrameFlags = 0xff
		frameSize(r, &h)
		renderSize(r, &h)
	} else {
		if !h.ShowFrame {
			h.IntraOnly = r.flag()
		}
		intra = h.IntraOnly
		if !h.ErrorResilientMode {
			h.ResetFrameContext = uint8(r.f(2))
		}
		if h.IntraOnly {
			if err := syncCode(r); err != nil {
				return h, err
			}
			if h.Profile > 0 {
				if err := colorConfig(r, &h); err != nil {
					return h, err
				}
			} else {
				h.Color = ColorConfig{BitDepth: 8, SubsamplingX: 1, SubsamplingY: 1, ColorSpace: CSBT601}
			}
			h.RefreshFrameFlags = uint8(r.f(8))
			frameSize(r, &h)
			renderSize(r, &h)
		} else {
			h.RefreshFrameFlags = uint8(r.f(8))
			for i := range refsPerFrame {
				h.RefFrameIdx[i] = uint8(r.f(3))
				h.RefFrameSignBias |= uint8(r.f(1)) << (LastFrame + i)
			}
			if r.err != nil {
				return h, r.err
			}
			for _, idx := range h.RefFrameIdx {
				if d.refs[idx] < 0 {
					return h, invalid("reference %d is empty (decoding must start at a key frame)", idx)
				}
			}
			for i := range refsPerFrame {
				if r.flag() { // found_ref
					s := &d.slots[d.refs[h.RefFrameIdx[i]]]
					h.Width, h.Height = s.width, s.height
					h.SizeRef = int8(i)
					break
				}
			}
			if h.SizeRef < 0 {
				frameSize(r, &h)
			}
			renderSize(r, &h)
			h.AllowHighPrecisionMV = r.flag()
			h.IsFilterSwitchable = r.flag()
			if h.IsFilterSwitchable {
				h.InterpolationFilter = Switchable
			} else {
				h.InterpolationFilter = literalToType[r.f(2)]
			}
			if r.err != nil {
				return h, r.err
			}
			if err := d.checkRefs(&h); err != nil {
				return h, err
			}
		}
	}
	if !h.ErrorResilientMode {
		h.RefreshFrameContext = r.flag()
		h.FrameParallelDecodingMode = r.flag()
	} else {
		h.FrameParallelDecodingMode = true
	}
	h.CodedFrameContextIdx = uint8(r.f(2))
	h.FrameContextIdx = h.CodedFrameContextIdx

	refDeltas, modeDeltas := d.refDeltas, d.modeDeltas
	seg := d.seg
	if intra || h.ErrorResilientMode {
		// setup_past_independence
		refDeltas, modeDeltas = defaultRefDeltas, [2]int8{}
		seg = segmentationState{}
		h.FrameContextIdx = 0
	}
	loopFilter(r, &h, refDeltas, modeDeltas)
	quantization(r, &h)
	segmentation(r, &h, seg)
	tileInfo(r, &h)
	h.CompressedSize = int(r.f(16))
	h.UncompressedSize = r.bytes()
	if r.err != nil {
		return h, r.err
	}
	if h.CompressedSize == 0 {
		return h, invalid("header_size_in_bytes is 0")
	}
	q := h.Quantization
	h.Lossless = q.BaseQIdx == 0 && q.DeltaQYDc == 0 && q.DeltaQUVDc == 0 && q.DeltaQUVAc == 0
	h.UsePrevFrameMVs = !h.ErrorResilientMode && d.last.valid &&
		d.last.width == h.Width && d.last.height == h.Height &&
		d.last.shown && !d.last.intraOnly
	return h, nil
}

func syncCode(r *bitReader) error {
	if v := r.f(24); v != 0x498342 && r.err == nil {
		return invalid("frame sync code %06x", v)
	}
	return r.err
}

func colorConfig(r *bitReader, h *Header) error {
	c := ColorConfig{BitDepth: 8, SubsamplingX: 1, SubsamplingY: 1}
	if h.Profile >= 2 {
		c.BitDepth = 10
		if r.flag() {
			c.BitDepth = 12
		}
	}
	c.ColorSpace = uint8(r.f(3))
	odd := h.Profile == 1 || h.Profile == 3
	if c.ColorSpace != CSRGB {
		c.ColorRange = r.flag()
		if odd {
			c.SubsamplingX = uint8(r.f(1))
			c.SubsamplingY = uint8(r.f(1))
			if r.flag() {
				return invalid("reserved bit set in color_config")
			}
			if c.SubsamplingX == 1 && c.SubsamplingY == 1 {
				return invalid("4:2:0 in profile %d", h.Profile)
			}
		}
	} else {
		c.ColorRange = true
		if !odd {
			return invalid("RGB in profile %d", h.Profile)
		}
		c.SubsamplingX, c.SubsamplingY = 0, 0
		if r.flag() {
			return invalid("reserved bit set in color_config")
		}
	}
	h.Color = c
	return r.err
}

func frameSize(r *bitReader, h *Header) {
	h.Width = int(r.f(16)) + 1
	h.Height = int(r.f(16)) + 1
}

func renderSize(r *bitReader, h *Header) {
	h.RenderAndFrameSizeDifferent = r.flag()
	h.RenderWidth, h.RenderHeight = h.Width, h.Height
	if h.RenderAndFrameSizeDifferent {
		h.RenderWidth = int(r.f(16)) + 1
		h.RenderHeight = int(r.f(16)) + 1
	}
}

// checkRefs refuses references an inter frame cannot predict from.
func (d *Decoder) checkRefs(h *Header) error {
	depth := uint8(8)
	if h.Profile >= 2 {
		depth = h.Color.BitDepth
		if depth == 8 {
			return invalid("profile %d without a key frame of more than 8 bits", h.Profile)
		}
	}
	if h.Color.BitDepth != depth {
		return invalid("profile %d with %d bits", h.Profile, h.Color.BitDepth)
	}
	scaled := false
	for _, idx := range h.RefFrameIdx {
		s := &d.slots[d.refs[idx]]
		if s.color.BitDepth != h.Color.BitDepth || s.color.SubsamplingX != h.Color.SubsamplingX || s.color.SubsamplingY != h.Color.SubsamplingY {
			return invalid("reference %d has another sample format", idx)
		}
		// A reference may be at most twice as large and 16 times smaller.
		// As in libvpx one that fits is enough: the others may go unused.
		if 2*h.Width >= s.width && 2*h.Height >= s.height && h.Width <= 16*s.width && h.Height <= 16*s.height {
			scaled = true
		}
	}
	if !scaled {
		return invalid("no reference has a usable size for %dx%d", h.Width, h.Height)
	}
	return nil
}

var defaultRefDeltas = [4]int8{1, 0, -1, -1}

func loopFilter(r *bitReader, h *Header, refDeltas [4]int8, modeDeltas [2]int8) {
	l := &h.LoopFilter
	l.RefDeltas, l.ModeDeltas = refDeltas, modeDeltas
	l.Level = uint8(r.f(6))
	l.Sharpness = uint8(r.f(3))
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
			l.RefDeltas[i] = int8(r.su(6))
		}
	}
	for i := range l.ModeDeltas {
		if r.flag() {
			l.UpdateModeDelta |= 1 << i
			l.ModeDeltas[i] = int8(r.su(6))
		}
	}
}

func deltaQ(r *bitReader) int8 {
	if r.flag() {
		return int8(r.su(4))
	}
	return 0
}

func quantization(r *bitReader, h *Header) {
	q := &h.Quantization
	q.BaseQIdx = uint8(r.f(8))
	q.DeltaQYDc = deltaQ(r)
	q.DeltaQUVDc = deltaQ(r)
	q.DeltaQUVAc = deltaQ(r)
}

// segmentationState is what of segmentation_params lasts between frames.
type segmentationState struct {
	absOrDelta bool
	enabled    [maxSegments]uint8
	data       [maxSegments][segLvlMax]int16
}

func prob(r *bitReader) uint8 {
	if r.flag() {
		return uint8(r.f(8))
	}
	return 255
}

func segmentation(r *bitReader, h *Header, st segmentationState) {
	s := &h.Segmentation
	s.AbsOrDeltaUpdate, s.FeatureEnabled, s.FeatureData = st.absOrDelta, st.enabled, st.data
	for i := range s.TreeProbs {
		s.TreeProbs[i] = 255
	}
	for i := range s.PredProbs {
		s.PredProbs[i] = 255
	}
	s.Enabled = r.flag()
	if !s.Enabled {
		return
	}
	s.UpdateMap = r.flag()
	if s.UpdateMap {
		for i := range s.TreeProbs {
			s.TreeProbs[i] = prob(r)
		}
		s.TemporalUpdate = r.flag()
		if s.TemporalUpdate {
			for i := range s.PredProbs {
				s.PredProbs[i] = prob(r)
			}
		}
	}
	s.UpdateData = r.flag()
	if !s.UpdateData {
		return
	}
	s.AbsOrDeltaUpdate = r.flag()
	for i := range maxSegments {
		s.FeatureEnabled[i] = 0
		for j := range segLvlMax {
			s.FeatureData[i][j] = 0
			if !r.flag() {
				continue
			}
			s.FeatureEnabled[i] |= 1 << j
			v := int(r.f(featureBits[j]))
			if featureSigned[j] && r.flag() {
				v = -v
			}
			s.FeatureData[i][j] = int16(v)
		}
	}
}

func tileInfo(r *bitReader, h *Header) {
	sb64Cols := (h.Width + 63) >> 6
	const minWidth, maxWidth = 4, 64 // of a tile, in superblocks
	lo := 0
	for maxWidth<<lo < sb64Cols {
		lo++
	}
	hi := 1
	for sb64Cols>>hi >= minWidth {
		hi++
	}
	hi--
	n := lo
	for n < hi && r.flag() {
		n++
	}
	h.TileColsLog2 = uint8(n)
	h.TileRowsLog2 = uint8(r.f(1))
	if h.TileRowsLog2 != 0 {
		h.TileRowsLog2 += uint8(r.f(1))
	}
}
