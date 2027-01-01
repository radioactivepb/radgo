package vt

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Resizing in step with a shell's redraw.
//
// A shell told of a new size draws its prompt and the line being edited
// again: it goes up from the cursor as many rows as it counted when it
// last drew, erases, and writes for the size it has just read. The rows
// it counts are rows of the grid as it was when they were written, so
// the one moment at which the grid can take the new size without the
// shell and the screen ever disagreeing is between those two halves:
// after the shell has gone up and erased, before the first character it
// writes for the new size. ResizeAtRedraw resizes then. The front end
// gives the pty its new size and calls ResizeAtRedraw with the same
// size; the screen keeps its old size until the redraw comes in the
// output, whenever that is and whatever else is still on its way.
//
// The start of a redraw is known by a sign in the output, which differs
// between shells (SetShell), or by an OSC 133 A prompt mark. The
// resize is done when the next character is printed: by then the shell
// has gone up to where its drawing starts. What is left of the old
// drawing from there down is erased first, as the shell is about to
// write all of it again and would leave what a narrower grid wrapped
// into more rows than it counts.
type pendingSize struct {
	set, armed bool
	hidden     bool // the cursor was hidden when the size was given
	// line is the line the cursor was on when the size was given, for a
	// pseudo console: the cursor may leave it before the repaint begins. It
	// is the one the last repaint was looked up with when this size came
	// so soon after it that the line may not be drawn again yet.
	line       string
	drawn      bool // line is the cursor's own, and all there
	home       bool // the cursor was in the top-left corner then
	cols, rows int
	track      []*Pos
	// bound is the first row the shell may have drawn last time, taken
	// when the sign of its redraw came: -1 when that is not known.
	bound int64
	// moved is promptDraw.moved then.
	moved bool
	// top is the topmost line the shell has erased from column 0 since
	// the sign: where it went up to before it draws. See redrawClears.
	top int64
}

// redrawSign is how a shell's output shows that it starts to draw its
// prompt and command line again.
type redrawSign uint8

const (
	// redrawErases: the shell first erases from column 0, to the end of
	// the line or of the screen, as bash does.
	redrawErases redrawSign = iota
	// redrawErasesScreen: only an erase to the end of the screen from
	// column 0 counts, for a shell that erases single lines in the
	// middle of a redraw too, as zsh does.
	redrawErasesScreen
	// redrawMarked is an OSC 133 A, which counts for any shell.
	redrawMarked
)

// redrawSign is the sign of the shell that SetShell has told of.
func (s *Screen) redrawSign() redrawSign {
	if s.shell == ShellZsh {
		return redrawErasesScreen
	}
	return redrawErases
}

// ResizeAtRedraw resizes the screen to cols by rows when the shell next
// starts to draw its prompt again, as it does once it has been told of
// that size. Call it while the shell is editing its
// command line (SetShellEditing) and the primary screen is shown; track
// is as for Resize, and the positions must stay valid until the resize
// is done or cancelled. TakeResized reports when it has been done. A
// second call replaces the first.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) ResizeAtRedraw(cols, rows int, track ...*Pos) {
	line := s.rep.line
	s.repaintDrop()
	s.countLine()
	drawn := line == ""
	if drawn && s.repaints {
		line = s.cursorLine() // the program may leave it before it draws
	}
	s.pend = pendingSize{set: true, line: line, drawn: drawn, home: s.cur.x == 0 && s.cur.y == 0, cols: max(cols, 1), rows: max(rows, 1), hidden: !s.modes.CursorVisible, track: track}
}

// CancelResize forgets the size given to ResizeAtRedraw, if it has not
// been taken yet.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) CancelResize() {
	s.pend = pendingSize{}
	s.repaintDrop()
}

// ResizePending reports whether a size given to ResizeAtRedraw has not
// been taken yet.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) ResizePending() bool { return s.pend.set || s.rep.live }

// redrawStarts notes that the shell has started to draw its prompt
// again. It is called before the erase or mark that shows it is acted
// on.
func (s *Screen) redrawStarts(sign redrawSign) {
	if sign != s.redrawSign() && sign != redrawMarked {
		return
	}
	p := &s.pend
	if !p.set || s.repaints || s.buf != s.primary {
		return
	}
	here := s.hist.total + int64(s.cur.y)
	if p.armed {
		p.top = min(p.top, here)
		return
	}
	s.settleCleared(0) // it may move the lines taken note of here
	here = s.hist.total + int64(s.cur.y)
	p.armed, p.top = true, here
	p.bound, p.moved = -1, true
	// A shell that uses bracketed paste has it on at its prompt. With it
	// off, what draws is a command of the shell's own that reads keys,
	// and nothing above it is the prompt's.
	if d := &s.prompt; d.set && !d.partial && (s.modes.BracketedPaste || !s.pasteSeen) {
		p.moved = d.moved
		p.bound = d.at.Line
		if d.at.Col > 0 {
			p.bound++ // the row is shared with the end of a command's output
		}
	}
}

