package av1hdr

// Values of the sequence header's force fields that leave the choice to each
// frame.
const (
	SelectScreenContentTools = 2
	SelectIntegerMV          = 2
)

// Colour code points that change the syntax.
const (
	cpBT709       = 1
	cpUnspecified = 2
	tcSRGB        = 13
	mcIdentity    = 0
)

// ColorConfig is color_config.
type ColorConfig struct {
	HighBitdepth            bool
	TwelveBit               bool
	Monochrome              bool
	ColorDescriptionPresent bool
	ColorPrimaries          uint8 // ITU-T H.273, 2 is unspecified
	TransferCharacteristics uint8
	MatrixCoefficients      uint8
	ColorRange              bool // full range
	ChromaSamplePosition    uint8
	SeparateUVDeltaQ        bool

	BitDepth     uint8
	SubsamplingX uint8
	SubsamplingY uint8
}

// TimingInfo is timing_info.
type TimingInfo struct {
	NumUnitsInDisplayTick    uint32
	TimeScale                uint32
	EqualPictureInterval     bool
	NumTicksPerPictureMinus1 uint32
}

// DecoderModelInfo is decoder_model_info.
type DecoderModelInfo struct {
	BufferDelayLengthMinus1           uint8
	NumUnitsInDecodingTick            uint32
	BufferRemovalTimeLengthMinus1     uint8
	FramePresentationTimeLengthMinus1 uint8
}

// OperatingPoint is one entry of the sequence header's list, with
// operating_parameters_info.
type OperatingPoint struct {
	Idc                        uint16
	LevelIdx                   uint8
	Tier                       uint8
	DecoderModelPresent        bool
	DecoderBufferDelay         uint32
	EncoderBufferDelay         uint32
	LowDelayMode               bool
	InitialDisplayDelayPresent bool
	InitialDisplayDelayMinus1  uint8
}

// SequenceHeader is sequence_header_obu.
type SequenceHeader struct {
	Profile                    uint8
	StillPicture               bool
	ReducedStillPictureHeader  bool
	TimingInfoPresent          bool
	Timing                     TimingInfo
	DecoderModelInfoPresent    bool
	DecoderModel               DecoderModelInfo
	InitialDisplayDelayPresent bool
	OperatingPoints            []OperatingPoint

	FrameWidthBitsMinus1          uint8
	FrameHeightBitsMinus1         uint8
	MaxFrameWidthMinus1           uint16
	MaxFrameHeightMinus1          uint16
	FrameIDNumbersPresent         bool
	DeltaFrameIDLengthMinus2      uint8
	AdditionalFrameIDLengthMinus1 uint8
	Use128x128Superblock          bool
	EnableFilterIntra             bool
	EnableIntraEdgeFilter         bool
	EnableInterintraCompound      bool
	EnableMaskedCompound          bool
	EnableWarpedMotion            bool
	EnableDualFilter              bool
	EnableOrderHint               bool
	EnableJntComp                 bool
	EnableRefFrameMVs             bool
	SeqChooseScreenContentTools   bool
	SeqForceScreenContentTools    uint8
	SeqChooseIntegerMV            bool
	SeqForceIntegerMV             uint8
	OrderHintBitsMinus1           uint8
	EnableSuperres                bool
	EnableCdef                    bool
	EnableRestoration             bool
	Color                         ColorConfig
	FilmGrainParamsPresent        bool
}

// NumPlanes is 1 for monochrome streams and 3 otherwise.
func (s *SequenceHeader) NumPlanes() int {
	if s.Color.Monochrome {
		return 1
	}
	return 3
}

// OrderHintBits is OrderHintBits, 0 without order hints.
func (s *SequenceHeader) OrderHintBits() int {
	if !s.EnableOrderHint {
		return 0
	}
	return int(s.OrderHintBitsMinus1) + 1
}

// idLen is the length of current_frame_id and display_frame_id.
func (s *SequenceHeader) idLen() int {
	return int(s.AdditionalFrameIDLengthMinus1) + int(s.DeltaFrameIDLengthMinus2) + 3
}

