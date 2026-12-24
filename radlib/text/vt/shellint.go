package vt

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Shell integration: the working directory a shell reports with OSC 7, and
// the prompt marks it sets with OSC 133.

// maxPromptMarks bounds how many prompt marks a screen keeps.
const maxPromptMarks = 100000

// oscCwd handles OSC 7 ; file://host/path. Kitty's
// kitty-shell-cwd://host/path, which isn't percent-encoded, is taken too.
func (s *Screen) oscCwd(data []byte) {
	u := string(data)
	var raw bool
	switch {
	case strings.HasPrefix(u, "file://"):
		u = u[len("file://"):]
	case strings.HasPrefix(u, "kitty-shell-cwd://"):
		u, raw = u[len("kitty-shell-cwd://"):], true
	default:
		return
	}
	host, path, ok := strings.Cut(u, "/")
	if !ok || len(u) > 4096 {
		return
	}
	path = "/" + path
	if !raw {
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
	}
	if strings.ContainsRune(path, 0) {
		return
	}
	s.cwdHost, s.cwdPath = host, path
}

// WorkingDir is the directory the shell last reported with OSC 7, and the
// host it is on ("" or "localhost" for this machine, if the shell left it
// out). ok is false when nothing was reported.
func (s *Screen) WorkingDir() (host, path string, ok bool) {
	return s.cwdHost, s.cwdPath, s.cwdPath != ""
}

// CommandEvent is a command starting (OSC 133 ; C) or finishing
// (OSC 133 ; D, with its exit status when the shell gave one).
type CommandEvent struct {
	Done    bool
	Exit    int
	HasExit bool
}

// maxCommandEvents bounds the events kept until TakeCommandEvents.
const maxCommandEvents = 64

// TakeCommandEvents returns the commands that started and finished since
// the last call.
func (s *Screen) TakeCommandEvents() []CommandEvent {
	ev := s.cmdEvents
	s.cmdEvents = nil
	return ev
}

func (s *Screen) commandEvent(e CommandEvent) {
	if len(s.cmdEvents) < maxCommandEvents {
		s.cmdEvents = append(s.cmdEvents, e)
	}
}

// promptInfo is what is known of the command run from a prompt.
type promptInfo struct {
	out     Pos // where its output started (133 C); Line -1 if it didn't
	exit    int32
	hasExit bool // D gave a status
	done    bool // D came (or the next prompt)
}

// oscPrompt handles OSC 133: A (a prompt starts here), B (typing starts
// here), C (the command's output starts) and D [; status] (the command
// finished).
func (s *Screen) oscPrompt(data []byte) {
	if len(data) == 0 || s.buf != s.primary {
		return
	}
	s.repaintSettle()
	here := Pos{Line: s.hist.total + int64(s.cur.y), Col: s.cur.x}
	last := func() *promptInfo {
		if n := len(s.markInfo); n > 0 && n == len(s.marks) {
			return &s.markInfo[n-1]
		}
		return nil
	}
	switch data[0] {
	case 'B':
		if len(s.marks) > 0 && s.outputState != 1 {
			s.input, s.inputSet = here, true
		}
		return
	case 'C':
		s.settleHeld(true)
		s.settleCleared(0)
		s.prompt = promptDraw{} // the prompt is done with
		s.output = [2]Pos{here, here}
		s.outputState = 1
		s.inputSet = false
		if in := last(); in != nil && in.out.Line < 0 {
			in.out = here
		}
		s.commandEvent(CommandEvent{})
		return
	case 'D':
		if s.outputState != 1 {
			return // a D for a prompt with no command, as bash sends at startup
		}
		s.output[1] = here
		s.outputState = 2
		e := CommandEvent{Done: true}
		if len(data) > 2 && data[1] == ';' {
			st, _, _ := strings.Cut(string(data[2:]), ";")
			// 32 bits: what PromptMark keeps, and all a 386 int holds.
			if n, err := strconv.ParseInt(st, 10, 32); err == nil {
				e.Exit, e.HasExit = int(n), true
			}
		}
		if in := last(); in != nil {
			in.done, in.exit, in.hasExit = true, int32(e.Exit), e.HasExit
		}
		s.commandEvent(e)
		return
	case 'A':
		s.redrawStarts(redrawMarked)
		// kitty's redraw=0: this shell doesn't draw the whole prompt
		// again when the size changes.
		s.promptStarts(strings.Contains(string(data), ";redraw=0"))
	default:
		return
	}
	s.inputSet = false
	if s.outputState == 1 { // no D: the prompt ends the output
		s.output[1] = here
		s.outputState = 2
		if in := last(); in != nil {
			in.done = true
		}
		s.commandEvent(CommandEvent{Done: true})
	}
	s.alignMarks()
	line := s.hist.total + int64(s.cur.y)
	first := s.FirstLine()
	i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] >= first })
	if i > 0 {
		s.marks = append(s.marks[:0], s.marks[i:]...)
		s.markInfo = append(s.markInfo[:0], s.markInfo[i:]...)
	}
	// A prompt drawn again on its line, or above (the screen was cleared
	// and the prompt redrawn), replaces what was marked from there down.
	i = sort.Search(len(s.marks), func(i int) bool { return s.marks[i] >= line })
	s.marks = append(s.marks[:i], line)
	s.markInfo = append(s.markInfo[:i], promptInfo{out: Pos{Line: -1}})
	if n := len(s.marks); n > maxPromptMarks {
		s.marks = s.marks[n-maxPromptMarks:]
		s.markInfo = s.markInfo[n-maxPromptMarks:]
	}
}