// redrawClears is an erase of the whole screen with the cursor in its
// top-left corner, after the sign of a redraw and before anything is
// printed. bash from 5.3 on sends that, after it has gone up over its
// old drawing and erased it row by row, when the line will be taller
// than the window at the new size: all of such a window is the line's.
// That is said of the window the shell knows, though, not of this grid,
// which still has the old size and may show output above the line. So
// the erase is not done: the drawing starts where the shell went up to,
// as it does for a shell that draws from there without clearing, and
// the size is taken now.
func (s *Screen) redrawClears() bool {
	p := &s.pend
	if !p.armed || s.repaints || s.redrawSign() != redrawErases || s.buf != s.primary || s.cur.x != 0 || s.cur.y != 0 {
		return false
	}
	// As in redrawStarts: with bracketed paste off in a shell that uses
	// it, a command of the shell's own draws, and its clear is one.
	if !s.modes.BracketedPaste && s.pasteSeen {
		return false
	}
	if y := p.top - s.hist.total; y >= 0 && y < int64(s.rows) {
		s.cur.y = int(y)
	}
	s.cur.wrapNext = false
	s.redrawResize()
	return true
}

// promptErases reports whether an erase of the whole screen is by a shell at
// its prompt, that draws it again from the top, and if so, whether a line
// break has come that is not the drawing's: see promptClears.
func (s *Screen) promptErases() (ok, other bool) {
	d := &s.prompt
	if !d.set || s.repaints || s.cur.x != 0 || s.cur.y != 0 {
		return false, false
	}
	// bash's prompt can have rows of its own above the last, and a job
	// may have printed lines since it was drawn.
	other = d.moved && (s.shell == ShellZsh || d.lfs-d.breaks > d.own)
	if other && (s.shell == ShellZsh || !s.modes.BracketedPaste) {
		return false, false
	}
	return s.modes.BracketedPaste || !s.pasteSeen, other
}

// promptClears is an erase of the whole screen from its top-left
// corner by a shell at its prompt, with no size waiting: Ctrl+L, or
// bash from 5.3 on before each drawing of a line taller than the
// window. The shell draws its prompt and line again from the top after
// it. Rows of the screen above where its drawing started are output.
// Ctrl+L asks for them to be erased, bash's own clear does not, and the
// drawing that follows tells which it was: see settleCleared. Until then
// they are held in Screen.cleared. Rows of the drawing that are
// in the history already, the top of a line taller than the window,
// would stay there as a copy each time. They are probably the
// drawing's, but output with no line break looks the same, so they
// stay where they are and dropCopy decides. It reports whether it has
// seen to what is kept.
//
// After a line break that is not the drawing's the rows are not known
// apart. With bash those above the last such line break are held all the
// same, and rows of its drawing among them may stay as a copy (what a job
// has printed after its last line break goes with the clear). Otherwise it
// is the clear it says. A shell that has bracketed paste on is known to be
// at its prompt; so is one that never had it on, as long as no such line
// break has come. All of it goes for a prompt marked redraw=0 too: that is
// about a Resize, and says nothing of a clear.
func (s *Screen) promptClears() bool {
	d := &s.prompt
	ok, other := s.promptErases()
	if !ok {
		return false
	}
	s.settleHeld(true)
	s.settleCleared(0)
	total := s.hist.total
	from, to, length := d.copyFrom, d.copyTo, d.copyLen
	switch {
	case to > from && to == d.at.Line && to == total && s.drawn(to, 1) == 0:
		// Nothing drawn since the last clear, as between the two
		// that bash sends for Ctrl+L: its rows are still to decide.
	case d.copyBurst:
		// The drawing after the last clear is all there by now.
		s.dropCopy(0)
		d, total = &s.prompt, s.hist.total
		fallthrough
	default:
		from, to, length = 0, 0, 0
	}
	bound := d.at.Line
	if d.at.Col > 0 {
		bound++ // the row is shared with the end of a command's output
	}
	if other {
		bound = max(bound, d.after.Line)
	}
	lo := max(bound, s.FirstLine())
	if !other && to == 0 && lo < total && total-lo <= heldMax {
		// All of the old drawing, for dropCopy to compare with.
		from, to, length = lo, total, s.drawn(lo, math.MaxInt)
	}
	var was []rune
	if other {
		for n := max(d.at.Line, s.FirstLine(), total-heldMax); n < total+int64(s.rows); n++ {
			was = squeezed(was, s.AbsLine(n))
		}
	}
	if y := int(min(bound-total, int64(s.rows))); y > 0 {
		s.holdCleared(y, s.drawn(bound, math.MaxInt))
	} else {
		s.endHistoryLine()
	}
	if other && len(s.cleared.rows) > 0 && total-d.at.Line <= heldMax {
		s.cleared.was = was
	}
	s.cleared.sure = s.edit.due && s.edit.answers || s.edit.home // never so for Ctrl+L
	s.cleared.line, s.cleared.copies = s.edit.line, slices.Clone(s.copies)
	own, guessed, marked := d.own, d.guessed, d.marked
	s.promptStarts(d.partial)
	d = &s.prompt
	d.own, d.first, d.guessed, d.marked = own, s.shell == ShellZsh, guessed, marked
	d.copyFrom, d.copyTo, d.copyLen, d.copyBurst = from, to, length, to > from
	return true
}

