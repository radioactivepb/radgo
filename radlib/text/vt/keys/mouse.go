package keys

import (
	"strconv"
	"unicode/utf8"
)

// Mouse button codes as xterm reports them, before modifier and motion bits.
const (
	MouseLeft       = 0
	MouseMiddle     = 1
	MouseRight      = 2
	MouseNone       = 3 // motion with no button held
	MouseWheelUp    = 64
	MouseWheelDown  = 65
	MouseWheelLeft  = 66
	MouseWheelRight = 67
	MouseBack       = 128 // button 8
	MouseForward    = 129 // button 9

	MouseShift  = 4
	MouseAlt    = 8
	MouseCtrl   = 16
	MouseMotion = 32
)

// MouseFormat is how a mouse report is written.
type MouseFormat uint8

const (
	FormatX10       MouseFormat = iota // CSI M and three bytes; cells up to 223
	FormatUTF8                         // mode 1005: the same, positions in UTF-8 (up to 2015)
	FormatSGR                          // mode 1006: CSI < b ; x ; y M, or m for a release
	FormatURXVT                        // mode 1015: CSI b+32 ; x ; y M
	FormatSGRPixels                    // mode 1016: SGR with x and y in pixels
)

// EncodeMouse returns the report for a mouse event: code is a button code
// above plus modifier and motion bits, col and row are 0-based cells, and
// press is false for a button release. sgr selects the SGR encoding (mode
// 1006); see EncodeMouseAs.
func EncodeMouse(code, col, row int, press, sgr bool) []byte {
	f := FormatX10
	if sgr {
		f = FormatSGR
	}
	return EncodeMouseAs(f, code, col, row, press)
}

// EncodeMouseAs writes a mouse report in format f. x and y are 0-based
// cells, or pixels for FormatSGRPixels. The SGR formats tell releases
// apart by their final byte and have no size limit; the others report
// every release as button 3, have no wheel "releases" (nil), and the byte
// formats can't express positions past 223 (2015 in UTF-8): nil there.
func EncodeMouseAs(f MouseFormat, code, x, y int, press bool) []byte {
	x, y = x+1, y+1
	switch f {
	case FormatSGR, FormatSGRPixels:
		final := byte('M')
		if !press {
			final = 'm'
		}
		b := append([]byte("\x1b[<"), strconv.Itoa(code)...)
		b = append(append(b, ';'), strconv.Itoa(x)...)
		b = append(append(b, ';'), strconv.Itoa(y)...)
		return append(b, final)
	}
	if !press {
		if code&64 != 0 {
			return nil
		}
		code = MouseNone | code&^3&^128 // the button is not reported
	}
	switch f {
	case FormatURXVT:
		return []byte("\x1b[" + strconv.Itoa(32+code) + ";" + strconv.Itoa(x) + ";" + strconv.Itoa(y) + "M")
	case FormatUTF8:
		if x > 2015 || y > 2015 || code > 223 {
			return nil
		}
		b := []byte{0x1b, '[', 'M', byte(32 + code)}
		b = utf8.AppendRune(b, rune(32+x))
		return utf8.AppendRune(b, rune(32+y))
	}
	if x > 223 || y > 223 || code > 223 {
		return nil
	}
	return []byte{0x1b, '[', 'M', byte(32 + code), byte(32 + x), byte(32 + y)}
}
