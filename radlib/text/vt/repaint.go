package vt

import (
	"slices"
	"strings"
)

// Resizing under a Windows pseudo console.
//
// A pseudo console keeps a screen of its own, without a history. Told of
// a new size it rewraps that screen by its own rules, keeps the part
// that fits around its cursor and paints all of it again from the
// top-left corner. It doesn't say which part that is, and it is often
// not the part a Resize here would show, so painting over a resized grid
// loses the rows between the two or leaves copies of them.
//
// So with SetRepaintsOnResize the size given to ResizeAtRedraw is taken
// like this. What comes before the first cursor address belongs on the
// old grid. From there on it goes to a blank grid of the new size, set
// aside from the old one, which the front end goes on showing until the
// repaint is whole. Then its text is looked up in the old grid
// (repaintTop): the old rows above it go into the history, and the rest
// of the old rows are dropped, as the repaint has just drawn them.
//
// Between the size and the repaint cmd's line editor draws its line
// again, with row numbers of the old and the new screen mixed and with
// line feeds that scroll blank rows and pieces of the line off the top.
// Rows scrolled off the new grid before the repaint are therefore kept
// only if they are not blank and not part of the line the cursor was on.
//
// Such a drawing can look like the repaint. The old grid is kept for a
// little longer (RepaintDone), and when another cursor address follows
// the lookup is done again with what is on the screen by then. That is not
// needed when the cursor was on an empty line.

// repaint is the state of a resize under a pseudo console.
type repaint struct {
	on   bool // other holds the grid as it was
	live bool // output goes to the new grid, and the resize is not done yet
	in   bool // the new grid is the Screen's (during a Write), not other
	// done: the resize has been done once, and is being done again.
	done       bool
	cols, rows int
	home       bool   // the cursor has been sent to the top-left corner
	bottom     bool   // and what was drawn since has reached the last row
	ended      bool   // it was whole when the cursor was last sent there
	line       string // the text of the line the cursor was on, for ownRow
	// own is the rows scrolled off that were part of line. A program that
	// printed them prints others too: they are kept then (printed).
	own     [][]Cell
	printed bool
	alike   int  // how many rows at the end of own are the same
	hidden  bool // the cursor was hidden, so where it was is not known
	// begun is set from the address of the corner to the next one, which ends
	// the repaint: it puts the cursor back where it was (sent). before is what
	// was drawn before that place, and off how many characters have been scrolled
	// off since.
	begun, sent bool
	before      []rune
	off         int
	other       gridState // the old grid, or the new one while live and not in
	pos         savedPos
	last        lookup
}

// lookup is what the last lookup of a repaint came to. Rewrapping a long
// history takes long, and a second lookup mostly finds the same place.
type lookup struct {
	top   Pos // from repaintTop
	total int64
	above Pos  // the start of the line the cursor is on, for lineAbove
	again bool // grid and pos hold the screen as it was made then
	grid  gridState
	pos   savedPos
}

// gridState is what changes with the grid.
type gridState struct {
	hist            history
	lines           [][]Cell
	cols, rows      int
	top, bot        int
	left, right     int
	cur             cursor
	dirty           []bool
	shift, scrolled int
	lastAtEdge      bool
}

// savedPos holds the positions a resize moves, as they were before it.
type savedPos struct {
	marks    []int64
	info     []promptInfo
	output   [2]Pos
	input    Pos
	prompt   promptDraw
	above    lineAbove
	saved    cursor
	places   []*Placement
	placeAt  []Pos
	track    []*Pos
	was, now []Pos // the values of track before and after the resize
}

// grid returns the grid in use.
func (s *Screen) grid() gridState {
	return gridState{s.hist, s.primary.lines, s.cols, s.rows, s.top, s.bot, s.left, s.right, s.cur, s.dirty, s.shift, s.scrolled, s.lastAtEdge}
}

func (s *Screen) setGrid(g gridState) {
	s.hist, s.primary.lines, s.cols, s.rows, s.top, s.bot = g.hist, g.lines, g.cols, g.rows, g.top, g.bot
	s.left, s.right = g.left, g.right
	s.cur, s.dirty, s.shift, s.scrolled, s.lastAtEdge = g.cur, g.dirty, g.shift, g.scrolled, g.lastAtEdge
}

