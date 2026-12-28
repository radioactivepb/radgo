package mpeg2

import (
	"strings"
	"sync"
)

// The tables of ISO/IEC 13818-2 (ITU-T H.262). Codes are written with their
// bits as there.

// coefCodes0 are the codes of table B.14: for each run of zeros those of the
// levels from 1 on, without the sign.
var coefCodes0 = [32]string{
	"11 0100 00101 0000110 00100110 00100001 " +
		"0000001010 000000011101 000000011000 000000010011 000000010000 0000000011010 " +
		"0000000011001 0000000011000 0000000010111 00000000011111 00000000011110 00000000011101 " +
		"00000000011100 00000000011011 00000000011010 00000000011001 00000000011000 00000000010111 " +
		"00000000010110 00000000010101 00000000010100 00000000010011 00000000010010 00000000010001 " +
		"00000000010000 000000000011000 000000000010111 000000000010110 000000000010101 000000000010100 " +
		"000000000010011 000000000010010 000000000010001 000000000010000",
	"011 000110 00100101 0000001100 000000011011 0000000010110 " +
		"0000000010101 000000000011111 000000000011110 000000000011101 000000000011100 000000000011011 " +
		"000000000011010 000000000011001 0000000000010011 0000000000010010 0000000000010001 0000000000010000",
	"0101 0000100 0000001011 000000010100 0000000010100",
	"00111 00100100 000000011100 0000000010011",
	"00110 0000001111 000000010010",
	"000111 0000001001 0000000010010",
	"000101 000000011110 0000000000010100",
	"000100 000000010101",
	"0000111 000000010001",
	"0000101 0000000010001",
	"00100111 0000000010000",
	"00100011 0000000000011010",
	"00100010 0000000000011001",
	"00100000 0000000000011000",
	"0000001110 0000000000010111",
	"0000001101 0000000000010110",
	"0000001000 0000000000010101",
	"000000011111",
	"000000011010",
	"000000011001",
	"000000010111",
	"000000010110",
	"0000000011111",
	"0000000011110",
	"0000000011101",
	"0000000011100",
	"0000000011011",
	"0000000000011111",
	"0000000000011110",
	"0000000000011101",
	"0000000000011100",
	"0000000000011011",
}

// coefCodes1 are those of table B.15.
var coefCodes1 = [32]string{
	"10 110 0111 11100 11101 000101 " +
		"000100 1111011 1111100 00100011 00100010 11111010 " +
		"11111011 11111110 11111111 00000000011111 00000000011110 00000000011101 " +
		"00000000011100 00000000011011 00000000011010 00000000011001 00000000011000 00000000010111 " +
		"00000000010110 00000000010101 00000000010100 00000000010011 00000000010010 00000000010001 " +
		"00000000010000 000000000011000 000000000010111 000000000010110 000000000010101 000000000010100 " +
		"000000000010011 000000000010010 000000000010001 000000000010000",
	"010 00110 1111001 00100111 00100000 0000000010110 " +
		"0000000010101 000000000011111 000000000011110 000000000011101 000000000011100 000000000011011 " +
		"000000000011010 000000000011001 0000000000010011 0000000000010010 0000000000010001 0000000000010000",
	"00101 0000111 11111100 0000001100 0000000010100",
	"00111 00100110 000000011100 0000000010011",
	"000110 11111101 000000010010",
	"000111 000000100 0000000010010",
	"0000110 000000011110 0000000000010100",
	"0000100 000000010101",
	"0000101 000000010001",
	"1111000 0000000010001",
	"1111010 0000000010000",
	"00100001 0000000000011010",
	"00100101 0000000000011001",
	"00100100 0000000000011000",
	"000000101 0000000000010111",
	"000000111 0000000000010110",
	"0000001101 0000000000010101",
	"000000011111",
	"000000011010",
	"000000011001",
	"000000010111",
	"000000010110",
	"0000000011111",
	"0000000011110",
	"0000000011101",
	"0000000011100",
	"0000000011011",
	"0000000000011111",
	"0000000000011110",
	"0000000000011101",
	"0000000000011100",
	"0000000000011011",
}

