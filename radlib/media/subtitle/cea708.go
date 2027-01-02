package subtitle

// CEA-708 closed captions of digital television (ANSI/CTA-708, DTVCC):
// packets that carry blocks of up to 63 services, each of which has eight
// windows of text.

import (
	"image/color"
	"strings"
	"time"
)

const (
	windows708 = 8
	maxRows708 = 15
	maxCols708 = 42
	// maxPacket708 is the largest DTVCC packet.
	maxPacket708 = 128
)

// window708 is one window of a service.
type window708 struct {
	visible  bool
	priority int
	// Where its anchor point is: rel counts in hundredths of the picture,
	// otherwise vertical counts to 75 and horizontal to 210 (16:9) or 160.
	rel         bool
	vert, horiz int
	anchor      int // 0 to 8, as a keypad read from the top left
	centred     int // justification: 0 left, 1 right, 2 centred
	rows, cols  int
	row, col    int
	pen         Style
	cells       [][]cell
	def         [6]byte // the definition it was last given
}

// service708 is one of the caption services.
type service708 struct {
	win [windows708]*window708
	cur int

	now, pending, space bool
	wrote               time.Duration
}

// dtvcc puts DTVCC packets together from their byte pairs.
type dtvcc struct {
	buf  []byte
	size int // of the packet under way, 0 when there is none
}

// start begins a packet with its first pair.
func (d *dtvcc) start(b1, b2 byte) {
	d.size = int(b1&0x3f) * 2
	if d.size == 0 {
		d.size = maxPacket708
	}
	d.buf = append(d.buf[:0], b1, b2)
}

func (d *dtvcc) add(b1, b2 byte) {
	if d.size != 0 && len(d.buf) < d.size {
		d.buf = append(d.buf, b1, b2)
	}
}

// done calls fn with each service block of a packet that is complete.
func (d *dtvcc) done(fn func(service int, block []byte)) {
	if d.size == 0 || len(d.buf) < d.size {
		return
	}
	b := d.buf[1:d.size]
	d.size = 0
	for len(b) > 0 {
		service, n := int(b[0]>>5), int(b[0]&0x1f)
		b = b[1:]
		if service == 7 && n != 0 { // extended service numbers
			if len(b) == 0 {
				return
			}
			service = int(b[0] & 0x3f)
			b = b[1:]
		}
		if service == 0 || n > len(b) { // a null block ends the packet
			return
		}
		if n > 0 {
			fn(service, b[:n])
		}
		b = b[n:]
	}
}

// g2 are the characters of the second set, which follow 0x10.
var g2708 = map[byte]rune{
	0x20: ' ', 0x21: '\u00a0', 0x25: '…', 0x2a: 'Š', 0x2c: 'Œ', 0x30: '█',
	0x31: '‘', 0x32: '’', 0x33: '“', 0x34: '”', 0x35: '•', 0x39: '™', 0x3a: 'š',
	0x3c: 'œ', 0x3d: '℠', 0x3f: 'Ÿ', 0x76: '⅛', 0x77: '⅜', 0x78: '⅝', 0x79: '⅞',
	0x7a: '│', 0x7b: '┐', 0x7c: '└', 0x7d: '─', 0x7e: '┘', 0x7f: '┌',
}

// run takes the commands and characters of one service block. A command that
// is cut off by the block's end is dropped.
func (s *service708) run(b []byte, at time.Duration) {
	for len(b) > 0 {
		c := b[0]
		n := 1
		switch {
		case c == 0x10: // the extended sets
			n = s.extended(b[1:], at) + 1
		case c < 0x10:
			s.c0(c, at)
		case c < 0x18:
			n = 2
		case c < 0x20:
			n = 3
		case c == 0x7f:
			s.put('♪', at)
		case c < 0x80:
			s.put(rune(c), at)
		case c < 0xa0:
			n = s.c1(b, at)
		default:
			s.put(rune(c), at) // Latin-1
		}
		if n <= 0 || n > len(b) {
			return
		}
		b = b[n:]
	}
}

// extended reads what follows 0x10 and returns how many bytes it is.
func (s *service708) extended(b []byte, at time.Duration) int {
	if len(b) == 0 {
		return 0
	}
	c := b[0]
	switch {
	case c < 0x20: // C2: commands of the future, with 0 to 3 bytes
		return 1 + int(c>>3)
	case c < 0x80: // G2
		r, ok := g2708[c]
		if !ok {
			r = '_'
		}
		s.put(r, at)
	case c < 0x88:
		return 5
	case c < 0x90:
		return 6
	case c < 0xa0: // C3, of variable length
		if len(b) < 2 {
			return len(b)
		}
		return 2 + int(b[1]&0x3f)
	default: // G3, of which there is the [CC] mark
		s.put('_', at)
	}
	return 1
}

