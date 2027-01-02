package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// mv is a motion vector in 1/8 sample units (row, col).
type mv [2]int

// frameState is the state of the frame being decoded: the per-4x4 mode
// info arrays and what is the same for every tile. Field names follow the
// specification.
//
// Tiles write the arrays for their own blocks only, and read those of
// blocks decoded before, so that tiles can be decoded at the same time.
type frameState struct {
	d    *Decoder
	seq  *SequenceHeader
	fh   *frameHeader // hdr
	hdr  frameHeader
	refs [totalRefsPerFrame]reference // for inter frames, from lastFrame on

	threads int
	job     *codec.Job
	read    *readState
	primary *readState  // of the frame whose CDFs this one begins with, nil if none
	cdf     cdfContext  // at the beginning of every tile
	queue   chan *sbRow // from the first step to the second
	result  *decoded

	miRows, miCols int
	subX, subY     int
	numPlanes      int
	bitDepth       int

	frame   *picture // CurrFrame
	filters frameFilters

	// Per mode-info (4x4) arrays, indexed row*miCols+col.
	miSizes        []uint8
	yModes         []uint8
	uvModes        []uint8
	refFrames      [][2]int8
	isInters       []bool
	skipModes      []bool
	skips          []bool
	interTxSizes   []uint8
	segmentIDs     []uint8
	prevSegmentIDs []uint8 // nil if they don't count
	paletteSizes   [2][]uint8
	paletteColors  [2][][paletteColors]uint16 // only with allow_screen_content_tools
	deltaLFs       [][frameLfCount]int8       // only with delta_lf_present
	txTypes        []uint8
	mvs            [][2]smv
	compGroupIdxs  []uint8
	compoundIdxs   []uint8
	interpFilters  [][2]uint8
	lfTxSizes      [3][]uint8 // LoopfilterTxSizes, indexed (row>>subY)*miCols+(col>>subX)

	cdefIdx    []int8 // per 64x64 block
	cdefStride int

	// Loop restoration units.
	lrUnitRows, lrUnitCols [3]int
	lrType                 [3][]uint8
	lrWiener               [3][][2][3]int8
	lrSgrSet               [3][]uint8
	lrSgrXqd               [3][][2]int8

	usePrevSegmentIDs bool
	motionField       motionFieldState
}

// block is the state of one block, as the later stages of decoding need it.
type block struct {
	miRow, miCol, miSize       int
	bw4, bh4                   int
	hasChroma                  bool
	availU, availL             bool
	availUChroma, availLChroma bool
	lossless                   bool
	skip                       bool
	isInter                    bool
	useIntrabc                 bool
	yMode, uvMode              int
	angleDeltaY, angleDeltaUV  int
	cflAlphaU, cflAlphaV       int
	useFilterIntra             bool
	filterIntraMode            int
	paletteSizeY               int
	paletteSizeUV              int
	paletteColorsY             [8]uint16
	paletteColorsU             [8]uint16
	paletteColorsV             [8]uint16
	txSize                     int
	refFrame                   [2]int
	motionMode                 int
	compoundType               int
	interintra                 bool
	interintraMode             int
	wedgeInterintra            bool
	wedgeIndex                 int
	wedgeSign                  int
	maskType                   int
	localValid                 bool
	localWarpParams            [6]int
}

// tileState decodes a tile. It works in two steps, each with its own
// tileState when they run at the same time: the first reads the symbols
// of a row of superblocks into an sbRow, the second predicts and
// reconstructs the samples from it.
type tileState struct {
	*frameState
	block

	// Tile.
	miRowStart, miRowEnd int
	miColStart, miColEnd int

	colorMapY  [64 * 64]uint8
	colorMapUV [64 * 64]uint8

	// First step.
	out                       *sbRow // where the row goes
	currentQIndex             int
	cdf                       cdfContext
	sd                        symbolDecoder
	aboveLevelCtx, aboveDcCtx [3][]uint8
	leftLevelCtx, leftDcCtx   [3][32 + 32]uint8 // by row in the superblock
	aboveSegPred              []uint8
	leftSegPred               [32 + 32]uint8
	deltaLF                   [frameLfCount]int
	refSgrXqd                 [3][2]int
	refLrWiener               [3][2][3]int
	readDeltas                bool
	segmentID                 int
	skipMode                  bool
	mvv                       [2]mv // Mv
	interpFilter              [2]int
	compGroupIdx              int
	compoundIdx               int
	inter                     interBlockState
	levels                    [(32 + levelPad) * (32 + levelPad)]uint8

	// Second step.
	in                 *sbRow
	next               rowCursor
	blockDecoded       [3][bdStride * bdStride]bool
	maxLumaW, maxLumaH int
	pred               *interPredState
	itx                itxState
	intra              intraState
}