// clearedRows are the rows a clear at the prompt took off the screen, the
// top ones of it, with what was known of them, until settleCleared.
type clearedRows struct {
	rows [][]Cell
	at   int64 // the line of the screen's first row at the clear
	old  int   // the characters of the shell's drawing before the clear
	// small is how many Writes in a row were shorter than keyEcho.
	small int
	// was is the text from where the prompt started, when something else had
	// printed a line break there, so that old says nothing: see drawnBefore.
	was []rune
	// sure: the shell cleared the screen on its own for a new size.
	sure bool
	// line is editRows.line and copies are Screen.copies, which can be on
	// the rows.
	line   Pos
	copies []lineCopy
	// marks are the prompts on the rows, outs where the output of older
	// ones starts on them.
	marks []int64
	info  []promptInfo
	outs  map[int64]Pos
	// own: the last of marks is that of the prompt itself.
	own      bool
	images   []*Placement
	relative []*Placement // those relative to them, or on the rows themselves
	// The last command's output: see Screen.output.
	output      [2]Pos
	outputState uint8
}

// holdCleared takes the first y rows of the screen, which are about to be
// erased. old is how many characters the shell's drawing below them has.
func (s *Screen) holdCleared(y, old int) {
	c := clearedRows{
		rows: copyLines(s.primary.lines[:y]), at: s.hist.total, old: old,
		output: s.output, outputState: s.outputState,
	}
	end := c.at + int64(y)
	if n := len(s.marks); n > 0 && s.prompt.marked && !s.prompt.unmarked {
		m := s.marks[n-1]
		c.own = m >= max(c.at, s.prompt.at.Line) && m < end
	}
	c.rows[y-1][s.cols-1].Wrapped = false // the prompt does not go on from it
	s.alignMarks()
	for i, m := range s.marks {
		if out := s.markInfo[i].out; m >= c.at && m < end {
			c.marks, c.info = append(c.marks, m), append(c.info, s.markInfo[i])
		} else if m < c.at && out.Line >= c.at {
			if c.outs == nil {
				c.outs = map[int64]Pos{}
			}
			c.outs[m] = out
		}
	}
	for _, p := range s.gfx.placements {
		if !p.alt && p.line < end && p.line+int64(p.Rows) > c.at {
			c.images = append(c.images, p)
		}
	}
	s.locateReal(func(p *Placement) {
		if p.line < end && p.line+int64(p.Rows) > c.at || slices.Contains(c.images, p.root()) {
			c.relative = append(c.relative, p)
		}
	})
	s.cleared = c
}

// settleCleared decides about the rows that a clear at the prompt took
// off the screen. It is called at the end of a Write of size bytes that
// had the clear in it or came after it, and with 0 when no more of the
// shell's drawing is to be waited for.
//
// bash from 5.3 on clears the screen on its own when the line has become
// taller than the window, as by a paste, and then draws as much of it as
// the window holds, to the last row. Nobody asked for the output above
// to be erased, so it goes into the history. The same goes for rows that
// bash cleared before it drew for a new size (clearedRows.sure). After
// Ctrl+L a shell draws what was there before, and as there was output above that, it does not
// fill the window: the rows were cleared by the user, who may not want
// them to be found in the history, and are forgotten. (SetClearKeeps
// keeps them, and all else that is cleared.)
//
// The drawing can come in any number of Writes. While it is shorter than
// the old one, or longer without filling the window, the rest of it is
// waited for, but not once keys are typed. When it is as long (or, after a
// job has printed, reads the same: see drawnBefore) it is the old one
// again, unless the Write was a full piece (see dropCopy; a Linux terminal also gives a
// reader at most 4095 bytes at once) and more may follow.
func (s *Screen) settleCleared(size int) {
	c := &s.cleared
	if len(c.rows) == 0 {
		return
	}
	if c.sure || s.clearFilled() {
		s.putBackCleared()
	} else if size > 0 {
		if c.small++; size >= keyEcho {
			c.small = 0
		}
		n := s.drawn(c.at, c.old+1)
		switch {
		case size%stdioBuf != 0 && size%stdioBuf != stdioBuf-1 && s.drawnBefore():
			// The old drawing again, all of it.
		case n != c.old && c.small < keyEchoes:
			return
		case size%stdioBuf == 0 || size%stdioBuf == stdioBuf-1:
			return
		}
	}
	if s.hist.total == c.at {
		s.endHistoryLine() // it does not go on in the drawing
	}
	s.cleared = clearedRows{}
}

// drawnBefore reports whether what the shell has drawn since the clear is
// what was there before it but for something in the middle, which is what a
// job printed: that is the old prompt and line again, as after Ctrl+L.
func (s *Screen) drawnBefore() bool {
	was := s.cleared.was
	if len(was) == 0 || s.buf != s.primary || blankRow(s.primary.lines[s.cur.y]) {
		return false // a row of the line is still to come
	}
	var now []rune
	for n := s.cleared.at; n < s.hist.total+int64(s.rows) && len(now) <= len(was); n++ {
		now = squeezed(now, s.AbsLine(n))
	}
	if len(now) == 0 || len(now) > len(was) {
		return false
	}
	i, j := 0, 0
	for i < len(now) && now[i] == was[i] {
		i++
	}
	for j < len(now) && now[len(now)-1-j] == was[len(was)-1-j] {
		j++
	}
	return i > 0 && i+j >= len(now)
}

// keyEcho is more bytes than a shell answers a typed character with. One
// or two Writes shorter than that can be a piece of a tall line's drawing,
// cut by the size of a buffer; keyEchoes in a row are somebody typing.
const (
	keyEcho   = 32
	keyEchoes = 3
)

