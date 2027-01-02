package subtitle

// CEA-608 closed captions (ANSI/CTA-608, "line 21" captions): pairs of bytes,
// at most one for each field of a frame, that write on a screen of 15 rows of
// 32 characters. Each field carries two channels, CC1 and CC2 in the first and
// CC3 and CC4 in the second.

import (
	"image/color"
	"time"
)

const rows608, cols608 = 15, 32

type mode608 uint8

const (
	idle608 mode608 = iota // no caption mode chosen yet
	popOn                  // written off screen, then shown at once
	rollUp                 // lines that move up
	paintOn                // written on the screen
	text608                // the text service, which is not captions
)

type screen608 [rows608][cols608]cell

// channel608 is one of the four captions of CEA-608.
type channel608 struct {
	mode          mode608
	shown, hidden screen608
	row, col      int
	roll          int // lines of roll-up
	pen           Style

	now     bool // what is shown has changed in a way to tell at once
	pending bool // characters were added to what is shown
	space   bool // the last of them was a space
	wrote   time.Duration
}

// field608 follows the bytes of one field.
type field608 struct {
	chans [2]channel608
	cur   int     // the channel that characters go to
	last  [2]byte // the control pair before, which is sent twice
	again bool    // last may be a repeat
	xds   bool    // in a packet of the program's data, not captions
}

var colors608 = [7]color.NRGBA{
	{}, // white is what a program draws text in
	{0, 255, 0, 255},
	{0, 0, 255, 255},
	{0, 255, 255, 255},
	{255, 0, 0, 255},
	{255, 255, 0, 255},
	{255, 0, 255, 255},
}

// pen608 is the style of a code's three bits of colour and its underline bit.
func pen608(code, underline byte) Style {
	s := Style{Underline: underline != 0, Back: boxColor}
	if code == 7 {
		s.Italic = true
	} else {
		s.Color = colors608[code]
	}
	return s
}

// The characters that differ from ASCII.
var chars608 = map[byte]rune{
	0x2a: 'á', 0x5c: 'é', 0x5e: 'í', 0x5f: 'ó', 0x60: 'ú',
	0x7b: 'ç', 0x7c: '÷', 0x7d: 'Ñ', 0x7e: 'ñ', 0x7f: '█',
}

// special608 are the characters of 0x11 0x30 to 0x3f.
var special608 = []rune("®°½¿™¢£♪à\u00a0èâêîôû")

// extended608 are the characters of 0x12 and 0x13, from 0x20 to 0x3f. Each
// comes after a character of the basic set, for receivers without these, and
// takes its place.
var extended608 = [2][]rune{
	[]rune("ÁÉÓÚÜü‘¡*'—©℠•“”ÀÂÇÈÊËëÎÏïÔÙùÛ«»"),
	[]rune("ÃãÍÌìÒòÕõ{}\\^_|~ÄäÖöß¥¤│ÅåØø┌┐└┘"),
}

// pacRows is the row of a preamble address code, by the first byte's low bits
// and bit 5 of the second.
var pacRows = [8][2]int{{10, 10}, {0, 1}, {2, 3}, {11, 12}, {13, 14}, {4, 5}, {6, 7}, {8, 9}}

// push takes a byte pair at a time, with the parity bits.
func (f *field608) push(b1, b2 byte, at time.Duration) {
	b1, b2 = b1&0x7f, b2&0x7f
	if b1 == 0 && b2 == 0 {
		return
	}
	if b1 < 0x10 {
		// The data of the second field's other service (XDS), which is
		// mixed into the captions and ends with 0x0f. In the first field
		// these bytes mean nothing.
		f.xds = b1 != 0x0f && b1 != 0
		f.again = false
		if b1 == 0 {
			f.characters(at, b2)
		}
		return
	}
	if b1 >= 0x20 {
		f.again = false
		if !f.xds {
			f.characters(at, b1, b2)
		}
		return
	}
	f.xds = false
	if f.again && f.last == [2]byte{b1, b2} {
		f.again = false
		return
	}
	f.last, f.again = [2]byte{b1, b2}, true
	f.cur = int(b1>>3) & 1
	f.chans[f.cur].control(b1&0x17, b2, at)
}

func (f *field608) characters(at time.Duration, b ...byte) {
	c := &f.chans[f.cur]
	for _, x := range b {
		if x < 0x20 {
			continue
		}
		r := rune(x)
		if s, ok := chars608[x]; ok {
			r = s
		}
		c.put(r, at)
	}
}

// screen returns the memory that characters go to, or nil when there is none.
func (c *channel608) screen() *screen608 {
	switch c.mode {
	case popOn:
		return &c.hidden
	case rollUp, paintOn:
		return &c.shown
	}
	return nil
}