func (s *service708) window() *window708 { return s.win[s.cur] }

// changed marks a change of a window.
func (s *service708) changed(w *window708, at time.Duration) {
	if w.visible {
		s.pending, s.space, s.wrote = true, false, at
	}
}

func (s *service708) put(r rune, at time.Duration) {
	w := s.window()
	if w == nil {
		return
	}
	w.cells[w.row][w.col] = cell{r, w.pen}
	if w.col < w.cols-1 {
		w.col++
	}
	s.changed(w, at)
	s.space = s.space || r == ' '
}

func (s *service708) c0(c byte, at time.Duration) {
	w := s.window()
	if c == 0x03 { // end of text
		s.now = s.now || s.pending
		return
	}
	if w == nil {
		return
	}
	switch c {
	case 0x08: // backspace
		if w.col > 0 {
			w.col--
			w.cells[w.row][w.col] = cell{}
			s.changed(w, at)
		}
	case 0x0c: // form feed
		w.clear()
		s.now = s.now || w.visible
	case 0x0d: // carriage return
		if w.row < w.rows-1 {
			w.row++
		} else {
			first := w.cells[0]
			copy(w.cells, w.cells[1:])
			clear(first)
			w.cells[w.rows-1] = first
		}
		w.col = 0
		s.now = s.now || w.visible
	case 0x0e: // carriage return in the same line
		clear(w.cells[w.row])
		w.col = 0
		s.changed(w, at)
	}
}

func (w *window708) clear() {
	for _, r := range w.cells {
		clear(r)
	}
	w.row, w.col = 0, 0
}

// c1 runs the command that b begins with and returns its length.
func (s *service708) c1(b []byte, at time.Duration) int {
	c := b[0]
	length := 1
	switch {
	case c >= 0x98:
		length = 7
	case c >= 0x88 && c <= 0x8d:
		length = 2
	case c == 0x90, c == 0x92:
		length = 3
	case c == 0x91:
		length = 4
	case c == 0x97:
		length = 5
	}
	if length > len(b) {
		return len(b)
	}
	each := func(fn func(i int)) {
		for i := range windows708 {
			if b[1]&(1<<i) != 0 && s.win[i] != nil {
				fn(i)
			}
		}
	}
	show := func(i int, v bool) {
		if w := s.win[i]; w.visible != v {
			w.visible, s.now = v, true
		}
	}
	switch {
	case c <= 0x87:
		if s.win[c-0x80] != nil {
			s.cur = int(c - 0x80)
		}
	case c == 0x88: // clear windows
		each(func(i int) {
			s.now = s.now || s.win[i].visible
			s.win[i].clear()
		})
	case c == 0x89: // display windows
		each(func(i int) { show(i, true) })
	case c == 0x8a: // hide windows
		each(func(i int) { show(i, false) })
	case c == 0x8b: // toggle windows
		each(func(i int) { show(i, !s.win[i].visible) })
	case c == 0x8c: // delete windows
		each(func(i int) {
			s.now = s.now || s.win[i].visible
			s.win[i] = nil
		})
	case c == 0x8f: // reset
		s.reset()
	case c == 0x90: // pen attributes
		if w := s.window(); w != nil {
			w.pen.Italic, w.pen.Underline = b[2]&0x80 != 0, b[2]&0x40 != 0
		}
	case c == 0x91: // pen colour
		if w := s.window(); w != nil {
			w.pen.Color = color708(b[1], color.NRGBA{255, 255, 255, 255})
			if w.pen.Color == (color.NRGBA{255, 255, 255, 255}) {
				w.pen.Color = color.NRGBA{}
			}
			w.pen.Back = color708(b[2], boxColor)
		}
	case c == 0x92: // pen location
		if w := s.window(); w != nil {
			row, col := int(b[1]&0x0f), int(b[2]&0x3f)
			// The text before is a line by itself.
			s.now = s.now || s.pending && row != w.row
			w.row, w.col = min(row, w.rows-1), min(col, w.cols-1)
		}
	case c == 0x97: // window attributes
		if w := s.window(); w != nil {
			w.centred = int(b[3] & 3)
		}
	case c >= 0x98:
		s.define(int(c-0x98), b[1:7])
	}
	return length
}