const bdStride = 35 // BlockDecoded row stride (sbSize4 + 3)

func (t *frameState) mi(r, c int) int { return r*t.miCols + c }

// zeroed returns a slice of n zero values, in s if it is large enough.
func zeroed[T any](s []T, n int) []T {
	s = grow(s, n)
	clear(s)
	return s
}

// startFrame prepares the state for a new frame (after the frame header).
func (d *Decoder) startFrame() {
	h := &d.fh
	s := d.seq
	d.dropFrame() // one without its last tiles
	d.tiles = nil
	t := take(&d.pools, &d.pools.frames)
	d.cur = t
	t.d, t.seq, t.hdr, t.fh = d, s, *h, &t.hdr
	t.threads = d.threads()
	t.job, t.queue = codec.NewJob(), nil
	t.result = &decoded{done: make(chan struct{}), users: 1, job: t.job}
	d.findReferences(t)
	t.miRows, t.miCols = h.miRows, h.miCols
	t.subX, t.subY = s.SubsamplingX, s.SubsamplingY
	t.numPlanes = s.numPlanes
	t.bitDepth = s.BitDepth
	n := t.miRows * t.miCols
	// Every block writes its part of these before anything reads it.
	t.miSizes = grow(t.miSizes, n)
	t.yModes = grow(t.yModes, n)
	t.uvModes = grow(t.uvModes, n)
	t.isInters = grow(t.isInters, n)
	t.skipModes = grow(t.skipModes, n)
	t.skips = grow(t.skips, n)
	t.interTxSizes = grow(t.interTxSizes, n)
	t.txTypes = grow(t.txTypes, n)
	t.mvs = grow(t.mvs, n)
	t.compGroupIdxs = grow(t.compGroupIdxs, n)
	t.compoundIdxs = grow(t.compoundIdxs, n)
	t.interpFilters = grow(t.interpFilters, n)
	t.refFrames = grow(t.refFrames, n)
	for i := range t.refFrames {
		t.refFrames[i] = [2]int8{unwritten, none}
	}
	for i := 0; i < 2; i++ {
		t.paletteSizes[i] = grow(t.paletteSizes[i], n)
		if h.allowScreenContent {
			t.paletteColors[i] = grow(t.paletteColors[i], n)
		}
	}
	if h.deltaLfPresent {
		t.deltaLFs = grow(t.deltaLFs, n)
	}
	for p := 0; p < t.numPlanes; p++ {
		t.lfTxSizes[p] = grow(t.lfTxSizes[p], n)
	}
	t.cdefStride = (t.miCols+31)/16 + 1
	t.cdefIdx = zeroed(t.cdefIdx, t.cdefStride*((t.miRows+31)/16+1))
	if h.usesLr {
		for p := 0; p < t.numPlanes; p++ {
			if h.frameRestorationType[p] == restoreNone {
				continue
			}
			sx, sy := 0, 0
			if p > 0 {
				sx, sy = t.subX, t.subY
			}
			size := h.loopRestorationSize[p]
			t.lrUnitRows[p] = countUnitsInFrame(size, round2(h.frameHeight, uint(sy)))
			t.lrUnitCols[p] = countUnitsInFrame(size, round2(h.upscaledWidth, uint(sx)))
			m := t.lrUnitRows[p] * t.lrUnitCols[p]
			t.lrType[p] = zeroed(t.lrType[p], m)
			t.lrWiener[p] = zeroed(t.lrWiener[p], m)
			t.lrSgrSet[p] = zeroed(t.lrSgrSet[p], m)
			t.lrSgrXqd[p] = zeroed(t.lrSgrXqd[p], m)
		}
	}
	d.prepareReading(t)
	// CurrFrame, padded to whole 128x128 superblocks plus a margin.
	padW := (t.miCols*4 + 127) &^ 127
	padH := (t.miRows*4 + 127) &^ 127
	t.frame = d.newPicture(s, h.frameWidth, h.frameHeight, padW, padH)
	if !h.useSuperres {
		t.result.pic = t.frame
	}
	t.prepareFilters()
	t.result.lastBand = t.filters.bands
}

func countUnitsInFrame(unitSize, frameSize int) int {
	return max((frameSize+(unitSize>>1))/unitSize, 1)
}