// clearFilled reports whether the drawing that came after a clear at the
// prompt has filled the window the shell knows. That can be lower than
// the grid, while the pty has yet to be given the grid's size.
func (s *Screen) clearFilled() bool {
	if s.buf != s.primary {
		return false
	}
	if s.hist.total > s.cleared.at {
		return true
	}
	rows := s.rows
	if s.ptyRows > 0 {
		rows = min(rows, s.ptyRows)
	}
	if s.pend.set {
		rows = min(rows, s.pend.rows)
	}
	for _, l := range s.primary.lines[rows-1:] {
		if !blankRow(l) {
			return true
		}
	}
	return false
}

// putBackCleared puts the rows held into the history as they were, above
// the drawing that came after them.
func (s *Screen) putBackCleared() {
	c := s.cleared
	if c.at < s.FirstLine() {
		return // the history is full of what came after them
	}
	s.insertRows(c.at, c.rows, nil)
	s.scrolled += len(c.rows)
	if c.sure { // right after the clear
		s.edit.line, s.copies = c.line, c.copies
	}
	// What was on the rows has its old line numbers again.
	i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] >= c.at })
	for j := range i {
		if out, ok := c.outs[s.marks[j]]; ok {
			s.markInfo[j].out = out
		}
	}
	s.marks = slices.Insert(s.marks, i, c.marks...)
	s.markInfo = slices.Insert(s.markInfo, i, c.info...)
	if p := &s.prompt; c.own && p.set {
		// The prompt's first rows are back with its mark: bash draws only
		// the last one again before a tall line. So B marks nothing there.
		p.unmarked = false
		if j, ok := slices.BinarySearch(s.marks, p.at.Line); ok && p.remarked {
			s.marks, s.markInfo = slices.Delete(s.marks, j, j+1), slices.Delete(s.markInfo, j, j+1)
			p.remarked = false
		}
	}
	if s.outputState != 1 {
		s.output, s.outputState = c.output, c.outputState
	}
	hasImage := func(img *Image) bool {
		// It can have gone with its last placement at the clear.
		return s.gfx.images[img.ID] == img ||
			(img.own || img.cleared) && s.gfx.images[img.ID] == nil && s.addImage(img)
	}
	for _, p := range c.images {
		if len(s.gfx.placements) >= maxPlacements {
			break
		}
		if hasImage(p.Image) {
			s.addPlacement(p)
		}
	}
	for _, p := range c.relative {
		if len(s.gfx.relative) >= maxPlacements {
			break
		}
		if p.gone && hasImage(p.Image) {
			s.addRelative(p)
		}
	}
	s.dropOrphans() // whose parents did not come back
}

// drawn is how many characters there are from line n on. It stops
// counting at limit.
func (s *Screen) drawn(n int64, limit int) (k int) {
	for ; n < s.hist.total+int64(s.rows) && k < limit; n++ {
		k += len(squeezed(nil, s.AbsLine(n)))
	}
	return k
}

// stdioBuf is the size of the buffer a C program's standard output has
// for a terminal, or a divisor of it: a shell's drawing that is larger
// reaches the terminal in pieces of a multiple of this size, all but
// the last. (bash 5.3 on Linux: 1024.)
const stdioBuf = 1024

// dropCopy decides about the rows of the history that promptClears took
// for the top of the shell's last drawing. It is called at the end of a
// Write of size bytes while the drawing that followed the clear may
// still be coming. If the new drawing starts with the text of those
// rows and is as long as the old one was, but for a few characters
// typed or deleted, it is the old drawing again and they were its
// copy: they go. In every other case they stay.
//
// The drawing is the shell's own burst of output after its clear, and
// nothing later: what comes afterwards may be a job's, which is not a
// copy of the prompt even where it repeats what it printed before. A
// burst larger than the shell's output buffer comes in pieces that a
// fast reader gets one by one. Each piece but the last fills the
// buffer, so after a Write of a multiple of that size with less than
// the old drawing there, the decision waits for the next. Any other
// size ends the burst, and so does more text than the old drawing had.
func (s *Screen) dropCopy(size int) {
	d := &s.prompt
	from, to, length := d.copyFrom, d.copyTo, d.copyLen
	d.copyFrom, d.copyTo, d.copyLen, d.copyBurst = 0, 0, 0, false
	if to <= from || d.moved || to != d.at.Line || to > s.hist.total || from < s.FirstLine() {
		return
	}
	// The same drawing scrolls as many rows into the history as the
	// old one had there. With more, and be they blank, it is something
	// else, and the burst is over.
	if s.hist.total-to > to-from+1 {
		return
	}
	// To the end of the screen: at a second clear the cursor is in the
	// corner again.
	n := s.drawn(to, length+heldSlack+1)
	switch {
	case n > length+heldSlack:
		return
	case n < length-heldSlack:
		if size > 0 && size%stdioBuf == 0 {
			d.copyFrom, d.copyTo, d.copyLen, d.copyBurst = from, to, length, true
		}
		return
	}
	var want, got []rune
	for n := from; n < to; n++ {
		want = squeezed(want, s.AbsLine(n))
	}
	for n := to; n < s.hist.total+int64(s.rows); n++ {
		got = squeezed(got, s.AbsLine(n))
	}
	if len(want) == 0 || !strings.HasPrefix(string(got), string(want)) || repeats(want) {
		return
	}
	s.dropHistory(from, to, nil)
}

