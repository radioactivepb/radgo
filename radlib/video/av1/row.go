package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// sbRow is one row of superblocks of a tile between the two steps of
// decoding: its blocks, and the coefficients of their transform blocks, in
// bitstream order.
type sbRow struct {
	miRow                int
	miRowStart, miRowEnd int
	miColStart, miColEnd int
	progress             *codec.Progress // of this row
	above                *codec.Progress // of the row above in the tile, nil for the first

	sbEnd  []int32 // the number of blocks up to the end of each superblock
	blocks []blockRec
	txs    []txRec
	coefs  []uint32 // see packCoef
	warps  [][6]int32
	colors [][3][8]uint16 // palettes
	maps   []uint8        // palette colour maps
}

func (r *sbRow) reset() {
	r.sbEnd = r.sbEnd[:0]
	r.blocks = r.blocks[:0]
	r.txs = r.txs[:0]
	r.coefs = r.coefs[:0]
	r.warps = r.warps[:0]
	r.colors = r.colors[:0]
	r.maps = r.maps[:0]
}

// rowCursor is a place in an sbRow.
type rowCursor struct{ block, tx, coef, warp, color, mapPos int }

// txRec is a transform block of a block that has coefficients: how many of
// them are not zero, and the transform type.
type txRec struct {
	n   uint16
	typ uint8
}

// packCoef puts a dequantized coefficient, 20 bits with its sign, and its
// position, below 1024, in one word.
func packCoef(pos, v int) uint32 { return uint32(pos)<<20 | uint32(v)&(1<<20-1) }

func unpackCoef(c uint32) (pos int, v int32) { return int(c >> 20), int32(c<<12) >> 12 }

// blockRec is a block in compact form.
type blockRec struct {
	miRow, miCol         int32
	flags                uint32
	miSize               uint8
	yMode, uvMode        uint8
	angleY, angleUV      int8
	cflU, cflV           int8
	filterIntraMode      uint8
	paletteY, paletteUV  uint8
	txSize               uint8
	refFrame             [2]int8
	motionMode           uint8
	compoundType         uint8
	interintraMode       uint8
	wedgeIndex, maskType uint8
	wedgeSign            uint8
}

const (
	flagChroma = 1 << iota
	flagAvailU
	flagAvailL
	flagAvailUChroma
	flagAvailLChroma
	flagLossless
	flagSkip
	flagInter
	flagIntrabc
	flagFilterIntra
	flagInterintra
	flagWedgeInterintra
	flagLocalWarp
)

func flagIf(b bool, f uint32) uint32 {
	if b {
		return f
	}
	return 0
}

// putBlock adds the current block to the row being read.
func (t *tileState) putBlock() {
	r := t.out
	local := t.motionMode == localwarp && t.localValid
	r.blocks = append(r.blocks, blockRec{
		miRow: int32(t.miRow), miCol: int32(t.miCol),
		flags: flagIf(t.hasChroma, flagChroma) | flagIf(t.availU, flagAvailU) | flagIf(t.availL, flagAvailL) |
			flagIf(t.availUChroma, flagAvailUChroma) | flagIf(t.availLChroma, flagAvailLChroma) |
			flagIf(t.lossless, flagLossless) | flagIf(t.skip, flagSkip) | flagIf(t.isInter, flagInter) |
			flagIf(t.useIntrabc, flagIntrabc) | flagIf(t.useFilterIntra, flagFilterIntra) |
			flagIf(t.interintra, flagInterintra) | flagIf(t.wedgeInterintra, flagWedgeInterintra) |
			flagIf(local, flagLocalWarp),
		miSize: uint8(t.miSize), yMode: uint8(t.yMode), uvMode: uint8(t.uvMode),
		angleY: int8(t.angleDeltaY), angleUV: int8(t.angleDeltaUV),
		cflU: int8(t.cflAlphaU), cflV: int8(t.cflAlphaV),
		filterIntraMode: uint8(t.filterIntraMode),
		paletteY:        uint8(t.paletteSizeY), paletteUV: uint8(t.paletteSizeUV),
		txSize: uint8(t.txSize), refFrame: [2]int8{int8(t.refFrame[0]), int8(t.refFrame[1])},
		motionMode: uint8(t.motionMode), compoundType: uint8(t.compoundType),
		interintraMode: uint8(t.interintraMode), wedgeIndex: uint8(t.wedgeIndex),
		maskType: uint8(t.maskType), wedgeSign: uint8(t.wedgeSign),
	})
	if local {
		var w [6]int32
		for i, v := range t.localWarpParams {
			w[i] = int32(v)
		}
		r.warps = append(r.warps, w)
	}
	if t.paletteSizeY|t.paletteSizeUV != 0 {
		r.colors = append(r.colors, [3][8]uint16{t.paletteColorsY, t.paletteColorsU, t.paletteColorsV})
		if t.paletteSizeY != 0 {
			r.maps = putColorMap(r.maps, &t.colorMapY, blockWidth(t.miSize), blockHeight(t.miSize))
		}
		if t.paletteSizeUV != 0 {
			w, h := t.chromaMapSize()
			r.maps = putColorMap(r.maps, &t.colorMapUV, w, h)
		}
	}
}