// incrementCodes are the codes of table B.1, for increments from 1 to 33.
const incrementCodes = "1 011 010 0011 0010 00011 00010 0000111 0000110 00001011 " +
	"00001010 00001001 00001000 00000111 00000110 0000010111 0000010110 0000010101 0000010100 0000010011 " +
	"0000010010 00000100011 00000100010 00000100001 00000100000 00000011111 00000011110 00000011101 00000011100 00000011011 " +
	"00000011010 00000011001 00000011000"

// patternCodes are the codes of table B.9 by their coded block pattern.
const patternCodes = "000000001 01011 01001 001101 1101 0010111 0010011 00011111 1100 0010110 " +
	"0010010 00011110 10011 00011011 00010111 00010011 1011 0010101 0010001 00011101 " +
	"10001 00011001 00010101 00010001 001111 00001111 00001101 000000011 01111 00001011 " +
	"00000111 000000111 1010 0010100 0010000 00011100 001110 00001110 00001100 000000010 " +
	"10000 00011000 00010100 00010000 01110 00001010 00000110 000000110 10010 00011010 " +
	"00010110 00010010 01101 00001001 00000101 000000101 01100 00001000 00000100 000000100 " +
	"111 01010 01000 001100"

// motionCodes are the codes of table B.10 for 0 to 16, without the sign.
const motionCodes = "1 01 001 0001 000011 0000101 0000100 0000011 000001011 000001010 " +
	"000001001 0000010001 0000010000 0000001111 0000001110 0000001101 0000001100"

// The codes of tables B.12 and B.13: the size of a DC difference in luma and
// in chroma.
const (
	dcLumaCodes   = "100 00 01 101 110 1110 11110 111110 1111110 11111110 111111110 111111111"
	dcChromaCodes = "00 01 10 110 1110 11110 111110 1111110 11111110 111111110 1111111110 1111111111"
)

// What a macroblock has.
const (
	mbIntra = 1 << iota
	mbPattern
	mbBackward
	mbForward
	mbQuant
)

type typeCode struct {
	code string
	typ  uint8
}

// typeCodes are the macroblock types of tables B.2 to B.4, and of D pictures,
// by the coding type of the picture.
var typeCodes = [5][]typeCode{
	pictureI: {{"1", mbIntra}, {"01", mbIntra | mbQuant}},
	pictureP: {
		{"1", mbForward | mbPattern}, {"01", mbPattern}, {"001", mbForward}, {"00011", mbIntra},
		{"00010", mbForward | mbPattern | mbQuant}, {"00001", mbPattern | mbQuant}, {"000001", mbIntra | mbQuant},
	},
	pictureB: {
		{"10", mbForward | mbBackward}, {"11", mbForward | mbBackward | mbPattern},
		{"010", mbBackward}, {"011", mbBackward | mbPattern}, {"0010", mbForward}, {"0011", mbForward | mbPattern},
		{"00011", mbIntra}, {"00010", mbForward | mbBackward | mbPattern | mbQuant},
		{"000011", mbForward | mbPattern | mbQuant}, {"000010", mbBackward | mbPattern | mbQuant},
		{"000001", mbIntra | mbQuant},
	},
	pictureD: {{"1", mbIntra}},
}

// zigzag and alternate are the scans of figures 7-2 and 7-3.
var zigzag = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

var alternate = [64]uint8{
	0, 8, 16, 24, 1, 9, 2, 10, 17, 25, 32, 40, 48, 56, 57, 49,
	41, 33, 26, 18, 3, 11, 4, 12, 19, 27, 34, 42, 50, 58, 35, 43,
	51, 59, 20, 28, 5, 13, 6, 14, 21, 29, 36, 44, 52, 60, 37, 45,
	53, 61, 22, 30, 7, 15, 23, 31, 38, 46, 54, 62, 39, 47, 55, 63,
}

