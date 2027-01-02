package vt

import "slices"

// Redraws that overlap.
//
// A shell draws its prompt and line again for each new size it notices, and
// before it does, it goes up over its last drawing by the rows that took at the
// width the shell knew then. While a window is dragged, several sizes are on
// their way to the shell and several drawings on their way back. Nothing in a
// drawing says which size it is for, and a shell leaves out sizes that came while
// it was drawing. So when one arrives, the grid can have another width than the
// shell drew for, and the shell goes up by too few rows of this grid: the top of
// its last drawing stays above the new one.
//
// Counting rows can't tell for certain then whether the rows left above are the
// shell's. A job can have printed there too, and for one of the widths the count
// may fit all the same. So they are only noted (see copyAbove), and go when the
// new drawing shows the same text once more, from its start. Whatever is not in
// it stays. The next drawing is compared with them again, so what a window too
// small for the prompt has left goes as soon as there is room.

// redrawBegins notes that the shell starts to draw on the cursor's row, and that
// its last drawing started on line from. It is called only at what bash and zsh
// send for that and for nothing else: back to the first column with a CR, up, and
// an erase there, without a line break.
func (s *Screen) redrawBegins(from int64) {
	if from < s.hist.total+int64(s.cur.y) && from >= s.FirstLine() {
		s.copyAbove(from)
	}
	s.copiesDue = len(s.copies) > 0
}

// wentUp is how many rows the shell counted from where it went up to the cursor.
func (s *Screen) wentUp() int {
	if s.up.to != s.hist.total+int64(s.cur.y) {
		return 0
	}
	return s.up.by
}

// takesAnswer counts a drawing of the shell as the answer to a size it was told
// of. It reports whether it may be for an older one than the last.
func (s *Screen) takesAnswer() (doubt bool) {
	doubt = s.owed > 1
	s.owed = max(s.owed-1, 0)
	s.otherWidth = 0
	if doubt || s.ptyCols > 0 && s.ptyCols != s.cols {
		s.otherWidth = s.writes
	}
	return doubt
}

// drawingTop returns the first row of the shell's drawing while it is still coming
// and is, or may be, for another width than the grid's. When it is done the shell
// goes up to its cursor by its own count of rows, which can be more than there are
// here. Above the first row is output, which its next drawing would erase then.
func (s *Screen) drawingTop() (line int64, ok bool) {
	if s.otherWidth == 0 || s.otherWidth != s.writes && s.ptyCols == s.cols || !s.redraws() {
		return 0, false
	}
	if s.shell == ShellZsh {
		return s.prompt.at.Line, true
	}
	return s.edit.from.Line, s.edit.set
}

// zshAgain is called at an erase to the end of the screen from column 0. zsh
// starts every drawing of its prompt with that, after a CR and the way up. When
// it lists completions it erases too, but after a line break.
func (s *Screen) zshAgain() {
	p := &s.prompt
	if s.shell != ShellZsh || !s.edit.back || s.cur.wrapNext || !s.redraws() {
		return
	}
	doubt := s.takesAnswer()
	from := p.at.Line
	if p.at.Col > 0 {
		from++ // the row is shared with the end of a command's output
	}
	here := s.hist.total + int64(s.cur.y)
	to := here
	if s.up.to == here {
		to = s.up.from
	}
	if !s.edit.below && s.more(from, to) {
		from = here // something else has printed there
	}
	s.redrawBegins(from)
	if p.at.Line < here && (from < here || !s.padded(p.at.Line, here)) {
		d := *p
		s.promptStarts(false)
		p.own, p.first, p.sized, p.resized = s.promptOwn, true, d.sized, d.resized
		p.marked, p.unmarked = d.marked, d.unmarked
	}
	p.doubt = doubt
}

