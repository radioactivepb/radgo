package terminal

import (
	"errors"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// DefaultScrollback is the scrollback, in lines, when Options.Scrollback
// is zero.
const DefaultScrollback = 10000

// DefaultMaxPending is how many bytes Output.Writer queues before it
// blocks, when Options.MaxPending is zero or negative.
const DefaultMaxPending = 4 << 20

// ErrClosed is returned by writes to a closed Output.Writer.
var ErrClosed = errors.New("terminal: closed")

// Options configure an Output or a View. A nil *Options means the
// defaults. The widget copies what it needs; changing the struct later
// changes nothing.
type Options struct {
	// Scrollback is the number of lines of history kept: 0 means
	// DefaultScrollback, a negative number none.
	Scrollback int
	// FontSize is the text size in logical pixels; 0 means the theme's
	// FontSize.
	FontSize float64
	// Fonts are a monospace font and its fallbacks; nil means the
	// theme's Mono fonts.
	Fonts []*text.Font
	// BoldFonts are used for bold text. Nil means bold text is drawn
	// with Fonts, and the 8 basic colours turn bright, as xterm does by
	// default.
	BoldFonts []*text.Font
	// FontBoxDrawing draws box drawing characters, block elements,
	// Braille patterns and the Powerline separators with the font's
	// glyphs. By default the widget draws them itself, to the exact
	// cell, so that lines join across cells and rows.
	//
	// Experimental: new in 0.4.
	FontBoxDrawing bool
	// TextSizing lets programs draw text at other sizes, larger or
	// smaller, with kitty's text sizing protocol (OSC 66): see
	// vt.Options.TextSizing. Without it such text has the normal size.
	//
	// Experimental: new in 0.6.
	TextSizing bool
	// NoLineSizes gives all lines the normal size. Otherwise programs can draw
	// lines twice as wide, or twice as wide and high (DECDWL, DECDHL): see
	// vt.Options.LineSizes.
	//
	// Experimental: new in 1.6.
	NoLineSizes bool
	// Bidi draws Hebrew, Arabic and other right-to-left text in the order it
	// is read in, and joins Arabic letters: see vt.Screen.SetBidi, which also
	// turns it on or off later, followed by Invalidate. Without it each
	// character is drawn on the right of the one before. Leave it to the user:
	// a program that puts such text in order itself and doesn't tell the
	// terminal is drawn wrong with it.
	//
	// Experimental: new in 1.6.
	Bidi bool
	// NoPictures leaves out the pictures that programs show with kitty's
	// graphics protocol, sixel or iTerm2's inline images. Programs that ask
	// are told then that there are none, and pictures that come all the same
	// are ignored: see vt.Options.NoPictures.
	NoPictures bool
	// PromptMarks puts a mark in the scroll bar for each prompt in the
	// history, a red one if its command failed, when the shell has
	// integration (OSC 133).
	//
	// Experimental: new in 0.7.
	PromptMarks bool
	// Palette is the colours to draw with. Nil means DarkPalette or
	// LightPalette, following the theme's Scheme.
	Palette *Palette
	// WordSeparators are the characters, besides space, that end a word
	// for double-click selection; "" means vt.DefaultWordSeparators.
	WordSeparators string
	// MaxPending bounds the bytes Output.Writer queues, as for
	// DefaultMaxPending; 0 or negative means DefaultMaxPending.
	MaxPending int
	// OnLink is called with an OSC 8 link's URI when the user clicks it
	// with Primary held. The URI comes from the program's output: treat
	// it as untrusted (check its scheme before opening it). Nil means
	// links are underlined on hover but not opened.
	OnLink func(uri string)
}

// Palette is the 16 ANSI colours and the special colours a terminal
// draws with.
type Palette struct {
	// Foreground and Background are the default text and background
	// colours, Cursor the cursor's colour and CursorText the colour of
	// text under a block cursor.
	Foreground, Background, Cursor, CursorText gfx.Color
	// Selection and SelectionText colour selected text; zero values
	// mean the theme's selection colours.
	Selection, SelectionText gfx.Color
	// ANSI are colours 0-7 (normal) and 8-15 (bright).
	ANSI [16]gfx.Color
}

// DarkPalette and LightPalette are the default palettes for dark and
// light themes. Copy one to change a colour; do not modify them.
var (
	DarkPalette = Palette{
		Foreground: gfx.RGB(0xd8, 0xdb, 0xe0), Background: gfx.RGB(0x1c, 0x1e, 0x21),
		Cursor: gfx.RGB(0xd8, 0xdb, 0xe0), CursorText: gfx.RGB(0x1c, 0x1e, 0x21),
		ANSI: [16]gfx.Color{
			gfx.RGB(0x2e, 0x34, 0x36), gfx.RGB(0xe0, 0x5a, 0x5a), gfx.RGB(0x6c, 0xc0, 0x5c), gfx.RGB(0xd8, 0xb0, 0x4c),
			gfx.RGB(0x5a, 0x92, 0xe0), gfx.RGB(0xb8, 0x7c, 0xd8), gfx.RGB(0x4c, 0xb8, 0xc0), gfx.RGB(0xc8, 0xcc, 0xd0),
			gfx.RGB(0x68, 0x6e, 0x72), gfx.RGB(0xf2, 0x7c, 0x7c), gfx.RGB(0x8c, 0xdc, 0x7a), gfx.RGB(0xf0, 0xd0, 0x6c),
			gfx.RGB(0x7c, 0xb0, 0xf6), gfx.RGB(0xd2, 0x9c, 0xf0), gfx.RGB(0x6c, 0xd6, 0xde), gfx.RGB(0xf4, 0xf6, 0xf8),
		},
	}
	LightPalette = Palette{
		Foreground: gfx.RGB(0x1c, 0x1e, 0x21), Background: gfx.RGB(0xfb, 0xfb, 0xfc),
		Cursor: gfx.RGB(0x1c, 0x1e, 0x21), CursorText: gfx.RGB(0xfb, 0xfb, 0xfc),
		ANSI: [16]gfx.Color{
			gfx.RGB(0x1c, 0x1e, 0x21), gfx.RGB(0xb8, 0x22, 0x22), gfx.RGB(0x2a, 0x7a, 0x1e), gfx.RGB(0x8a, 0x64, 0x00),
			gfx.RGB(0x1e, 0x5c, 0xc0), gfx.RGB(0x8a, 0x34, 0xa8), gfx.RGB(0x10, 0x78, 0x80), gfx.RGB(0xb8, 0xbc, 0xc0),
			gfx.RGB(0x60, 0x66, 0x6c), gfx.RGB(0xd8, 0x3a, 0x3a), gfx.RGB(0x3a, 0x94, 0x2c), gfx.RGB(0xa8, 0x7c, 0x00),
			gfx.RGB(0x2e, 0x74, 0xe0), gfx.RGB(0xa6, 0x4c, 0xc6), gfx.RGB(0x1c, 0x92, 0x9c), gfx.RGB(0xe8, 0xea, 0xec),
		},
	}
)

// color256 returns entry i of the xterm 256-colour palette for i >= 16:
// the 6x6x6 cube, then 24 greys.
func color256(i uint8) gfx.Color {
	if i >= 232 {
		v := 8 + 10*(i-232)
		return gfx.RGB(v, v, v)
	}
	i -= 16
	lv := func(n uint8) uint8 {
		if n == 0 {
			return 0
		}
		return 55 + 40*n
	}
	return gfx.RGB(lv(i/36), lv(i/6%6), lv(i%6))
}

// rgb24 is c as 0xRRGGBB.
func rgb24(c gfx.Color) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

// fromRGB24 is 0xRRGGBB as an opaque colour.
func fromRGB24(v uint32) gfx.Color { return gfx.RGB(uint8(v>>16), uint8(v>>8), uint8(v)) }

// maxPending is opt's MaxPending or its default.
func maxPending(opt *Options) int {
	if opt != nil && opt.MaxPending > 0 {
		return opt.MaxPending
	}
	return DefaultMaxPending
}
