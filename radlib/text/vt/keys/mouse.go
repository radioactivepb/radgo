package keys

import (
	"strconv"
	"unicode/utf8"
)

// MouseButton is a button of a mouse, or a step of its wheel, by the number
// that xterm reports.
//
// Experimental: new in 0.7.
type MouseButton uint8

const (
	MouseLeft       MouseButton = 0
	MouseMiddle     MouseButton = 1
	MouseRight      MouseButton = 2
	MouseNone       MouseButton = 3 // motion with no button held
	MouseWheelUp    MouseButton = 64
	MouseWheelDown  MouseButton = 65
	MouseWheelLeft  MouseButton = 66
	MouseWheelRight MouseButton = 67
	MouseBack       MouseButton = 128 // button 8
	MouseForward    MouseButton = 129 // button 9
)

// Mouse is something that a mouse did: a button that was pressed or released,
// a step of the wheel, or a movement.
//
// Experimental: new in 0.7.
type Mouse struct {
	Button MouseButton // for a movement the one held, or MouseNone
	// Motion says that the mouse has moved, and Release that Button was
	// released. Without either it was pressed, or the wheel turned.
	Motion, Release bool
	// Mods are the modifiers held. Shift, Ctrl and Alt are reported.
	Mods Mods
	// X and Y are the cell under the pointer, and PixelX and PixelY the pixel,
	// for FormatSGRPixels. All count from 0 in the top left corner.
	X, Y, PixelX, PixelY int
}

// MouseFormat is how a mouse report is written: vt.Modes.MouseEncoding says
// which one the program has asked for.
type MouseFormat uint8

const (
	FormatX10       MouseFormat = iota // CSI M and three bytes; cells up to 223
	FormatUTF8                         // mode 1005: the same, positions in UTF-8 (up to 2015)
	FormatSGR                          // mode 1006: CSI < b ; x ; y M, or m for a release
	FormatURXVT                        // mode 1015: CSI b+32 ; x ; y M
	FormatSGRPixels                    // mode 1016: SGR with x and y in pixels
)

// EncodeMouse returns the report of m in format f, or nil if there is none.
// The SGR formats tell releases apart by their final byte and have no size
// limit. The others report every release as button 3, have none for the wheel,
// and the byte formats can't express positions past 223 (2015 in UTF-8). No
// format has positions left of or above the screen.
//
// Experimental: new in 0.7.
func EncodeMouse(m Mouse, f MouseFormat) []byte {
	x, y := m.X+1, m.Y+1
	if f == FormatSGRPixels {
		x, y = m.PixelX+1, m.PixelY+1
	}
	if x < 1 || y < 1 {
		return nil
	}
	bits := 0
	for _, b := range []struct {
		set bool
		bit int
	}{{m.Mods.Shift, 4}, {m.Mods.Alt, 8}, {m.Mods.Ctrl, 16}, {m.Motion, 32}} {
		if b.set {
			bits |= b.bit
		}
	}
	code := int(m.Button) | bits
	switch f {
	case FormatSGR, FormatSGRPixels:
		final := byte('M')
		if m.Release {
			final = 'm'
		}
		b := append([]byte("\x1b[<"), strconv.Itoa(code)...)
		b = append(append(b, ';'), strconv.Itoa(x)...)
		b = append(append(b, ';'), strconv.Itoa(y)...)
		return append(b, final)
	}
	if m.Release {
		if m.Button&64 != 0 {
			return nil
		}
		code = int(MouseNone) | bits // the button is not reported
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
