package av1

import (
	"errors"
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

const obuSequenceHeader = 1

var (
	// ErrInvalid is wrapped by the errors Decode returns for a malformed
	// or truncated bitstream.
	ErrInvalid = errors.New("av1: invalid bitstream")
	// ErrUnsupported is wrapped by the errors Decode returns for valid
	// streams that use a feature this decoder lacks. It matches
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("av1: unsupported feature")
	// ErrTooLarge is wrapped by the error Decode returns for a frame over
	// Decoder.MaxPixels.
	ErrTooLarge = errors.New("av1: frame exceeds the pixel limit")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// SequenceHeader holds the fields of a sequence header OBU.
type SequenceHeader struct {
	Profile             int
	StillPicture        bool
	ReducedStillPicture bool
	MaxWidth            int
	MaxHeight           int

	BitDepth                int
	Monochrome              bool
	SubsamplingX            int
	SubsamplingY            int
	ColorPrimaries          int
	TransferCharacteristics int
	MatrixCoefficients      int
	FullRange               bool
	ChromaSamplePosition    int
	FilmGrainPresent        bool

	timingInfoPresent        bool
	decoderModelInfoPresent  bool
	equalPictureInterval     bool
	bufferRemovalTimeLen     int
	framePresentationTimeLen int
	operatingPoints          int
	operatingPointIdc        [32]int
	decoderModelPresentForOp [32]bool
	opIdc                    int // OperatingPointIdc of the chosen point (0)

	frameWidthBits, frameHeightBits int
	frameIDNumbersPresent           bool
	deltaFrameIDLen                 int // delta_frame_id_length_minus_2 + 2
	additionalFrameIDLen            int // additional_frame_id_length_minus_1 + 1
	use128                          bool
	enableFilterIntra               bool
	enableIntraEdgeFilter           bool
	enableInterintraCompound        bool
	enableMaskedCompound            bool
	enableWarpedMotion              bool
	enableDualFilter                bool
	enableOrderHint                 bool
	enableJntComp                   bool
	enableRefFrameMvs               bool
	forceScreenContentTools         int
	forceIntegerMv                  int
	orderHintBits                   int
	enableSuperres                  bool
	enableCdef                      bool
	enableRestoration               bool
	separateUVDeltaQ                bool
	numPlanes                       int
}

// ParseSequenceHeader parses the payload of a sequence header OBU.
func ParseSequenceHeader(b []byte) (*SequenceHeader, error) {
	r := &bitReader{b: b}
	s := &SequenceHeader{}
	if err := s.parse(r); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *SequenceHeader) parse(r *bitReader) error {
	s.Profile = r.f(3)
	if s.Profile > 2 {
		return invalid("seq_profile %d", s.Profile)
	}
	s.StillPicture = r.flag()
	s.ReducedStillPicture = r.flag()
	if s.ReducedStillPicture && !s.StillPicture {
		return invalid("reduced_still_picture_header without still_picture")
	}
	if s.ReducedStillPicture {
		s.operatingPoints = 1
		r.f(5) // seq_level_idx[0]
	} else {
		s.timingInfoPresent = r.flag()
		bufferDelayLen := 0
		if s.timingInfoPresent {
			r.f(32) // num_units_in_display_tick
			r.f(32) // time_scale
			s.equalPictureInterval = r.flag()
			if s.equalPictureInterval {
				r.uvlc()
			}
			s.decoderModelInfoPresent = r.flag()
			if s.decoderModelInfoPresent {
				bufferDelayLen = r.f(5) + 1
				r.f(32) // num_units_in_decoding_tick
				s.bufferRemovalTimeLen = r.f(5) + 1
				s.framePresentationTimeLen = r.f(5) + 1
			}
		}
		initialDisplayDelayPresent := r.flag()
		s.operatingPoints = r.f(5) + 1
		for i := 0; i < s.operatingPoints; i++ {
			s.operatingPointIdc[i] = r.f(12)
			lvl := r.f(5)
			if lvl > 7 {
				r.f(1) // seq_tier
			}
			if s.decoderModelInfoPresent {
				s.decoderModelPresentForOp[i] = r.flag()
				if s.decoderModelPresentForOp[i] {
					r.f(bufferDelayLen) // decoder_buffer_delay
					r.f(bufferDelayLen) // encoder_buffer_delay
					r.f(1)              // low_delay_mode_flag
				}
			}
			if initialDisplayDelayPresent {
				if r.flag() {
					r.f(4)
				}
			}
		}
	}
	// choose_operating_point: operating point 0 (the highest quality).
	s.opIdc = s.operatingPointIdc[0]
	s.frameWidthBits = r.f(4) + 1
	s.frameHeightBits = r.f(4) + 1
	s.MaxWidth = r.f(s.frameWidthBits) + 1
	s.MaxHeight = r.f(s.frameHeightBits) + 1
	if !s.ReducedStillPicture {
		s.frameIDNumbersPresent = r.flag()
	}
	if s.frameIDNumbersPresent {
		s.deltaFrameIDLen = r.f(4) + 2
		s.additionalFrameIDLen = r.f(3) + 1
	}
	s.use128 = r.flag()
	s.enableFilterIntra = r.flag()
	s.enableIntraEdgeFilter = r.flag()
	if s.ReducedStillPicture {
		s.forceScreenContentTools = selectScreenContentTools
		s.forceIntegerMv = selectIntegerMv
	} else {
		s.enableInterintraCompound = r.flag()
		s.enableMaskedCompound = r.flag()
		s.enableWarpedMotion = r.flag()
		s.enableDualFilter = r.flag()
		s.enableOrderHint = r.flag()
		if s.enableOrderHint {
			s.enableJntComp = r.flag()
			s.enableRefFrameMvs = r.flag()
		}
		if r.flag() { // seq_choose_screen_content_tools
			s.forceScreenContentTools = selectScreenContentTools
		} else {
			s.forceScreenContentTools = r.f(1)
		}
		if s.forceScreenContentTools > 0 {
			if r.flag() { // seq_choose_integer_mv
				s.forceIntegerMv = selectIntegerMv
			} else {
				s.forceIntegerMv = r.f(1)
			}
		} else {
			s.forceIntegerMv = selectIntegerMv
		}
		if s.enableOrderHint {
			s.orderHintBits = r.f(3) + 1
		}
	}
	s.enableSuperres = r.flag()
	s.enableCdef = r.flag()
	s.enableRestoration = r.flag()
	s.colorConfig(r)
	s.FilmGrainPresent = r.flag()
	if r.err != nil {
		return r.err
	}
	return nil
}

func (s *SequenceHeader) colorConfig(r *bitReader) {
	highBitdepth := r.flag()
	s.BitDepth = 8
	if s.Profile == 2 && highBitdepth {
		if r.flag() {
			s.BitDepth = 12
		} else {
			s.BitDepth = 10
		}
	} else if highBitdepth {
		s.BitDepth = 10
	}
	if s.Profile != 1 {
		s.Monochrome = r.flag()
	}
	s.numPlanes = 3
	if s.Monochrome {
		s.numPlanes = 1
	}
	s.ColorPrimaries = cpUnspecified
	s.TransferCharacteristics = tcUnspecified
	s.MatrixCoefficients = mcUnspecified
	if r.flag() { // color_description_present_flag
		s.ColorPrimaries = r.f(8)
		s.TransferCharacteristics = r.f(8)
		s.MatrixCoefficients = r.f(8)
	}
	if s.Monochrome {
		s.FullRange = r.flag()
		s.SubsamplingX, s.SubsamplingY = 1, 1
		s.ChromaSamplePosition = cspUnknown
		return
	} else if s.ColorPrimaries == cpBt709 && s.TransferCharacteristics == tcSrgb && s.MatrixCoefficients == mcIdentity {
		s.FullRange = true
	} else {
		s.FullRange = r.flag()
		switch s.Profile {
		case 0:
			s.SubsamplingX, s.SubsamplingY = 1, 1
		case 1:
		default:
			if s.BitDepth == 12 {
				s.SubsamplingX = r.f(1)
				if s.SubsamplingX != 0 {
					s.SubsamplingY = r.f(1)
				}
			} else {
				s.SubsamplingX = 1
			}
		}
		if s.SubsamplingX != 0 && s.SubsamplingY != 0 {
			s.ChromaSamplePosition = r.f(2)
		}
	}
	s.separateUVDeltaQ = r.flag()
}

// filmGrainParams holds the syntax elements of film_grain_params.
type filmGrainParams struct {
	applyGrain            bool
	grainSeed             int
	updateGrain           bool
	numYPoints            int
	pointYValue           [16]int
	pointYScaling         [16]int
	chromaScalingFromLuma bool
	numCbPoints           int
	pointCbValue          [16]int
	pointCbScaling        [16]int
	numCrPoints           int
	pointCrValue          [16]int
	pointCrScaling        [16]int
	grainScalingMinus8    int
	arCoeffLag            int
	arCoeffsY             [24]int // ar_coeffs_y_plus_128 - 128
	arCoeffsCb            [25]int
	arCoeffsCr            [25]int
	arCoeffShiftMinus6    int
	grainScaleShift       int
	cbMult, cbLumaMult    int
	cbOffset              int
	crMult, crLumaMult    int
	crOffset              int
	overlapFlag           bool
	clipToRestricted      bool
}

// frameHeader holds the per-frame values derived by uncompressed_header.
type frameHeader struct {
	showExistingFrame   bool
	frameToShowMapIdx   int
	frameType           int
	frameIsIntra        bool
	showFrame           bool
	showableFrame       bool
	errorResilientMode  bool
	disableCdfUpdate    bool
	allowScreenContent  bool
	forceIntegerMv      bool
	currentFrameID      int
	frameSizeOverride   bool
	orderHint           int
	primaryRefFrame     int
	refreshFrameFlags   int
	allowIntrabc        bool
	refFrameIdx         [refsPerFrame]int
	allowHighPrecisionM bool
	interpFilter        int
	isMotionModeSwitch  bool
	useRefFrameMvs      bool
	disableFrameEndCdf  bool

	frameWidth, frameHeight    int
	upscaledWidth              int
	renderWidth, renderHeight  int
	useSuperres                bool
	superresDenom              int
	miCols, miRows             int
	orderHints                 [totalRefsPerFrame]int
	refFrameSignBias           [totalRefsPerFrame]int
	tileColsLog2, tileRowsLog2 int
	tileCols, tileRows         int
	miColStarts, miRowStarts   [maxTileCols + 1]int
	contextUpdateTileID        int
	tileSizeBytes              int
	baseQIdx                   int
	deltaQYDc                  int
	deltaQUDc, deltaQUAc       int
	deltaQVDc, deltaQVAc       int
	usingQmatrix               bool
	qmY, qmU, qmV              int
	segmentationEnabled        bool
	segmentationUpdateMap      bool
	segmentationTemporalUpdate bool
	segmentationUpdateData     bool
	featureEnabled             [maxSegments][segLvlMax]bool
	featureData                [maxSegments][segLvlMax]int
	segIDPreSkip               bool
	lastActiveSegID            int
	deltaQPresent              bool
	deltaQRes                  int
	deltaLfPresent             bool
	deltaLfRes                 int
	deltaLfMulti               bool
	codedLossless, allLossless bool
	losslessArray              [maxSegments]bool
	segQMLevel                 [3][maxSegments]int
	loopFilterLevel            [4]int
	loopFilterSharpness        int
	loopFilterDeltaEnabled     bool
	loopFilterRefDeltas        [totalRefsPerFrame]int
	loopFilterModeDeltas       [2]int
	cdefDamping                int
	cdefBits                   int
	cdefYPri, cdefYSec         [8]int
	cdefUVPri, cdefUVSec       [8]int
	frameRestorationType       [3]int
	loopRestorationSize        [3]int
	usesLr                     bool
	txMode                     int
	referenceSelect            bool
	skipModePresent            bool
	skipModeFrame              [2]int
	allowWarpedMotion          bool
	reducedTxSet               bool
	gmType                     [totalRefsPerFrame]int
	gmParams                   [totalRefsPerFrame][6]int
	grain                      filmGrainParams
	temporalID, spatialID      int
}

func tileLog2(blk, target int) int {
	k := 0
	for blk<<k < target {
		k++
	}
	return k
}

// getRelativeDist is get_relative_dist.
func (s *SequenceHeader) relativeDist(a, b int) int {
	if !s.enableOrderHint {
		return 0
	}
	diff := a - b
	m := 1 << (s.orderHintBits - 1)
	return (diff & (m - 1)) - (diff & m)
}

func (d *Decoder) uncompressedHeader(r *bitReader) error {
	s := d.seq
	h := &d.fh
	idLen := 0
	if s.frameIDNumbersPresent {
		idLen = s.additionalFrameIDLen + s.deltaFrameIDLen // both already hold the full lengths (#355)
	}
	const allFrames = 1<<numRefFrames - 1
	if s.ReducedStillPicture {
		h.showExistingFrame = false
		h.frameType = keyFrame
		h.frameIsIntra = true
		h.showFrame = true
		h.showableFrame = false
		h.errorResilientMode = true
	} else {
		h.showExistingFrame = r.flag()
		if h.showExistingFrame {
			h.frameToShowMapIdx = r.f(3)
			if s.decoderModelInfoPresent && !s.equalPictureInterval {
				r.f(s.framePresentationTimeLen)
			}
			h.refreshFrameFlags = 0
			if s.frameIDNumbersPresent {
				r.f(idLen)
			}
			ref := &d.ref[h.frameToShowMapIdx]
			if !ref.valid {
				return invalid("show_existing_frame of an empty slot")
			}
			h.frameType = ref.frameType
			if h.frameType == keyFrame {
				h.refreshFrameFlags = allFrames
			}
			if s.FilmGrainPresent {
				h.grain = ref.grain
			}
			return r.err
		}
		h.frameType = r.f(2)
		h.frameIsIntra = h.frameType == intraOnlyFrame || h.frameType == keyFrame
		h.showFrame = r.flag()
		if h.showFrame && s.decoderModelInfoPresent && !s.equalPictureInterval {
			r.f(s.framePresentationTimeLen)
		}
		if h.showFrame {
			h.showableFrame = h.frameType != keyFrame
		} else {
			h.showableFrame = r.flag()
		}
		if h.frameType == switchFrame || (h.frameType == keyFrame && h.showFrame) {
			h.errorResilientMode = true
		} else {
			h.errorResilientMode = r.flag()
		}
	}
	if h.frameType == keyFrame && h.showFrame {
		for i := range d.ref {
			d.ref[i].valid = false
			d.ref[i].orderHint = 0
		}
		for i := 0; i < refsPerFrame; i++ {
			h.orderHints[lastFrame+i] = 0
		}
	}
	h.disableCdfUpdate = r.flag()
	if s.forceScreenContentTools == selectScreenContentTools {
		h.allowScreenContent = r.flag()
	} else {
		h.allowScreenContent = s.forceScreenContentTools != 0
	}
	if h.allowScreenContent {
		if s.forceIntegerMv == selectIntegerMv {
			h.forceIntegerMv = r.flag()
		} else {
			h.forceIntegerMv = s.forceIntegerMv != 0
		}
	} else {
		h.forceIntegerMv = false
	}
	if h.frameIsIntra {
		h.forceIntegerMv = true
	}
	if s.frameIDNumbersPresent {
		h.currentFrameID = r.f(idLen)
		// mark_ref_frames
		diffLen := s.deltaFrameIDLen
		for i := range d.ref {
			id := d.ref[i].frameID
			if h.currentFrameID > 1<<diffLen {
				if id > h.currentFrameID || id < h.currentFrameID-1<<diffLen {
					d.ref[i].valid = false
				}
			} else if id > h.currentFrameID && id < 1<<idLen+h.currentFrameID-1<<diffLen {
				d.ref[i].valid = false
			}
		}
	} else {
		h.currentFrameID = 0
	}
	if h.frameType == switchFrame {
		h.frameSizeOverride = true
	} else if s.ReducedStillPicture {
		h.frameSizeOverride = false
	} else {
		h.frameSizeOverride = r.flag()
	}
	h.orderHint = r.f(s.orderHintBits)
	if h.frameIsIntra || h.errorResilientMode {
		h.primaryRefFrame = primaryRefNone
	} else {
		h.primaryRefFrame = r.f(3)
	}
	if s.decoderModelInfoPresent {
		if r.flag() { // buffer_removal_time_present_flag
			for op := 0; op < s.operatingPoints; op++ {
				if s.decoderModelPresentForOp[op] {
					idc := s.operatingPointIdc[op]
					inT := (idc >> h.temporalID) & 1
					inS := (idc >> (h.spatialID + 8)) & 1
					if idc == 0 || (inT != 0 && inS != 0) {
						r.f(s.bufferRemovalTimeLen)
					}
				}
			}
		}
	}
	h.allowHighPrecisionM = false
	h.useRefFrameMvs = false
	h.allowIntrabc = false
	if h.frameType == switchFrame || (h.frameType == keyFrame && h.showFrame) {
		h.refreshFrameFlags = allFrames
	} else {
		h.refreshFrameFlags = r.f(8)
	}
	if h.frameType == intraOnlyFrame && h.refreshFrameFlags == allFrames {
		return invalid("intra_only frame refreshing all slots")
	}
	if !h.frameIsIntra || h.refreshFrameFlags != allFrames {
		if h.errorResilientMode && s.enableOrderHint {
			for i := 0; i < numRefFrames; i++ {
				v := r.f(s.orderHintBits)
				if v != d.ref[i].orderHint {
					d.ref[i].valid = false
				}
			}
		}
	}
	if h.frameIsIntra {
		if err := d.frameSize(r); err != nil {
			return err
		}
		d.renderSize(r)
		if h.allowScreenContent && h.upscaledWidth == h.frameWidth {
			h.allowIntrabc = r.flag()
		}
	} else {
		frameRefsShort := false
		if s.enableOrderHint {
			frameRefsShort = r.flag()
			if frameRefsShort {
				last := r.f(3)
				gold := r.f(3)
				d.setFrameRefs(last, gold)
			}
		}
		for i := 0; i < refsPerFrame; i++ {
			if !frameRefsShort {
				h.refFrameIdx[i] = r.f(3)
			}
			if s.frameIDNumbersPresent {
				r.f(s.deltaFrameIDLen) // delta_frame_id_minus_1
			}
		}
		for i := 0; i < refsPerFrame; i++ {
			if !d.ref[h.refFrameIdx[i]].valid {
				return invalid("reference to an empty slot")
			}
		}
		if h.frameSizeOverride && !h.errorResilientMode {
			if err := d.frameSizeWithRefs(r); err != nil {
				return err
			}
		} else {
			if err := d.frameSize(r); err != nil {
				return err
			}
			d.renderSize(r)
		}
		if h.forceIntegerMv {
			h.allowHighPrecisionM = false
		} else {
			h.allowHighPrecisionM = r.flag()
		}
		if r.flag() { // is_filter_switchable
			h.interpFilter = switchable
		} else {
			h.interpFilter = r.f(2)
		}
		h.isMotionModeSwitch = r.flag()
		if h.errorResilientMode || !s.enableRefFrameMvs {
			h.useRefFrameMvs = false
		} else {
			h.useRefFrameMvs = r.flag()
		}
		for i := 0; i < refsPerFrame; i++ {
			refFrame := lastFrame + i
			hint := d.ref[h.refFrameIdx[i]].orderHint
			h.orderHints[refFrame] = hint
			h.refFrameSignBias[refFrame] = 0
			if s.enableOrderHint && d.seq.relativeDist(hint, h.orderHint) > 0 {
				h.refFrameSignBias[refFrame] = 1
			}
		}
	}
	if s.ReducedStillPicture || h.disableCdfUpdate {
		h.disableFrameEndCdf = true
	} else {
		h.disableFrameEndCdf = r.flag()
	}
	if h.primaryRefFrame == primaryRefNone {
		d.cdf.initNonCoeff()
		d.setupPastIndependence()
	} else {
		prev := &d.ref[h.refFrameIdx[h.primaryRefFrame]]
		d.cdf = *prev.cdfs
		d.cdf.resetCounts()
		// load_previous
		d.prevGmParams = prev.gmParams
		h.loopFilterRefDeltas = prev.lfRefDeltas
		h.loopFilterModeDeltas = prev.lfModeDeltas
		h.featureEnabled = prev.featureEnabled
		h.featureData = prev.featureData
	}
	// use_ref_frame_mvs: motion_field_estimation runs at the start of frame decoding.
	if err := d.tileInfo(r); err != nil {
		return err
	}
	d.quantizationParams(r)
	d.segmentationParams(r)
	h.deltaQRes = 0
	h.deltaQPresent = false
	if h.baseQIdx > 0 {
		h.deltaQPresent = r.flag()
	}
	if h.deltaQPresent {
		h.deltaQRes = r.f(2)
	}
	h.deltaLfPresent = false
	h.deltaLfRes = 0
	h.deltaLfMulti = false
	if h.deltaQPresent {
		if !h.allowIntrabc {
			h.deltaLfPresent = r.flag()
		}
		if h.deltaLfPresent {
			h.deltaLfRes = r.f(2)
			h.deltaLfMulti = r.flag()
		}
	}
	if h.primaryRefFrame == primaryRefNone {
		d.cdf.initCoeff(coeffCdfIdx(h.baseQIdx))
		d.prevSegmentIDsValid = false
	} else {
		// load_previous_segment_ids
		prev := &d.ref[h.refFrameIdx[h.primaryRefFrame]]
		d.prevSegmentIDsValid = h.segmentationEnabled && prev.miCols == h.miCols && prev.miRows == h.miRows && prev.segmentIDs != nil
		if d.prevSegmentIDsValid {
			d.prevSegmentIDs = prev.segmentIDs
		}
	}
	h.codedLossless = true
	for seg := 0; seg < maxSegments; seg++ {
		q := d.getQIndex(true, seg, 0)
		h.losslessArray[seg] = q == 0 && h.deltaQYDc == 0 && h.deltaQUAc == 0 && h.deltaQUDc == 0 && h.deltaQVAc == 0 && h.deltaQVDc == 0
		if !h.losslessArray[seg] {
			h.codedLossless = false
		}
		if h.usingQmatrix {
			if h.losslessArray[seg] {
				h.segQMLevel[0][seg], h.segQMLevel[1][seg], h.segQMLevel[2][seg] = 15, 15, 15
			} else {
				h.segQMLevel[0][seg], h.segQMLevel[1][seg], h.segQMLevel[2][seg] = h.qmY, h.qmU, h.qmV
			}
		}
	}
	h.allLossless = h.codedLossless && h.frameWidth == h.upscaledWidth
	d.loopFilterParams(r)
	d.cdefParams(r)
	d.lrParams(r)
	if h.codedLossless {
		h.txMode = only4x4
	} else if r.flag() {
		h.txMode = txModeSelect
	} else {
		h.txMode = txModeLargest
	}
	if h.frameIsIntra {
		h.referenceSelect = false
	} else {
		h.referenceSelect = r.flag()
	}
	d.skipModeParams(r)
	if h.frameIsIntra || h.errorResilientMode || !s.enableWarpedMotion {
		h.allowWarpedMotion = false
	} else {
		h.allowWarpedMotion = r.flag()
	}
	h.reducedTxSet = r.flag()
	d.globalMotionParams(r)
	d.filmGrainParams(r)
	return r.err
}

func coeffCdfIdx(q int) int {
	switch {
	case q <= 20:
		return 0
	case q <= 60:
		return 1
	case q <= 120:
		return 2
	}
	return 3
}

func (d *Decoder) setupPastIndependence() {
	h := &d.fh
	h.featureData = [maxSegments][segLvlMax]int{}
	h.featureEnabled = [maxSegments][segLvlMax]bool{}
	d.prevSegmentIDsValid = false
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		for i := 0; i < 6; i++ {
			d.prevGmParams[ref][i] = 0
			if i%3 == 2 {
				d.prevGmParams[ref][i] = 1 << warpedmodelPrecBits
			}
		}
	}
	h.loopFilterDeltaEnabled = true
	h.loopFilterRefDeltas = [totalRefsPerFrame]int{1, 0, 0, 0, -1, 0, -1, -1}
	h.loopFilterModeDeltas = [2]int{}
}

func (d *Decoder) setFrameRefs(last, gold int) {
	h := &d.fh
	for i := range h.refFrameIdx {
		h.refFrameIdx[i] = -1
	}
	h.refFrameIdx[0] = last
	h.refFrameIdx[goldenFrame-lastFrame] = gold
	var used [numRefFrames]bool
	used[last] = true
	used[gold] = true
	cur := 1 << (d.seq.orderHintBits - 1)
	var shifted [numRefFrames]int
	for i := range shifted {
		shifted[i] = cur + d.seq.relativeDist(d.ref[i].orderHint, h.orderHint)
	}
	// ALTREF: latest backward.
	ref, best := -1, 0
	for i := 0; i < numRefFrames; i++ {
		hint := shifted[i]
		if !used[i] && hint >= cur && (ref < 0 || hint >= best) {
			ref, best = i, hint
		}
	}
	if ref >= 0 {
		h.refFrameIdx[altrefFrame-lastFrame] = ref
		used[ref] = true
	}
	earliestBackward := func() int {
		ref, best := -1, 0
		for i := 0; i < numRefFrames; i++ {
			hint := shifted[i]
			if !used[i] && hint >= cur && (ref < 0 || hint < best) {
				ref, best = i, hint
			}
		}
		return ref
	}
	if ref := earliestBackward(); ref >= 0 {
		h.refFrameIdx[bwdrefFrame-lastFrame] = ref
		used[ref] = true
	}
	if ref := earliestBackward(); ref >= 0 {
		h.refFrameIdx[altref2Frame-lastFrame] = ref
		used[ref] = true
	}
	for i := 0; i < refsPerFrame-2; i++ {
		rf := int(refFrameList[i])
		if h.refFrameIdx[rf-lastFrame] < 0 {
			ref, best := -1, 0
			for j := 0; j < numRefFrames; j++ {
				hint := shifted[j]
				if !used[j] && hint < cur && (ref < 0 || hint >= best) {
					ref, best = j, hint
				}
			}
			if ref >= 0 {
				h.refFrameIdx[rf-lastFrame] = ref
				used[ref] = true
			}
		}
	}
	ref, best = -1, 0
	for i := 0; i < numRefFrames; i++ {
		hint := shifted[i]
		if ref < 0 || hint < best {
			ref, best = i, hint
		}
	}
	for i := range h.refFrameIdx {
		if h.refFrameIdx[i] < 0 {
			h.refFrameIdx[i] = ref
		}
	}
}

func (d *Decoder) frameSize(r *bitReader) error {
	h := &d.fh
	if h.frameSizeOverride {
		h.frameWidth = r.f(d.seq.frameWidthBits) + 1
		h.frameHeight = r.f(d.seq.frameHeightBits) + 1
	} else {
		h.frameWidth = d.seq.MaxWidth
		h.frameHeight = d.seq.MaxHeight
	}
	d.superresParams(r)
	return d.computeImageSize()
}

func (d *Decoder) renderSize(r *bitReader) {
	h := &d.fh
	if r.flag() {
		h.renderWidth = r.f(16) + 1
		h.renderHeight = r.f(16) + 1
	} else {
		h.renderWidth = h.upscaledWidth
		h.renderHeight = h.frameHeight
	}
}

func (d *Decoder) frameSizeWithRefs(r *bitReader) error {
	h := &d.fh
	for i := 0; i < refsPerFrame; i++ {
		if r.flag() {
			ref := &d.ref[h.refFrameIdx[i]]
			h.upscaledWidth = ref.upscaledWidth
			h.frameWidth = h.upscaledWidth
			h.frameHeight = ref.frameHeight
			h.renderWidth = ref.renderWidth
			h.renderHeight = ref.renderHeight
			d.superresParams(r)
			return d.computeImageSize()
		}
	}
	if err := d.frameSize(r); err != nil {
		return err
	}
	d.renderSize(r)
	return nil
}

func (d *Decoder) superresParams(r *bitReader) {
	h := &d.fh
	h.useSuperres = false
	if d.seq.enableSuperres {
		h.useSuperres = r.flag()
	}
	if h.useSuperres {
		h.superresDenom = r.f(superresDenomBits) + superresDenomMin
	} else {
		h.superresDenom = superresNum
	}
	h.upscaledWidth = h.frameWidth
	h.frameWidth = (h.upscaledWidth*superresNum + h.superresDenom/2) / h.superresDenom
}

// DefaultMaxPixels bounds the frame area when Decoder.MaxPixels is zero,
// protecting against huge allocations from hostile headers.
const DefaultMaxPixels = 1 << 28

// noLimitPixels bounds the frame area when Decoder.MaxPixels is negative:
// the most pixels whose padded 16-bit planes an int can count. On 64-bit
// platforms every frame AV1 can code (65536x65536 at most) fits.
const noLimitPixels = math.MaxInt / 4

func (d *Decoder) computeImageSize() error {
	h := &d.fh
	if h.frameWidth > d.seq.MaxWidth || h.frameHeight > d.seq.MaxHeight || h.upscaledWidth > d.seq.MaxWidth {
		return invalid("frame size %dx%d exceeds the sequence maximum", h.upscaledWidth, h.frameHeight)
	}
	maxPix := d.MaxPixels
	switch {
	case maxPix == 0:
		maxPix = DefaultMaxPixels
	case maxPix < 0:
		maxPix = noLimitPixels
	}
	if int64(h.upscaledWidth)*int64(h.frameHeight) > int64(maxPix) {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, h.upscaledWidth, h.frameHeight)
	}
	h.miCols = 2 * ((h.frameWidth + 7) >> 3)
	h.miRows = 2 * ((h.frameHeight + 7) >> 3)
	return nil
}

