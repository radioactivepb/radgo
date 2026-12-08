//go:build av1wip

package av1

// mv is a motion vector in 1/8 sample units (row, col).
type mv [2]int

// frameState is the state of the frame being decoded: the per-4x4 mode
// info arrays, the tile contexts and the variables of the block being
// decoded. Field names follow the specification.
type frameState struct {
	d   *Decoder
	seq *SequenceHeader
	fh  *frameHeader

	miRows, miCols int
	subX, subY     int
	numPlanes      int
	bitDepth       int

	frame *picture // CurrFrame

	// Tile.
	miRowStart, miRowEnd int
	miColStart, miColEnd int
	currentQIndex        int
	cdf                  cdfContext
	intraFrameYModeCdf   [intraModeContexts][intraModeContexts][intraModes + 1]uint16
	sd                   symbolDecoder

	// Per mode-info (4x4) arrays, indexed row*miCols+col.
	miSizes       []uint8
	yModes        []uint8
	uvModes       []uint8
	refFrames     [][2]int8
	isInters      []bool
	skipModes     []bool
	skips         []bool
	txSizes       []uint8
	interTxSizes  []uint8
	segmentIDs    []uint8
	paletteSizes  [2][]uint8
	paletteColors [2][][paletteColors]uint16
	deltaLFs      [][frameLfCount]int8
	txTypes       []uint8
	mvs           [][2]mv
	compGroupIdxs []uint8
	compoundIdxs  []uint8
	interpFilters [][2]uint8
	motionModes   []uint8
	isInterIntras []bool
	lfTxSizes     [3][]uint8 // LoopfilterTxSizes, indexed (row>>subY)*miCols+(col>>subX)

	cdefIdx    []int8 // per 64x64 block
	cdefStride int

	// Loop restoration units.
	lrUnitRows, lrUnitCols [3]int
	lrType                 [3][]uint8
	lrWiener               [3][][2][3]int8
	lrSgrSet               [3][]uint8
	lrSgrXqd               [3][][2]int8

	// Motion field.
	mfRefFrames []int8
	mfMvs       []mv
	motionField motionFieldState

	// Contexts.
	aboveLevelCtx, aboveDcCtx [3][]uint8
	leftLevelCtx, leftDcCtx   [3][]uint8
	aboveSegPred, leftSegPred []uint8
	deltaLF                   [frameLfCount]int
	refSgrXqd                 [3][2]int
	refLrWiener               [3][2][3]int
	blockDecoded              [3][bdStride * bdStride]bool
	readDeltas                bool

	// Block.
	miRow, miCol, miSize       int
	bw4, bh4                   int
	hasChroma                  bool
	availU, availL             bool
	availUChroma, availLChroma bool
	segmentID                  int
	lossless                   bool
	skip                       bool
	skipMode                   bool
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
	colorMapY                  [64 * 64]uint8
	colorMapUV                 [64 * 64]uint8
	txSize                     int
	refFrame                   [2]int
	mvv                        [2]mv // Mv
	interpFilter               [2]int
	motionMode                 int
	compoundType               int
	compGroupIdx               int
	compoundIdx                int
	interintra                 bool
	interintraMode             int
	wedgeInterintra            bool
	wedgeIndex                 int
	wedgeSign                  int
	maskType                   int
	maxLumaW, maxLumaH         int
	planeTxType                int

	// Inter-frame neighbour info (set by the ref frames syntax helpers).
	inter interBlockState
	pred  *interPredState // scratch shared by the decoder's frames

	// Coefficients.
	quant   [1024]int32
	dequant [64 * 64]int32
	residue [64 * 64]int32
	// Scratch for prediction.
	predBuf [2][128 * 128]int32
}

const bdStride = 35 // BlockDecoded row stride (sbSize4 + 3)

func (t *frameState) mi(r, c int) int { return r*t.miCols + c }

// startFrame allocates the state for a new frame (after the frame header).
func (d *Decoder) startFrame() {
	h := &d.fh
	s := d.seq
	t := &frameState{d: d, seq: s, fh: h}
	d.cur = t
	if d.predScratch == nil {
		d.predScratch = new(interPredState)
	}
	t.pred = d.predScratch
	t.miRows, t.miCols = h.miRows, h.miCols
	t.subX, t.subY = s.SubsamplingX, s.SubsamplingY
	t.numPlanes = s.numPlanes
	t.bitDepth = s.BitDepth
	n := t.miRows * t.miCols
	t.miSizes = make([]uint8, n)
	t.yModes = make([]uint8, n)
	t.uvModes = make([]uint8, n)
	t.refFrames = make([][2]int8, n)
	for i := range t.refFrames {
		t.refFrames[i] = [2]int8{unwritten, none}
	}
	t.isInters = make([]bool, n)
	t.skipModes = make([]bool, n)
	t.skips = make([]bool, n)
	t.txSizes = make([]uint8, n)
	t.interTxSizes = make([]uint8, n)
	t.segmentIDs = make([]uint8, n)
	for i := 0; i < 2; i++ {
		t.paletteSizes[i] = make([]uint8, n)
		t.paletteColors[i] = make([][paletteColors]uint16, n)
	}
	t.deltaLFs = make([][frameLfCount]int8, n)
	t.txTypes = make([]uint8, n)
	t.mvs = make([][2]mv, n)
	t.compGroupIdxs = make([]uint8, n)
	t.compoundIdxs = make([]uint8, n)
	t.interpFilters = make([][2]uint8, n)
	t.motionModes = make([]uint8, n)
	t.isInterIntras = make([]bool, n)
	for p := 0; p < t.numPlanes; p++ {
		t.lfTxSizes[p] = make([]uint8, n)
	}
	t.cdefStride = (t.miCols+31)/16 + 1
	t.cdefIdx = make([]int8, t.cdefStride*((t.miRows+31)/16+1))
	for p := 0; p < t.numPlanes; p++ {
		t.aboveLevelCtx[p] = make([]uint8, t.miCols+32)
		t.aboveDcCtx[p] = make([]uint8, t.miCols+32)
		t.leftLevelCtx[p] = make([]uint8, t.miRows+32)
		t.leftDcCtx[p] = make([]uint8, t.miRows+32)
	}
	t.aboveSegPred = make([]uint8, t.miCols+32)
	t.leftSegPred = make([]uint8, t.miRows+32)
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
			t.lrType[p] = make([]uint8, m)
			t.lrWiener[p] = make([][2][3]int8, m)
			t.lrSgrSet[p] = make([]uint8, m)
			t.lrSgrXqd[p] = make([][2]int8, m)
		}
	}
	t.mfRefFrames = make([]int8, n)
	t.mfMvs = make([]mv, n)
	// CurrFrame, padded to whole 128x128 superblocks plus a margin.
	padW := (t.miCols*4 + 127) &^ 127
	padH := (t.miRows*4 + 127) &^ 127
	t.frame = newPicture(h.frameWidth, h.frameHeight, padW, padH, t.subX, t.subY, t.numPlanes, t.bitDepth)
	if h.useRefFrameMvs {
		d.motionFieldEstimation()
	}
}

func countUnitsInFrame(unitSize, frameSize int) int {
	return max((frameSize+(unitSize>>1))/unitSize, 1)
}
