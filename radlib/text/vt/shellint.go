package vt

import (
	"math"
	"net/url"
	"runtime"
	"slices"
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
		s.unknown()
		return
	}
	host, path, ok := strings.Cut(u, "/")
	if !ok || len(u) > 4096 {
		s.unknown()
		return
	}
	path = "/" + path
	if !raw {
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
	}
	if strings.ContainsRune(path, 0) {
		s.unknown()
		return
	}
	s.setWorkingDir(host, path)
}

func (s *Screen) setWorkingDir(host, path string) {
	s.cwdHost, s.cwdPath = host, reportedDir(path, runtime.GOOS == "windows")
}

// reportedDir is the directory to keep for a reported path that starts
// with /. More than one / is the same as one, as on Unix, except that
// Windows takes a path that starts with two separators for a share on the
// server named next, or for a device: that is not a directory of the host
// it was reported for, and only looking at it connects to the server, so
// it is "", for no directory known.
func reportedDir(path string, windows bool) string {
	rest := strings.TrimLeft(path, "/")
	if windows && (len(path)-len(rest) > 1 || strings.HasPrefix(rest, `\`) || strings.HasPrefix(rest, "??")) {
		return ""
	}
	return "/" + rest
}

// WorkingDir is the directory the shell last reported with OSC 7, and the
// host it is on ("" or "localhost" for this machine, if the shell left it
// out). ok is false when nothing was reported, and on Windows also when the
// path was that of a network share or device (//server/share). The path is
// what the program sent: it need not exist, and may hold any character but
// NUL.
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
		if len(data) == 0 {
			s.unknown()
		}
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
		s.markAgain()
		s.edit.input = true
		if len(s.marks) > 0 && s.outputState != 1 {
			s.input, s.inputSet = here, true
		}
		return
	case 'C':
		s.settleHeld(true)
		s.settleCleared(0)
		s.prompt, s.backTo.set, s.owed = promptDraw{}, false, 0 // the prompt is done with
		s.output = [2]Pos{here, here}
		s.outputState, s.innerShell, s.atEditor = 1, false, false
		s.inputSet, s.copies = false, nil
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
		s.atEditor = true
		again := s.bashAgain()
		if !again {
			s.promptInLine()
			here.Line = s.hist.total + int64(s.cur.y)
		}
		s.redrawStarts(redrawMarked)
		// kitty's redraw=0: this shell doesn't draw the whole prompt
		// again when the size changes.
		d := s.prompt
		s.promptStarts(strings.Contains(string(data), ";redraw=0"))
		if d.copyBurst && !d.moved && d.at == s.prompt.at && d.copyTo == d.at.Line && s.drawn(d.copyTo, 1) == 0 {
			// Nothing has come since promptClears but this mark, which
			// is in the prompt: the drawing it waits for starts here.
			p := &s.prompt
			p.copyFrom, p.copyTo, p.copyLen, p.copyBurst = d.copyFrom, d.copyTo, d.copyLen, true
		}
		s.prompt.marked = true
		s.prompt.doubt = d.doubt && (again || d.at == s.prompt.at)
	default:
		s.unknown()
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
	s.markPrompt(s.hist.total + int64(s.cur.y))
}

// markPrompt marks line as the first of a prompt.
func (s *Screen) markPrompt(line int64) {
	s.alignMarks()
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

// markAgain puts back the mark of the prompt whose OSC 133 B has come, if
// its A did not come again. A shell that sends A before its prompt and not
// in it draws the prompt without it after a clear of the screen, as for
// Ctrl+L, which took the mark. Where the prompt starts is known then: see
// promptClears.
func (s *Screen) markAgain() {
	p := &s.prompt
	if !p.set || !p.unmarked || s.outputState == 1 || p.at.Line < s.FirstLine() || p.at.Line > s.hist.total+int64(s.cur.y) {
		return
	}
	p.unmarked = false
	if n := len(s.marks); n == 0 || s.marks[n-1] < p.at.Line {
		s.markPrompt(p.at.Line)
		p.remarked = true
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
// SetShell), at that erase.
type promptDraw struct {
	set     bool
	at      Pos  // Col is only looked at for being 0
	partial bool // the shell redraws only the cursor's line (133 A ; redraw=0)
	// marked: an OSC 133 A said where it starts, and nothing has had to be
	// guessed since. unmarked: a clear has taken that mark since. A new size
	// does not, and at can be a lower row after it: bash draws only the last
	// row of its prompt again. See markAgain.
	marked, unmarked bool
	remarked         bool // the mark is from markAgain
	// guessed: at is where a shell that says nothing about its prompt
	// turned bracketed paste on, as bash does. That is a bound for what
	// it may have drawn, but not what it draws again: readline goes back
	// to the last row of the prompt only. Resize rewraps the rows above
	// that one like any other text (see reflow). fish turns it on there too
	// and draws all of the prompt again. After a new size at is where it
	// started to: see guessedDraws.
	guessed bool
	// The width of the grid then, and the width the pty had, which is the
	// one the shell drew it for.
	cols, forCols int
	told          int // the latter as it was then: a Resize changes forCols
	turn          rowTurn
	// moved: more line breaks have come since (lfs) than the drawing
	// has itself (own). bash draws its line without one. zsh ends each
	// row of its prompt but the last with one; how many that is, is
	// learned when it turns bracketed paste on after a prompt (see
	// Screen.promptOwn). A line break more is the output of something
	// else, or may be, and the rows from at on are then no longer known
	// to be the shell's.
	lfs, own   int
	zshCleared int // consecutive CR LF EL rows below the redrawn line
	moved      bool
	// lower: with moved set, the shell has since erased to the end of the
	// screen from column 0 of a row below at, not because the top of the
	// screen stopped it on the way up to at. It draws from there then, as
	// zsh does below what a job has printed, and at is not where it goes
	// back to. (Or it is about to list completions, which is no harm: at is
	// then only not used where it may be wrong.) fish erases nothing first:
	// see guessedDraws.
	lower bool
	// drawn: with guessed set, at is where the shell started to draw for the
	// size before, as fish does, so it is no guess now. See guessedDraws.
	drawn bool
	// breaks: as many of lfs have the form of readline's own line breaks
	// and are on rows known to be bash's (see editRows). That is enough to
	// keep output (see promptClears), not to drop any: another program can
	// write them too.
	breaks int
	// after is the line that the last line break of lfs that is not in breaks
	// went to, and before what it was before the last one. Rows above it are
	// not all the shell's.
	after, before Pos
	// first: nothing of the drawing has shown yet. zsh starts one that
	// has no room for its prompt with "<" and what fits of the typed
	// line, and that one has no line break of its own: see
	// drawingBegins.
	first bool
	// sized: the shell has drawn it for a size given to ResizeAtRedraw.
	sized bool
	// resized: the shell has drawn for a new size at this prompt, however
	// the grid was resized. See resizedPrompt.
	resized bool
	// held are rows taken out of the history just above at, until the
	// drawing shows whether they were copies of it: see settleHeld.
	held      [][]Cell
	heldTrack []*Pos
	heldPos   []heldPos // what was on them
	// copyFrom to copyTo are lines of the history just above at that
	// are probably the last drawing's: see dropCopy.
	copyFrom, copyTo int64
	copyLen          int  // the characters of all of that drawing
	copyBurst        bool // the drawing after the clear may still be coming
	// doubt: the shell may have drawn it for an older size than the last it was
	// told of, so forCols can be wrong: see redrawBegins.
	doubt bool
}

// rowTurn is what the row under the cursor held when the shell went back to
// its first column, on a grid of another width than the shell drew for.
// The shell means the first column of its own row then, which can start
// further on in the text: after a line that exactly fills its last row zsh
// sends a space, CR and EL 0, to be on an empty row, while here the end of
// the line may be on that row. unturned puts this right at the next layout.
type rowTurn struct {
	set    bool
	below  int64  // the row, counted from promptDraw.at
	row    []Cell // what it held
	x      int    // the column the cursor was at, len(row) past a full row
	erased bool   // what was there is off the shell's own row, and the row is that one now
}

// rowTurns is called before a CR.
func (s *Screen) rowTurns() {
	p := &s.prompt
	if p.cols == p.forCols || p.cols != s.cols || !p.set || s.buf != s.primary {
		return
	}
	x := s.cur.x
	if s.cur.wrapNext || s.lastAtEdge && x == s.cols-1 {
		x++ // (zsh erases to the end of the row before the CR.)
	}
	n := s.hist.total + int64(s.cur.y) - p.at.Line
	if t := &p.turn; x > 0 || t.set && t.below != n {
		*t = rowTurn{set: x > 0 && n >= 0 && s.fullRow(x), below: n, row: append(t.row[:0], s.primary.lines[s.cur.y]...), x: x}
	}
}

// fullRow reports whether what the shell has written, up to column x of the
// cursor's row, fills its rows and has one space more. Other shells go back to
// the first column too, fish each time it places its cursor.
func (s *Screen) fullRow(x int) bool {
	n, here := x, s.hist.total+int64(s.cur.y)
	for a := s.cur.y - 1; a >= 0 && here > s.prompt.at.Line && wrappedLine(s.buf.lines[a]); a-- {
		n += textEnd(s.buf.lines[a])
		here--
	}
	return n%s.prompt.forCols == 1 && blankRow(s.buf.lines[s.cur.y][x-1:x])
}

// turnDraws is called before a character is printed. At the turn it is the
// first of the shell's own row. When that was a new one to the shell, with
// nothing on it, but here has text from before, that text is not to be taken
// for what the shell writes over.
func (s *Screen) turnDraws() {
	t := &s.prompt.turn
	here := s.hist.total + int64(s.cur.y)
	if t.erased || s.cur.x > 0 || s.buf != s.primary || here != s.prompt.at.Line+t.below {
		return
	}
	n := t.x
	for a := s.cur.y - 1; a >= 0 && here > s.prompt.at.Line && wrappedLine(s.buf.lines[a]); a-- {
		n += textEnd(s.buf.lines[a])
		here--
	}
	n %= s.prompt.forCols
	if n == 0 || n >= t.x || !blankRow(t.row[t.x-n:]) {
		return
	}
	t.erased = true
	s.clearLine(s.cur.y)
}

// unturned lays out st at cols, the width the shell drew it at, with the
// shell's own row for what came after a rowTurn. It returns false, and leaves
// st as it is, if there is none that counts. from and pts are as for rewrap.
func (s *Screen) unturned(st *editStash, cols int, from int64, pts []*Pos) bool {
	t := &s.prompt.turn
	i := int(s.prompt.at.Line + t.below - from)
	if !t.set || i < 0 || i > st.cy || !t.erased && (i < st.cy || st.cx > 0 || !slices.Equal(st.rows[i], t.row)) {
		return false
	}
	if !t.erased {
		// Only the cursor's place is another.
		st.rows, st.cy, _ = rewrap(st.rows, i, t.x, cols, from, pts)
		st.cx = 0
		return true
	}
	split := 0
	for split < len(pts) && pts[split].Line <= from+int64(i) { // on the row: from before it was erased
		split++
	}
	rows, y, _ := rewrap(append(slices.Clone(st.rows[:i]), slices.Clone(t.row)), i, t.x, cols, from, pts[:split])
	for _, p := range pts[:split] {
		p.Line = min(p.Line, from+int64(y))
	}
	for _, p := range pts[split:] {
		p.Line += int64(y - i)
	}
	below, cy, cx := rewrap(st.rows[i:], st.cy-i, st.cx, cols, from+int64(y), pts[split:])
	st.rows, st.cy, st.cx = append(rows[:y], below...), y+cy, cx
	return true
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
	if s.cur.x == 0 && s.buf == s.primary && !s.repaints && len(s.cleared.rows) == 0 {
		// zsh and fish get to the first column by filling the row that the
		// last output ended in, so the terminal has wrapped it to here.
		// (Rows held after a clear are what the history goes on in.)
		s.endLineAbove()
	}
	resized := s.prompt.set && (s.prompt.resized || s.edit.due) && s.atPrompt()
	s.prompt = promptDraw{
		set: true, partial: partial, resized: resized,
		at: Pos{Line: s.hist.total + int64(s.cur.y), Col: s.cur.x},
	}
	s.promptDrawn()
}

// promptDrawn notes the width that the shell starts to draw for.
func (s *Screen) promptDrawn() {
	p := &s.prompt
	p.cols, p.forCols, p.told, p.turn.set = s.cols, s.cols, s.ptyCols, false
	if s.ptyCols > 0 {
		p.forCols = s.ptyCols
	}
}

// ShellKind is a shell whose way of drawing its prompt the screen knows.
//
// Experimental: how a shell's redraw is followed may still change.
type ShellKind uint8

const (
	// ShellOther is any other shell, or none: only what every shell does
	// is counted on. It is what a new Screen starts with.
	ShellOther ShellKind = iota
	ShellBash
	ShellZsh
)

// SetLineEditorWidth sets how many cells the line editor of the shell at the
// prompt counts for a character. width is asked for the characters after ASCII
// that are printed at a prompt, from OSC 133 ; A to C on the main screen, while
// mode 2027 is off (Modes.GraphemeCluster). 0, 1 and 2 are taken as they are;
// anything else means the usual width. A shell that counts otherwise than the
// terminal puts the cursor in the wrong place: zsh on macOS, for one, takes 2
// cells for each of a flag's two letters, where wcwidth has 1. Programs that the
// shell runs, one on another machine among them, are not asked about. Nil, as in
// a new Screen, is the usual width for all.
//
// Set it when another shell comes to the prompt, as with SetShell. What is on
// the screen already stays as it is.
//
// Experimental: new in 0.7.
func (s *Screen) SetLineEditorWidth(width func(r rune) int) { s.editorWidth = width }

// SetShell says which shell is at the prompt. How a shell draws its prompt
// again after a new size differs from one to the next, and the screen needs
// to tell its drawing from output (see Resize and ResizeAtRedraw). zsh
// erases to the end of the screen from where it is about to draw, so its
// prompt's first row is known without OSC 133 marks too.
//
// Call it when a shell comes to the foreground; while a command of its own
// runs, the kind stays that of the shell. Saying the same kind again changes
// nothing. When another shell takes over, ShellChanged is to be called too.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) SetShell(k ShellKind) { s.shell = k }

// PtySized tells the screen that the pty has been given cols columns, the
// width programs now believe. The front end resizes the grid at once but
// tells the pty later (a shell must not be told of every step of a drag),
// so a shell can draw its prompt for one width on a grid of another; what
// it drew is laid out here as it counts it, before it is told and
// redraws. track is as for Resize.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) PtySized(cols int, track ...*Pos) {
	if p := &s.prompt; p.set && p.cols == s.cols && p.forCols != p.cols && s.buf == s.primary {
		s.settleCleared(0)
		s.reflow(s.cols, s.rows, track, nil, nil)
		s.markAllDirty()
		p.forCols = p.cols
		p.copyFrom, p.copyTo, p.copyLen, p.copyBurst = 0, 0, 0, false // the lines are numbered anew
	}
	s.owes(cols, track)
	if s.ptyCols > 0 && (cols != s.ptyCols || s.rows != s.ptyRows) && (s.prompt.set || !s.pasteSeen) && s.atReadline() {
		s.edit.due = true
	}
	s.ptyCols, s.ptyRows = cols, s.rows
	s.tellCols(cols, true)
}

// SetShellEditing says whether the shell is in the foreground, editing
// its command line, so that it will redraw that line when told of a new
// size. The line is then not rewrapped by Resize, as the shell draws it
// again.
//
// Being in the foreground is not enough: a shell that runs a loop or a
// function is there too, and what it prints can be cut off if a new size
// comes then with on true. While a shell's line editor reads keys, the
// terminal doesn't hand it whole lines: the ForegroundPgrp of its pty.Pty is
// the shell, and Canonical is false. Ask before each new size. A shell without
// a line editor, such as dash, draws nothing again and is never editing.
//
// Experimental: how a shell's redraw is followed may still change.
func (s *Screen) SetShellEditing(on bool) { s.shellEditing = on }

// commandRuns reports whether what is on the screen last is the output of a
// command, by the shell's marks. It is not when that command is a shell.
func (s *Screen) commandRuns() bool { return s.outputState == 1 && !s.innerShell }

// promptBound is how far up the cursor may be moved by a count of rows:
// the top of the screen or of the scrolling region, and while the shell
// is about to draw its prompt again for a new size (ResizeAtRedraw), or
// has done so and is still at that prompt, and the prompt's first row is
// known, that row. (After zsh has drawn it, backToPrompt sees to that.) A
// shell goes up from the cursor to where it started drawing, by its own
// count of rows. When the count is too high the rows above the prompt, which are
// output and not the shell's, would be erased with the old prompt: zsh
// counts one row too many after drawing in a window of one or two rows.
// Stopping at the prompt's first row is where a right count would have
// ended.
//
// A bash without bracketed paste (3.2 on macOS) also counts rows too many
// where a prompt with colours wraps. When it has begun to draw for a new
// size (editRows.answers) it is stopped at the first row it was seen to
// draw on. Not before: a job may go up to write on rows of its own. Any bash
// is: it counts from its last row, and is further down when a job has printed
// lines since, or knows of rows that a wider window doesn't have any more.
//
// fish counts the rows its last drawing took at the width it had then. After a
// Resize to a wider window there can be fewer here, so it is stopped at the first
// row of its prompt too: see goesBackTo.
func (s *Screen) promptBound() int {
	top := s.upperBound()
	if p := &s.prompt; (s.pend.set || p.sized && s.shell != ShellZsh && s.atPrompt()) && s.shellEditing && s.promptTopKnown() && s.buf == s.primary && !s.commandRuns() {
		if r := p.at.Line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	if s.shell == ShellBash && s.cur.x == 0 && (blankRow(s.buf.lines[s.cur.y]) || s.up.goesOn(s)) && s.resizedPrompt() {
		// Not on the way up from a row with text: a job can go up from the
		// prompt to write above it, while bash erases a row first. (Not each:
		// it can go up twice in a row then.)
		if r := s.prompt.at.Line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	if line, ok := s.goesBackTo(); ok {
		if r := line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	if line, ok := s.drawingTop(); ok {
		if r := line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	if e := &s.edit; e.set && (e.answers || e.erased) && (!s.pasteSeen || s.shell == ShellBash) && s.atReadline() {
		if r := e.from.Line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	if e, p := &s.edit, &s.prompt; (e.answers || e.erased || s.pend.armed) && p.moved && s.shell == ShellBash && s.atReadline() {
		// The lines that a job has printed below bash's drawing are not its own.
		if r := p.after.Line - s.hist.total; r > int64(top) && r <= int64(s.cur.y) {
			top = int(r)
		}
	}
	return top
}

// goesBackTo returns the first row of the prompt if a shell such as fish may
// be about to go back to it, to draw for a new size, and it is known. bash and
// zsh have rules of their own.
func (s *Screen) goesBackTo() (line int64, ok bool) {
	switch p := &s.prompt; {
	case s.shell != ShellOther || s.buf != s.primary || s.repaints:
		return 0, false
	case s.backTo.set:
		return s.backTo.at.Line, true
	default:
		// (One that erases a row first is bash, on a host where it isn't known.)
		return p.at.Line, s.edit.due && !s.edit.answers && p.startKnown() && s.atReadline()
	}
}

// resizedPrompt reports whether the shell is at a prompt whose first row is
// known, and draws it for a new size, or has done so. What it then goes up over,
// above that row, is not its own. bash and zsh can count more rows than they have
// drawn when the size changes again while they draw, and draw twice then.
func (s *Screen) resizedPrompt() bool {
	p := &s.prompt
	return s.promptTopKnown() && (p.sized || p.resized || s.edit.due && !p.guessed) && !s.pend.set &&
		s.shellEditing && s.buf == s.primary && !s.commandRuns() && s.atPrompt()
}

// promptTopKnown reports whether the shell at the prompt never goes up past
// promptDraw.at. bash with redraw=0 doesn't: it draws only the last row of its
// prompt again. Of another shell with redraw=0 nothing is known.
func (s *Screen) promptTopKnown() bool {
	p := &s.prompt
	return p.set && (!p.partial || s.shell == ShellBash)
}

// startKnown reports whether at is where the shell started to draw, and will
// again.
func (p *promptDraw) startKnown() bool { return p.set && !p.partial && (p.drawn || p.marked) }

// pasteEnds is called when bracketed paste is turned off. A shell does that
// when the line is entered: the prompt is done with (see reflow). But fish 4
// also does it when it is told of a new size, and turns it on again right before
// or after it draws. Until something is printed it can still go back to its
// prompt. (In the first column a line break has come first, as when bash runs a
// command, unless a new size is due.)
func (s *Screen) pasteEnds() {
	if s.buf == s.primary && s.prompt.startKnown() && (s.edit.due || s.cur.x > 0) {
		s.backTo = promptBack{set: true, at: s.prompt.at}
	}
	s.settleHeld(true)
	s.settleCleared(0)
	s.prompt, s.owed = promptDraw{}, 0
	s.edit, s.copies = editRows{}, nil
}

// promptBack is where the prompt started that a shell has left, until it
// prints something or ends a row. See Screen.pasteEnds.
type promptBack struct {
	set bool
	at  Pos
}

// editRows are the rows a shell without prompt marks (bash) has drawn its
// command line on, as far as its output shows it: they go from the row where
// it started to draw, over every line break of readline's own. bash counts
// all of them when it draws the line again, so Resize must treat them as
// one: see reflow. A line break of anything else, such as a background job's
// output or the prompt's own first rows, is not followed, so rows after one
// are not taken for the shell's.
type editRows struct {
	set      bool
	from, to Pos // Col is 0; to is the row the last break went to
	// step is how much of readline's line break has come: 1 a CR, 2 the LF
	// after it, 3 the CR after that. See breakStep. It is stepResized when the
	// last of it was a CR and a Resize has come since. at is the row it began
	// on, full whether that row was.
	step uint8
	at   int64
	full bool
	// chain is how many such breaks promptDraw.breaks has counted since the last
	// text, and text whether a single CR from behind that, on a row that was not
	// full, began them: see notBreak.
	chain int
	text  bool
	// start: the shell has erased a row from column 0, above or below the
	// rows known, and will start its drawing there if it prints now.
	start bool
	// redraw: Resize has changed the rows, and the shell has yet to draw
	// them again. It will start on a row of its own then, wherever that is.
	redraw bool
	// tall: with redraw, the line was taller than the window before, and
	// Resize has put its start on the first row of the screen. The shell
	// goes up by the rows it had then, so what is above stays in the history
	// for as long as that is still to come.
	tall bool
	// cols, unless it is 0, is the width at which the shell wrote its line,
	// which Resize has laid out for another as a whole: see tall lines, at
	// reflower. That holds while Screen.writes is writes.
	cols   int
	writes uint64
	// due: the pty has a new size (see PtySized), and the shell at its prompt
	// has printed nothing since. answers: with due or redraw, it has erased a
	// row from column 0 and printed nothing since, as bash does first when it
	// draws for a new size, and not for Ctrl+L. byRow: what it erased last
	// was a single row, as readline does. zsh erases the rest of the screen,
	// and counts the rows above the one it draws on.
	due, answers, byRow bool
	// below: with answers, zsh has been sent down below a job's lines to draw. It
	// counts no row above that then. See belowJob.
	below bool
	// line is where the line bash draws starts, and rows how many bash counts
	// from there, 0 when that isn't known or something has been printed since:
	// see countLine. That was when Screen.writes was counted.
	line    Pos
	rows    int
	counted uint64
	// input: an OSC 133 B has come in the drawing.
	input bool
	// back: the cursor went to the first column with a CR, and since then only
	// up and there again. erased: bash has erased rows from there on that way,
	// one by one, and its last drawing started on one of the lines old: see
	// bashErases.
	back, erased bool
	old          []lineStart
	// home: after that the cursor went to the top-left corner, and nothing else has
	// come since. homeUp is how many rows it had gone up before.
	home   bool
	homeUp int
}

// stepResized is the value of editRows.step after a CR and then a Resize, which
// ends readline's line break: see toLineEnd.
const stepResized = 4

// breakStep follows the control characters with which readline goes on from
// one row of its line to the next: CR LF CR, right before the next
// character, or CR LF CR LF CR over an empty row. It sends them for a line
// break in a command of several lines, and also in the middle of a line that
// is just too long for the row: it mostly lets the terminal wrap there, but
// not where invisible characters in the prompt make it believe that the
// cursor is elsewhere.
func (s *Screen) breakStep(b byte) {
	e := &s.edit
	k := e.step
	e.back = b == '\r' || b == 0 && e.back
	e.home = e.home && b == 0
	e.erased = e.erased && e.back
	switch {
	case b == '\r' && k == 0:
		e.step, e.full, e.at = 1, s.cur.wrapNext, s.hist.total+int64(s.cur.y)
		e.chain, e.text = 0, s.cur.x > 0 && !e.full
	case b == '\r' && k == 2:
		if e.step = 3; s.shell != ShellZsh && s.atReadline() && s.inEdit(e.at) {
			s.prompt.breaks++
			s.prompt.after = s.prompt.before // it was readline's own
			e.chain++
		}
	case b == '\r':
		e.text = e.text && k != 1
	case b == '\n' && (k == 1 || k == 3):
		e.step, e.start = 2, false
	case b == 0 || b == 0x07 || b == 0x0e || b == 0x0f: // no move
	default:
		e.step, e.start = 0, false
	}
}

// notBreak is called at an erase to the end of the row right after what breakStep
// took for readline's line breaks. bash draws its line again with a CR and such an
// erase, and after the line break of a job that looks the same. Then the rows
// above are not all bash's. (bash goes on from a full row with a line break of its
// own. And when its cursor is in the line, it first goes down with some, but it
// sends a CR before those.)
func (s *Screen) notBreak() {
	e, p := &s.edit, &s.prompt
	if e.text && e.chain > 0 && p.moved && s.shell == ShellBash && (e.due || s.pend.set) {
		p.breaks -= e.chain
		p.after.Line = s.hist.total + int64(s.cur.y)
	}
}

// editDraws is called before a character is printed when Screen.edit waits
// for one.
func (s *Screen) editDraws() {
	e := &s.edit
	s.prompt.resized = s.prompt.resized || s.prompt.set && e.due
	s.bashAgain()
	if a, ok := s.lineAgain(e.answers && e.byRow); ok && !s.pend.set {
		s.copyAbove(a)
		e.start = true
	}
	e.rows = 0
	if s.cur.x == 0 && !e.start && s.prompt.guessed {
		s.guessedDraws()
	}
	if e.start && s.cur.x == 0 && s.atReadline() {
		if e.redraw {
			s.restoreCut()
			s.endLineAbove()
		}
		s.editStarts()
		if p := &s.prompt; p.set && p.guessed && e.from.Line >= p.at.Line {
			// The last row of the prompt, and the line, are drawn from
			// here. What is above is not the shell's to draw again.
			p.at, p.lfs, p.breaks, p.drawn = e.from, p.own, 0, false
			s.promptDrawn()
		}
	} else if e.step == 3 {
		s.rowBreak()
	} else if e.step == 2 && s.buf == s.primary {
		// Another line break: what comes now is not the shell's.
		e.to.Line = min(e.to.Line, s.hist.total+int64(s.cur.y)-1)
		e.set = e.set && e.to.Line >= e.from.Line
		if s.prompt.moved {
			s.settleCleared(0) // as at any other one: see execute
		}
	}
	e.step, e.start, e.due, e.answers, e.byRow, e.below, e.back, e.erased, e.home = 0, false, false, false, false, false, false, false, false
}

// lineMost is more rows than a typed line has.
const lineMost = 200

// countLine is called before the grid gets another size. When bash hears of
// that size it goes up over its line by the rows it counts there, at the width
// it knows, and draws all of it again. By then the line can have other rows here:
// a window too low for it has the first of them in the history, where bash
// can't go, and one that starts there is laid out anew (see tall lines, at
// reflower). So what bash counts is noted while it can still be seen.
func (s *Screen) countLine() {
	e, p := &s.edit, &s.prompt
	if s.shell != ShellBash || s.buf != s.primary || s.repaints || e.counted == s.writes {
		return
	}
	e.rows, e.counted = 0, s.writes
	if !p.set || !s.shellEditing || s.commandRuns() || !s.atPrompt() {
		return
	}
	here, a := s.hist.total+int64(s.cur.y), int64(0)
	switch {
	case e.set:
		a = e.from.Line
	case s.inputSet && !p.moved:
		for a = s.input.Line; a > s.FirstLine() && s.lineWrapped(a-1); {
			a--
		}
		if p.at.Line >= a && p.at.Col > 0 {
			return // the row begins with the end of a command's output
		}
	default:
		return
	}
	if a > here || a < s.FirstLine() || here-a > lineMost || !s.ownFrom(a) {
		return
	}
	var rows [][]Cell
	for n := a; n <= here || n <= s.LastLine() && s.lineWrapped(n-1); n++ {
		rows = append(rows, append([]Cell(nil), s.AbsLine(n)...))
	}
	if s.ptyCols > 0 && s.ptyCols != s.cols {
		cx := s.cur.x
		if s.cur.wrapNext {
			cx++
		}
		rows, _, _ = rewrap(rows, int(here-a), cx, s.ptyCols, a, nil)
	}
	e.line, e.rows = Pos{Line: a}, len(rows)
}

// ownFrom reports whether no line break has come from line a on but
// readline's own.
func (s *Screen) ownFrom(a int64) bool { return !s.prompt.moved || s.prompt.after.Line <= a }

// lineAgain returns where bash's line starts, if bash has gone up over all the
// rows it counts for it (see countLine) to draw it again, and that is above the
// cursor. All from there on is the line then. If something else had been printed
// into it that takes rows, bash would have counted fewer than there were.
// erased is whether bash has erased a row from column 0 first, as it does.
func (s *Screen) lineAgain(erased bool) (a int64, ok bool) {
	here := s.hist.total + int64(s.cur.y)
	by := 0
	if s.up.to == here {
		by = s.up.by
	}
	return s.edit.line.Line, erased && s.edit.line.Line < here && s.overLine(by)
}

// lineCleared is lineAgain for an erase of the whole screen. bash from 5.3 on
// sends one from the top-left corner, after it has gone up over its line, when
// the line will be taller than the window. What is left of it then is in the
// history: see clearedLine.
//
// While drawings overlap, the size this one answers can have been taken for one
// before. Then it is the way up to the corner that tells: see bashHomes. The line is
// editRows.line then, as in the other case.
func (s *Screen) lineCleared() bool {
	e := &s.edit
	if s.cur.x != 0 || s.cur.y != 0 {
		return false
	}
	if e.home {
		s.prompt.doubt = s.takesAnswer()
	}
	if e.answers && e.due && s.overLine(s.up.by) {
		return true
	}
	if e.home {
		for _, l := range e.old {
			if e.homeUp >= l.rows {
				e.line, e.rows = Pos{Line: l.line}, 0
				return true
			}
		}
	}
	return false
}

// clearedLine is called after the erase that lineCleared is about. cut is whether
// the last row above the screen went on in the first before.
func (s *Screen) clearedLine(cut bool) {
	top := Pos{Line: s.hist.total}
	for i := range s.copies {
		if c := &s.copies[i]; top.Less(c.to) {
			c.to, c.cut = top, cut // the rest is erased
		}
	}
	if a := s.edit.line.Line; a < top.Line {
		s.copyAbove(a)
		s.copies[len(s.copies)-1].cut = cut
	}
	s.edit.start = true
}

// overLine reports whether bash, back in the first column, has gone up over its
// line if it went up by rows.
func (s *Screen) overLine(by int) bool {
	e := &s.edit
	return e.rows > 0 && by >= e.rows-1 && s.shell == ShellBash && s.cur.x == 0 && e.line.Line >= s.FirstLine() && s.ownFrom(e.line.Line) &&
		!s.repaints && s.buf == s.primary && s.shellEditing && !s.commandRuns() && s.atPrompt()
}

// lineCopy is rows above bash's drawing of its line that may be left of an
// older drawing, from from to before to. The columns are 0. With below they are the
// end of the line, below where bash draws it.
type lineCopy struct {
	from, to Pos
	below    bool
	// cut: the last of the rows went on in the next, which the shell has erased or
	// draws over. What is left of an older drawing ends there, or with a line.
	cut bool
}

// lineCopies is how many drawings can wait for dropLineCopies. A fast drag leaves
// one for each that the shell was late with.
const lineCopies = 64

// copyAbove notes that the rows from line a to above the cursor may be such
// rows: bash is about to draw its line.
func (s *Screen) copyAbove(a int64) {
	here := s.hist.total + int64(s.cur.y)
	cut := s.editGoesOn(here - 1)
	s.endLineAbove()
	s.noteCopy(lineCopy{from: Pos{Line: a}, to: Pos{Line: here}, cut: cut})
}

func (s *Screen) noteCopy(c lineCopy) {
	if len(s.copies) == lineCopies {
		s.copies = slices.Delete(s.copies, 0, 1)
	}
	s.copies = append(s.copies, c)
}

// dropLineCopies takes away the rows noted by copyAbove that the shell's drawing
// repeats. It is called at the end of a Write. Rows go only once their text
// stands in the drawing: a job may have printed words into the line, which
// look just like typed ones, and those are nowhere else.
//
// Where the window has no room for the line, bash draws only the end of it,
// after a "<". The other rows wait for a drawing with all of the line then.
func (s *Screen) dropLineCopies(size int) {
	// Of a full piece the rest may still come (see dropCopy). What comes after
	// any other can be a job's, and is not compared. But bash 5.3 writes the
	// prompt first and then the mark at its end with what is typed.
	s.copiesDue = size%stdioBuf == 0 || size%stdioBuf == stdioBuf-1
	zsh := s.shell == ShellZsh
	if s.buf != s.primary || zsh && !s.prompt.set || !zsh && !s.edit.set {
		return
	}
	// zsh draws all of its prompt again, and has erased what was below it. bash
	// draws the last row of its prompt, and the cursor can be in the line.
	start, end := s.prompt.at.Line, s.LastLine()+1
	if !zsh {
		start, end = s.edit.from.Line, s.hist.total+int64(s.cur.y)+1
		for end <= s.LastLine() && s.lineWrapped(end-1) {
			end++
		}
	}
	if s.hist.total+int64(s.cur.y) < start {
		return // replaceRows takes rows above the cursor only
	}
	now, nowLines := s.drawingText(start, end, math.MaxInt)
	// ends reports whether the rows of c can end n characters into the drawing. The
	// first rows of a prompt can have the same text as the start of its last one,
	// and bash does not draw them again: they end with a line, and this does not.
	ends := func(c lineCopy, n int) bool {
		return c.cut || n == len(now) || slices.ContainsFunc(nowLines, func(l textLine) bool { return l.at == n })
	}
	if strings.Trim(string(now), "\n") == "" {
		s.copiesDue = zsh // the drawing is still to come
		return
	}
	// Text longer than the drawing's is not in it, nor are many more rows, so no
	// more is read: this is done for each Write in which a drawing begins, however
	// short.
	most, mostRows := len(now), int64(len(now))+end-start
	for i := len(s.copies) - 1; i >= 0; i-- {
		c := s.copies[i]
		if c.below && c.from.Col == 0 && c.to.Col == 0 && c.from.Line >= end && c.to.Line <= s.LastLine()+1 && c.from.Line < c.to.Line {
			if c.to.Line-c.from.Line > mostRows {
				continue
			}
			old, _ := s.drawingText(c.from.Line, c.to.Line, most)
			if len(old) <= len(now) && slices.Equal(old, now[len(now)-len(old):]) {
				style := s.cur.style
				s.cur.style = Style{}
				for n := c.from.Line; n < c.to.Line; n++ {
					s.clearLine(int(n - s.hist.total))
				}
				s.cur.style = style
				s.copies = slices.Delete(s.copies, i, i+1)
			}
			continue
		}
		if c.below || c.from.Col != 0 || c.to.Col != 0 || c.from.Line < s.FirstLine() || c.to.Line > start || c.from.Line >= c.to.Line {
			s.copies = slices.Delete(s.copies, i, i+1)
			continue
		}
		from := s.copyTail(c, most, mostRows)
		old, lines := s.drawingText(from, c.to.Line, math.MaxInt)
		if from > c.from.Line && zsh {
			lines = nil
		} else if !zsh && from == c.from.Line && len(old) > 1 && old[0] == '<' && shownAfter(now[1:], old[1:], func(n int) bool { return ends(c, n+1) }) {
			lines = lines[:1]
		} else {
			if zsh {
				lines = lines[:1] // bash does not draw the first rows of its prompt again
			}
			for len(lines) > 0 && (!startsWith(now, old[lines[0].at:]) || !ends(c, len(old)-lines[0].at)) {
				lines = lines[1:]
			}
		}
		if len(lines) == 0 {
			if !zsh && s.inputSet && !s.edit.input && now[0] != '<' {
				old, _ = s.drawingText(c.from.Line, min(c.to.Line, c.from.Line+mostRows), most)
				if startsWith(old, now) || old[0] == '<' {
					s.copiesDue = true // the typed line is still to come
				}
			}
			continue // a later drawing may show it
		}
		s.copies = slices.Delete(s.copies, i, i+1)
		s.replaceRows(lines[0].line, c.to.Line, nil, false)
		gone := c.to.Line - lines[0].line
		start, end = start-gone, end-gone
	}
}

// copyTail returns the first line of text from which on the rows of c have at most
// most characters as drawingText counts them, and are at most rows. It is c.to if
// there is none.
func (s *Screen) copyTail(c lineCopy, most int, rows int64) int64 {
	tail := c.to.Line
	var row []rune
	for n := c.to.Line - 1; n >= max(c.from.Line, c.to.Line-rows); n-- {
		row = squeezed(row[:0], s.AbsLine(n))
		starts := n == c.from.Line || !s.lineWrapped(n-1)
		if starts && len(row) == 0 {
			most--
		}
		if most -= len(row); most < 0 {
			break
		}
		if starts {
			tail = n
		}
	}
	return tail
}

// shownAfter reports whether text has part somewhere with its end where ends says.
func shownAfter(text, part []rune, ends func(int) bool) bool {
	for i := 0; i+len(part) <= len(text); i++ {
		if ends(i+len(part)) && slices.Equal(text[i:i+len(part)], part) {
			return true
		}
	}
	return false
}

func startsWith(text, with []rune) bool {
	return len(with) <= len(text) && slices.Equal(text[:len(with)], with)
}

// guessedDraws is called when a character comes in the first column at a
// guessed prompt (see promptDraw.guessed), where the shell has erased
// nothing: fish draws over what is there, and erases what is left after.
// The first of what it draws for a new size, after a CR or the way up, is
// where its prompt starts. At another time a CR with no LF behind it can as
// well be a change to the line, but on a row below the start also a drawing
// below what a job has printed.
func (s *Screen) guessedDraws() {
	p, here := &s.prompt, s.hist.total+int64(s.cur.y)
	cr, up := s.edit.step == 1, s.up.to == here && s.up.by > 0
	switch {
	case !p.set || !s.atReadline():
	case s.edit.due && !s.pend.set && (cr || up):
		if s.edit.redraw {
			s.restoreCut() // what is above is not the shell's
			s.edit.redraw = false
		}
		p.at, p.lfs, p.moved, p.breaks, p.lower = Pos{Line: s.hist.total + int64(s.cur.y)}, p.own, false, 0, false
		p.drawn = true
	case cr && p.moved && here > p.at.Line:
		p.lower = true
	}
}

// restoreCut is called when the shell starts to draw its line again on the
// cursor's row after a Resize that kept the rows of the line in place and
// cut them to the new width (see reflower.keep). If that row is not the
// first of them, those above were not the shell's: a background job can
// write a line break like readline's, or no line break at all. They get
// their whole text back, as the shell will not write it again, and under
// bash a line that went on in the next row is one again in a wider window.
// (If they were the shell's after all, they stay as a copy.)
func (s *Screen) restoreCut() {
	st, total := s.editStash, s.hist.total
	s.editStash = nil
	if st == nil || st.at < s.FirstLine() || s.hist.limit < len(st.rows)+s.rows { // see reflow
		return
	}
	lines := s.edit.byRow || s.edit.below
	n, end := 0, 0
	for ; n < len(st.rows) && st.at+int64(n) < total+int64(s.cur.y); n++ {
		row, l := s.AbsLine(st.at+int64(n)), st.rows[n]
		if !cutOf(row, l) {
			break // written over since
		}
		if cutLoses(l, len(row)) || lines && wrappedLine(l) && len(l) < len(row) {
			end = n + 1
		}
	}
	if end == 0 {
		return
	}
	for lines && end < n && wrappedLine(st.rows[end-1]) {
		end++ // the rest of that line
	}
	s.replaceRows(st.at, st.at+int64(end), st.rows[:end], !lines)
}

// atReadline reports whether what comes now can be a line editor's: with
// bracketed paste on, or while a shell that does not use it is editing.
func (s *Screen) atReadline() bool {
	return s.buf == s.primary && !s.repaints && (s.modes.BracketedPaste || s.shellEditing && !s.pasteSeen)
}

// editStarts notes that the shell starts to draw on the cursor's row.
func (s *Screen) editStarts() {
	at := Pos{Line: s.hist.total + int64(s.cur.y)}
	s.edit = editRows{set: true, from: at, to: at}
	s.copiesDue = len(s.copies) > 0
}

// inEdit reports whether the logical line of row n is one of the rows known
// to be the shell's.
func (s *Screen) inEdit(n int64) bool {
	e := &s.edit
	if !e.set || n < e.from.Line {
		return false
	}
	for lo := max(e.to.Line, s.FirstLine(), n-lineMost); n > lo && s.lineWrapped(n-1); {
		n--
	}
	return n <= e.to.Line
}

// editGoesOn reports whether the text of row n goes on in the next, because the
// terminal wrapped it or readline broke it there, for a narrower window.
func (s *Screen) editGoesOn(n int64) bool {
	e := &s.edit
	return s.lineWrapped(n) || e.set && n >= e.from.Line && n < e.to.Line
}

// rowBreak follows readline's line break to the cursor's row. The next row
// after a full one goes on with its line, as if the terminal had wrapped it.
func (s *Screen) rowBreak() {
	e, here := &s.edit, s.hist.total+int64(s.cur.y)
	if s.cur.x != 0 || s.top > 0 || s.bot < s.rows-1 || s.margined() || !s.atReadline() || !s.inEdit(e.at) {
		return
	}
	if e.full && s.cur.y > 0 && e.at == here-1 && s.rowCols(s.cur.y-1) == s.cols && s.rowCols(s.cur.y) == s.cols {
		s.buf.lines[s.cur.y-1][s.cols-1].Wrapped = true
	}
	e.to.Line = max(e.to.Line, here)
}

// editErases notes an erase from column 0. readline goes up over its old
// drawing and erases it row by row, and then starts to draw on the topmost.
// One in the middle of the rows known is only a change to the line.
func (s *Screen) editErases(row bool) {
	if s.cur.x == 0 && (s.edit.due || s.edit.redraw) {
		s.edit.answers, s.edit.byRow = true, row && s.shell != ShellZsh
	}
	if n := s.hist.total + int64(s.cur.y); s.cur.x == 0 && (s.edit.redraw || !s.inEdit(n) || n == s.edit.from.Line) {
		s.edit.start = true
	}
}

// upMove is the last way up the cursor was sent by counts of rows: the
// lines it went from and to, and how many rows it was sent up in all, which
// can be more than there were. A shell goes up over its last drawing by as
// many rows as it counts in that.
type upMove struct {
	from, to int64
	by       int
	// blank: it began in the first column of a blank row, when Screen.writes
	// was writes.
	blank  bool
	writes uint64
}

// goesOn reports whether the cursor is where a way up from a blank row has
// brought it, with nothing printed since: a move up now is part of that one.
func (u *upMove) goesOn(s *Screen) bool {
	return u.blank && u.by > 0 && u.to == s.hist.total+int64(s.cur.y) && u.writes == s.writes
}

// When a wider window takes fewer rows, zsh goes down clearing the
// leftover rows (CR LF EL), then back up to the end of the command.
// Count only clears immediately following each extra line break. A job
// printing a line in between must leave the prompt marked as moved.
func (s *Screen) zshClearRow() {
	p := &s.prompt
	if !p.resized || p.lower || !s.modes.BracketedPaste || !s.shellEditing || s.repaints ||
		s.buf != s.primary || s.cur.x != 0 || s.edit.at+1 != s.hist.total+int64(s.cur.y) {
		return
	}
	if p.lfs-max(p.own, s.promptOwn) == p.zshCleared+1 {
		p.zshCleared++
	}
}

// Only discount the extra line breaks once the cursor has returned
// over exactly those rows. Text in any of them could be job output,
// which dropUnreached must leave alone.
func (s *Screen) zshBackUp() {
	p, u := &s.prompt, s.up
	n := p.zshCleared
	p.zshCleared = 0
	if s.buf != s.primary || n >= s.rows-s.cur.y || !u.blank || u.from != p.after.Line || u.by != n ||
		u.from-u.to != int64(n) || p.lfs-n != max(p.own, s.promptOwn) {
		return
	}
	for y := s.cur.y + 1; y <= s.cur.y+n; y++ {
		if !blankRow(s.buf.lines[y]) {
			return
		}
	}
	p.lfs -= n
	p.moved = false
}

// cursorUp moves the cursor up n rows.
func (s *Screen) cursorUp(n int) {
	s.prompt.turn.set = false
	line := func() int64 { return s.hist.total + int64(s.cur.y) }
	if u := &s.up; u.to != line() || u.by == 0 {
		*u = upMove{from: line(), blank: s.cur.x == 0 && blankRow(s.buf.lines[s.cur.y]), writes: s.writes}
	}
	s.cur.y = clamp(s.cur.y-n, s.promptBound(), s.rows-1)
	s.up.to = line()
	s.up.by = min(s.up.by+n, 1<<30)
	if n := s.prompt.zshCleared; n > 0 && s.up.by >= n {
		s.zshBackUp()
	}
	if s.cur.x == 0 && s.edit.answers && !s.pasteSeen {
		// bash before 4 (macOS) erases only the last row of its old
		// drawing, and draws over the others from where it goes now.
		s.edit.start = true
	}
}

// backToPrompt is called at an erase to the end of the screen from column 0.
// A shell can draw its prompt more than once for a size: zsh does with a
// TRAPWINCH that calls reset-prompt. When it has gone up above the first row
// of the prompt it drew for that size, the rows there are not its own, and it
// erases and draws from the prompt's row. (Not a bound for every way up, as in
// promptBound: something else may go up from the prompt to write above it.)
func (s *Screen) backToPrompt() {
	p, here := &s.prompt, s.hist.total+int64(s.cur.y)
	if s.shell == ShellZsh && s.resizedPrompt() &&
		s.up.to == here && here < p.at.Line && s.up.from >= p.at.Line && p.at.Line < s.hist.total+int64(s.rows) {
		s.cur.y = int(p.at.Line - s.hist.total)
	}
}

// dropUnreached is called at an erase to the end of the screen from column 0.
// A window too low for the prompt has its first rows in the history, out of
// the shell's reach: zsh goes up as far as the top of the screen and draws all
// of the prompt again from there, which left a copy of those rows behind.
// They are dropped only when we know where the prompt starts, no line
// break but its own has come since, and there are no more rows than zsh counts
// (see longerThan), so that no output is among them.
func (s *Screen) dropUnreached() {
	p, top := &s.prompt, s.hist.total
	// (With a size from ResizeAtRedraw still to come, redrawResize sees to it.)
	if s.pend.armed || s.shell != ShellZsh || s.buf != s.primary || s.repaints || s.cur.y != 0 || !s.shellEditing || s.commandRuns() {
		return
	}
	if !p.set || p.partial || p.doubt || p.lfs > max(p.own, s.promptOwn) || !s.atPrompt() {
		return
	}
	if !p.marked {
		// Without OSC 133, zsh starts with an erase and turns on
		// bracketed paste after drawing its prompt. Trust that start
		// only for a pending resize, with exactly the learned line
		// breaks and a move back to that very row. A completion list
		// or a background job may otherwise be above the cursor.
		if !s.edit.due || !s.modes.BracketedPaste || p.guessed || p.moved ||
			p.own == 0 || p.lfs != p.own || p.at.Col != 0 || s.up.from-p.at.Line != int64(s.up.by) {
			return
		}
	}
	from := p.at.Line
	if p.at.Col > 0 {
		from++ // the row is shared with the end of a command's output
	}
	if u := s.up; from >= top || from < s.FirstLine() || u.to != top || u.by == 0 || s.longerThan(from) {
		return
	}
	s.dropHistoryFrom(from, nil)
}

// backToEndMark is called at an erase to the end of the screen from column 0,
// as zsh starts its prompt with. Before that zsh writes a "%", or "#" for root,
// in reverse, and as many spaces as go up to the end of the row, and goes back to
// the first column. After output without a line break that is a row further
// down, else the mark's own row, which the erase clears. But when the window
// has become narrower since zsh looked, as a new one can while zsh starts, the
// spaces go on in the next row, and the mark would stay above the prompt. The
// erase then starts at the mark. (A program's line is taken for one only if it
// is no more than that: the character in reverse, and spaces for the whole row.)
func (s *Screen) backToEndMark() {
	if s.buf != s.primary || s.cur.y == 0 || !blankRow(s.buf.lines[s.cur.y]) {
		return
	}
	b := blank(Style{})
	for y := s.cur.y - 1; y >= 0 && wrappedLine(s.buf.lines[y]); y-- {
		row := s.buf.lines[y]
		for x := len(row) - 1; x >= 0; x-- {
			c := row[x]
			c.Wrapped = false
			if c == b {
				continue
			}
			if x > 0 || c.Rune != '%' && c.Rune != '#' || c.Style.Attr&AttrReverse == 0 || y > 0 && wrappedLine(s.buf.lines[y-1]) {
				return
			}
			s.cur.y = y
			if at := (Pos{Line: s.hist.total + int64(y)}); s.outputState == 2 && s.output[1].Line > at.Line {
				s.output[1] = at // an OSC 133 D has come since
			}
			return
		}
	}
}

// longerThan reports whether the shell, which has just gone up over its
// last drawing to draw again, counted fewer rows in that than there are
// from line on: some of them are then not its own. A window one column wide
// says nothing, as bash counts there with another width.
func (s *Screen) longerThan(line int64) bool {
	u, here := s.up, s.hist.total+int64(s.cur.y)
	if u.to != here {
		u = upMove{from: here}
	}
	return u.from-line > int64(u.by) && s.cols > 1
}

// atPrompt reports whether the shell that drew the prompt still has
// bracketed paste on, if it uses it: it turns that off to run a command.
func (s *Screen) atPrompt() bool { return s.modes.BracketedPaste || !s.pasteSeen && !s.prompt.moved }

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
	if e := &s.edit; e.from.Line <= b && e.to.Line >= a {
		*e = editRows{}
	}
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
	// Out is where the command's output starts (the 133 C mark), also
	// when it starts with blank lines. Without Ran, Out.Line is -1; it is
	// below FirstLine if that row is no longer in the history.
	//
	// Experimental: new in 0.7.
	Out Pos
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
			Exit: int(in.exit), HasExit: in.hasExit, Out: in.out})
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
	for b.Line > a.Line && blankText(s.AbsLine(b.Line)) {
		b = Pos{Line: b.Line - 1, Col: s.cols - 1}
	}
	if b.Less(a) || blankText(s.AbsLine(a.Line)) && a.Line == b.Line {
		return Pos{}, Pos{}, false
	}
	return a, b, true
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
