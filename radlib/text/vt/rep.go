package vt

import (
	"slices"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	uw "git.radon.win/radon/radgo/radlib/unicode/width"
)

// REP (CSI Ps b) prints the last character again, up to 65,535 times for
// eight bytes of output, so a print for each of them kept Write busy for
// seconds. repeat leaves the screen, the history and all else as those
// prints would, and is quick in two ways: what goes into a row is written at
// once (printRow), and when one row after the other comes out the same, the
// rest of them are only counted (skipRows).

// repState is what decides, with the cells of the cursor's row, what printing
// the same character again does.
type repState struct {
	cur    cursor
	gb     segment.GraphemeState
	char   rune
	cell   rune
	atEdge bool
}

func (s *Screen) repState() repState {
	return repState{s.cur, s.gb, s.lastRune, s.lastCell, s.lastAtEdge}
}

// repeat is n calls of print(s.lastRune).
func (s *Screen) repeat(n int) {
	s.repeating = true
	defer func() { s.repeating = false }()
	if !fastPath { // the tests compare the two
		for ; n > 0; n-- {
			s.print(s.lastRune)
		}
		return
	}
	var (
		prev     repState // before the step before this one
		prevDone int      // its prints
		prevMiss int      // and its misses, see misses
		plain    int      // steps in a row before this one that did not wrap

		mark      repState // after the last step that wrapped
		markLeft  int      // n then
		markWait  int      // s.clusters.wait then
		markWraps uint     // s.wraps then
		marked    bool     // there is such a step, and s.repRow is its row
		wait      int      // rows to go by before comparing all of them again
	)
	for n > 0 {
		s.textBegins(s.lastRune)
		before, wraps, waited := s.repState(), s.wraps, s.clusters.wait
		done := s.printRow(n)
		if done == 0 {
			s.print(s.lastRune)
			done = 1
		}
		n -= done
		now := s.repState()
		if s.wraps == wraps {
			// Without a wrap, steps that end where they began write only
			// what writing again leaves as it is: the last column with
			// autowrap off, or a cluster that is full. The steps have to
			// begin at what a step here has left, as what is in the cells
			// counts too.
			miss := waited - s.clusters.wait
			switch {
			case plain >= 1 && now == before:
				n -= s.misses(n/done, miss) * done
			case plain >= 2 && now == prev:
				n -= s.misses(n/(done+prevDone), miss+prevMiss) * (done + prevDone)
			}
			prev, prevDone, prevMiss = before, done, miss
			plain++
			continue
		}
		plain = 0
		// Has a whole row gone by that left everything as it was?
		if marked && s.wraps == markWraps+1 {
			period := markLeft - n
			if k := n / period; k > 0 && s.sameRow(now, mark, period) {
				if wait > 0 {
					wait--
				} else if ok, later := s.canSkipRows(); ok {
					if k = s.misses(k, markWait-s.clusters.wait); k > 0 {
						s.skipRows(k)
					}
					n -= k * period
					// With mode 2027 off the cluster state can take turns
					// from one row to the next; nothing shows it.
					if k&1 != 0 {
						s.gb = mark.gb
					}
					// Less than a row is left, or room in the table of
					// clusters is looked for soon.
					marked = false
					continue
				} else {
					wait = later
				}
			}
		}
		mark, markLeft, markWait, markWraps, marked = now, n, s.clusters.wait, s.wraps, true
		s.repRow = append(s.repRow[:0], s.buf.lines[s.cur.y]...)
	}
}

// misses returns how many of k repetitions change nothing, and counts them
// against the table of clusters. When that is full, a character that finds
// no room to join the one before is a miss, and after some of them there can
// be room again (see refill). miss is how many the last repetition had.
func (s *Screen) misses(k, miss int) int {
	if miss == 0 {
		return k
	}
	if miss < 0 { // it has just been looked for
		return 0
	}
	k = min(k, s.clusters.wait/miss)
	s.clusters.wait -= k * miss
	return k
}