func (d *Decoder) tileInfo(r *bitReader) error {
	h := &d.fh
	sbCols := (h.miCols + 15) >> 4
	sbRows := (h.miRows + 15) >> 4
	sbShift := 4
	if d.seq.use128 {
		sbCols = (h.miCols + 31) >> 5
		sbRows = (h.miRows + 31) >> 5
		sbShift = 5
	}
	sbSize := sbShift + 2
	maxTileWidthSb := maxTileWidth >> sbSize
	maxTileAreaSb := maxTileArea >> (2 * sbSize)
	minLog2TileCols := tileLog2(maxTileWidthSb, sbCols)
	maxLog2TileCols := tileLog2(1, min(sbCols, maxTileCols))
	maxLog2TileRows := tileLog2(1, min(sbRows, maxTileRows))
	minLog2Tiles := max(minLog2TileCols, tileLog2(maxTileAreaSb, sbRows*sbCols))
	if r.flag() { // uniform_tile_spacing_flag
		h.tileColsLog2 = minLog2TileCols
		for h.tileColsLog2 < maxLog2TileCols {
			if !r.flag() {
				break
			}
			h.tileColsLog2++
		}
		tileWidthSb := (sbCols + 1<<h.tileColsLog2 - 1) >> h.tileColsLog2
		i := 0
		for start := 0; start < sbCols; start += tileWidthSb {
			h.miColStarts[i] = start << sbShift
			i++
		}
		h.miColStarts[i] = h.miCols
		h.tileCols = i
		minLog2TileRows := max(minLog2Tiles-h.tileColsLog2, 0)
		h.tileRowsLog2 = minLog2TileRows
		for h.tileRowsLog2 < maxLog2TileRows {
			if !r.flag() {
				break
			}
			h.tileRowsLog2++
		}
		tileHeightSb := (sbRows + 1<<h.tileRowsLog2 - 1) >> h.tileRowsLog2
		i = 0
		for start := 0; start < sbRows; start += tileHeightSb {
			h.miRowStarts[i] = start << sbShift
			i++
		}
		h.miRowStarts[i] = h.miRows
		h.tileRows = i
	} else {
		widest := 0
		start := 0
		i := 0
		for ; start < sbCols; i++ {
			if i >= maxTileCols {
				return invalid("too many tile columns")
			}
			h.miColStarts[i] = start << sbShift
			maxW := min(sbCols-start, maxTileWidthSb)
			size := r.ns(maxW) + 1
			widest = max(size, widest)
			start += size
		}
		h.miColStarts[i] = h.miCols
		h.tileCols = i
		h.tileColsLog2 = tileLog2(1, h.tileCols)
		if minLog2Tiles > 0 {
			maxTileAreaSb = (sbRows * sbCols) >> (minLog2Tiles + 1)
		} else {
			maxTileAreaSb = sbRows * sbCols
		}
		maxTileHeightSb := max(maxTileAreaSb/widest, 1)
		start = 0
		i = 0
		for ; start < sbRows; i++ {
			if i >= maxTileRows {
				return invalid("too many tile rows")
			}
			h.miRowStarts[i] = start << sbShift
			maxH := min(sbRows-start, maxTileHeightSb)
			start += r.ns(maxH) + 1
		}
		h.miRowStarts[i] = h.miRows
		h.tileRows = i
		h.tileRowsLog2 = tileLog2(1, h.tileRows)
	}
	if h.tileCols > maxTileCols || h.tileRows > maxTileRows {
		return invalid("too many tiles")
	}
	if h.tileColsLog2 > 0 || h.tileRowsLog2 > 0 {
		h.contextUpdateTileID = r.f(h.tileRowsLog2 + h.tileColsLog2)
		h.tileSizeBytes = r.f(2) + 1
		if h.contextUpdateTileID >= h.tileCols*h.tileRows {
			return invalid("context_update_tile_id out of range")
		}
	} else {
		h.contextUpdateTileID = 0
	}
	return nil
}