// defaultIntra is the matrix for intra blocks of streams that bring none, by
// rows. That for the others is all 16.
var defaultIntra = [64]uint8{
	8, 16, 19, 22, 26, 27, 29, 34,
	16, 16, 22, 24, 27, 29, 34, 37,
	19, 22, 26, 27, 29, 34, 34, 38,
	22, 22, 26, 27, 29, 34, 37, 40,
	22, 26, 27, 29, 32, 35, 40, 48,
	26, 27, 29, 32, 35, 40, 48, 58,
	26, 27, 29, 34, 38, 46, 56, 69,
	27, 29, 35, 38, 46, 56, 69, 83,
}

// nonlinearScale is the quantiser scale of table 7-6 with q_scale_type 1.
var nonlinearScale = [32]uint8{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 10, 12, 14, 16, 18, 20, 22,
	24, 28, 32, 36, 40, 44, 48, 52, 56, 64, 72, 80, 88, 96, 104, 112,
}

// code is what a table has for the next bits: a value and the number of bits
// it takes, 0 if there is no such code.
type code struct{ value, size uint8 }

// coef is a run of zeros, the level after it without its sign, and the bits
// of their code with the sign.
type coef struct{ run, level, size uint8 }

// Runs too long for a block stand for something else.
const (
	runEnd    = 64
	runEscape = 65
	runBad    = 66
)

// coefTable has the codes that begin with six zeros by their 16 bits, and the
// others by their first 10.
type coefTable struct{ long, short [1024]coef }

const (
	incrementBits = 11
	typeBits      = 6
	patternBits   = 9
	motionBits    = 10
	dcBits        = 10
)

// Values of the table of increments that are none.
const (
	incrementEscape = 64 + iota
	incrementStuffing
)

type codeTables struct {
	coefs     [2]coefTable
	increment [1 << incrementBits]code
	types     [5][1 << typeBits]code
	pattern   [1 << patternBits]code
	motion    [1 << motionBits]code
	dc        [2][1 << dcBits]code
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
		addCode(table, width, bits, code{uint8(i), uint8(len(bits))})
	}
}

// getTables returns the tables to read codes with.
var getTables = sync.OnceValue(func() *codeTables {
	t := new(codeTables)
	for i, codes := range []*[32]string{&coefCodes0, &coefCodes1} {
		c := &t.coefs[i]
		for j := range c.long {
			c.long[j], c.short[j] = coef{run: runBad}, coef{run: runBad}
		}
		add := func(bits string, v coef) {
			if rest, ok := strings.CutPrefix(bits, "000000"); ok {
				addCode(c.long[:], 10, rest, v)
			} else {
				addCode(c.short[:], 10, bits, v)
			}
		}
		for run, list := range codes {
			for level, bits := range strings.Fields(list) {
				add(bits, coef{uint8(run), uint8(level + 1), uint8(len(bits) + 1)})
			}
		}
		add("000001", coef{run: runEscape, size: 6})
		add([]string{"10", "0110"}[i], coef{run: runEnd, size: uint8(2 + 2*i)})
	}
	addCodes(t.increment[:], incrementBits, incrementCodes)
	addCode(t.increment[:], incrementBits, "00000001000", code{incrementEscape, 11})
	addCode(t.increment[:], incrementBits, "00000001111", code{incrementStuffing, 11})
	for i, types := range typeCodes {
		for _, c := range types {
			addCode(t.types[i][:], typeBits, c.code, code{c.typ, uint8(len(c.code))})
		}
	}
	addCodes(t.pattern[:], patternBits, patternCodes)
	addCodes(t.motion[:], motionBits, motionCodes)
	addCodes(t.dc[0][:], dcBits, dcLumaCodes)
	addCodes(t.dc[1][:], dcBits, dcChromaCodes)
	return t
})