// sameRow reports whether the cursor's row and the state are as they were at
// mark, period prints ago.
func (s *Screen) sameRow(now, mark repState, period int) bool {
	gb := now.gb
	now.gb = mark.gb
	if now != mark || !sameCells(s.repRow, s.buf.lines[s.cur.y]) {
		return false
	}
	if gb == mark.gb {
		return true
	}
	if s.modes.GraphemeCluster {
		return false
	}
	// The state has to be mark's again after another period.
	for range period {
		gb, _ = gb.Next(now.char)
	}
	return gb == mark.gb
}

// scrollsToHistory reports whether a line break at the bottom margin puts a
// line into the history.
func (s *Screen) scrollsToHistory() bool { return s.top == 0 && s.buf == s.primary && !s.margined() }

// canSkipRows is asked when a row has gone by that left the cursor and its
// row as they were: whether every further one does nothing but scroll rows
// that are all alike, or that lie between margins. If not, later is how many
// rows to print before asking again.
func (s *Screen) canSkipRows() (ok bool, later int) {
	if s.cur.y != s.bot {
		return true, 0 // the last row below the region, over and over
	}
	// Text of other sizes is split where rows move apart.
	sized := func(row []Cell) bool {
		return s.sized.any && slices.ContainsFunc(row, func(c Cell) bool { return isSized(c.Rune) })
	}
	// Blocks outside of the margins stay where they are.
	lines, l, r := s.buf.lines, s.left, s.right+1
	if sized(lines[s.cur.y][l:r]) {
		return false, 0
	}
	if s.scrollsToHistory() {
		// Each row that scrolls is looked at by these.
		if s.rep.on && (s.rep.in || !s.rep.live) {
			return false, 0
		}
		if t := &s.prompt.turn; t.set && !t.erased && s.prompt.at.Line+t.below >= s.hist.total+int64(s.cur.y) {
			return false, 0
		}
	}
	if s.top == s.bot {
		return true, 0
	}
	full := lines[s.bot-1][l:r] // the row just finished
	if sized(full) {
		return false, 0
	}
	// Between margins skipRows moves the rows itself, but not blocks, which
	// are cut as they leave.
	if s.margined() && (!s.sized.any || !slices.ContainsFunc(lines[s.top:s.bot], func(row []Cell) bool { return sized(row[l:r]) })) {
		return true, 0
	}
	for y := s.bot - 2; y >= s.top; y-- {
		if !sameCells(lines[y][l:r], full) {
			return false, y - s.top // until it has left at the top
		}
	}
	return true, 0
}

// skipRows is what k more rows of the same do once canSkipRows has said yes.
// No cell changes, but for rows between margins: the others are all alike
// already.
func (s *Screen) skipRows(k int) {
	if s.cur.y != s.bot {
		return
	}
	switch {
	case s.scrollsToHistory():
		s.holdBelow(s.bot, k)
		n := k
		if s.top < s.bot {
			// The line at the top can be older than the last one that
			// went into the history; those after it are the same.
			s.hist.push(s.buf.lines[s.top])
			n--
		}
		s.hist.again(n)
		s.scrolled += k
	case s.top == 0:
		s.shiftPlacements(0, s.bot, -k)
	default:
		// Images stop above the region, after at most this many.
		for range min(k, s.bot-s.top+2) {
			s.shiftPlacements(s.top, s.bot, -1)
		}
	}
	if s.margined() && s.top < s.bot {
		// The rows between the margins go up, and each new one is as the
		// one just finished, above the cursor's.
		rows, l, r := s.buf.lines[s.top:s.bot], s.left, s.right+1
		full := rows[len(rows)-1]
		for y := range rows[:len(rows)-1] {
			from := full
			if k < len(rows)-y {
				from = rows[y+k]
			}
			copy(rows[y][l:r], from[l:r])
		}
	}
	if s.top == 0 && s.bot == s.rows-1 && s.rows > 1 && !s.margined() {
		m := min(k, s.rows)
		copy(s.dirty, s.dirty[m:])
		for y := s.rows - m; y < s.rows; y++ {
			s.dirty[y] = true
		}
		s.shift += k
		return
	}
	for y := s.top; y <= s.bot; y++ {
		s.dirty[y] = true
	}
}

