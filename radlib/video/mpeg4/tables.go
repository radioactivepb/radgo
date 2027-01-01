package mpeg4

import (
	"strings"
	"sync"
)

// The tables of ISO/IEC 14496-2. Codes are written with their bits as there.

// coefCodes are the codes of table B-17, which are those of ITU-T H.263: for
// each run of zeros those of the levels from 1 on, without the sign. The
// second list is for the last coefficient of a block.
var interCodes = [2]string{
	"10 1111 010101 0010111 00011111 000100101 000100100 0000100001 0000100000 00000000111 00000000110 00000100000 / " +
		"110 010100 00011110 0000001111 00000100001 000001010000 / 1110 00011101 0000001110 000001010001 / " +
		"01101 000100011 0000001101 / 01100 000100010 000001010010 / 01011 0000001100 000001010011 / " +
		"010011 0000001011 000001010100 / 010010 0000001010 / 010001 0000001001 / 010000 0000001000 / " +
		"0010110 000001010101 / 0010101 / 0010100 / 00011100 / 00011011 / 000100001 / 000100000 / 000011111 / " +
		"000011110 / 000011101 / 000011100 / 000011011 / 000011010 / 00000100010 / 00000100011 / 000001010110 / 000001010111",
	"0111 000011001 00000000101 / 001111 00000000100 / 001110 / 001101 / 001100 / 0010011 / 0010010 / 0010001 / " +
		"0010000 / 00011010 / 00011001 / 00011000 / 00010111 / 00010110 / 00010101 / 00010100 / 00010011 / " +
		"000011000 / 000010111 / 000010110 / 000010101 / 000010100 / 000010011 / 000010010 / 000010001 / " +
		"0000000111 / 0000000110 / 0000000101 / 0000000100 / 00000100100 / 00000100101 / 00000100110 / 00000100111 / " +
		"000001011000 / 000001011001 / 000001011010 / 000001011011 / 000001011100 / 000001011101 / 000001011110 / 000001011111",
}

// intraCodes are those of table B-16.
var intraCodes = [2]string{
	"10 110 1111 01101 01100 010101 010011 010010 0010111 00011111 00011110 00011101 000100101 000100100 " +
		"000100011 000100001 0000100001 0000100000 0000001111 0000001110 00000000111 00000000110 00000100000 " +
		"00000100001 000001010000 000001010001 000001010010 / " +
		"1110 010100 0010110 00011100 000100000 000011111 0000001101 00000100010 000001010011 000001010101 / " +
		"01011 0010101 000011110 0000001100 000001010110 / 010001 00011011 000011101 0000001011 / " +
		"010000 000100010 0000001010 / 001101 000011100 0000001000 / 0010010 000011011 000001010100 / " +
		"0010100 000011010 000001010111 / 00011001 0000001001 / 00011000 00000100011 / 00010111 / 000011001 / " +
		"000011000 / 0000000111 / 000001011000",
	"0111 001100 00010110 000010111 0000000110 00000000101 00000000100 000001011001 / " +
		"001111 000010110 0000000101 / 001110 0000000100 / 0010001 00000100100 / 0010000 00000100101 / " +
		"0010011 000001011010 / 00010101 000001011011 / 00010100 / 00010011 / 00011010 / 000010101 / 000010100 / " +
		"000010011 / 000010010 / 000010001 / 00000100110 / 00000100111 / 000001011100 / 000001011101 / 000001011110 / 000001011111",
}

// coefEscape begins a coefficient that has no code of its own.
const coefEscape = "0000011"

// Types of macroblocks, as in table B-3.
const (
	mbInter = iota
	mbInterQ
	mbInter4
	mbIntra
	mbIntraQ
	mbStuffing
)

// The codes of the macroblock type and the pattern of chroma (tables B-6 and
// B-7), by 4*type + pattern.
var (
	typeCodesI = "- - - - - - - - - - - - 1 001 010 011 0001 000001 000010 000011 000000001"
	typeCodesP = "1 0011 0010 000101 011 0000111 0000110 000000101 010 0000101 0000100 00000101 " +
		"00011 00000100 00000011 0000011 000100 000000100 000000011 000000010 000000001"
)