func readDeltaQ(r *bitReader) int {
	if r.flag() {
		return r.su(7)
	}
	return 0
}

func (d *Decoder) quantizationParams(r *bitReader) {
	h := &d.fh
	h.baseQIdx = r.f(8)
	h.deltaQYDc = readDeltaQ(r)
	h.deltaQUDc, h.deltaQUAc, h.deltaQVDc, h.deltaQVAc = 0, 0, 0, 0
	if d.seq.numPlanes > 1 {
		diffUV := false
		if d.seq.separateUVDeltaQ {
			diffUV = r.flag()
		}
		h.deltaQUDc = readDeltaQ(r)
		h.deltaQUAc = readDeltaQ(r)
		if diffUV {
			h.deltaQVDc = readDeltaQ(r)
			h.deltaQVAc = readDeltaQ(r)
		} else {
			h.deltaQVDc = h.deltaQUDc
			h.deltaQVAc = h.deltaQUAc
		}
	}
	h.usingQmatrix = r.flag()
	if h.usingQmatrix {
		h.qmY = r.f(4)
		h.qmU = r.f(4)
		if !d.seq.separateUVDeltaQ {
			h.qmV = h.qmU
		} else {
			h.qmV = r.f(4)
		}
	}
}

func (d *Decoder) segmentationParams(r *bitReader) {
	h := &d.fh
	h.segmentationEnabled = r.flag()
	if h.segmentationEnabled {
		if h.primaryRefFrame == primaryRefNone {
			h.segmentationUpdateMap = true
			h.segmentationTemporalUpdate = false
			h.segmentationUpdateData = true
		} else {
			h.segmentationUpdateMap = r.flag()
			h.segmentationTemporalUpdate = false
			if h.segmentationUpdateMap {
				h.segmentationTemporalUpdate = r.flag()
			}
			h.segmentationUpdateData = r.flag()
		}
		if h.segmentationUpdateData {
			for i := 0; i < maxSegments; i++ {
				for j := 0; j < segLvlMax; j++ {
					en := r.flag()
					h.featureEnabled[i][j] = en
					v := 0
					if en {
						bits := int(segmentationFeatureBits[j])
						limit := int(segmentationFeatureMax[j])
						if segmentationFeatureSigned[j] == 1 {
							v = clip3(-limit, limit, r.su(1+bits))
						} else {
							v = clip3(0, limit, r.f(bits))
						}
					}
					h.featureData[i][j] = v
				}
			}
		}
	} else {
		h.featureEnabled = [maxSegments][segLvlMax]bool{}
		h.featureData = [maxSegments][segLvlMax]int{}
	}
	h.segIDPreSkip = false
	h.lastActiveSegID = 0
	for i := 0; i < maxSegments; i++ {
		for j := 0; j < segLvlMax; j++ {
			if h.featureEnabled[i][j] {
				h.lastActiveSegID = i
				if j >= segLvlRefFrame {
					h.segIDPreSkip = true
				}
			}
		}
	}
}