func (s *Screen) swapGrid() {
	g := s.grid()
	s.setGrid(s.rep.other)
	s.rep.other, s.rep.in = g, !s.rep.in
}

func copyLines(lines [][]Cell) [][]Cell {
	out := make([][]Cell, len(lines))
	for y, l := range lines {
		out[y] = append([]Cell(nil), l...)
	}
	return out
}

// RepaintDone says that nothing more of the repaint a pseudo console
// answered the last size with is on its way (see SetRepaintsOnResize).
// The front end calls it a moment after TakeResized has reported the
// size. A cursor address before that is taken for more of the repaint.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) RepaintDone() {
	if !s.rep.live {
		s.rep = repaint{}
	}
}

// repaintAddress is called for every cursor address on the primary
// screen of a pseudo console while a size waits or was just taken.
func (s *Screen) repaintAddress(home bool) {
	r := &s.rep
	switch {
	case s.pend.set:
		p := s.pend
		s.pend = pendingSize{}
		*r = repaint{on: true, live: true, in: true, cols: p.cols, rows: p.rows}
		r.pos.track = p.track
		s.savePositions()
		r.line = s.cursorLine()
		if p.drawn && r.line == "" && s.lastText() == p.line || !p.drawn && strings.Contains(p.line, r.line) {
			// The cursor has left it, but nothing was printed since, or a
			// line editor is in the middle of drawing it.
			r.line = p.line
		}
		r.hidden = p.hidden
		r.other = s.grid()
		s.newGrid(p.cols, p.rows)
	case r.on && !r.live:
		// More of it after all: back to before the resize, keeping what
		// is on the screen.
		lines, cur := s.primary.lines, s.cur
		if l := &r.last; l.total == s.hist.total {
			l.again, l.grid, l.pos = true, s.grid(), s.positions(r.pos.track)
		}
		s.restorePositions()
		r.live, r.in, r.done, r.home, r.bottom, r.ended = true, true, true, false, false, false
		s.newGrid(s.cols, s.rows)
		s.primary.lines, s.cur = lines, cur
	}
	if !r.live {
		return
	}
	s.repaintAtBottom()
	if home {
		r.ended = s.repaintWhole()
		r.home, r.bottom = true, s.rows == 1
		r.begun = true
	}
}

// repaintFirstRow begins a repaint that has not sent the cursor to the
// top-left corner because it was there already, at the end of its first
// row: that row was drawn on the old grid, and goes to the new one too.
func (s *Screen) repaintFirstRow() {
	n := s.cur.x
	if s.cur.wrapNext {
		n = s.cols
	}
	row := append([]Cell(nil), s.primary.lines[0][:n]...)
	s.repaintAddress(true)
	if s.sized.any && n > 0 {
		row, _ = s.plainRow(row)
		n = len(row)
	}
	n = min(n, s.cols)
	if n > 0 && row[n-1].Width == 2 {
		n-- // only half of it fits
	}
	copy(s.primary.lines[0], row[:n])
	s.cur.x = min(n, s.cols-1)
}

// newGrid makes the grid a blank one with an empty history, numbered on
// from the old one's.
func (s *Screen) newGrid(cols, rows int) {
	cur := s.cur
	cur.x, cur.y, cur.wrapNext = min(cur.x, cols-1), min(cur.y, rows-1), false
	g := gridState{
		hist: history{limit: s.hist.limit, total: s.hist.total},
		cols: cols, rows: rows, bot: rows - 1, right: cols - 1, cur: cur, dirty: make([]bool, rows),
	}
	for range rows {
		g.lines = append(g.lines, blankLine(cols, Style{}))
	}
	s.setGrid(g)
	s.growTabs()
}

func (s *Screen) repaintAtBottom() {
	if s.rep.home && s.cur.y == s.rows-1 {
		s.rep.bottom = true
	}
}

