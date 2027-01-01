package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// sbRow is one row of superblocks of a tile between the two steps of
// decoding: its blocks, and the coefficients of their transform blocks, in
// bitstream order.
type sbRow struct {
	miRow, miCol, miColEnd int
	progress               *codec.Progress // of this row
	above                  *codec.Progress // of the row above, nil for the first

	sbEnd  []int32 // the number of blocks up to the end of each superblock
	blocks []blockRec
	mvs    [][2][4]mv // of the blocks smaller than 8x8
	txs    []txRec
	coefs  []uint32 // see packCoef
}

func (r *sbRow) reset() {
	r.sbEnd = r.sbEnd[:0]
	r.blocks = r.blocks[:0]
	r.mvs = r.mvs[:0]
	r.txs = r.txs[:0]
	r.coefs = r.coefs[:0]
}

// txRec is a transform block of a block that isn't skipped: how many of its
// coefficients are not zero, and the transform type.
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
	miRow, miCol int32
	mv           [2]mv // unless the block is smaller than 8x8
	size         uint8
	mode, uvMode uint8
	subModes     [4]uint8 // of an intra block
	tx           uint8
	filter       uint8
	ref          [2]int8
	skip         bool
}

type mv struct{ row, col int16 }

// modeInfo is what later blocks, the next frame and the loop filter need to
// know about the block that covers 8x8 luma samples.
type modeInfo struct {
	mv     [2]mv // of its last 4x4 block
	ref    [2]int8
	size   uint8
	mode   uint8
	tx     uint8
	filter uint8
	seg    uint8
	skip   bool
}