// alignMarks makes markInfo match marks again, should anything have
// changed one without the other.
func (s *Screen) alignMarks() {
	for len(s.markInfo) < len(s.marks) {
		s.markInfo = append(s.markInfo, promptInfo{out: Pos{Line: -1}, done: true})
	}
	s.markInfo = s.markInfo[:len(s.marks)]
}

// promptDraw is where the shell last started drawing its prompt: at an
// OSC 133 A or, for a shell known to erase from there down first (see
// SetEraseStartsPrompt), at that erase.
type promptDraw struct {
	set     bool
	at      Pos  // Col is only looked at for being 0
	partial bool // the shell redraws only the cursor's line (133 A ; redraw=0)
	// guessed: at is where a shell that says nothing about its prompt
	// turned bracketed paste on, as bash does. That is a bound for what
	// it may have drawn, but not what it draws again: readline goes back
	// to the last row of the prompt only. Resize rewraps the rows above
	// that one like any other text (see reflow).
	guessed bool
	// The width of the grid then, and the width the pty had, which is the
	// one the shell drew it for.
	cols, forCols int
	// moved: more line breaks have come since (lfs) than the drawing
	// has itself (own). bash draws its line without one. zsh ends each
	// row of its prompt but the last with one; how many that is, is
	// learned when it turns bracketed paste on after a prompt (see
	// Screen.promptOwn). A line break more is the output of something
	// else, or may be, and the rows from at on are then no longer known
	// to be the shell's.
	lfs, own int
	moved    bool
	// first: nothing of the drawing has shown yet. zsh starts one that
	// has no room for its prompt with "<" and what fits of the typed
	// line, and that one has no line break of its own: see
	// drawingBegins.
	first bool
	// held are rows taken out of the history just above at, until the
	// drawing shows whether they were copies of it: see settleHeld.
	held      [][]Cell
	heldTrack []*Pos
	// copyFrom to copyTo are lines of the history just above at that
	// are probably the last drawing's: see dropCopy.
	copyFrom, copyTo int64
	copyLen          int  // the characters of all of that drawing
	copyBurst        bool // the drawing after the clear may still be coming
}

// drawingBegins sees the first character of zsh's drawing. A window
// with no room for the prompt gets only the end of the typed line,
// after a "<", and none of the prompt's line breaks: one that comes
// then is something else's. (A prompt that starts with "<" itself only
// has its rows kept where they could have gone.)
func (s *Screen) drawingBegins(r rune) {
	s.prompt.first = false
	if r == '<' {
		s.prompt.own = 0
	}
}

func (s *Screen) promptStarts(partial bool) {
	s.settleHeld(true)
	s.prompt = promptDraw{
		set: true, partial: partial,
		at:   Pos{Line: s.hist.total + int64(s.cur.y), Col: s.cur.x},
		cols: s.cols, forCols: s.cols,
	}
	if s.ptyCols > 0 {
		s.prompt.forCols = s.ptyCols
	}
}

// SetEraseStartsPrompt says that the shell erases to the end of the
// screen from where it is about to draw its prompt, as zsh does, so that
// the prompt's first row is known without OSC 133 marks.
func (s *Screen) SetEraseStartsPrompt(on bool) { s.eraseStartsPrompt = on }