// belowJob is called before zshAgain. Lines that a job has printed since zsh drew its
// prompt stand between that and the cursor. zsh doesn't know of them: it goes up by
// the rows of its prompt, which ends on the job's last lines, and erases them. It
// is sent back down to the row that the last of them ended above, and its
// prompt is drawn there.
func (s *Screen) belowJob() {
	p, here := &s.prompt, s.hist.total+int64(s.cur.y)
	if s.shell != ShellZsh || !s.edit.back || s.cur.wrapNext || !p.moved || !s.ownPrompt() {
		return
	}
	end := here
	if s.up.to == here {
		end = s.up.from
	}
	if here > p.after.Line || end < p.after.Line || p.after.Line >= s.hist.total+int64(s.rows) {
		return
	}
	from := p.at.Line
	if p.at.Col > 0 {
		from++ // the row is shared with the end of a command's output
	}
	rows := end - from
	if s.edit.cols != 0 && p.told > 0 && end-from <= lineMost && from >= s.FirstLine() {
		// A Resize has laid them out anew, from a start in the history. zsh counts
		// them at the width it drew for.
		var l [][]Cell
		for n := from; n <= end; n++ {
			l = append(l, append([]Cell(nil), s.AbsLine(n)...))
		}
		_, y, _ := rewrap(l, len(l)-1, 0, p.told, from, nil)
		rows = max(rows, int64(y))
	}
	// The rows are as the shell counts them, unless its drawing may be for another
	// width: then they can all be rows of the prompt and the typed line.
	if doubt := p.doubt || s.owed > 1; doubt && !s.more(from, end) ||
		!doubt && rows <= int64(s.wentUp()) {
		return
	}
	s.cur.y = int(p.after.Line - s.hist.total)
	s.edit.below = true
}

// more reports whether the rows from line from to before to are more than the shell
// has just gone up over, at whatever width it was told of.
func (s *Screen) more(from, to int64) bool {
	l := s.lineStarts(from, to)
	return len(l) == 0 || s.wentUp() < l[0].rows
}

// padded reports whether a Resize has padded a row that goes on in the next, from
// line from to before to. Such rows come back as they were only while they count
// as the shell's: see reflower.keep.
func (s *Screen) padded(from, to int64) bool {
	for n := max(from, to-lineMost, s.FirstLine()); n < to; n++ {
		if s.lineWrapped(n) {
			if l := s.AbsLine(n); l[len(l)-1].Rune == ' ' {
				return true
			}
		}
	}
	return false
}

// bashErases is called before an erase from the first column to the end of the
// row. bash starts to draw its line again with a CR and such an erase. It goes up
// over its old drawing then and erases that row by row, so the rows are counted
// here. Of a prompt with several rows it draws the last one only. Where that
// starts is known after an OSC 133 B or from its last drawing. At the first it can
// be any line of the prompt.
func (s *Screen) bashErases() {
	e := &s.edit
	if s.shell != ShellBash || !e.back || e.erased || !s.redraws() || !e.set && !s.inputSet {
		return
	}
	e.erased = true
	here, from := s.hist.total+int64(s.cur.y), e.from.Line
	if s.inputSet {
		a := s.input.Line
		for a > s.FirstLine() && s.lineWrapped(a-1) {
			a--
		}
		if !e.set || a > e.to.Line {
			from = a
		}
	}
	// The cursor can be in the line. bash goes down to the last row it counts, and
	// does not erase what is below that.
	end := here + 1
	for end <= s.LastLine() && s.lineWrapped(end-1) {
		end++
	}
	if end > here+1 {
		s.noteCopy(lineCopy{from: Pos{Line: here + 1}, to: Pos{Line: end}, below: true})
	}
	e.old = s.lineStarts(from, here)
}

// bashHomes is called at each CSI but SGR, before it is carried out. home is whether
// it sends the cursor to the top-left corner, erase whether it is an ED. bash from
// 5.3 on goes there after it has gone up over its last drawing and erased that, and
// clears the screen, when its line will be taller than the window. See lineCleared.
func (s *Screen) bashHomes(home, erase bool) {
	e := &s.edit
	if home && e.erased {
		e.home, e.homeUp = true, s.wentUp()
	} else if !erase {
		e.home = false
	}
}

// bashAgain is called before a character is printed and at an OSC 133 A. After
// bashErases, when there was nothing but the way up, bash draws its line there.
func (s *Screen) bashAgain() bool {
	e := &s.edit
	if !e.back || !e.erased || s.cur.x != 0 || !s.redraws() {
		return false
	}
	e.erased = false
	s.prompt.doubt = s.takesAnswer()
	from := s.hist.total + int64(s.cur.y)
	for _, l := range e.old {
		if s.wentUp() >= l.rows {
			from = l.line
			break
		}
		// More than bash went up over: something else has printed there.
	}
	s.redrawBegins(from)
	e.start = true
	return true
}

// promptInLine is called at an OSC 133 A that does not begin a redraw. With the
// cursor in the line, bash draws that, goes up to its first row as it counts them,
// and writes its prompt once more. That is the row it has started on.
func (s *Screen) promptInLine() {
	line, ok := s.drawingTop()
	if y := line - s.hist.total; ok && s.shell == ShellBash && s.cur.x == 0 && s.wentUp() > 0 && y >= 0 && y < int64(s.cur.y) {
		s.cur.y = int(y)
	}
}