// patternCodes are the codes of table B-8 by the pattern of the luma blocks of
// an intra macroblock.
const patternCodes = "0011 00101 00100 1001 00011 0111 000010 1011 00010 000011 0101 1010 0100 1000 0110 11"

// motionCodes are the codes of table B-12 for 0 to 32, without the sign.
const motionCodes = "1 01 001 0001 000011 0000101 0000100 0000011 000001011 000001010 000001001 " +
	"0000010001 0000010000 0000001111 0000001110 0000001101 0000001100 0000001011 0000001010 0000001001 " +
	"0000001000 0000000111 0000000110 0000000101 0000000100 00000000111 00000000110 00000000101 00000000100 " +
	"00000000011 00000000010 000000000011 000000000010"

// The codes of tables B-13 and B-14: the size of a DC difference in luma and
// in chroma.
const (
	dcLumaCodes   = "011 11 10 010 001 0001 00001 000001 0000001 00000001 000000001 0000000001 00000000001"
	dcChromaCodes = "11 10 01 001 0001 00001 000001 0000001 00000001 000000001 0000000001 00000000001 000000000001"
)

// spriteCodes are those of table B-33: the size of a coordinate of a warping
// point.
const spriteCodes = "00 010 011 100 101 110 1110 11110 111110 1111110 11111110 111111110 1111111110 11111111110 111111111110"

// zigzag, acrossFirst and downFirst are the scans of figure 7-8.
var zigzag = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

var acrossFirst = [64]uint8{
	0, 1, 2, 3, 8, 9, 16, 17, 10, 11, 4, 5, 6, 7, 15, 14,
	13, 12, 19, 18, 24, 25, 32, 33, 26, 27, 20, 21, 22, 23, 28, 29,
	30, 31, 34, 35, 40, 41, 48, 49, 42, 43, 36, 37, 38, 39, 44, 45,
	46, 47, 50, 51, 56, 57, 58, 59, 52, 53, 54, 55, 60, 61, 62, 63,
}

var downFirst = [64]uint8{
	0, 8, 16, 24, 1, 9, 2, 10, 17, 25, 32, 40, 48, 56, 57, 49,
	41, 33, 26, 18, 3, 11, 4, 12, 19, 27, 34, 42, 50, 58, 35, 43,
	51, 59, 20, 28, 5, 13, 6, 14, 21, 29, 36, 44, 52, 60, 37, 45,
	53, 61, 22, 30, 7, 15, 23, 31, 38, 46, 54, 62, 39, 47, 55, 63,
}

// The matrices of streams that bring none, by rows.
var defaultIntra = [64]uint8{
	8, 17, 18, 19, 21, 23, 25, 27,
	17, 18, 19, 21, 23, 25, 27, 28,
	20, 21, 22, 23, 24, 26, 28, 30,
	21, 22, 23, 24, 26, 28, 30, 32,
	22, 23, 24, 26, 28, 30, 32, 35,
	23, 24, 26, 28, 30, 32, 35, 38,
	25, 26, 28, 30, 32, 35, 38, 41,
	27, 28, 30, 32, 35, 38, 41, 45,
}

var defaultInter = [64]uint8{
	16, 17, 18, 19, 20, 21, 22, 23,
	17, 18, 19, 20, 21, 22, 23, 24,
	18, 19, 20, 21, 22, 23, 24, 25,
	19, 20, 21, 22, 23, 24, 26, 27,
	20, 21, 22, 23, 25, 26, 27, 28,
	21, 22, 23, 24, 26, 27, 28, 30,
	22, 23, 24, 26, 27, 28, 30, 31,
	23, 24, 25, 27, 28, 30, 31, 33,
}

// dcScale returns what the DC coefficients of luma or chroma are multiplied
// with (table 7-1).
func dcScale(quant int32, chroma bool) int32 {
	switch {
	case quant < 5:
		return 8
	case chroma && quant < 25:
		return (quant + 13) / 2
	case chroma:
		return quant - 6
	case quant < 9:
		return 2 * quant
	case quant < 25:
		return quant + 8
	}
	return 2*quant - 16
}