// repeats reports whether text is the same few characters over and
// over, as the dots of a progress display or a line a job prints again
// and again without a line break. Such rows could be that job's output
// as well as the shell's drawing, which the same output after the
// clear would then look like: they are not taken for a copy. A typed
// line that reads so leaves its copy.
//
// The start is left out, where a prompt would be. The rest counts as
// repeating when, moved by some period of up to repeatMax characters,
// it falls on itself but for fewer than one character in two rounds
// (and in 64 characters):
// a counter that changes once does not hide the repeating, and a list
// of numbered names, which differ in every round, is not one.
func repeats(text []rune) bool {
	const lead, window, repeatMax = 64, 2048, 256
	t := text
	if len(t) > 2*lead {
		t = t[lead:]
	} else {
		t = t[len(t)/2:]
	}
	if len(t) > window {
		t = t[:window]
	}
	for p := 1; p <= repeatMax && 2*p <= len(t); p++ {
		same := 0
		for i := p; i < len(t); i++ {
			if t[i] == t[i-p] {
				same++
			}
		}
		if n := len(t) - p; (n-same)*max(2*p, 64) < n {
			return true
		}
	}
	return false
}

// redrawResize does the resize of ResizeAtRedraw: the shell is about to
// print the first character of its new drawing.
func (s *Screen) redrawResize() {
	p := s.pend
	s.pend = pendingSize{}
	// Rows still held from the last drawing stay held for this one: a
	// shell shows less of a prompt in a window it has no room in, and
	// all of it again in the next that has.
	held, on := s.prompt.held, s.heldStill()
	s.prompt.held, s.prompt.heldPos = nil, nil
	// Rows of the shell's last drawing that are in the history are out
	// of its reach: it went up as far as the top of the screen and
	// draws all of it again from there. They are dropped, or a prompt
	// taller than the window would leave a copy of its top in the
	// history each time it is drawn. Dropping a row that is not the
	// shell's loses output for good, where leaving one of its rows is
	// only a copy, so:
	//
	//   - Nothing above where the screen last saw the shell start to
	//     draw goes (see promptStarts). When it saw no start, nothing
	//     goes.
	//   - While no line break has come since that start but the
	//     drawing's own (see promptDraw.moved), the rows from there
	//     are the drawing and what was typed into it, and go.
	//   - After any other line break, output of another program may be
	//     among them. They are taken out and held until the new
	//     drawing shows their text again, and put back if it does not:
	//     see settleHeld. Too many to be a prompt, they stay.
	if total := s.hist.total; !s.repaints && s.buf == s.primary && s.cur.y == 0 && p.bound >= 0 && p.bound < total {
		lo := max(p.bound, s.FirstLine())
		switch {
		case !p.moved && !s.longerThan(lo):
			s.dropHistoryFrom(lo, p.track)
			s.pull = true
		case total-lo <= heldMax-int64(len(held)):
			on = s.posOn(on, lo, total, len(held), p.track)
			for n := lo; n < total; n++ {
				l := s.AbsLine(n)
				if st := s.editStash; st != nil && s.edit.redraw {
					// A Resize cut it, and the history is all that keeps it.
					if o := st.uncut(n, l); o != nil {
						l = o
					}
				}
				held = append(held, append([]Cell(nil), l...))
			}
			s.dropHistoryFrom(lo, p.track)
			s.pull = true
		}
	}
	// Rows above that may be left of bash's drawing go when it has drawn.
	if a, ok := s.lineAgain(p.armed); ok {
		s.copyAbove(a)
	}
	// Nothing of the prompt is left for Resize to keep count of: the
	// shell has erased it and stands where it starts.
	editing := s.shellEditing
	if editing && !s.repaints && s.cur.x == 0 {
		for y := s.cur.y; y < s.rows; y++ {
			for x := range s.cols {
				s.setCell(x, y, blank(Style{}))
			}
		}
	}
	if editing && !s.repaints && s.cur.x == 0 {
		s.endLineAbove()
	}
	s.shellEditing = false
	s.Resize(p.cols, p.rows, p.track...)
	if s.ptyRows > 0 {
		s.ptyRows = p.rows // the pty had this size first
	}
	s.pull = false
	s.shellEditing = editing
	if editing && !s.repaints {
		// This is where the shell's drawing starts now.
		d := s.prompt
		s.promptStarts(d.set && d.partial)
		s.prompt.guessed, s.prompt.sized = d.set && d.guessed, true
		s.prompt.marked, s.prompt.unmarked = d.set && d.marked, d.set && d.unmarked
		if s.redrawSign() == redrawErasesScreen {
			s.prompt.own, s.prompt.first = s.promptOwn, true
		}
		for i := range on {
			on[i].now = on[i].at()
		}
		s.prompt.held, s.prompt.heldTrack, s.prompt.heldPos = held, p.track, on
		held = nil
		if s.cur.x == 0 && s.atReadline() {
			s.editStarts()
		}
	}
	if len(held) > 0 {
		s.putBack(s.hist.total+int64(s.cur.y), held, p.track, on)
	}
	s.resized = true
}

// squeezed is the text of rows without its blanks.
func squeezed(b []rune, rows ...[]Cell) []rune {
	for _, l := range rows {
		for _, c := range l {
			if c.Width != 0 && c.Rune != 0 && c.Rune != ' ' {
				b = append(b, c.Rune)
			}
		}
	}
	return b
}