func (d *Decoder) loopFilterParams(r *bitReader) {
	h := &d.fh
	if h.codedLossless || h.allowIntrabc {
		h.loopFilterLevel[0], h.loopFilterLevel[1] = 0, 0
		h.loopFilterRefDeltas = [totalRefsPerFrame]int{1, 0, 0, 0, -1, 0, -1, -1}
		h.loopFilterModeDeltas = [2]int{}
		return
	}
	h.loopFilterLevel[0] = r.f(6)
	h.loopFilterLevel[1] = r.f(6)
	h.loopFilterLevel[2], h.loopFilterLevel[3] = 0, 0
	if d.seq.numPlanes > 1 && (h.loopFilterLevel[0] != 0 || h.loopFilterLevel[1] != 0) {
		h.loopFilterLevel[2] = r.f(6)
		h.loopFilterLevel[3] = r.f(6)
	}
	h.loopFilterSharpness = r.f(3)
	h.loopFilterDeltaEnabled = r.flag()
	if h.loopFilterDeltaEnabled {
		if r.flag() { // loop_filter_delta_update
			for i := 0; i < totalRefsPerFrame; i++ {
				if r.flag() {
					h.loopFilterRefDeltas[i] = r.su(7)
				}
			}
			for i := 0; i < 2; i++ {
				if r.flag() {
					h.loopFilterModeDeltas[i] = r.su(7)
				}
			}
		}
	}
}

