package live

import (
	"strings"
	"unicode/utf8"
)

// simTerm is a small terminal for the resize tests. It knows only what a
// Region writes (text, CR, LF, cursor up, down and forward, erase below,
// autowrap on and off) and models what terminals do to the screen when
// their window changes size, in the ways simOpt names. The rows are the
// scrollback followed by the screen.
type simTerm struct {
	opt  simOpt
	w, h int
	rows []simRow
	top  int // rows[top] is the first screen row
	x, y int // the cursor; y counts from rows[0]
	pend bool
	awm  bool
	esc  []byte // an unfinished escape sequence
	// The cursor saved by ESC 7, y from the screen's top, and the answers
	// to questions for the size.
	sx, sy  int
	answers [][2]int
	// edge: the last reflow left the cursor just after text that
	// fills its row, where terminals differ (simOpt.nextRow).
	edge bool
}

// simRow is one row. cells holds runes: 0 is a cell never written (or
// erased) and -1 is the second half of a wide character. wrapped says
// the text goes on in the next row.
type simRow struct {
	cells   []rune
	wrapped bool
}

type simOpt struct {
	// reflow: a width change wraps the lines again and the cursor
	// stays on its text (VTE, kitty, iTerm2, Apple's Terminal, Windows
	// Terminal, tmux). Otherwise rows are cut or padded (xterm).
	reflow bool
	// pull: the last row with text stays at the bottom: a taller window
	// pulls rows back from the scrollback, and a shorter one scrolls
	// rows off the top. Otherwise the top row stays where it is while
	// the cursor still fits, and rows below the window are lost.
	pull bool
	// nextRow: where the cursor goes when the text before it fills a
	// row exactly after a reflow. Set: the start of the next row. Not
	// set: it waits at the right edge.
	nextRow bool
}

func (o simOpt) String() string {
	b := func(v bool, yes, no string) string {
		if v {
			return yes
		}
		return no
	}
	return b(o.reflow, "reflow", "cut") + "," + b(o.pull, "pull", "nopull") + "," + b(o.nextRow, "nextrow", "edge")
}

func newSimTerm(w, h int, opt simOpt) *simTerm {
	return &simTerm{opt: opt, w: w, h: h, rows: make([]simRow, h), awm: true}
}

func wideRune(r rune) bool { return r >= 0x1100 }

func (t *simTerm) row(y int) *simRow {
	for len(t.rows) <= y {
		t.rows = append(t.rows, simRow{})
	}
	return &t.rows[y]
}

func (t *simTerm) set(x int, r rune) {
	row := t.row(t.y)
	for len(row.cells) <= x {
		row.cells = append(row.cells, 0)
	}
	// Overwriting half of a wide character blanks the other half.
	if row.cells[x] == -1 && x > 0 {
		row.cells[x-1] = ' '
	}
	if x+1 < len(row.cells) && row.cells[x+1] == -1 && r != -1 {
		row.cells[x+1] = ' '
	}
	row.cells[x] = r
}

func (t *simTerm) lineFeed() {
	t.y++
	if t.y >= t.top+t.h {
		t.top++
	}
	t.row(t.top + t.h - 1)
}

func (t *simTerm) put(r rune) {
	n := 1
	if wideRune(r) {
		n = 2
	}
	if t.pend && t.awm {
		t.row(t.y).wrapped = true
		t.lineFeed()
		t.x, t.pend = 0, false
	}
	if t.x+n > t.w {
		if !t.awm || n > t.w {
			return // does not fit and may not wrap
		}
		t.row(t.y).wrapped = true
		t.lineFeed()
		t.x = 0
	}
	t.set(t.x, r)
	if n == 2 {
		t.set(t.x+1, -1)
	}
	t.x += n
	if t.x >= t.w {
		// At the right edge: wait to wrap, or with autowrap off stay
		// on the last cell, which the next character writes over.
		t.x, t.pend = t.w-1, t.awm
	}
}

func (t *simTerm) Write(p []byte) (int, error) {
	s := string(append(t.esc, p...))
	t.esc = nil
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x1b:
			j := i + 1
			if j < len(s) && s[j] == '7' {
				t.sx, t.sy = t.x, t.y-t.top
				i = j + 1
				continue
			}
			if j < len(s) && s[j] == '8' {
				t.x, t.y, t.pend = t.sx, t.top+t.sy, false
				i = j + 1
				continue
			}
			if j < len(s) && s[j] != '[' {
				panic("simTerm: unknown escape " + s[i:])
			}
			j++
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			if j >= len(s) {
				t.esc = []byte(s[i:])
				return len(p), nil
			}
			t.csi(s[i+2:j], s[j])
			i = j + 1
		case c == '\r':
			t.x, t.pend = 0, false
			i++
		case c == '\n':
			t.pend = false
			t.lineFeed()
			i++
		default:
			if !utf8.FullRuneInString(s[i:]) {
				t.esc = []byte(s[i:])
				return len(p), nil
			}
			r, n := utf8.DecodeRuneInString(s[i:])
			t.put(r)
			i += n
		}
	}
	return len(p), nil
}

