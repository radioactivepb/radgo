package qr

import "errors"

// Level is an error correction level: the share of the symbol that can
// be damaged and still read.
type Level int

// Error correction levels.
const (
	L Level = iota // recovers about 7% of the codewords
	M              // about 15%
	Q              // about 25%
	H              // about 30%
)

// String returns "L", "M", "Q" or "H".
func (l Level) String() string {
	if l >= L && l <= H {
		return "LMQH"[l : l+1]
	}
	return "Level(?)"
}

// formatBits is the level's two-bit value in the format information.
func (l Level) formatBits() int { return [...]int{1, 0, 3, 2}[l] }

// Errors.
var (
	// ErrTooLong reports data that does not fit in the largest symbol
	// (version 40, or the Encoder's MaxVersion) at the level asked for.
	ErrTooLong = errors.New("qr: data too long")
	// ErrNotFound reports an image in which no QR code was found.
	ErrNotFound = errors.New("qr: no code found")
	// ErrFormat reports a code that was found but could not be read:
	// too damaged, or not valid.
	ErrFormat = errors.New("qr: unreadable code")
)

// Code is an encoded QR code symbol: a square of dark and light
// modules. Image, SVG and String draw it; Black gives each module for
// drawing it some other way.
type Code struct {
	Version int   // 1 to 40
	Level   Level // error correction level
	Mask    int   // data mask pattern, 0 to 7
	Size    int   // modules per side: 17 + 4*Version

	modules []bool // row-major, true is dark
}

// Black reports whether the module at column x, row y is dark. Modules
// outside the symbol (in the quiet zone) are light.
func (c *Code) Black(x, y int) bool {
	if x < 0 || y < 0 || x >= c.Size || y >= c.Size {
		return false
	}
	return c.modules[y*c.Size+x]
}

// Tables from ISO/IEC 18004:2015 table 9, indexed by level then version.
var eccPerBlock = [4][41]int8{
	{-1, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{-1, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26, 26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28},
	{-1, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30, 28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
	{-1, 17, 28, 22, 16, 22, 28, 26, 26, 24, 28, 24, 28, 22, 24, 24, 30, 28, 28, 26, 28, 30, 24, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30},
}

var numBlocks = [4][41]int8{
	{-1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25},
	{-1, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16, 17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49},
	{-1, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20, 23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68},
	{-1, 1, 1, 2, 4, 4, 4, 5, 6, 8, 8, 11, 11, 16, 16, 18, 16, 19, 21, 25, 25, 25, 34, 30, 32, 35, 37, 40, 42, 45, 48, 51, 54, 57, 60, 63, 66, 70, 74, 77, 81},
}

// rawModules is the number of modules in a symbol of version v that
// hold data and error correction bits (including remainder bits).
func rawModules(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		a := v/7 + 2
		n -= (25*a-10)*a - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n
}

// dataCodewords is the number of data codewords (excluding error
// correction) in a symbol of version v at level l.
func dataCodewords(v int, l Level) int {
	return rawModules(v)/8 - int(eccPerBlock[l][v])*int(numBlocks[l][v])
}

// alignmentPositions returns the centre coordinates of version v's
// alignment patterns along one axis.
func alignmentPositions(v int) []int {
	if v == 1 {
		return nil
	}
	n := v/7 + 2
	step := (v*8 + n*3 + 5) / (n*4 - 4) * 2
	pos := make([]int, n)
	pos[0] = 6
	for i, p := n-1, 17+4*v-7; i >= 1; i, p = i-1, p-step {
		pos[i] = p
	}
	return pos
}