// repaintWhole reports whether what is on the new grid can be all of a
// repaint: drawn from the top-left corner to the last row, and not blank
// when the cursor was on a line with text.
func (s *Screen) repaintWhole() bool {
	s.repaintAtBottom()
	if s.rep.ended && s.cur.x == 0 && s.cur.y == 0 {
		return true // the corner is where the cursor belongs
	}
	if !s.rep.home || !s.rep.bottom {
		return false
	}
	if s.rep.line == "" {
		return true
	}
	for _, l := range s.primary.lines {
		if !textless(l) {
			return true
		}
	}
	return false
}

// repaintScrolls is called before the top n rows are scrolled into the
// history while rep.on.
func (s *Screen) repaintScrolls(n int) {
	r := &s.rep
	own, off := true, 0
	for _, l := range s.primary.lines[:n] {
		own = own && s.ownRow(l)
		off += len(appendText(nil, l))
	}
	defer func() { s.rep.off += off }()
	if own {
		if !r.live {
			for _, l := range s.primary.lines[:n] {
				s.keepOwn(l)
			}
		}
		if !r.printed {
			return
		}
	}
	// A program's output, not a line editor's: the repaint is over.
	r.printed = true
	if r.live && (r.done || s.repaintWhole()) {
		s.takeRepaint()
	}
	if !r.live {
		s.rep, s.above = repaint{}, lineAbove{}
	}
}

// ownRow reports whether a row scrolled off the new grid says nothing: it
// is blank, or part of the line the cursor was on, which is drawn again.
func (s *Screen) ownRow(l []Cell) bool {
	t := string(appendText(nil, l))
	return t == "" || s.rep.line != "" && strings.Contains(s.rep.line, t)
}

// maxOwn bounds the rows kept in own, and maxAlike how many of them in a
// row can be the same.
const (
	maxOwn   = 1000
	maxAlike = 4
)

// keepOwn keeps a row that was part of the edited line. Too many of them,
// or of the same one, are a program's output that looks like the line.
func (s *Screen) keepOwn(l []Cell) {
	r := &s.rep
	if textless(l) {
		return
	}
	if t := appendText(nil, l); len(r.own) == 0 || !slices.Equal(appendText(nil, r.own[len(r.own)-1]), t) {
		r.alike = 0
	}
	r.alike++
	if len(r.own) >= maxOwn || r.alike > maxAlike {
		r.printed = true
	}
	r.own = append(r.own, append([]Cell(nil), l...))
}

// repaintWrite is called at the end of a Write in which, or before
// which, a repaint has begun.
func (s *Screen) repaintWrite() {
	if s.rep.done || s.repaintWhole() {
		s.takeRepaint()
	} else {
		s.swapGrid() // the old grid is shown until the rest comes
	}
}

// takeRepaint does the resize: the new grid becomes the screen, and the
// old rows above what it shows go into the history.
func (s *Screen) takeRepaint() {
	r := &s.rep
	live := s.grid()
	for i := range live.hist.n {
		r.printed = r.printed || !s.ownRow(live.hist.at(i))
	}
	top := s.repaintTop(live, r.other, r.hidden, r.line != "")
	if s.sameLookup(live, top) {
		return
	}
	r.last = lookup{top: top, total: -1}
	s.setGrid(r.other)
	s.primary.lines = copyLines(r.other.lines) // reflow takes them apart
	s.hist.cache = nil

	var more [][]Cell
	for i := range live.hist.n {
		if l := live.hist.at(i); s.ownRow(l) {
			s.keepOwn(l)
		} else {
			more = append(more, l)
		}
	}
	if r.printed {
		more = append(copyLines(r.own), more...)
	}
	editing := s.shellEditing
	s.shellEditing = false
	from := s.above.from
	if !s.above.set {
		from.Line, _ = s.logical(s.hist.total + int64(s.cur.y))
		from.Col = 0
	}
	s.reflow(r.cols, r.rows, append([]*Pos{&from}, r.pos.track...), &top, more)
	s.resizeBuffer(s.alt, r.cols, r.rows)
	s.cols, s.rows = r.cols, r.rows
	s.growTabs()
	s.dirty = make([]bool, r.rows)
	s.shellEditing = editing
	s.primary.lines = live.lines
	s.left, s.right = live.left, live.right
	s.cur, s.top, s.bot, s.lastAtEdge = live.cur, live.top, live.bot, live.lastAtEdge
	s.markAllDirty()
	for _, p := range r.pos.track {
		r.pos.now = append(r.pos.now, *p)
	}
	r.live, r.in = false, false
	if r.last.above = from; len(more) == 0 {
		r.last.total = s.hist.total
	}
	s.lookAbove(from, len(more) == 0)
	s.resized = true
	if r.line == "" {
		s.rep = repaint{} // no line that is drawn again
	}
}