// touch marks a change of what is on the screen.
func (c *channel608) touch(at time.Duration) {
	if c.mode == rollUp || c.mode == paintOn {
		c.pending, c.space, c.wrote = true, false, at
	}
}

func (c *channel608) put(r rune, at time.Duration) {
	s := c.screen()
	if s == nil {
		return
	}
	s[c.row][c.col] = cell{r, c.pen}
	if c.col < cols608-1 {
		c.col++
	}
	c.touch(at)
	c.space = r == ' '
}

func (c *channel608) backspace(at time.Duration) {
	s := c.screen()
	if s == nil || c.col == 0 {
		return
	}
	// In the last column the cursor stays on the character that was written.
	if c.col != cols608-1 || s[c.row][c.col].r == 0 {
		c.col--
	}
	s[c.row][c.col] = cell{}
	c.touch(at)
}

// control runs a control code; b1 is without the channel bit.
func (c *channel608) control(b1, b2 byte, at time.Duration) {
	switch {
	case b2 >= 0x40: // preamble address code: row, and indent or style
		row := pacRows[b1&7][b2>>5&1]
		if c.mode == rollUp {
			// The window does not go past the top of the screen.
			row = max(row, c.roll-1)
			c.move(row)
		}
		c.row, c.col = row, 0
		if b2&0x10 != 0 {
			c.col = int(b2>>1&7) * 4
			c.pen = pen608(0, b2&1)
		} else {
			c.pen = pen608(b2>>1&7, b2&1)
		}
	case b1 == 0x11 && b2 >= 0x20 && b2 < 0x30: // mid-row style
		c.put(' ', at)
		pen := pen608(b2>>1&7, b2&1)
		if pen.Italic { // italics keep the colour
			pen.Color = c.pen.Color
		}
		c.pen = pen
	case b1 == 0x11 && b2 >= 0x30: // special characters
		c.put(special608[b2-0x30], at)
	case (b1 == 0x12 || b1 == 0x13) && b2 >= 0x20 && b2 < 0x40:
		c.backspace(at)
		c.put(extended608[b1-0x12][b2-0x20], at)
	case (b1 == 0x14 || b1 == 0x15) && b2 >= 0x20 && b2 < 0x30:
		c.command(b2, at)
	case b1 == 0x17 && b2 >= 0x21 && b2 <= 0x23: // tab offset
		c.col = min(c.col+int(b2-0x20), cols608-1)
	}
}

// command runs a miscellaneous control code.
func (c *channel608) command(b byte, at time.Duration) {
	switch b {
	case 0x20: // resume caption loading
		c.mode = popOn
	case 0x21: // backspace
		c.backspace(at)
	case 0x24: // delete to end of row
		if s := c.screen(); s != nil {
			clear(s[c.row][c.col:])
			c.touch(at)
		}
	case 0x25, 0x26, 0x27: // roll-up of 2, 3 or 4 lines
		if c.mode != rollUp {
			c.now = c.now || c.mode != idle608 && c.mode != text608
			c.shown, c.hidden = screen608{}, screen608{}
			c.row = rows608 - 1
		}
		c.mode, c.roll, c.col = rollUp, int(b-0x23), 0
		c.row = max(c.row, c.roll-1)
	case 0x29: // resume direct captioning
		c.mode = paintOn
	case 0x2a, 0x2b: // text restart, resume text display
		c.mode = text608
	case 0x2c: // erase displayed memory
		c.shown, c.now = screen608{}, true
	case 0x2d: // carriage return
		if c.mode != rollUp {
			return
		}
		top := c.row - c.roll + 1
		copy(c.shown[top:c.row], c.shown[top+1:c.row+1])
		c.shown[c.row] = [cols608]cell{}
		// Nothing stays above the window.
		clear(c.shown[:top])
		c.col, c.now = 0, true
		c.pen = pen608(0, 0)
	case 0x2e: // erase non-displayed memory
		c.hidden = screen608{}
	case 0x2f: // end of caption: swap the memories
		c.mode = popOn
		c.shown, c.hidden = c.hidden, c.shown
		c.now = true
	}
}

// move brings the lines of a roll-up to a new base row, which has room for
// the window above it.
func (c *channel608) move(row int) {
	if row == c.row {
		return
	}
	var s screen608
	for i := range c.roll {
		if from, to := c.row-i, row-i; from >= 0 && to >= 0 {
			s[to] = c.shown[from]
		}
	}
	c.shown, c.now = s, true
}

// cues returns what the channel shows.
func (c *channel608) cues(start time.Duration) []Cue {
	var rows []gridRow
	for i := range c.shown {
		rows = append(rows, gridRow{at: i, height: 1, cells: c.shown[i][:]})
	}
	return grid{rows608, cols608}.cues(rows, start)
}