// color708 reads a colour of two bits of opacity and two each of red, green
// and blue. A solid colour equal to fallback's keeps its opacity.
func color708(b byte, fallback color.NRGBA) color.NRGBA {
	part := func(v byte) uint8 { return v & 3 * 85 }
	c := color.NRGBA{part(b >> 4), part(b >> 2), part(b), 255}
	switch b >> 6 {
	case 2: // translucent
		c.A = 0x80
	case 3: // transparent
		return color.NRGBA{255, 255, 255, 0}
	}
	if c.R == fallback.R && c.G == fallback.G && c.B == fallback.B && c.A == 255 {
		return fallback
	}
	return c
}

// define makes a window, or changes one that is there, which keeps its text.
func (s *service708) define(id int, p []byte) {
	w := s.win[id]
	s.cur = id
	// A definition is sent again and again, for receivers that begin in
	// between. One that says nothing new leaves the window as it is: it may
	// have been shown or justified since. But a hidden window that is
	// defined as a visible one shows again, as in other decoders.
	if w != nil && w.def == [6]byte(p) {
		if p[0]&0x20 != 0 && !w.visible {
			w.visible, s.now = true, true
		}
		return
	}
	rows := min(int(p[3]&0x0f)+1, maxRows708)
	cols := min(int(p[4]&0x3f)+1, maxCols708)
	if w == nil {
		w = &window708{pen: Style{Back: boxColor}}
		s.win[id] = w
	}
	w.def = [6]byte(p)
	visible := p[0]&0x20 != 0
	if w.visible != visible {
		s.now = true
	}
	w.visible, w.priority = visible, int(p[0]&7)
	w.rel, w.vert, w.horiz = p[1]&0x80 != 0, int(p[1]&0x7f), int(p[2])
	w.anchor = min(int(p[3]>>4), 8)
	if w.rows != rows || w.cols != cols {
		old := w.cells
		w.rows, w.cols = rows, cols
		w.cells = make([][]cell, rows)
		for i := range w.cells {
			w.cells[i] = make([]cell, cols)
			if i < len(old) {
				copy(w.cells[i], old[i])
			}
		}
		w.row, w.col = min(w.row, rows-1), min(w.col, cols-1)
	}
	// Of the predefined window styles 3 and 6 centre their text; 0 is for
	// one that stays as it is.
	switch p[5] >> 3 & 7 {
	case 0:
	case 3, 6:
		w.centred = 2
	default:
		w.centred = 0
	}
}

func (s *service708) reset() {
	for i, w := range s.win {
		if w != nil && w.visible {
			s.now = true
		}
		s.win[i] = nil
	}
	s.cur = 0
}

// cues returns a cue for each window that shows text, those of the lowest
// priority on top. wide says that the picture is wider than 4:3.
func (s *service708) cues(start time.Duration, wide bool) []Cue {
	var out []Cue
	for priority := 7; priority >= 0; priority-- {
		for _, w := range s.win {
			if w == nil || !w.visible || w.priority != priority {
				continue
			}
			if c, ok := w.cue(start, wide); ok {
				c.Layer = 7 - priority
				out = append(out, c)
			}
		}
	}
	return out
}

func (w *window708) cue(start time.Duration, wide bool) (Cue, bool) {
	var b builder
	empty := 0
	written := false
	for _, r := range w.cells {
		from, to := ink(r)
		if to == 0 {
			empty++
			continue
		}
		if written {
			b.add(strings.Repeat("\n", empty+1), b.last())
		}
		written, empty = true, 0
		if w.centred == 0 {
			// Left justified text keeps its indent.
			if from > 0 {
				b.add(strings.Repeat("\u00a0", from), Style{})
			}
		}
		for _, c := range r[from:to] {
			if c.r == 0 {
				b.add(" ", c.style)
			} else {
				b.add(string(c.r), c.style)
			}
		}
	}
	if !written {
		return Cue{}, false
	}
	across := 160.0
	if wide {
		across = 210
	}
	x, y := float64(w.horiz)/across, float64(w.vert)/75
	if w.rel {
		x, y = float64(w.horiz)/100, float64(w.vert)/100
	}
	c := Cue{
		Start: start, End: start + textHold,
		// The anchor points count from the top, the alignments from the
		// bottom.
		Align:    Align((2-w.anchor/3)*3 + w.anchor%3 + 1),
		Position: &Point{X: safeEdge + min(x, 1)*safeSize, Y: safeEdge + min(y, 1)*safeSize},
	}
	b.plain(&c)
	return c, true
}