// sameLookup does the resize as the last lookup did it, when the place is
// the same and nothing was scrolled off since.
func (s *Screen) sameLookup(live gridState, top Pos) bool {
	r, l := &s.rep, &s.rep.last
	if !l.again || l.top != top || live.hist.n > 0 || r.printed {
		return false
	}
	g := l.grid
	g.left, g.right = live.left, live.right
	g.lines, g.cur, g.top, g.bot, g.lastAtEdge = live.lines, live.cur, live.top, live.bot, live.lastAtEdge
	s.setGrid(g)
	s.setPositions(&l.pos)
	for i, t := range l.pos.track {
		*t = l.pos.was[i]
		r.pos.now = append(r.pos.now, *t)
	}
	s.markAllDirty()
	l.again, l.grid, l.pos = false, gridState{}, savedPos{}
	r.live, r.in = false, false
	s.lookAbove(l.above, true)
	s.resized = true
	return true
}

// lookAbove begins the look-out of drawnWhole for a line that starts at
// from, when that is in the history.
func (s *Screen) lookAbove(from Pos, ok bool) {
	s.above = lineAbove{}
	if to := s.hist.total; from.Line < to && ok {
		_, end := s.logical(to + int64(s.cur.y))
		n := 0
		for y := to; y <= end; y++ {
			n += len(appendText(nil, s.AbsLine(y)))
		}
		s.above = lineAbove{set: from.Line >= to-maxAbove, from: from, to: to, rest: n, track: s.rep.pos.track}
	}
}

// repaintErase does an ED 2 or 3 that comes in the middle of a repaint to
// the old grid: what it erases is not to go into the history.
func (s *Screen) repaintErase(mode int) {
	s.rep.last = lookup{} // it has what is erased now
	s.swapGrid()
	s.eraseDisplay(mode)
	if mode == 2 {
		s.cur.x, s.cur.y, s.cur.wrapNext = 0, 0, false
	}
	s.rep.line = s.cursorLine()
	s.savePositions()
	s.swapGrid()
}

func (s *Screen) savePositions() { s.rep.pos = s.positions(s.rep.pos.track) }

// positions returns a copy of all positions.
func (s *Screen) positions(track []*Pos) savedPos {
	s.alignMarks()
	p := savedPos{
		marks: append([]int64(nil), s.marks...), info: append([]promptInfo(nil), s.markInfo...),
		output: s.output, input: s.input, prompt: s.prompt, above: s.above, saved: s.primary.saved, track: track,
	}
	for _, pl := range s.gfx.placements {
		p.places, p.placeAt = append(p.places, pl), append(p.placeAt, Pos{pl.line, pl.Col})
	}
	for _, t := range track {
		p.was = append(p.was, *t)
	}
	return p
}

// setPositions puts back all of them but those of the front end.
func (s *Screen) setPositions(p *savedPos) {
	s.marks, s.markInfo = append(s.marks[:0], p.marks...), append(s.markInfo[:0], p.info...)
	s.output, s.input, s.prompt, s.above, s.primary.saved = p.output, p.input, p.prompt, p.above, p.saved
	s.gfx.empty = emptyRows{}
	for i, pl := range p.places {
		pl.line, pl.Col = p.placeAt[i].Line, p.placeAt[i].Col
	}
}

func (s *Screen) restorePositions() {
	p := &s.rep.pos
	s.setPositions(p)
	for i, t := range p.track {
		if i < len(p.now) && *t == p.now[i] { // else the front end moved it
			*t = p.was[i]
		}
	}
	p.now = nil
}

// Text without its blanks: a pseudo console adds and drops blanks and row
// ends where it rewraps, but not characters.

func textCell(c Cell) bool { return c.Width != 0 && c.Rune != 0 && c.Rune != ' ' && c.Rune != sizedPad }