// heldDrawn reports whether the shell's drawing, from where it started
// to the cursor's row, shows the text of the rows held back.
func (s *Screen) heldDrawn() bool {
	d := &s.prompt
	want := squeezed(nil, d.held...)
	if len(want) == 0 {
		return true
	}
	var got []rune
	for n := max(d.at.Line, s.FirstLine()); n <= s.hist.total+int64(s.cur.y); n++ {
		got = squeezed(got, s.AbsLine(n))
	}
	// The copies are of the top of the drawing, so that is where their
	// text is, but for a few characters the shell left out of a prompt
	// it had no room for. Text found further down is something printed
	// later that happens to read the same.
	i := strings.Index(string(got), string(want))
	return i >= 0 && utf8.RuneCountInString(string(got)[:i]) <= heldSlack
}

// ShellChanged says that another shell edits at the terminal than the
// one before, as when one was started from the other: call it then besides
// SetShell, also when both are of the same kind. Whether the last one used
// bracketed paste says nothing about this one. One that was started from a
// shell with integration runs as a command there (OSC 133 C), and its prompt
// is no output all the same.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) ShellChanged() {
	s.pasteSeen = s.modes.BracketedPaste
	s.innerShell = s.outputState == 1
}

// heldMax is how many rows are held back at most. A prompt and a typed
// line have fewer.
const heldMax = 1000

// heldSlack is how many characters of the new drawing may come before
// the text of the rows held back.
const heldSlack = 8

// drawnAgain is called at an erase to the end of the screen. When the
// shell, having drawn its prompt for a new size, has gone up to the top of
// the screen and erases there to draw all of it once more, the rows of the
// drawing that have scrolled into the history are out of its reach, as in
// redrawResize, and are dropped, but only while no line break has come
// except the drawing's own.
func (s *Screen) drawnAgain() {
	d, total := &s.prompt, s.hist.total
	if !d.sized || s.shell != ShellZsh || s.pend.armed || d.partial || d.moved || !s.shellEditing || s.buf != s.primary ||
		s.cur.x != 0 || s.cur.y != 0 || s.up.to != total || d.at.Line >= total || !s.atPrompt() || s.longerThan(d.at.Line) {
		return
	}
	s.settleHeld(true) // it may move the lines
	bound := d.at.Line
	if d.at.Col > 0 {
		bound++ // the row is shared with the end of a command's output
	}
	s.dropHistoryFrom(max(bound, s.FirstLine()), nil)
	marked, unmarked := d.marked, d.unmarked
	s.promptStarts(false)
	s.prompt.own, s.prompt.first, s.prompt.sized = s.promptOwn, true, true
	s.prompt.marked, s.prompt.unmarked = marked, unmarked
}

// settleHeld decides about the rows redrawResize took out of the
// history as most likely copies of the prompt. When the drawing shows
// their text, copies they were, and they are gone. Otherwise, and at
// last, they are something else and go back above the drawing: it is
// better to keep a copy of a prompt than to lose a row of output. At
// the end of a Write only a drawing that shows them decides, since the
// rest of it may still come.
func (s *Screen) settleHeld(last bool) {
	d := &s.prompt
	if len(d.held) == 0 {
		return
	}
	switch {
	case s.heldDrawn():
	case !last:
		return // the rest of the drawing may still come
	default:
		s.putBack(d.at.Line, d.held, d.heldTrack, s.heldStill())
	}
	d.held, d.heldTrack, d.heldPos = nil, nil, nil
}

// heldPos is a position of the caller's, or an image, that was on a held
// row. It waits on the prompt's row and goes back with the row.
type heldPos struct {
	pos *Pos
	pl  *Placement // when pos is nil
	was Pos        // where it was; Line counts the held rows
	now Pos        // where it waits
}

func (h *heldPos) at() Pos {
	if h.pos != nil {
		return *h.pos
	}
	return Pos{h.pl.line, h.pl.Col}
}

func (h *heldPos) set(p Pos) {
	if h.pos != nil {
		*h.pos = p
	} else {
		h.pl.line, h.pl.Col = p.Line, p.Col
	}
}

// posOn adds to on the positions of track and the images on the history
// lines from lo to before hi, the first of which will be held row number
// row. One that waits there already goes back to where it was at first.
func (s *Screen) posOn(on []heldPos, lo, hi int64, row int, track []*Pos) []heldPos {
	waits := slices.Clone(on)
	add := func(h heldPos) {
		if p := h.at(); p.Line >= lo && p.Line < hi &&
			!slices.ContainsFunc(waits, func(w heldPos) bool { return w.pos == h.pos && w.pl == h.pl }) {
			h.was = Pos{p.Line - lo + int64(row), p.Col}
			on = append(on, h)
		}
	}
	for _, p := range track {
		add(heldPos{pos: p})
	}
	for _, pl := range s.gfx.placements {
		if !pl.alt {
			add(heldPos{pl: pl})
		}
	}
	return on
}

// heldStill returns those of the held positions that are where they were
// left: the caller may have given its own another meaning since, as a new
// selection has, and an image may be gone.
func (s *Screen) heldStill() []heldPos {
	var on []heldPos
	for _, h := range s.prompt.heldPos {
		if h.at() == h.now && (h.pl == nil || slices.Contains(s.gfx.placements, h.pl)) {
			on = append(on, h)
		}
	}
	return on
}