// ParseSequenceHeader parses the payload of a sequence header OBU.
func ParseSequenceHeader(payload []byte) (*SequenceHeader, error) {
	return parseSequence(&bitReader{b: payload})
}

func parseSequence(r *bitReader) (*SequenceHeader, error) {
	s := &SequenceHeader{}
	s.Profile = r.u8(3)
	if s.Profile > 2 {
		return nil, unsupported("seq_profile above 2")
	}
	s.StillPicture = r.flag()
	s.ReducedStillPictureHeader = r.flag()
	if s.ReducedStillPictureHeader && !s.StillPicture {
		return nil, invalid("reduced_still_picture_header without still_picture")
	}
	if s.ReducedStillPictureHeader {
		s.OperatingPoints = []OperatingPoint{{LevelIdx: r.u8(5)}}
	} else {
		s.operatingPoints(r)
	}
	s.FrameWidthBitsMinus1 = r.u8(4)
	s.FrameHeightBitsMinus1 = r.u8(4)
	s.MaxFrameWidthMinus1 = uint16(r.f(int(s.FrameWidthBitsMinus1) + 1))
	s.MaxFrameHeightMinus1 = uint16(r.f(int(s.FrameHeightBitsMinus1) + 1))
	if !s.ReducedStillPictureHeader {
		s.FrameIDNumbersPresent = r.flag()
	}
	if s.FrameIDNumbersPresent {
		s.DeltaFrameIDLengthMinus2 = r.u8(4)
		s.AdditionalFrameIDLengthMinus1 = r.u8(3)
		if s.idLen() > 16 {
			return nil, invalid("frame ids of %d bits", s.idLen())
		}
	}
	s.Use128x128Superblock = r.flag()
	s.EnableFilterIntra = r.flag()
	s.EnableIntraEdgeFilter = r.flag()
	s.SeqForceScreenContentTools = SelectScreenContentTools
	s.SeqForceIntegerMV = SelectIntegerMV
	if !s.ReducedStillPictureHeader {
		s.EnableInterintraCompound = r.flag()
		s.EnableMaskedCompound = r.flag()
		s.EnableWarpedMotion = r.flag()
		s.EnableDualFilter = r.flag()
		s.EnableOrderHint = r.flag()
		if s.EnableOrderHint {
			s.EnableJntComp = r.flag()
			s.EnableRefFrameMVs = r.flag()
		}
		s.SeqChooseScreenContentTools = r.flag()
		if !s.SeqChooseScreenContentTools {
			s.SeqForceScreenContentTools = r.u8(1)
		}
		if s.SeqForceScreenContentTools > 0 {
			s.SeqChooseIntegerMV = r.flag()
			if !s.SeqChooseIntegerMV {
				s.SeqForceIntegerMV = r.u8(1)
			}
		}
		if s.EnableOrderHint {
			s.OrderHintBitsMinus1 = r.u8(3)
		}
	}
	s.EnableSuperres = r.flag()
	s.EnableCdef = r.flag()
	s.EnableRestoration = r.flag()
	s.colorConfig(r)
	s.FilmGrainParamsPresent = r.flag()
	if r.err != nil {
		return nil, r.err
	}
	return s, nil
}