func textless(l []Cell) bool {
	for _, c := range l {
		if textCell(c) {
			return false
		}
	}
	return true
}

func appendText(b []rune, l []Cell) []rune {
	for _, c := range l {
		if textCell(c) {
			b = append(b, c.Rune)
		}
	}
	return b
}

// cursorLine returns the text of the logical line the cursor is on, with
// the start of it that a repaint left in the history.
func (s *Screen) cursorLine() string {
	a, b := s.logical(s.hist.total + int64(s.cur.y))
	if s.above.set {
		a = min(a, s.above.from.Line)
	}
	var t []rune
	for n := max(a, b-maxAbove); n <= b; n++ {
		t = appendText(t, s.AbsLine(n))
	}
	return string(t)
}

// lastText returns the text of the last logical line that has any, looking
// back a few screens.
func (s *Screen) lastText() string {
	n := s.hist.total + int64(s.rows) - 1
	for first := max(n-int64(4*s.rows), s.FirstLine()); n > first && textless(s.AbsLine(n)); n-- {
	}
	a, b := s.logical(n)
	if s.above.set {
		a = min(a, s.above.from.Line)
	}
	var t []rune
	for ; a <= b; a++ {
		t = appendText(t, s.AbsLine(a))
	}
	return string(t)
}

// oldText is the text of the last rows of the old grid and its history.
type oldText struct {
	text   []rune
	at     []Pos // where each character is
	cursor int   // how many of them come before the cursor
	line   int   // and before the logical line it is on
}

// readOld reads all of the grid, and back into the history until there are
// want characters before the cursor.
func readOld(g gridState, want int) oldText {
	row := func(n int64) []Cell {
		if y := n - g.hist.total; y >= 0 {
			return g.lines[y]
		}
		return g.hist.at(g.hist.n + int(n-g.hist.total))
	}
	cur := g.hist.total + int64(g.cur.y)
	first, have := cur, 0
	for least := g.hist.total - maxAbove - int64(g.rows); ; first-- {
		have += len(appendText(nil, row(first)))
		if first <= g.hist.total && have >= want || first <= max(g.hist.total-int64(g.hist.n), least) {
			break
		}
	}
	var o oldText
	for n := first; n < g.hist.total+int64(g.rows); n++ {
		if n <= cur && (n == first || !wrappedLine(row(n-1))) {
			o.line = len(o.text)
		}
		for x, c := range row(n) {
			if !textCell(c) {
				continue
			}
			if n < cur || n == cur && (x < g.cur.x || g.cur.wrapNext) {
				o.cursor++
			}
			o.text, o.at = append(o.text, c.Rune), append(o.at, Pos{n, x})
		}
	}
	return o
}