// redraws reports whether the shell is at its prompt, and the grid takes each
// size at once. (ResizeAtRedraw has the grid wait for the shell instead.)
func (s *Screen) redraws() bool { return !s.pend.set && s.ownPrompt() }

// ownPrompt reports whether the shell is at its prompt and draws all of it again.
func (s *Screen) ownPrompt() bool {
	return s.prompt.set && !s.prompt.partial && s.shellEditing && s.buf == s.primary && !s.repaints &&
		!s.commandRuns() && s.atPrompt()
}

// lineStart is where a line of text starts that the shell may have drawn last, and
// the fewest rows that it and what is below take above the cursor's.
type lineStart struct {
	line int64
	rows int
}

// lineStarts returns the lines of text from line from to before to. A line takes
// the fewest rows at the greatest width that the shell was told of. Wide
// characters can make it more.
func (s *Screen) lineStarts(from, to int64) []lineStart {
	from = max(from, s.FirstLine())
	if from >= to || to-from > lineMost || to > s.LastLine()+1 {
		return nil
	}
	widest := max(slices.Max(s.told.cols[:]), 1)
	starts := []lineStart{{line: from}}
	cells := 0 // of the line so far
	for n := from; n < to; n++ {
		l, goesOn := s.AbsLine(n), s.lineWrapped(n)
		if st := s.editStash; st != nil {
			if o := st.uncut(n, l); o != nil {
				l = o
			}
		}
		end := textEnd(l)
		for end > 0 && l[end-1].Rune == ' ' { // a Resize can have padded the row: see reflower.keep
			end--
		}
		cells += end
		last := &starts[len(starts)-1]
		switch {
		case !goesOn:
			last.rows = max((cells+widest-1)/widest, 1)
			cells = 0
			if n+1 < to {
				starts = append(starts, lineStart{line: n + 1})
			}
		case n+1 == to:
			last.rows = cells / widest
		}
	}
	for i := len(starts) - 2; i >= 0; i-- {
		starts[i].rows += starts[i+1].rows
	}
	return starts
}

// textLine is where a line of text starts, in rows and in what drawingText returns.
type textLine struct {
	line int64
	at   int
}

// drawingText is the text of the rows from from to before to, and its lines. It is
// without the blanks, which each width puts elsewhere. A line that is blank counts
// as a line break. It stops after the row that brings it over most characters.
func (s *Screen) drawingText(from, to int64, most int) (b []rune, lines []textLine) {
	for n := from; n < to && len(b) <= most; n++ {
		k := len(b)
		b = squeezed(b, s.AbsLine(n))
		if n == from || !s.lineWrapped(n-1) {
			lines = append(lines, textLine{n, k})
			if len(b) == k {
				b = append(b, '\n')
			}
		}
	}
	return b, lines
}

// drawnWider is called when the shell moves the cursor n columns from the first.
// Its window has more columns than that, so the drawing is not for the last width
// it was told of if that has fewer, but for one before.
func (s *Screen) drawnWider(n int) {
	p, t := &s.prompt, &s.told
	if s.shell != ShellZsh || s.ptyCols == 0 || n < p.forCols || p.cols != s.cols || !s.redraws() {
		return
	}
	for i := t.n - 1; i >= max(t.n-len(t.cols), 0); i-- {
		if c := t.cols[i%len(t.cols)]; c > n {
			p.forCols = c
			return
		}
	}
}

// owes is called before the pty gets cols columns. The shell will draw for that,
// unless it is the size it has drawn for last. When it is not known which size
// that was, the drawing may have been for this one, and then it is the last: it is
// laid out as such. If the shell draws again after all, it goes up by a count
// that does not fit, which redrawBegins and backToPrompt see to.
func (s *Screen) owes(cols int, track []*Pos) {
	if s.ptyCols == 0 || cols == s.ptyCols && s.rows == s.ptyRows || !s.redraws() {
		return
	}
	s.owed++
	st := s.editStash
	if !s.prompt.doubt || cols != s.cols || !s.told.has(cols) || !s.edit.redraw || st == nil || st.writes != s.writes || len(st.rows[st.cy]) == cols {
		return
	}
	s.settleCleared(0)
	s.answered = true
	s.reflow(s.cols, s.rows, track, nil, nil)
	s.answered = false
	s.markAllDirty()
}