func (s *SequenceHeader) operatingPoints(r *bitReader) {
	bufferDelayBits := 0
	s.TimingInfoPresent = r.flag()
	if s.TimingInfoPresent {
		t := &s.Timing
		t.NumUnitsInDisplayTick = r.f(32)
		t.TimeScale = r.f(32)
		t.EqualPictureInterval = r.flag()
		if t.EqualPictureInterval {
			t.NumTicksPerPictureMinus1 = r.uvlc()
		}
		s.DecoderModelInfoPresent = r.flag()
		if s.DecoderModelInfoPresent {
			m := &s.DecoderModel
			m.BufferDelayLengthMinus1 = r.u8(5)
			m.NumUnitsInDecodingTick = r.f(32)
			m.BufferRemovalTimeLengthMinus1 = r.u8(5)
			m.FramePresentationTimeLengthMinus1 = r.u8(5)
			bufferDelayBits = int(m.BufferDelayLengthMinus1) + 1
		}
	}
	s.InitialDisplayDelayPresent = r.flag()
	s.OperatingPoints = make([]OperatingPoint, r.f(5)+1)
	for i := range s.OperatingPoints {
		p := &s.OperatingPoints[i]
		p.Idc = uint16(r.f(12))
		p.LevelIdx = r.u8(5)
		if p.LevelIdx > 7 {
			p.Tier = r.u8(1)
		}
		if s.DecoderModelInfoPresent {
			p.DecoderModelPresent = r.flag()
			if p.DecoderModelPresent {
				p.DecoderBufferDelay = r.f(bufferDelayBits)
				p.EncoderBufferDelay = r.f(bufferDelayBits)
				p.LowDelayMode = r.flag()
			}
		}
		if s.InitialDisplayDelayPresent {
			p.InitialDisplayDelayPresent = r.flag()
			if p.InitialDisplayDelayPresent {
				p.InitialDisplayDelayMinus1 = r.u8(4)
			}
		}
	}
}

func (s *SequenceHeader) colorConfig(r *bitReader) {
	c := &s.Color
	c.BitDepth = 8
	c.HighBitdepth = r.flag()
	if s.Profile == 2 && c.HighBitdepth {
		c.TwelveBit = r.flag()
		c.BitDepth = 10
		if c.TwelveBit {
			c.BitDepth = 12
		}
	} else if c.HighBitdepth {
		c.BitDepth = 10
	}
	if s.Profile != 1 {
		c.Monochrome = r.flag()
	}
	c.ColorPrimaries, c.TransferCharacteristics, c.MatrixCoefficients = cpUnspecified, cpUnspecified, cpUnspecified
	c.ColorDescriptionPresent = r.flag()
	if c.ColorDescriptionPresent {
		c.ColorPrimaries = r.u8(8)
		c.TransferCharacteristics = r.u8(8)
		c.MatrixCoefficients = r.u8(8)
	}
	switch {
	case c.Monochrome:
		c.ColorRange = r.flag()
		c.SubsamplingX, c.SubsamplingY = 1, 1
		return
	case c.ColorPrimaries == cpBT709 && c.TransferCharacteristics == tcSRGB && c.MatrixCoefficients == mcIdentity:
		c.ColorRange = true
	default:
		c.ColorRange = r.flag()
		switch {
		case s.Profile == 0:
			c.SubsamplingX, c.SubsamplingY = 1, 1
		case s.Profile == 1:
		case c.BitDepth == 12:
			c.SubsamplingX = r.u8(1)
			if c.SubsamplingX != 0 {
				c.SubsamplingY = r.u8(1)
			}
		default:
			c.SubsamplingX = 1
		}
		if c.SubsamplingX != 0 && c.SubsamplingY != 0 {
			c.ChromaSamplePosition = r.u8(2)
		}
	}
	c.SeparateUVDeltaQ = r.flag()
}

// sameVideo reports whether two sequence headers describe frames that can
// predict from one another.
func sameVideo(a, b *SequenceHeader) bool {
	return a.Profile == b.Profile && a.MaxFrameWidthMinus1 == b.MaxFrameWidthMinus1 &&
		a.MaxFrameHeightMinus1 == b.MaxFrameHeightMinus1 && a.Color.BitDepth == b.Color.BitDepth &&
		a.Color.SubsamplingX == b.Color.SubsamplingX && a.Color.SubsamplingY == b.Color.SubsamplingY &&
		a.Color.Monochrome == b.Color.Monochrome && a.Use128x128Superblock == b.Use128x128Superblock &&
		a.ReducedStillPictureHeader == b.ReducedStillPictureHeader
}