// repaintTop returns the place in the old grid g that the top-left corner
// of the repainted grid live shows. Every row above it is to be in the
// history. The repaint ends by putting the cursor back, which tells the
// place even if a program has printed since (repaintCursor). If the text
// before the cursor isn't the same any more, the place is looked for by the
// text: it shows the rows around the cursor, so only where it takes in the
// cursor's place, first where the two cursors agree. Of several places that fit the last is taken, and
// when none does all of the old text counts as above: a row then shows
// twice sooner than it is lost. Where the text repeats itself the place
// can still be the wrong one.
func (s *Screen) repaintTop(live, g gridState, hidden, editing bool) Pos {
	var text []rune
	before := 0 // characters before the cursor
	for y, l := range live.lines {
		if y == live.cur.y {
			x := live.cur.x
			if live.cur.wrapNext {
				x = len(l)
			}
			before = len(text) + len(appendText(nil, l[:x]))
		}
		text = appendText(text, l)
	}
	// The console can cut off the end of the line the cursor is on, so the
	// cursor may be up to a row past what it shows.
	o := readOld(g, max(len(text), len(s.rep.before))+live.cols)
	screen := len(o.text) // the first character on the old screen
	for screen > 0 && o.at[screen-1].Line >= g.hist.total {
		screen--
	}
	lo, hi := max(o.cursor-len(text)-live.cols, 0), min(o.cursor, len(o.text)-1)
	if hidden {
		lo, hi = screen, len(o.text)-1
	}
	// With blank rows below it the repaint shows the end of the text.
	all := hidden && textless(live.lines[live.rows-1])
	agree := agreement(text, o.text[lo:])
	same := func(a int) int { return agree[a-lo] }
	end := func() Pos { // all of it is above, less the blank rows the grid ends in
		p := Pos{Line: g.hist.total}
		if n := len(o.at); n > 0 {
			p.Line = max(p.Line, o.at[n-1].Line+1)
		}
		if len(text) == 0 {
			p.Line = max(p.Line, g.hist.total+int64(g.cur.y-live.cur.y))
		}
		return p
	}
	sure, best := -1, 0
	if !hidden {
		sure = s.repaintCursor(o)
	}
	if sure >= len(o.text) {
		return end()
	}
	at := sure
	for a := hi; sure < 0 && a >= lo; a-- {
		n := same(a)
		if n == len(text) {
			if n == 0 || all && a+n < len(o.text) || !hidden && !editing && a+n < o.line {
				// It would not show the line the cursor was on: a new
				// line that starts like an old one.
				continue
			}
			// The last place, unless the cursors agree on another.
			if at < 0 || !hidden && a == o.cursor-before {
				at = a
			}
		}
		best = max(best, n)
	}
	// Text was added after the old text's end: where the two overlap most.
	// A few characters in the middle of a line can agree by chance.
	for a := lo; at < 0 && a <= hi; a++ {
		if n := same(a); a+n == len(o.text) && (n >= repaintPart || a <= o.line) {
			at = a
		}
	}
	// Text was drawn over since, as a progress bar is: the place that
	// agrees longest, and by a row at least, as one row can be like another.
	for a := hi; at < 0 && best > 0 && best >= firstRow(live.lines); a-- {
		if same(a) == best {
			at = a
		}
	}
	if n := len(o.text) - screen; at < 0 && n >= repaintPart && strings.Contains(string(text), string(o.text[screen:])) {
		// All that was on the old screen is there, below something new.
		return Pos{Line: g.hist.total}
	}
	if at < 0 {
		return end()
	}
	// Back over the blanks before the first character.
	p := o.at[at]
	y, x := 0, 0
	for y < len(live.lines) && textless(live.lines[y]) {
		y++
	}
	if y == len(live.lines) {
		return p
	}
	for !textCell(live.lines[y][x]) {
		x++
	}
	old := func(n int64) []Cell {
		if i := n - g.hist.total; i >= 0 {
			return g.lines[i]
		}
		return g.hist.at(g.hist.n + int(n-g.hist.total))
	}
	first := g.hist.total - int64(g.hist.n)
	for ; x > 0; x-- {
		if p.Col == 0 {
			if p.Line == first || !wrappedLine(old(p.Line-1)) {
				break
			}
			p = Pos{p.Line - 1, len(old(p.Line - 1))}
		}
		if textCell(old(p.Line)[p.Col-1]) || old(p.Line)[p.Col-1].Width == 0 {
			break
		}
		p.Col--
	}
	for ; y > 0 && p.Col == 0 && p.Line > first && textless(old(p.Line-1)); y-- {
		p.Line--
	}
	return p
}

// repaintSent is called when a cursor address has put the cursor where it
// is after the repaint. What the program prints from there on is new.
func (s *Screen) repaintSent() {
	r := &s.rep
	r.begun, r.sent, r.before, r.off = false, true, r.before[:0], 0
	for y, l := range s.primary.lines[:s.cur.y+1] {
		if y == s.cur.y {
			l = l[:s.cur.x]
		}
		r.before = appendText(r.before, l)
	}
}

// repaintCursor returns the place in the old text o of the first character
// that the repainted grid shows, by where the repaint has put the cursor:
// that is where it was, if the same text was before it. It returns -1 if
// that isn't so, or not known.
func (s *Screen) repaintCursor(o oldText) int {
	r := &s.rep
	at := o.cursor - len(r.before)
	if !r.sent || at < 0 || !slices.Equal(r.before, o.text[at:o.cursor]) {
		return -1
	}
	if r.printed {
		return at // what was scrolled off comes below what is above it
	}
	return min(at+r.off, len(o.text))
}