// SettleRedraw ends what a redraw after ResizeAtRedraw left undecided:
// rows that are probably copies of the prompt are held back until the
// new drawing shows their text, and go back into the history now if it
// has not. Call it a moment after TakeResized has reported the size,
// when the shell has had time to draw.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) SettleRedraw() { s.settleHeld(true) }

// putBack inserts rows above line at, in the history. Rows of the
// screen above that line go into the history before them. The rows, which
// it may change, are laid out at the width of the screen as Resize lays out
// lines (see reflower): wide characters keep both halves, and a coloured
// bar stays one that reaches the right edge. What was on the rows goes with
// them.
func (s *Screen) putBack(at int64, rows [][]Cell, track []*Pos, on []heldPos) {
	at = min(max(at, s.FirstLine()), s.hist.total+int64(s.cur.y))
	s.insertRows(at, s.layOut(rows, on), track)
	for _, h := range on {
		h.set(Pos{at + h.now.Line, min(h.now.Col, s.cols-1)})
	}
}

// layOut returns rows, which it may change, laid out for putBack. The now
// of each of on is then where it is in them.
func (s *Screen) layOut(rows [][]Cell, on []heldPos) [][]Cell {
	w := reflower{cols: s.cols}
	for i, l := range rows {
		var pts []*Pos
		for k := range on {
			if on[k].was.Line == int64(i) {
				pts = append(pts, &on[k].now)
				on[k].now = on[k].was
			}
		}
		wrapped := wrappedLine(l) && i < len(rows)-1
		if !wrapped && wrappedLine(l) {
			// What it went on to is not among these rows.
			c := &l[len(l)-1]
			if isSpacer(*c) {
				*c = blank(c.Style)
			}
			c.Wrapped = false
		}
		w.line(l, wrapped, 0, pts)
	}
	return w.scr
}

// replaceRows is putBack for rows that stand on the lines from from to
// before to, which is at most the cursor's: they are laid out again there.
// If they get fewer, what is below them moves up. If they get more, or away
// is set, they scroll away with all that is above line to: a shell that
// clears its screen later, or goes up too far, does not erase them then.
func (s *Screen) replaceRows(from, to int64, rows [][]Cell, away bool) {
	h, b := &s.hist, s.primary
	var track []*Pos
	for i := range s.copies { // they stay on their text
		track = append(track, &s.copies[i].from, &s.copies[i].to)
	}
	on := s.posOn(nil, from, to, 0, track)
	laid := s.layOut(rows, on)
	total, move := h.total, int64(len(laid))-(to-from)
	r := int(max(to-total, 0)) // the rows of the screen above line to
	s.histEdits++
	var after [][]Cell
	for h.total > to {
		after = append(after, append([]Cell(nil), h.pop()...))
	}
	slices.Reverse(after)
	for h.total > from {
		h.pop()
	}
	var above [][]Cell // what goes into the history, and the last of it above the rest
	for n := total; n < from; n++ {
		above = append(above, b.lines[n-total])
	}
	above = append(append(above, laid...), after...)
	left := 0
	if move <= 0 && !away {
		left = max(r+int(move), 0)
	}
	for len(above) > left {
		h.push(above[0])
		above = above[1:]
	}
	lines := append(slices.Clip(above), b.lines[r:]...)
	for range r - left {
		lines = append(lines, blankLine(s.cols, Style{}))
	}
	s.cur.y -= r - left
	b.saved.y = max(b.saved.y-(r-left), 0)
	copy(b.lines, lines)
	s.scrolled += int(max(h.total-total, 0))
	s.renumber(nil, func(n *int64) {
		switch {
		case *n >= to:
			*n += move
		case *n > from:
			*n = from
		}
	})
	for _, h := range on {
		h.set(Pos{from + h.now.Line, min(h.now.Col, s.cols-1)})
	}
}

// insertRows is putBack for rows as wide as the screen, which stay as they
// are.
func (s *Screen) insertRows(at int64, lines [][]Cell, track []*Pos) {
	h := &s.hist
	k := int64(len(lines))
	s.histEdits++
	if at >= h.total {
		// Above a row of the screen: the rows over it scroll away first.
		r := int(at - h.total)
		for y := range r {
			h.push(s.primary.lines[y])
		}
		for _, l := range lines {
			h.push(l)
		}
		b := s.primary
		copy(b.lines, b.lines[r:])
		for y := len(b.lines) - r; y < len(b.lines); y++ {
			b.lines[y] = blankLine(s.cols, Style{})
		}
		if c := s.cursorOf(b); c != nil {
			c.y = max(c.y-r, 0)
			if c == &s.cur {
				b.saved.y = max(b.saved.y-r, 0)
			}
		}
		s.scrolled += r
	} else {
		var after [][]Cell
		for h.total > at {
			after = append(after, append([]Cell(nil), h.pop()...))
		}
		for _, l := range lines {
			h.push(l)
		}
		for i := len(after) - 1; i >= 0; i-- {
			h.push(after[i])
		}
	}
	s.renumber(track, func(n *int64) {
		if *n >= at {
			*n += k
		}
	})
}