// PtySized tells the screen that the pty has been given cols columns, the
// width programs now believe. The front end resizes the grid at once but
// tells the pty later (a shell must not be told of every step of a drag),
// so a shell can draw its prompt for one width on a grid of another; what
// it drew is laid out here as it counts it, before it is told and
// redraws. track is as for Resize.
func (s *Screen) PtySized(cols int, track ...*Pos) {
	if p := &s.prompt; p.set && p.cols == s.cols && p.forCols != p.cols && s.buf == s.primary {
		s.settleCleared(0)
		s.reflow(s.cols, s.rows, track, nil, nil)
		s.markAllDirty()
		p.forCols = p.cols
		p.copyFrom, p.copyTo, p.copyLen, p.copyBurst = 0, 0, 0, false // the lines are numbered anew
	}
	s.ptyCols, s.ptyRows = cols, s.rows
}

// SetShellEditing says whether the shell is in the foreground, editing
// its command line, so that it will redraw that line when told of a new
// size. The line is then not rewrapped by Resize: see reflower.
func (s *Screen) SetShellEditing(on bool) { s.shellEditing = on }

// promptBound is how far up the cursor may be moved by a count of rows:
// the top of the screen or of the scrolling region, and while the shell
// is about to draw its prompt again for a new size (ResizeAtRedraw) and
// the prompt's first row is known, that row. A shell goes
// up from the cursor to where it started drawing, by its own count of
// rows. When the count is too high the rows above the prompt, which are
// output and not the shell's, would be erased with the old prompt: zsh
// counts one row too many after drawing in a window of one or two rows.
// Stopping at the prompt's first row is where a right count would have
// ended.
func (s *Screen) promptBound() int {
	top := s.upperBound()
	if p := &s.prompt; s.pend.set && s.shellEditing && p.set && !p.partial && s.buf == s.primary && s.outputState != 1 {
		if r := p.at.Line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	return top
}

// breakStep follows the control characters with which readline goes on from
// a full row of its line to the next one: CR LF CR, right after the
// character that filled the row and right before the next. Mostly it lets
// the terminal wrap there, but not on a row where invisible characters in
// the prompt make it believe that the cursor is elsewhere. For bash it is
// all one line, of which it counts every row and draws every row again, so
// the row is marked as wrapped, as if the terminal had done it. Otherwise
// Resize would take only the rows after the break for the line being edited
// and lay out those before it anew (see reflower): bash would then go up
// more rows than there are and erase the output above its prompt.
// Screen.rowBreak is how many of the three have come.
func (s *Screen) breakStep(b byte) {
	k := s.rowBreak
	s.rowBreak = 0
	if b == '\r' && s.cur.wrapNext || b == '\n' && k == 1 || b == '\r' && k == 2 {
		s.rowBreak = k + 1
	}
}

// endBreak is called before a character is printed when breakStep has seen
// something. Only at a prompt can the break be readline's: with bracketed
// paste on, or while a shell that does not use it is editing. What a
// background job prints then can still look the same (a line as wide as the
// window, and a progress display that starts with a CR below it). It is
// joined too, and Resize can cut off the end of that line, as it does with
// anything on the line being edited.
func (s *Screen) endBreak() {
	k := s.rowBreak
	s.rowBreak = 0
	if k != 3 || s.cur.y == 0 || s.top > 0 || s.bot < s.rows-1 || s.buf != s.primary || s.repaints {
		return
	}
	if s.modes.BracketedPaste || s.shellEditing && !s.pasteSeen {
		s.buf.lines[s.cur.y-1][s.cols-1].Wrapped = true
	}
}

// clearOutput forgets the part of the last command's output that is on
// the screen, which is being erased.
func (s *Screen) clearOutput() {
	total := s.hist.total
	switch {
	case s.outputState != 2:
	case s.output[0].Line >= total:
		s.outputState = 0
	case s.output[1].Line >= total:
		s.output[1] = Pos{Line: total}
	}
}

// dropMarks forgets the prompt marks on lines a..b.
func (s *Screen) dropMarks(a, b int64) {
	s.alignMarks()
	out, info := s.marks[:0], s.markInfo[:0]
	for i, m := range s.marks {
		if m < a || m > b {
			out, info = append(out, m), append(info, s.markInfo[i])
		}
	}
	s.marks, s.markInfo = out, info
	if s.inputSet && s.input.Line >= a && s.input.Line <= b {
		s.inputSet = false
	}
	if s.prompt.at.Line >= a && s.prompt.at.Line <= b {
		s.settleHeld(true)
		s.prompt = promptDraw{}
	}
}

// Prompt returns the line of the nearest prompt before line n (dir < 0) or
// after it, and false when there is none.
func (s *Screen) Prompt(n int64, dir int) (int64, bool) {
	first := s.FirstLine()
	if dir < 0 {
		i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] >= n })
		if i > 0 && s.marks[i-1] >= first {
			return s.marks[i-1], true
		}
		return 0, false
	}
	i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] > n })
	for ; i < len(s.marks); i++ {
		if s.marks[i] >= first && s.marks[i] <= s.LastLine() {
			return s.marks[i], true
		}
	}
	return 0, false
}