// code is what a table has for the next bits: a value and the number of bits
// it takes, 0 if there is no such code.
type code struct{ value, size uint8 }

// coef is a run of zeros, the level after it without its sign, and the bits
// of their code with the sign. last is 1 for the last one of the block.
type coef struct{ run, level, size, last uint8 }

// Runs too long for a block stand for something else.
const (
	runEscape = 64 + iota
	runBad
)

// coefTable has the codes that begin with five zeros by the 7 bits after them,
// and the others by their first 10.
type coefTable struct {
	short [1024]coef
	long  [128]coef
	// maxLevel is the largest level that has a code, by last and run, and
	// maxRun the longest run, by last and level. They are 0 without one.
	maxLevel [2][64]uint8
	maxRun   [2][32]uint8
}

// find returns the entry for the next bits.
func (t *coefTable) find(cache uint64) coef {
	if v := cache >> 54; v >= 1<<5 {
		return t.short[v&1023]
	}
	return t.long[cache>>52&127]
}

const (
	typeBits    = 9
	patternBits = 6
	motionBits  = 12
	dcBits      = 12
	spriteBits  = 12
)

type codeTables struct {
	intra, inter coefTable
	typeI, typeP [1 << typeBits]code
	pattern      [1 << patternBits]code
	motion       [1 << motionBits]code
	dc           [2][1 << dcBits]code
	sprite       [1 << spriteBits]code
}

// addCode fills in a code for a table of the next width bits.
func addCode[T any](table []T, width int, bits string, v T) {
	first := 0
	for i := range width {
		first <<= 1
		if i < len(bits) && bits[i] == '1' {
			first |= 1
		}
	}
	for i := range 1 << (width - len(bits)) {
		table[first+i] = v
	}
}

func addCodes(table []code, width int, codes string) {
	for i, bits := range strings.Fields(codes) {
		if bits != "-" {
			addCode(table, width, bits, code{uint8(i), uint8(len(bits))})
		}
	}
}

func (t *coefTable) add(bits string, v coef) {
	if rest, ok := strings.CutPrefix(bits, "00000"); ok {
		addCode(t.long[:], 7, rest, v)
	} else {
		addCode(t.short[:], 10, bits, v)
	}
}

func (t *coefTable) init(codes *[2]string) {
	for i := range t.short {
		t.short[i].run = runBad
	}
	for i := range t.long {
		t.long[i].run = runBad
	}
	t.add(coefEscape, coef{run: runEscape, size: uint8(len(coefEscape))})
	for last, runs := range codes {
		for run, list := range strings.Split(runs, "/") {
			for i, bits := range strings.Fields(list) {
				level := i + 1
				t.add(bits, coef{uint8(run), uint8(level), uint8(len(bits) + 1), uint8(last)})
				t.maxLevel[last][run] = uint8(level)
				t.maxRun[last][level] = uint8(run)
			}
		}
	}
}

// getTables returns the tables to read codes with.
var getTables = sync.OnceValue(func() *codeTables {
	t := new(codeTables)
	t.intra.init(&intraCodes)
	t.inter.init(&interCodes)
	addCodes(t.typeI[:], typeBits, typeCodesI)
	addCodes(t.typeP[:], typeBits, typeCodesP)
	addCodes(t.pattern[:], patternBits, patternCodes)
	addCodes(t.motion[:], motionBits, motionCodes)
	addCodes(t.dc[0][:], dcBits, dcLumaCodes)
	addCodes(t.dc[1][:], dcBits, dcChromaCodes)
	addCodes(t.sprite[:], spriteBits, spriteCodes)
	return t
})

// next reads a code of a table of the next width bits. Without one it returns
// false.
func (b *bitReader) next(table []code, width int) (int, bool) {
	c := table[b.peek(width)]
	b.skip(int(c.size))
	return int(c.value), c.size != 0
}