func (d *Decoder) cdefParams(r *bitReader) {
	h := &d.fh
	if h.codedLossless || h.allowIntrabc || !d.seq.enableCdef {
		h.cdefBits = 0
		h.cdefYPri[0], h.cdefYSec[0], h.cdefUVPri[0], h.cdefUVSec[0] = 0, 0, 0, 0
		h.cdefDamping = 3
		return
	}
	h.cdefDamping = r.f(2) + 3
	h.cdefBits = r.f(2)
	for i := 0; i < 1<<h.cdefBits; i++ {
		h.cdefYPri[i] = r.f(4)
		h.cdefYSec[i] = r.f(2)
		if h.cdefYSec[i] == 3 {
			h.cdefYSec[i]++
		}
		if d.seq.numPlanes > 1 {
			h.cdefUVPri[i] = r.f(4)
			h.cdefUVSec[i] = r.f(2)
			if h.cdefUVSec[i] == 3 {
				h.cdefUVSec[i]++
			}
		}
	}
}

func (d *Decoder) lrParams(r *bitReader) {
	h := &d.fh
	h.frameRestorationType = [3]int{}
	h.usesLr = false
	if h.allLossless || h.allowIntrabc || !d.seq.enableRestoration {
		return
	}
	usesChroma := false
	for i := 0; i < d.seq.numPlanes; i++ {
		h.frameRestorationType[i] = int(remapLrType[r.f(2)])
		if h.frameRestorationType[i] != restoreNone {
			h.usesLr = true
			if i > 0 {
				usesChroma = true
			}
		}
	}
	if h.usesLr {
		shift := 0
		if d.seq.use128 {
			shift = r.f(1) + 1
		} else {
			shift = r.f(1)
			if shift != 0 {
				shift += r.f(1)
			}
		}
		h.loopRestorationSize[0] = restorationTilesizeMax >> (2 - shift)
		uvShift := 0
		if d.seq.SubsamplingX != 0 && d.seq.SubsamplingY != 0 && usesChroma {
			uvShift = r.f(1)
		}
		h.loopRestorationSize[1] = h.loopRestorationSize[0] >> uvShift
		h.loopRestorationSize[2] = h.loopRestorationSize[0] >> uvShift
	}
}