// LastOutput returns where the output of the last finished command starts
// and ends. With OSC 133 C and D that is exactly what the shell marked;
// with prompt marks alone it is the lines between the last two prompts,
// less the first (the prompt and the command typed on it). ok is false
// when there is none, or it has scrolled out of the history.
func (s *Screen) LastOutput() (a, b Pos, ok bool) {
	first := s.FirstLine()
	if s.outputState == 2 {
		a, b = s.output[0], s.output[1]
		if a == b {
			return Pos{}, Pos{}, false // C and D in the same place: no output
		}
		// D comes where the cursor is after the output: at the start of
		// the line after it, usually. That line isn't part of it.
		if b.Col == 0 && b.Line > a.Line {
			b = Pos{Line: b.Line - 1, Col: s.cols - 1}
		} else {
			b.Col = max(b.Col-1, 0)
		}
		if a.Line < first || !a.Less(b) && a != b {
			return Pos{}, Pos{}, false
		}
		return a, b, true
	}
	if n := len(s.marks); n >= 2 {
		p0, p1 := s.marks[n-2], s.marks[n-1]
		if p0 >= first && p1-p0 >= 2 {
			return Pos{Line: p0 + 1}, Pos{Line: p1 - 1, Col: s.cols - 1}, true
		}
	}
	return Pos{}, Pos{}, false
}

// PromptMark is a prompt (OSC 133 A) and how the command run from it
// went.
type PromptMark struct {
	Line    int64
	Done    bool // the command finished (or there was none)
	Ran     bool // a command ran (133 C)
	Exit    int
	HasExit bool
}

// PromptMarks returns the prompts on lines a..b, in order.
func (s *Screen) PromptMarks(a, b int64) []PromptMark {
	s.alignMarks()
	first := max(a, s.FirstLine())
	i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] >= first })
	var out []PromptMark
	for ; i < len(s.marks) && s.marks[i] <= b; i++ {
		in := s.markInfo[i]
		out = append(out, PromptMark{Line: s.marks[i], Done: in.done, Ran: in.out.Line >= 0,
			Exit: int(in.exit), HasExit: in.hasExit})
	}
	return out
}

// OutputAt returns where the output of the command whose prompt or output
// holds line n starts and ends: from its 133 C (or the line after its
// prompt) to the line before the next prompt, or to where the output got
// to for the last command. ok is false outside any command.
func (s *Screen) OutputAt(n int64) (a, b Pos, ok bool) {
	s.alignMarks()
	i := sort.Search(len(s.marks), func(i int) bool { return s.marks[i] > n }) - 1
	if i < 0 || s.marks[i] < s.FirstLine() {
		return Pos{}, Pos{}, false
	}
	in := s.markInfo[i]
	a = Pos{Line: s.marks[i] + 1}
	if in.out.Line >= 0 {
		a = in.out
	}
	if i+1 < len(s.marks) {
		b = Pos{Line: s.marks[i+1] - 1, Col: s.cols - 1}
	} else if s.outputState != 0 && s.output[0] == a {
		b = s.output[1]
		if s.outputState == 2 {
			if b.Col == 0 && b.Line > a.Line {
				b = Pos{Line: b.Line - 1, Col: s.cols - 1}
			} else {
				b.Col = max(b.Col-1, 0)
			}
		}
	} else {
		return Pos{}, Pos{}, false
	}
	// Trailing blank lines (before the next prompt) aren't output.
	for b.Line > a.Line && emptyLine(s.AbsLine(b.Line)) {
		b = Pos{Line: b.Line - 1, Col: s.cols - 1}
	}
	if b.Less(a) || emptyLine(s.AbsLine(a.Line)) && a.Line == b.Line {
		return Pos{}, Pos{}, false
	}
	return a, b, true
}

func emptyLine(l []Cell) bool {
	for _, c := range l {
		if c.Rune != 0 && c.Rune != ' ' {
			return false
		}
	}
	return true
}

// InputStart is where typing starts at the prompt the shell shows now
// (OSC 133 B), while it waits for a command: for moving the cursor there
// with a click. ok is false while a command runs or without B marks.
func (s *Screen) InputStart() (Pos, bool) {
	if !s.inputSet || s.buf != s.primary || s.outputState == 1 {
		return Pos{}, false
	}
	return s.input, true
}