func (t *tileState) chromaMapSize() (w, h int) {
	w, h = blockWidth(t.miSize)>>t.subX, blockHeight(t.miSize)>>t.subY
	return max(w, 4), max(h, 4)
}

func putColorMap(b []uint8, m *[64 * 64]uint8, w, h int) []uint8 {
	for i := 0; i < h; i++ {
		b = append(b, m[i*64:][:w]...)
	}
	return b
}

func getColorMap(b []uint8, m *[64 * 64]uint8, w, h int) int {
	for i := 0; i < h; i++ {
		copy(m[i*64:][:w], b[i*w:])
	}
	return w * h
}

// getBlock makes the next block of the row in t.in the current one.
func (t *tileState) getBlock() {
	r := t.in
	b := &r.blocks[t.next.block]
	t.next.block++
	is := func(f uint32) bool { return b.flags&f != 0 }
	t.miRow, t.miCol, t.miSize = int(b.miRow), int(b.miCol), int(b.miSize)
	t.bw4 = int(num4x4BlocksWide[b.miSize])
	t.bh4 = int(num4x4BlocksHigh[b.miSize])
	t.hasChroma = is(flagChroma)
	t.availU, t.availL = is(flagAvailU), is(flagAvailL)
	t.availUChroma, t.availLChroma = is(flagAvailUChroma), is(flagAvailLChroma)
	t.lossless, t.skip = is(flagLossless), is(flagSkip)
	t.isInter, t.useIntrabc = is(flagInter), is(flagIntrabc)
	t.useFilterIntra = is(flagFilterIntra)
	t.interintra, t.wedgeInterintra = is(flagInterintra), is(flagWedgeInterintra)
	t.localValid = is(flagLocalWarp)
	t.yMode, t.uvMode = int(b.yMode), int(b.uvMode)
	t.angleDeltaY, t.angleDeltaUV = int(b.angleY), int(b.angleUV)
	t.cflAlphaU, t.cflAlphaV = int(b.cflU), int(b.cflV)
	t.filterIntraMode = int(b.filterIntraMode)
	t.paletteSizeY, t.paletteSizeUV = int(b.paletteY), int(b.paletteUV)
	t.txSize = int(b.txSize)
	t.refFrame = [2]int{int(b.refFrame[0]), int(b.refFrame[1])}
	t.motionMode, t.compoundType = int(b.motionMode), int(b.compoundType)
	t.interintraMode = int(b.interintraMode)
	t.wedgeIndex, t.wedgeSign, t.maskType = int(b.wedgeIndex), int(b.wedgeSign), int(b.maskType)
	if t.localValid {
		for i, v := range r.warps[t.next.warp] {
			t.localWarpParams[i] = int(v)
		}
		t.next.warp++
	}
	if t.paletteSizeY|t.paletteSizeUV != 0 {
		c := &r.colors[t.next.color]
		t.next.color++
		t.paletteColorsY, t.paletteColorsU, t.paletteColorsV = c[0], c[1], c[2]
		if t.paletteSizeY != 0 {
			t.next.mapPos += getColorMap(r.maps[t.next.mapPos:], &t.colorMapY, blockWidth(t.miSize), blockHeight(t.miSize))
		}
		if t.paletteSizeUV != 0 {
			w, h := t.chromaMapSize()
			t.next.mapPos += getColorMap(r.maps[t.next.mapPos:], &t.colorMapUV, w, h)
		}
	}
}