// printRow prints lastRune as often as the cursor's row has room for, at most
// n times, and returns how many prints that was. It returns 0, with nothing
// done, when print has to do it: at a wrap, and for whatever is not a plain
// character in cells of its own (or, with mode 2027, a flag of two).
func (s *Screen) printRow(n int) int {
	r := s.lastRune
	if s.cur.wrapNext || s.cur.ss != 0 || r >= 0x5f && r <= 0x7e && s.cur.charset[s.cur.gl] == charsetDECGraphics {
		return 0
	}
	// Each cell, w wide, takes per prints and holds char.
	w, per, char := 1, 1, r
	gb, turns := s.gb, false
	if r >= 0x7f || gb != segment.GraphemePlain {
		if r >= 0x7f {
			w = s.width(r)
			if s.ambiguousWide && s.lastDrawn {
				w = min(w, uw.Rune(r)) // as print has it
			}
		}
		// After a move of the cursor, print starts the state afresh.
		if x := s.prevCell(); x < 0 || s.buf.lines[s.cur.y][x].Rune != s.lastCell {
			return 0
		}
		st, boundary := gb.Next(r)
		st2, boundary2 := st.Next(r)
		switch {
		case w < 1:
			return 0
		case !s.modes.GraphemeCluster:
			turns = true // every one has its own cell; only gb goes on
		case boundary && w == 1 && isRegionalIndicator(r):
			st3, boundary3 := st2.Next(r)
			if boundary2 || !boundary3 || st3 != st {
				return 0
			}
			w, per, gb = 2, 2, st2
		case boundary && boundary2 && st2 == st:
			gb = st
		default:
			return 0 // it joins the one before
		}
	}
	x, y, edge := s.cur.x, s.cur.y, s.edge()
	m := min(n/per, (edge+1-x)/w)
	if m <= 0 {
		return 0
	}
	insert := s.insert && x <= s.right
	if insert && x < s.left {
		return 0 // only from the margin on does the text move
	}
	line := s.buf.lines[y]
	end := x + m*w
	if s.sized.any {
		to := end
		if insert {
			to = s.cols
		}
		if slices.ContainsFunc(line[x:to], func(c Cell) bool { return isSized(c.Rune) }) {
			return 0
		}
	}
	if per == 2 {
		if t := &s.clusters; t.full() && t.ids[string([]rune{r, r})] == 0 {
			return 0 // print counts the misses
		}
		char = s.combine(r, r)
	}
	if turns {
		for range m {
			gb, _ = gb.Next(r)
		}
	}
	if insert {
		s.insertCells(y, x, m*w)
	} else {
		// Wide characters that lose a half to these.
		if x > 0 && line[x].Width == 0 && line[x-1].Width == 2 {
			line[x-1] = blank(line[x-1].Style)
		}
		if line[end-1].Width == 2 && end < s.cols {
			line[end] = blank(line[end-1].Style)
		}
	}
	span := line[x:end]
	span[0] = Cell{Rune: char, Width: uint8(w), Style: s.cur.style, Link: s.cur.link}
	if w == 2 {
		span[1] = Cell{Style: s.cur.style, Link: s.cur.link}
	}
	for k := w; k < len(span); k *= 2 {
		copy(span[k:], span[:k])
	}
	s.gb = gb
	s.dirty[y] = true
	s.lastCell = char
	if end > edge {
		s.cur.x = edge
		s.cur.wrapNext = s.autowrap
		s.lastAtEdge = true
	} else {
		s.cur.x = end
		s.lastAtEdge = false
	}
	return m * per
}

// sameCells reports whether a and b hold the same, comparing them as memory:
// many times faster than cell by cell.
func sameCells(a, b []Cell) bool {
	asBytes := func(c []Cell) string {
		return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(c))), len(c)*int(unsafe.Sizeof(Cell{})))
	}
	return asBytes(a) == asBytes(b)
}