func (t *simTerm) csi(params string, final byte) {
	n := 0
	for _, c := range params {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	one := max(n, 1)
	switch {
	case params == "?7" && final == 'h':
		t.awm = true
	case params == "?7" && final == 'l':
		t.awm, t.pend = false, false
	case params == "18" && final == 't':
		t.answers = append(t.answers, [2]int{t.w, t.h})
	case strings.HasPrefix(params, "?"), final == 'm':
	case final == 'A':
		t.y, t.pend = max(t.top, t.y-one), false
	case final == 'B':
		t.y, t.pend = min(t.top+t.h-1, t.y+one), false
	case final == 'C':
		t.x, t.pend = min(t.w-1, t.x+one), false
	case final == 'K' && n == 1:
		row := t.row(t.y)
		for x := 0; x <= t.x && x < len(row.cells); x++ {
			t.set(x, 0)
		}
		t.pend = false
	case final == 'J' && n == 0:
		row := t.row(t.y)
		if t.x < len(row.cells) {
			row.cells = row.cells[:t.x]
		}
		row.wrapped = false
		for y := t.y + 1; y < len(t.rows); y++ {
			t.rows[y] = simRow{}
		}
		t.pend = false
	default:
		panic("simTerm: unknown sequence CSI " + params + string(final))
	}
}

func trimRow(c []rune) []rune {
	for len(c) > 0 && c[len(c)-1] == 0 {
		c = c[:len(c)-1]
	}
	return c
}

func blankRow(c []rune) bool {
	for _, r := range c {
		if r != 0 && r != ' ' {
			return false
		}
	}
	return true
}

// lastUsed is the last row with text, or the cursor's row if that is
// lower.
func (t *simTerm) lastUsed() int {
	last := t.y
	for y := len(t.rows) - 1; y > last; y-- {
		if !blankRow(t.rows[y].cells) {
			last = y
			break
		}
	}
	return last
}

// Resize changes the window's size.
func (t *simTerm) Resize(w, h int) {
	topRow := t.top
	if t.opt.reflow && w != t.w {
		topRow = t.reflow(w)
	} else if w != t.w {
		for y := range t.rows {
			c := t.rows[y].cells
			if len(c) > w {
				c = c[:w]
				if c[w-1] != 0 && c[w-1] != -1 && wideRune(c[w-1]) {
					c[w-1] = ' '
				}
			}
			t.rows[y] = simRow{cells: c}
		}
		t.x, t.pend = min(t.x, w-1), false
	}
	t.w = w
	if t.opt.pull {
		t.top = max(0, t.lastUsed()+1-h)
	} else {
		t.top = topRow
		if t.y >= t.top+h {
			t.top = t.y - h + 1
		}
	}
	t.top = min(t.top, t.y) // the cursor stays on the screen
	t.h = h
	if len(t.rows) > t.top+h {
		t.rows = t.rows[:t.top+h] // rows below the window are lost
	}
	t.row(t.top + h - 1)
}

// reflow wraps every line again at width w and returns the row that now
// holds what was the first cell of the screen.
func (t *simTerm) reflow(w int) (topRow int) {
	var out []simRow
	t.edge = false
	cx, cy, pend := 0, 0, false
	last := t.lastUsed()
	for y := 0; y <= last; {
		// One logical line: rows y..e.
		var line []rune
		curOff, topOff := -1, -1
		e := y
		for {
			c := t.rows[e].cells
			if e == t.top {
				topOff = len(line)
			}
			if e == t.y {
				curOff = len(line) + t.x
				if t.pend {
					curOff++
				}
			}
			line = append(line, trimRow(c)...)
			if !t.rows[e].wrapped || e == last {
				break
			}
			e++
		}
		for curOff > len(line) {
			line = append(line, ' ') // cells before the cursor are text
		}
		// Lay the line out again.
		row := simRow{}
		flush := func(wrapped bool) {
			row.wrapped = wrapped
			out = append(out, row)
			row = simRow{}
		}
		for i := 0; i < len(line); i++ {
			n := 1
			if i+1 < len(line) && line[i+1] == -1 {
				n = 2
			}
			if len(row.cells)+n > w {
				flush(true)
			}
			if i == topOff {
				topRow = len(out)
			}
			if i == curOff {
				cx, cy = len(row.cells), len(out)
			}
			if n == 2 && w < 2 {
				row.cells = append(row.cells, ' ')
				i++
				continue
			}
			row.cells = append(row.cells, line[i:i+n]...)
			i += n - 1
		}
		if topOff >= len(line) || len(line) == 0 && topOff == 0 {
			topRow = len(out)
		}
		if curOff == len(line) {
			switch {
			case len(row.cells) < w:
				cx, cy = len(row.cells), len(out)
			case t.opt.nextRow:
				t.edge = true
				flush(true)
				cx, cy = 0, len(out)
			default:
				cx, cy, pend = w-1, len(out), true
			}
		}
		flush(false)
		y = e + 1
	}
	t.rows, t.x, t.y, t.pend = out, cx, cy, pend
	return topRow
}

// text returns every row as a string, scrollback first.
func (t *simTerm) text() []string {
	out := make([]string, len(t.rows))
	for y, row := range t.rows {
		var b strings.Builder
		for _, r := range row.cells {
			switch r {
			case 0:
				b.WriteByte(' ')
			case -1:
			default:
				b.WriteRune(r)
			}
		}
		out[y] = strings.TrimRight(b.String(), " ")
	}
	return out
}
