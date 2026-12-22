package vt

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
// between shells (SetRedrawSign), or by an OSC 133 A prompt mark. The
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
	// fresh: nothing but the shell has drawn from bound on.
	fresh bool
}

// RedrawSign is how a shell's output shows that it starts to draw its
// prompt and command line again.
type RedrawSign uint8

const (
	// RedrawErases: the shell first erases from column 0, to the end of
	// the line or of the screen, as bash does. This is the default.
	RedrawErases RedrawSign = iota
	// RedrawErasesScreen: only an erase to the end of the screen from
	// column 0 counts, for a shell that erases single lines in the
	// middle of a redraw too, as zsh does.
	RedrawErasesScreen
)

// SetRedrawSign says how the shell starts a redraw: see ResizeAtRedraw.
func (s *Screen) SetRedrawSign(k RedrawSign) { s.redrawSign = k }

// ResizeAtRedraw resizes the screen to cols by rows when the shell next
// starts to draw its prompt again, as it does once it has been told of
// that size: see pendingSize. Call it while the shell is editing its
// command line (SetShellEditing) and the primary screen is shown; track
// is as for Resize, and the positions must stay valid until the resize
// is done or cancelled. TakeResized reports when it has been done. A
// second call replaces the first.
func (s *Screen) ResizeAtRedraw(cols, rows int, track ...*Pos) {
	line := s.rep.line
	s.repaintDrop()
	drawn := line == ""
	if drawn && s.repaints {
		line = s.cursorLine() // the program may leave it before it draws
	}
	s.pend = pendingSize{set: true, line: line, drawn: drawn, home: s.cur.x == 0 && s.cur.y == 0, cols: max(cols, 1), rows: max(rows, 1), hidden: !s.modes.CursorVisible, track: track}
	s.upOver = 0
}

// CancelResize forgets the size given to ResizeAtRedraw, if it has not
// been taken yet.
func (s *Screen) CancelResize() {
	s.pend = pendingSize{}
	s.repaintDrop()
}

// ResizePending reports whether a size given to ResizeAtRedraw has not
// been taken yet.
func (s *Screen) ResizePending() bool { return s.pend.set || s.rep.live }

// redrawMarked is the sign of an OSC 133 A, which counts for any shell.
const redrawMarked RedrawSign = 255

// redrawStarts notes that the shell has started to draw its prompt
// again. It is called before the erase or mark that shows it is acted
// on.
func (s *Screen) redrawStarts(sign RedrawSign) {
	if sign != s.redrawSign && sign != redrawMarked {
		return
	}
	p := &s.pend
	if !p.set || p.armed || s.repaints || s.buf != s.primary {
		return
	}
	p.armed = true
	p.bound, p.fresh = -1, false
	if d := &s.prompt; d.set && !d.partial {
		p.fresh = !d.moved
		p.bound = d.at.Line
		if d.at.Col > 0 {
			p.bound++ // the row is shared with the end of a command's output
		}
	}
}

// redrawResize does the resize of ResizeAtRedraw: the shell is about to
// print the first character of its new drawing.
func (s *Screen) redrawResize() {
	p := s.pend
	s.pend = pendingSize{}
	// Rows of the shell's last drawing that are in the history are out
	// of its reach: it went up as far as the top of the screen and
	// draws all of it again from there. They are dropped, or a prompt
	// taller than the window would leave a copy of its top in the
	// history each time it is drawn. Which rows they are is known in
	// two ways:
	//
	//   - The screen saw where the drawing started (see promptStarts)
	//     and nothing but the shell has drawn since, as far as it can
	//     tell (see promptDraw.moved). Then it is the rows from there.
	//   - Otherwise the shell's own count: it went up by the rows it
	//     drew, and the moves the top of the screen stopped are the
	//     rows it could not reach (see countUp). The count is no help
	//     where the shell drew more rows than it counts, in a window
	//     of a column or a row, but it never takes for the shell's a
	//     row of output that only shares a line with the prompt.
	if !s.repaints && s.buf == s.primary && s.cur.y == 0 {
		from, total := int64(-1), s.hist.total
		switch over := int64(s.upOver); {
		case p.fresh && p.bound >= 0:
			from = p.bound
		case over > 0:
			// Not above where it last started, should it count a row
			// too many: zsh does after drawing in a window of one or
			// two rows.
			from = max(total-over, p.bound)
		}
		if from = max(from, s.FirstLine()); from < total && (p.fresh && p.bound >= 0 || s.upOver > 0) {
			s.dropHistoryFrom(from, p.track)
			// The drawing filled the screen and more. In a taller
			// screen it stays at the bottom, under lines back from
			// the history.
			s.pull = true
		}
	}
	s.upOver = 0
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
	s.pull = false
	s.shellEditing = editing
	if editing && !s.repaints {
		// This is where the shell's drawing starts now.
		partial := s.prompt.set && s.prompt.partial
		s.promptStarts(partial)
	}
	s.resized = true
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
func (s *Screen) SetRepaintsOnResize(on bool) { s.repaints = on }

// TakeResized reports whether the screen has taken a size given to
// ResizeAtRedraw since the last call.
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
	move := func(n *int64) {
		switch {
		case *n >= from+k:
			*n -= k
		case *n > from:
			*n = from
		}
	}
	s.alignMarks()
	out, info := s.marks[:0], s.markInfo[:0]
	for i, m := range s.marks {
		move(&m)
		if n := len(out); n > 0 && out[n-1] == m {
			info[n-1] = s.markInfo[i] // the newer prompt on the row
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
	for _, pl := range s.gfx.placements {
		move(&pl.line)
	}
	move(&s.output[0].Line)
	move(&s.output[1].Line)
	move(&s.input.Line)
	move(&s.prompt.at.Line)
	for _, p := range track {
		move(&p.Line)
	}
	s.editStash = nil
	s.markAllDirty()
}

// FinishResize takes the size given to ResizeAtRedraw now, if the sign
// of the redraw has come and only its first character has not: a shell
// with no room to draw its prompt in, one column wide for one, erases
// and prints nothing. It reports whether the size was taken.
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
	h := &s.hist
	if h.n == 0 || h.line(h.n-1).flags&clineWrapped == 0 {
		return
	}
	l := append([]Cell(nil), h.pop()...)
	l[len(l)-1].Wrapped = false
	h.push(l)
}