func (d *Decoder) skipModeParams(r *bitReader) {
	h := &d.fh
	allowed := false
	if !h.frameIsIntra && h.referenceSelect && d.seq.enableOrderHint {
		fwd, bwd := -1, -1
		var fwdHint, bwdHint int
		for i := 0; i < refsPerFrame; i++ {
			hint := d.ref[h.refFrameIdx[i]].orderHint
			if d.seq.relativeDist(hint, h.orderHint) < 0 {
				if fwd < 0 || d.seq.relativeDist(hint, fwdHint) > 0 {
					fwd, fwdHint = i, hint
				}
			} else if d.seq.relativeDist(hint, h.orderHint) > 0 {
				if bwd < 0 || d.seq.relativeDist(hint, bwdHint) < 0 {
					bwd, bwdHint = i, hint
				}
			}
		}
		if fwd < 0 {
			allowed = false
		} else if bwd >= 0 {
			allowed = true
			h.skipModeFrame[0] = lastFrame + min(fwd, bwd)
			h.skipModeFrame[1] = lastFrame + max(fwd, bwd)
		} else {
			fwd2 := -1
			var fwd2Hint int
			for i := 0; i < refsPerFrame; i++ {
				hint := d.ref[h.refFrameIdx[i]].orderHint
				if d.seq.relativeDist(hint, fwdHint) < 0 {
					if fwd2 < 0 || d.seq.relativeDist(hint, fwd2Hint) > 0 {
						fwd2, fwd2Hint = i, hint
					}
				}
			}
			if fwd2 >= 0 {
				allowed = true
				h.skipModeFrame[0] = lastFrame + min(fwd, fwd2)
				h.skipModeFrame[1] = lastFrame + max(fwd, fwd2)
			}
		}
	}
	h.skipModePresent = false
	if allowed {
		h.skipModePresent = r.flag()
	}
}