// agreement returns for every place in old how many characters of text
// are there: the Z-function of text followed by old, in linear time.
func agreement(text, old []rune) []int {
	z := make([]int, len(text)+len(old))
	at := func(i int) rune {
		if i < len(text) {
			return text[i]
		}
		return old[i-len(text)]
	}
	l, r := 0, 0
	for i := 1; i < len(z); i++ {
		n := 0
		if i < r {
			n = min(r-i, z[i-l])
		}
		for n < len(text) && i+n < len(z) && at(n) == at(i+n) {
			n++
		}
		z[i] = n
		if i+n > r {
			l, r = i, i+n
		}
	}
	return z[len(text):]
}

// firstRow returns how many characters the first row with text has, with
// the rows it may go on in: at 13 columns "output line 307" and "output
// line 308" have the first row in common and are two lines still.
func firstRow(lines [][]Cell) int {
	n := 0
	for _, l := range lines {
		n += len(appendText(nil, l))
		if n > 0 && !textCell(l[len(l)-1]) {
			break
		}
	}
	return n
}

// repaintPart is how many characters have to agree for text to be taken
// for a part of other text.
const repaintPart = 8

// cut puts every row before top into the history, and the rows more after
// them, and drops the others. A row that top is in the middle of is cut
// there: the rest of it is at the start of the next row, as the console
// wraps it. pts move with their text.
func (w *reflower) cut(top Pos, more [][]Cell, pts []*Pos) [][]Cell {
	var last []Cell // the row top cuts
	w.toHist = true
	if n := top.Line - w.hist.total; n >= 0 {
		n := min(int(n), len(w.scr))
		for _, l := range w.scr[:n] {
			w.emit(l)
		}
		if top.Col > 0 && n < len(w.scr) {
			last = w.scr[n]
		}
	} else {
		for range min(-n, int64(w.hist.n)) {
			last = w.hist.pop()
		}
		if top.Col == 0 {
			last = nil
		}
	}
	add := int64(len(more))
	if last != nil {
		if top.Col < len(last) {
			fillCells(last[top.Col:], blank(Style{}))
		}
		last[len(last)-1].Wrapped = false
		w.emit(last)
		add++
	}
	for _, l := range more {
		var no []*Pos
		w.line(l, false, 0, no)
	}
	for _, p := range pts {
		switch {
		case p.Less(top):
		case p.Line == top.Line:
			*p = Pos{p.Line + add, p.Col - top.Col}
		default:
			p.Line += add
		}
	}
	return nil
}

// repaintStop ends the wait for the rest of a repaint during a Write:
// what has come of it is taken for all of it.
func (s *Screen) repaintStop() {
	if s.rep.in {
		s.takeRepaint()
	}
	s.rep = repaint{}
}

// repaintSettle ends a repaint, as repaintStop does, before something that
// a second lookup could not keep: a position on the new grid, or an erase.
func (s *Screen) repaintSettle() {
	if s.rep.on && s.buf == s.primary && (s.rep.in || !s.rep.live) {
		s.repaintStop()
	}
}

// repaintDrop forgets a repaint that did not become whole, between
// Writes. The screen is the old grid still, and keeps all it has. Rows of
// the new one that are not the start of a repaint of that, nor the edited
// line, are what a program has printed meanwhile, and go below it.
func (s *Screen) repaintDrop() {
	r := s.rep
	s.rep = repaint{}
	if !r.live {
		return
	}
	g := r.other
	s.cur.style, s.cur.charset, s.cur.gl, s.cur.link = g.cur.style, g.cur.charset, g.cur.gl, g.cur.link
	var rows [][]Cell
	for i := range g.hist.n {
		rows = append(rows, append([]Cell(nil), g.hist.at(i)...))
	}
	end := g.rows
	for end > 0 && textless(g.lines[end-1]) {
		end--
	}
	rows = append(rows, g.lines[:end]...)
	below := g.cur.y >= end // the cursor is on a new row

	// What of it is in the old text.
	texts, all := make([]string, len(rows)), 0
	for i, l := range rows {
		texts[i] = string(appendText(nil, l))
		all += len(texts[i])
	}
	old := string(readOld(s.grid(), all).text)
	seen := len(rows)
	for seen > 0 && !strings.Contains(old, strings.Join(texts[:seen], "")) {
		seen--
	}
	var more [][]Cell
	for i := seen; i < len(rows); i++ {
		if l := rows[i]; !textless(l) && (r.line == "" || !strings.Contains(r.line, texts[i])) {
			if s.sized.any {
				l, _ = s.plainRow(l)
			}
			more = append(more, l)
		}
	}
	if len(more) == 0 {
		return
	}
	more, _, _ = rewrap(more, 0, 0, s.cols, 0, nil)
	y := s.rows - 1
	for y > s.cur.y && textless(s.primary.lines[y]) {
		y--
	}
	next := func() {
		if y++; y == s.rows {
			y--
			s.scrollUp(0, y, 1)
		}
	}
	for _, l := range more {
		next()
		clear(s.primary.lines[y])
		copy(s.primary.lines[y], l)
	}
	if below {
		next()
	}
	s.cur.x, s.cur.y, s.cur.wrapNext = min(g.cur.x, s.cols-1), y, false
	s.markAllDirty()
}