// renumber calls move for every line number that is kept, once rows have
// come or gone in the history or above the cursor. Of prompts that then are
// on one row the newest stays.
func (s *Screen) renumber(track []*Pos, move func(*int64)) {
	s.alignMarks()
	out, info := s.marks[:0], s.markInfo[:0]
	for i, m := range s.marks {
		move(&m)
		if n := len(out); n > 0 && out[n-1] == m {
			info[n-1] = s.markInfo[i]
			continue
		}
		out, info = append(out, m), append(info, s.markInfo[i])
	}
	s.marks, s.markInfo = out, info
	for i := range s.markInfo {
		if o := &s.markInfo[i].out; o.Line >= 0 {
			move(&o.Line)
		}
	}
	s.gfx.empty = emptyRows{}
	for _, pl := range s.gfx.placements {
		if !pl.alt || s.modes.AltScreen {
			move(&pl.line)
		}
	}
	move(&s.output[0].Line)
	move(&s.output[1].Line)
	move(&s.input.Line)
	move(&s.prompt.at.Line)
	move(&s.backTo.at.Line)
	move(&s.prompt.after.Line)
	move(&s.prompt.before.Line)
	move(&s.edit.from.Line)
	move(&s.edit.to.Line)
	move(&s.edit.line.Line)
	for i := range s.copies {
		move(&s.copies[i].from.Line)
		move(&s.copies[i].to.Line)
	}
	move(&s.edit.at)
	move(&s.cleared.at)
	move(&s.up.from)
	move(&s.up.to)
	if s.editStash != nil {
		move(&s.editStash.at)
	}
	for _, p := range track {
		move(&p.Line)
	}
	s.markAllDirty()
}

// SetRepaintsOnResize says that what feeds the screen keeps a screen of
// its own and answers every new size by painting all of it again from
// the top-left corner, as a Windows pseudo console does. Two things
// follow. A size given to ResizeAtRedraw is taken when that repaint has
// come, and the history then ends where it starts. Call RepaintDone a
// moment after TakeResized has reported the size. And a
// taller screen is not filled from the history: the console has no
// history, so it keeps its top row where it was and leaves the new rows
// blank, and lines brought back would be painted over.
//
// An app that runs a shell in a Windows pseudo console and feeds a Screen by
// itself should set it, and use ResizeAtRedraw and RepaintDone: after plain
// Resize calls, the console may paint over output that Resize has moved.
// RadUI's terminal widget does all of it.
//
// Give the console one size at a time: the next, the newest there is, only
// when TakeResized has reported the last. The repaint does not say which size
// it is for, and one that is taken for another size leaves lines twice or
// loses some. When no repaint comes for a second or two, CancelResize and
// Resize end the wait.
//
// The console paints its main screen for sizes that came under a full-screen
// program only when that program ends. The screen looks for that repaint by
// itself: ResizePending is true then without a call to ResizeAtRedraw, and
// TakeResized reports it as usual.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) SetRepaintsOnResize(on bool) { s.repaints = on }

// TakeResized reports whether the screen has taken a size given to
// ResizeAtRedraw since the last call.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) TakeResized() bool {
	r := s.resized
	s.resized = false
	return r
}

// dropHistoryFrom removes the history lines from line number from on.
func (s *Screen) dropHistoryFrom(from int64, track []*Pos) { s.dropHistory(from, s.hist.total, track) }

// dropHistory removes the history lines from line from to before line to.
// The rows of the screen are numbered from there afterwards, and every
// position kept moves with its text; one on a line removed goes to the
// first row of the screen.
func (s *Screen) dropHistory(from, to int64, track []*Pos) {
	h := &s.hist
	k := to - from
	if k <= 0 || to > h.total || int64(h.n) < h.total-from {
		return
	}
	s.histEdits++
	var after [][]Cell
	for h.total > to {
		after = append(after, h.pop())
	}
	for range k {
		h.pop()
	}
	for i := len(after) - 1; i >= 0; i-- {
		h.push(after[i])
	}
	s.editStash = nil
	s.renumber(track, func(n *int64) {
		switch {
		case *n >= from+k:
			*n -= k
		case *n > from:
			*n = from
		}
	})
}

// FinishResize takes the size given to ResizeAtRedraw now, if the sign
// of the redraw has come and only its first character has not: a shell
// with no room to draw its prompt in, one column wide for one, erases
// and prints nothing. It reports whether the size was taken.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) FinishResize() bool {
	if !s.pend.set || !s.pend.armed {
		return false
	}
	s.redrawResize()
	return true
}

// endLineAbove ends the logical line of the row above the cursor there.
// The shell starts its drawing at the cursor, in the first column, and
// what it draws does not go on from the row above, whatever was wrapped
// into the cursor's row before: output that ended without a line break
// and had the prompt after it. Left joined, each new width would move
// the end of that output into the rows the shell erases next.
func (s *Screen) endLineAbove() {
	if y := s.cur.y; y > 0 {
		if l := s.buf.lines[y-1]; len(l) > 0 {
			l[len(l)-1].Wrapped = false
		}
		return
	}
	s.endHistoryLine()
}

// endHistoryLine ends the logical line of the newest history row there.
func (s *Screen) endHistoryLine() {
	h := &s.hist
	if h.n == 0 || h.line(h.n-1).flags&clineWrapped == 0 {
		return
	}
	l := append([]Cell(nil), h.pop()...)
	l[len(l)-1].Wrapped = false
	h.push(l)
}