func (d *Decoder) globalMotionParams(r *bitReader) {
	h := &d.fh
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		h.gmType[ref] = identity
		for i := 0; i < 6; i++ {
			h.gmParams[ref][i] = 0
			if i%3 == 2 {
				h.gmParams[ref][i] = 1 << warpedmodelPrecBits
			}
		}
	}
	if h.frameIsIntra {
		return
	}
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		typ := identity
		if r.flag() { // is_global
			if r.flag() { // is_rot_zoom
				typ = rotzoom
			} else if r.flag() { // is_translation
				typ = translation
			} else {
				typ = affine
			}
		}
		h.gmType[ref] = typ
		if typ >= rotzoom {
			d.readGlobalParam(r, typ, ref, 2)
			d.readGlobalParam(r, typ, ref, 3)
			if typ == affine {
				d.readGlobalParam(r, typ, ref, 4)
				d.readGlobalParam(r, typ, ref, 5)
			} else {
				h.gmParams[ref][4] = -h.gmParams[ref][3]
				h.gmParams[ref][5] = h.gmParams[ref][2]
			}
		}
		if typ >= translation {
			d.readGlobalParam(r, typ, ref, 0)
			d.readGlobalParam(r, typ, ref, 1)
		}
	}
}

func (d *Decoder) readGlobalParam(r *bitReader, typ, ref, idx int) {
	h := &d.fh
	absBits := gmAbsAlphaBits
	precBits := gmAlphaPrecBits
	if idx < 2 {
		if typ == translation {
			hp := 0
			if !h.allowHighPrecisionM {
				hp = 1
			}
			absBits = gmAbsTransOnlyBits - hp
			precBits = gmTransOnlyPrecBits - hp
		} else {
			absBits = gmAbsTransBits
			precBits = gmTransPrecBits
		}
	}
	precDiff := warpedmodelPrecBits - precBits
	round, sub := 0, 0
	if idx%3 == 2 {
		round = 1 << warpedmodelPrecBits
		sub = 1 << precBits
	}
	mx := 1 << absBits
	rr := (d.prevGmParams[ref][idx] >> precDiff) - sub
	h.gmParams[ref][idx] = (decodeSignedSubexpWithRef(r, -mx, mx+1, rr) << precDiff) + round
}