// lineAbove is the start of the line being edited when a repaint shows
// only the end of it: the history lines from from.Line to before to. The
// console has no history, so to a program the start is gone, and it draws
// the whole line again, at once or at the next key. The history would then
// have the start twice.
type lineAbove struct {
	set   bool
	from  Pos
	to    int64
	rest  int  // how many characters the rest of the line had
	again bool // the program has sent the cursor somewhere since
	track []*Pos
}

// maxAbove bounds the rows of the start of a line: it is looked for after
// each Write.
const maxAbove = 1000

// drawnWhole looks for the start of the line in what follows it, and
// takes it out of the history when it finds it. The program can leave out
// its prompt, as cmd does, which then stays. It has to have sent the
// cursor to where the line starts: output that goes on after the line can
// look like the line too. The look-out ends when the cursor leaves the
// line.
func (s *Screen) drawnWhole() {
	a := &s.above
	if a.to > s.hist.total || a.from.Line < s.FirstLine() {
		*a = lineAbove{}
		return
	}
	if !a.again {
		if _, end := s.logical(a.to); !s.rep.on && s.hist.total+int64(s.cur.y) > end {
			*a = lineAbove{}
		}
		return
	}
	var start, now []rune
	var at []Pos
	for n := a.from.Line; n < a.to; n++ {
		for x, c := range s.AbsLine(n) {
			if textCell(c) && (n > a.from.Line || x >= a.from.Col) {
				start, at = append(start, c.Rune), append(at, Pos{n, x})
			}
		}
	}
	for n := a.to; n <= s.LastLine() && len(now) < len(start)+a.rest; n++ {
		now = appendText(now, s.AbsLine(n))
	}
	for i := range start {
		k := len(start) - i
		if i > 0 && k < repaintPart {
			return
		}
		if i > 0 && !strings.ContainsRune(promptEnds, start[i-1]) {
			continue
		}
		// In a line that repeats itself the rest alone can look like that, but
		// it is shorter. A few characters can have been deleted since.
		if len(now) < a.rest+k-min(k, repaintPart)+1 || k > len(now) || !slices.Equal(start[i:], now[:k]) {
			continue
		}
		from := at[i]
		if from.Col > 0 && !textless(s.AbsLine(from.Line)[:from.Col]) {
			// Keep the prompt's row, without the rest.
			from.Line++
			s.cutHistory(at[i])
		}
		s.dropHistory(from.Line, a.to, a.track)
		*a = lineAbove{}
		return
	}
}

// promptEnds is the characters a prompt that is not drawn again can end
// in.
const promptEnds = ">$#%:"

// cutHistory blanks a history line from p on.
func (s *Screen) cutHistory(p Pos) {
	h := &s.hist
	s.histEdits++
	var after [][]Cell
	for h.total > p.Line {
		after = append(after, h.pop())
	}
	for i := len(after) - 1; i >= 0; i-- {
		l := after[i]
		if i == len(after)-1 {
			fillCells(l[p.Col:], blank(Style{}))
			l[len(l)-1].Wrapped = false
		}
		h.push(l)
	}
}