func decodeSignedSubexpWithRef(r *bitReader, low, high, ref int) int {
	return decodeUnsignedSubexpWithRef(r, high-low, ref-low) + low
}

func decodeUnsignedSubexpWithRef(r *bitReader, mx, ref int) int {
	v := decodeSubexp(r, mx)
	if ref<<1 <= mx {
		return inverseRecenter(ref, v)
	}
	return mx - 1 - inverseRecenter(mx-1-ref, v)
}

func decodeSubexp(r *bitReader, numSyms int) int {
	i, mk, k := 0, 0, 3
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return r.ns(numSyms-mk) + mk
		}
		if r.flag() {
			i++
			mk += a
		} else {
			return r.f(b2) + mk
		}
		if r.err != nil {
			return 0
		}
	}
}

func inverseRecenter(r, v int) int {
	if v > 2*r {
		return v
	} else if v&1 != 0 {
		return r - ((v + 1) >> 1)
	}
	return r + (v >> 1)
}

func (d *Decoder) filmGrainParams(r *bitReader) {
	h := &d.fh
	s := d.seq
	if !s.FilmGrainPresent || (!h.showFrame && !h.showableFrame) {
		h.grain = filmGrainParams{}
		return
	}
	g := &h.grain
	*g = filmGrainParams{}
	g.applyGrain = r.flag()
	if !g.applyGrain {
		*g = filmGrainParams{}
		return
	}
	g.grainSeed = r.f(16)
	g.updateGrain = true
	if h.frameType == interFrame {
		g.updateGrain = r.flag()
	}
	if !g.updateGrain {
		idx := r.f(3)
		seed := g.grainSeed
		*g = d.ref[idx].grain
		g.grainSeed = seed
		return
	}
	g.numYPoints = r.f(4)
	for i := 0; i < g.numYPoints; i++ {
		g.pointYValue[i] = r.f(8)
		g.pointYScaling[i] = r.f(8)
	}
	if s.Monochrome {
		g.chromaScalingFromLuma = false
	} else {
		g.chromaScalingFromLuma = r.flag()
	}
	if s.Monochrome || g.chromaScalingFromLuma || (s.SubsamplingX == 1 && s.SubsamplingY == 1 && g.numYPoints == 0) {
		g.numCbPoints, g.numCrPoints = 0, 0
	} else {
		g.numCbPoints = r.f(4)
		for i := 0; i < g.numCbPoints; i++ {
			g.pointCbValue[i] = r.f(8)
			g.pointCbScaling[i] = r.f(8)
		}
		g.numCrPoints = r.f(4)
		for i := 0; i < g.numCrPoints; i++ {
			g.pointCrValue[i] = r.f(8)
			g.pointCrScaling[i] = r.f(8)
		}
	}
	g.grainScalingMinus8 = r.f(2)
	g.arCoeffLag = r.f(2)
	numPosLuma := 2 * g.arCoeffLag * (g.arCoeffLag + 1)
	numPosChroma := numPosLuma
	if g.numYPoints != 0 {
		numPosChroma = numPosLuma + 1
		for i := 0; i < numPosLuma; i++ {
			g.arCoeffsY[i] = r.f(8) - 128
		}
	}
	if g.chromaScalingFromLuma || g.numCbPoints != 0 {
		for i := 0; i < numPosChroma; i++ {
			g.arCoeffsCb[i] = r.f(8) - 128
		}
	}
	if g.chromaScalingFromLuma || g.numCrPoints != 0 {
		for i := 0; i < numPosChroma; i++ {
			g.arCoeffsCr[i] = r.f(8) - 128
		}
	}
	g.arCoeffShiftMinus6 = r.f(2)
	g.grainScaleShift = r.f(2)
	if g.numCbPoints != 0 {
		g.cbMult = r.f(8)
		g.cbLumaMult = r.f(8)
		g.cbOffset = r.f(9)
	}
	if g.numCrPoints != 0 {
		g.crMult = r.f(8)
		g.crLumaMult = r.f(8)
		g.crOffset = r.f(9)
	}
	g.overlapFlag = r.flag()
	g.clipToRestricted = r.flag()
}
