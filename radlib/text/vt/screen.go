package vt

import (
	"time"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// Cell is one grid position. A wide character occupies two cells: the first
// has Width 2, the second has Width 0 and Rune 0. Cells of one Screen can be
// compared with ==.
//
// Rune, when it is a cluster (see IsCluster), and Link are ids in the
// tables of the Screen the cell came from: read them with that Screen's
// CellText, ClusterText and LinkURI. In another Screen they mean nothing.
//
// Ids are reclaimed once no cell of the Screen uses them, so a Cell copied
// out by the caller may read as different text or another link after later
// Writes: read ids only from cells the Screen still holds, or copy the text
// out (see the package documentation).
type Cell struct {
	// Rune is the character, or a cluster id (see Screen.ClusterText).
	Rune    rune
	Width   uint8
	Wrapped bool // set on a line's last cell when the text continues on the next line
	// Link is the OSC 8 hyperlink the cell belongs to, an id in the
	// Screen's link table (see Screen.LinkURI); 0 for none.
	Link  uint16
	Style Style
}

func blank(s Style) Cell { return Cell{Rune: ' ', Width: 1, Style: Style{BG: s.BG}} }

type cursor struct {
	x, y     int
	style    Style
	wrapNext bool
	origin   bool
	// Character sets: what G0 and G1 hold, and which of them is in use
	// (SO selects G1, SI selects G0). Saved and restored with the cursor.
	charset [4]charset // G0 to G3
	gl      uint8
	ss      uint8  // SS2 or SS3: the next character comes from G2 or G3
	link    uint16 // OSC 8 hyperlink for printed text
}

// charset is a 94-character set that can be designated to G0 or G1.
type charset uint8

const (
	charsetASCII charset = iota
	charsetDECGraphics
)

// decGraphics maps 0x5f-0x7e in the DEC Special Graphics set (ESC ( 0),
// which terminfo's acsc/smacs use for line drawing.
var decGraphics = [...]rune{
	' ',                                    // _ blank
	'◆', '▒', '␉', '␌', '␍', '␊', '°', '±', // ` a b c d e f g
	'␤', '␋', '┘', '┐', '┌', '└', '┼', '⎺', // h i j k l m n o
	'⎻', '─', '⎼', '⎽', '├', '┤', '┴', '┬', // p q r s t u v w
	'│', '≤', '≥', 'π', '≠', '£', '·', // x y z { | } ~
}

type buffer struct {
	lines [][]Cell
	saved cursor
}

func newBuffer(cols, rows int) *buffer {
	b := &buffer{lines: make([][]Cell, rows)}
	for i := range b.lines {
		b.lines[i] = blankLine(cols, Style{})
	}
	return b
}

func blankLine(cols int, s Style) []Cell {
	l := make([]Cell, cols)
	for i := range l {
		l[i] = blank(s)
	}
	return l
}

// reuseLine blanks l in place when it has the right width, saving an
// allocation, and otherwise makes a new line.
func reuseLine(l []Cell, cols int, s Style) []Cell {
	if len(l) != cols {
		return blankLine(cols, s)
	}
	b := blank(s)
	if len(l) == 0 {
		return l
	}
	// Doubling copies are memmoves, much faster than a store per cell.
	l[0] = b
	for n := 1; n < len(l); n *= 2 {
		copy(l[n:], l[:n])
	}
	return l
}

// Modes are terminal modes the front end needs to know about.
type Modes struct {
	AppCursor      bool // DECCKM
	AppKeypad      bool // DECKPAM (ESC =) / DECNKM (mode 66): keypad sends ESC O x
	CursorVisible  bool // DECTCEM
	BracketedPaste bool
	AltScreen      bool
	Mouse          MouseMode
	// MouseEncoding is how mouse reports are written (modes 1005, 1006,
	// 1015, 1016; the last one set wins).
	MouseEncoding keys.MouseFormat
	// AltScroll (mode 1007, on by default): the wheel on the alternate
	// screen sends arrow keys when the program doesn't take the mouse.
	AltScroll   bool
	FocusReport bool // 1004: send CSI I / CSI O when focus changes
	SyncOutput  bool // 2026: the program is mid-update; see SyncHold
	// 2027: a grapheme cluster takes one cell group, as wide as the
	// cluster. Off, every character advances the
	// cursor by its own width, as wcwidth has it.
	GraphemeCluster bool
	// 2031: report the theme turning dark or light (CSI ? 997 ; 1|2 n).
	ColorSchemeReport bool
	// 2048: report size changes in-band (see Screen.ReportSize).
	InBandResize bool
	// The text cursor's shape and whether it blinks: what the program
	// asked for with DECSCUSR (CSI Ps SP q) or mode 12, else the defaults
	// given to SetCursorDefault.
	CursorShape CursorShape
	CursorBlink bool
	// KittyFlags are the kitty keyboard protocol's flags of the screen in use.
	KittyFlags keys.KittyFlags
	// ModifyOtherKeys is the level of xterm's mode of that name, 0 to 2.
	ModifyOtherKeys uint8
	// ReverseVideo (DECSCNM, mode 5): the screen's default foreground and
	// background change places, as tput flash does for a moment.
	ReverseVideo bool
	// Newline (LNM, ANSI mode 20): line feed also returns the carriage,
	// and Enter sends CR LF.
	Newline bool
}

// Keys returns the modes that change what keys send, for keys.Encode.
func (m Modes) Keys() keys.Modes {
	return keys.Modes{
		AppCursor: m.AppCursor, AppKeypad: m.AppKeypad, Newline: m.Newline,
		KittyFlags: m.KittyFlags, ModifyOtherKeys: m.ModifyOtherKeys,
	}
}

// CursorShape is the text cursor's shape.
type CursorShape uint8

const (
	CursorBlock CursorShape = iota
	CursorUnderline
	CursorBar
)

// cursorLook is a program's choice of cursor; the zero value means "the
// configured default" for both parts.
type cursorLook struct {
	shape CursorShape
	set   bool // shape chosen by DECSCUSR
	blink int8 // 0 default, 1 on, -1 off (DECSCUSR or mode 12)
}

// SetGraphemeDefault sets whether mode 2027 (grapheme clusters, see
// Modes.GraphemeCluster) is on when the screen starts and after a reset;
// it is off unless set. Changing the default also sets the mode now, and
// what XTSAVE saved; setting the same default again leaves alone what a
// program chose.
func (s *Screen) SetGraphemeDefault(on bool) {
	if s.graphemeDef == on {
		return
	}
	s.graphemeDef = on
	s.modes.GraphemeCluster = on
	// A shell at its prompt has saved the mode to put back for the next
	// command (see the shell integration): that is the new default too.
	if _, ok := s.savedModes[2027]; ok {
		s.savedModes[2027] = on
	}
}

// SetCursorDefault sets the cursor shape and blinking used until a program
// chooses its own (and after it resets to the default with DECSCUSR 0).
func (s *Screen) SetCursorDefault(shape CursorShape, blink bool) {
	s.cursorDef = cursorLook{shape: shape, set: true, blink: map[bool]int8{true: 1, false: -1}[blink]}
	s.applyCursorLook()
}

func (s *Screen) applyCursorLook() {
	s.modes.CursorShape = s.cursorDef.shape
	if s.look.set {
		s.modes.CursorShape = s.look.shape
	}
	b := s.cursorDef.blink
	if s.look.blink != 0 {
		b = s.look.blink
	}
	s.modes.CursorBlink = b > 0
}

// decscusr applies CSI Ps SP q: 0 default, 1/2 blinking/steady block,
// 3/4 underline, 5/6 bar.
func (s *Screen) decscusr(ps int) {
	switch {
	case ps == 0:
		s.look = cursorLook{}
	case ps >= 1 && ps <= 6:
		s.look = cursorLook{shape: CursorShape((ps - 1) / 2), set: true, blink: int8(1 - 2*((ps-1)%2))}
	default:
		s.unknown()
		return
	}
	s.applyCursorLook()
}

// decscusrParam is the DECSCUSR parameter that gives the current cursor.
func (s *Screen) decscusrParam() int {
	ps := 1 + 2*int(s.modes.CursorShape)
	if !s.modes.CursorBlink {
		ps++
	}
	return ps
}

// MouseMode is which mouse events the program wants reported.
type MouseMode uint8

const (
	MouseOff    MouseMode = iota
	MouseClick            // 1000: presses and releases
	MouseDrag             // 1002: plus motion while a button is held
	MouseMotion           // 1003: all motion
	MousePress            // 9: X10 compatibility, presses only, no modifiers
)

// Screen is the terminal state: two grids (primary and alternate), the
// cursor and modes. Make one with NewScreen; the zero Screen doesn't work. It
// is not safe for concurrent use.
type Screen struct {
	// Shell integration (shellint.go): the OSC 7 directory, and the stable
	// line numbers of OSC 133 prompts on the primary screen, in order.
	cwdHost, cwdPath string
	marks            []int64
	markInfo         []promptInfo   // what followed each mark, index for index
	input            Pos            // where typing starts at the last prompt (133 B)
	inputSet         bool           // input is that prompt's, and no command runs
	copies           []lineCopy     // rows the shell may have left of its drawings: see dropLineCopies
	copiesDue        bool           // the shell has begun to draw since the last Write
	cmdEvents        []CommandEvent // since TakeCommandEvents
	output           [2]Pos         // the last command's output, from OSC 133 C to D
	shellEditing     bool           // see SetShellEditing
	writes           uint64         // calls to Write, for editStash
	savedExtra       int            // columns clipped from the saved primary cursor during a drag
	editStash        *editStash     // see keep
	cutLine          *cutLine       // see cutLine
	prompt           promptDraw     // where the shell started its prompt
	backTo           promptBack     // see pasteEnds
	ptyCols          int            // see PtySized; 0 until it is called
	ptyRows          int            // the grid's rows at the last PtySized; 0 until then
	told             toldCols       // see unended
	unendedAt        unendedRow     // see unended
	pend             pendingSize    // see ResizeAtRedraw
	edit             editRows       // see shellint.go
	pasteSeen        bool           // a program on the primary screen has turned bracketed paste on
	up               upMove         // see cursorUp
	promptLFs        int            // line breaks since an erase to the end of the screen from column 0
	promptOwn        int            // how many of them zsh's prompt has itself: see promptDraw.moved
	owed             int            // sizes the shell was told of and has not drawn for: see takesAnswer
	otherWidth       uint64         // the Write in which the shell drew for another width: see drawingTop
	answered         bool           // reflow takes the drawing as one for the grid's width: see owes
	pull             bool           // Resize takes rows back from the history: see redrawResize
	resized          bool           // see TakeResized
	cleared          clearedRows    // see settleCleared
	rep              repaint        // see repaint.go
	above            lineAbove      // see repaint.go
	inErase          bool           // eraseLine is called by eraseDisplay
	repaints         bool           // see SetRepaintsOnResize
	shell            ShellKind      // see SetShell
	ul               ulTable        // true underline colours (style.go)
	textSizing       bool           // Options.TextSizing
	lineSizes        bool           // see linesize.go
	noPictures       bool           // Options.NoPictures
	editorWidth      func(rune) int // SetLineEditorWidth
	atEditor         bool           // OSC 133 A has come, and no C since
	bidi             bidiState      // see bidi.go
	sized            sizedTable     // text of other sizes in cells (sizedtext.go)
	keepRefs         bool           // ids are not to be reclaimed now
	clusters         clusterTable   // grapheme clusters in cells (cluster.go)
	links            linkTable      // OSC 8 links in cells (links.go)
	outputState      uint8          // 0 none, 1 running (C seen), 2 done (D seen)
	innerShell       bool           // a shell runs as that command: see ShellChanged

	clearKeeps bool   // ED 2 pushes the screen into history: SetClearKeeps
	wordSep    string // what ends a word for WordAt; "" is DefaultWordSeparators
	// protocols.go
	progress     Progress
	progressSeen bool
	pointerShape string
	pointerStack []string
	otherPointer string // those of the screen not shown
	otherStack   []string
	userVars     map[string]string

	cursorDef  cursorLook // configured cursor (SetCursorDefault)
	look       cursorLook // the program's choice
	cols, rows int
	primary    *buffer
	alt        *buffer
	buf        *buffer
	cur        cursor
	top, bot   int // scroll region, inclusive
	// The left and right margins, inclusive (margins.go), and whether mode
	// 69 (DECLRMM) lets DECSLRM set them.
	left, right int
	leftRight   bool
	rectExtent  uint8 // DECSACE: see changeRect
	autowrap    bool
	insert      bool
	modes       Modes
	// graphemeDef is mode 2027's state after a reset (SetGraphemeDefault).
	graphemeDef bool
	tabs        []bool // for the widest the grid has been, or more
	noTabs      bool   // TBC 3 cleared them all: a wider grid gets none
	lastRune    rune
	lastDrawn   bool // it came from the line drawing character set
	repeating   bool // repeat prints lastRune
	// ambiguousWide: see SetAmbiguousWide.
	ambiguousWide bool
	// Grapheme cluster segmentation of the text being printed: the state
	// after the last character, and what the cell it went to then held.
	// When the cell before the cursor holds something else (the cursor
	// moved, the cell was erased) the state describes text that is not
	// there, and the next character starts afresh.
	gb       segment.GraphemeState
	lastCell rune
	// lastAtEdge: that character ended at the right edge, so the cursor
	// could not move past it and is still on it.
	lastAtEdge  bool
	wraps       uint   // line breaks of text at the edge (see repeat)
	repRow      []Cell // scratch for repeat
	title       string
	titles      []string // CSI 22 t pushes, CSI 23 t pops
	bell        bool     // BEL since TakeBell
	notes       []Notification
	noteParts   []notifyPart // OSC 99 notifications still arriving
	dirty       []bool
	shift       int // see Shifted
	histEdits   int // see HistoryEdits
	reply       func([]byte)
	parser      *parser
	hist        history
	altSaved    bool // the alternate screen was entered saving the cursor
	altSized    bool // and has another size since
	scrolled    int
	gfx         graphics
	cellW       int // cell size in pixels, for images
	cellH       int
	onClipboard func(ClipboardRequest)
	colors      *Colors         // the theme, for colour queries; may be nil
	over        *ColorOverrides // colours programs set (OSC 4/10/11/12)
	overGen     uint64
	colorStack  []*ColorOverrides // XTPUSHCOLORS / OSC 30001
	savedModes  map[int]bool      // XTSAVE
	syncStart   time.Time         // when mode 2026 was last set
	keys        [2]keyFlags       // kitty keyboard flags: main screen, alternate screen
	wait        pictureWait       // see picturewait.go
	// noFileMedia refuses kitty graphics that name a file or shm object.
	noFileMedia   bool
	maxImageBytes int
	version       string // XTVERSION answer
	termName      string // XTGETTCAP TN
	pointerKnown  func(name string) bool
}

// NewScreen makes a screen of cols by rows cells (each at least 1). opt
// may be nil for the defaults: no history, no replies, and no images read
// from files.
func NewScreen(cols, rows int, opt *Options) *Screen {
	var o Options
	if opt != nil {
		o = *opt
	}
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	s := &Screen{reply: o.OnReply, cellW: 8, cellH: 16, noFileMedia: !o.FileMedia,
		maxImageBytes: o.MaxImageBytes, version: o.Version, termName: o.TermName,
		pointerKnown: o.PointerShapeKnown, textSizing: o.TextSizing, lineSizes: o.LineSizes, noPictures: o.NoPictures}
	s.wait.onResume = o.OnResume
	if s.maxImageBytes <= 0 {
		s.maxImageBytes = DefaultMaxImageBytes
	}
	if s.version == "" {
		s.version = "vt"
	}
	if s.termName == "" {
		s.termName = "xterm-256color"
	}
	s.cols, s.rows = cols, rows
	s.primary = newBuffer(cols, rows)
	s.alt = newBuffer(cols, rows)
	s.buf = s.primary
	s.tellCols(cols, false)
	s.reset()
	s.parser = newParser(s)
	s.SetScrollback(o.Scrollback)
	return s
}

func (s *Screen) reset() {
	s.cleared = clearedRows{}
	s.cutLine = nil
	s.repaintStop()
	s.cur = cursor{}
	s.top, s.bot = 0, s.rows-1
	s.leftRight, s.rectExtent = false, 0
	s.resetColumns()
	s.autowrap = true
	s.insert = false
	s.modes = Modes{CursorVisible: true, AltScroll: true, GraphemeCluster: s.graphemeDef}
	s.resetKeyboard()
	s.look = cursorLook{}
	s.applyCursorLook()
	s.buf = s.primary
	s.clearImages(true)
	s.gfx.file = nil
	s.gfx.pending, s.gfx.pendingBuf = nil, nil
	s.resetTabs()
	s.lastRune = 0
	s.gb, s.lastCell = 0, 0
	s.title, s.titles = "", nil
	s.resetColors()
	s.savedModes = nil
	s.marks, s.markInfo, s.inputSet = nil, nil, false
	s.edit, s.copies = editRows{}, nil
	s.outputState, s.cmdEvents, s.atEditor = 0, nil, false
	s.settleHeld(true)
	s.prompt, s.backTo, s.owed, s.otherWidth = promptDraw{}, promptBack{}, 0, 0
	if s.progress != (Progress{}) {
		s.progress, s.progressSeen = Progress{}, true
	}
	s.pointerShape, s.pointerStack = "", nil
	s.otherPointer, s.otherStack = "", nil
	s.dirty = make([]bool, s.rows)
	for _, b := range []*buffer{s.primary, s.alt} {
		b.saved = cursor{}
		for y := range b.lines {
			b.lines[y] = reuseLine(b.lines[y], s.cols, Style{})
		}
	}
	s.bidi.set = [2]bidiMode{}
	s.bidi.any = s.bidi.any && s.hist.n > 0 // Order is for lines of the history too
	s.markAllDirty()
}

// softReset is DECSTR (CSI ! p): modes and state go back to their
// defaults, the screen contents and cursor position stay. `reset` (tput
// rs2) sends it.
func (s *Screen) softReset() {
	s.modes.CursorVisible = true
	s.insert = false
	s.cur.origin = false
	s.autowrap = true
	s.modes.AppCursor = false
	s.modes.AppKeypad = false
	s.top, s.bot = 0, s.rows-1
	s.leftRight, s.rectExtent = false, 0
	s.resetColumns()
	s.cur.style = Style{}
	s.cur.charset = [4]charset{}
	s.cur.gl = 0
	s.cur.link = 0
	s.cur.wrapNext = false
	s.buf.saved = cursor{}
	s.setBidiMode(bidiMode{})
	s.resetKeyboard()
}

func (s *Screen) resetTabs() {
	clear(s.tabs)
	for i := 8; i < len(s.tabs); i += 8 {
		s.tabs[i] = true
	}
	s.noTabs = false
	s.growTabs()
}

// growTabs makes tab stops for the columns of a wider grid. Those that are
// there stay as they are, also when the grid gets narrower.
func (s *Screen) growTabs() {
	for x := len(s.tabs); x < s.cols; x++ {
		s.tabs = append(s.tabs, x > 0 && x%8 == 0 && !s.noTabs)
	}
}

// Write feeds program output into the terminal. It takes all of p and never
// fails. With Options.OnResume it can return before all of it is shown: see
// Waiting.
func (s *Screen) Write(p []byte) (int, error) {
	if s.wait.job != nil && s.keep(p) {
		return len(p), nil
	}
	s.wait.quick = quickWait
	s.payWorkTime()
	s.write(keptOutput{b: p}, nil)
	return len(p), nil
}

// write parses k, after first has run if that is not nil. What comes after a
// picture that is waited for is kept.
func (s *Screen) write(k keptOutput, first func()) {
	defer s.settleRelative()
	if s.bidi.on {
		defer s.staleOrders()
	}
	p := k.b
	s.writes++
	s.savedExtra = 0
	if !k.paid {
		s.payWork(int64(len(p)))
	}
	if s.rep.live {
		s.swapGrid()
	}
	if first != nil {
		first()
	}
	if n := s.parser.write(p); n < len(p) {
		s.keepRest(p[n:])
		p = p[:n]
	}
	s.settle()
	if s.rep.in {
		s.repaintWrite()
	}
	if s.above.set && !s.rep.live {
		s.drawnWhole()
	}
	if len(p) == 0 && first != nil {
		return // no output came, so it says nothing of the shell's drawing
	}
	if len(s.prompt.held) > 0 {
		s.settleHeld(false)
	}
	if len(s.cleared.rows) > 0 {
		s.settleCleared(len(p))
	}
	if s.copiesDue {
		s.dropLineCopies(len(p))
	}
	if s.prompt.copyBurst {
		s.dropCopy(len(p))
	}
}

// Size returns columns and rows.
func (s *Screen) Size() (int, int) { return s.cols, s.rows }

// Cell returns the cell at column x, row y. It panics outside the screen.
func (s *Screen) Cell(x, y int) Cell { return s.buf.lines[y][x] }

// Line returns row y. The slice belongs to the Screen: don't modify it, and
// use it only until the next call that changes the Screen. Line panics if there
// is no row y.
func (s *Screen) Line(y int) []Cell { return s.buf.lines[y] }

// Cursor returns the cursor position.
func (s *Screen) Cursor() (x, y int) { return s.cur.x, s.cur.y }

// Modes returns the current terminal modes.
func (s *Screen) Modes() Modes { return s.modes }

// TakeBell reports whether the bell rang since the last call.
func (s *Screen) TakeBell() bool {
	b := s.bell
	s.bell = false
	return b
}

// Title returns the window title set by the program.
func (s *Screen) Title() string { return s.title }

// Dirty reports whether row y changed since the last ClearDirty. It panics if
// there is no row y.
func (s *Screen) Dirty(y int) bool {
	if s.bidi.due {
		s.dirtyOrders()
	}
	return s.dirty[y]
}

// ClearDirty marks every row as drawn.
func (s *Screen) ClearDirty() {
	if s.bidi.on {
		s.drawnOrders()
		s.bidi.due = false
	}
	for i := range s.dirty {
		s.dirty[i] = false
	}
	s.shift = 0
}

// Shifted returns how many rows the whole screen scrolled up since the
// last ClearDirty. What was drawn then, moved up that many rows, is
// correct except for the rows Dirty reports; those are counted after the
// move. It is 0 when everything is dirty anyway.
func (s *Screen) Shifted() int { return s.shift }

// HistoryEdits counts the changes to lines that were in the history
// already: a reflow, or rows of a shell's prompt taken out of it or put
// back (see ResizeAtRedraw). As long as it stays the same, the line of a
// number (see Pos) never changes, so a drawing of it can be kept. Lines
// that come in at the end or are dropped at the start do not count.
func (s *Screen) HistoryEdits() int { return s.histEdits }

func (s *Screen) markAllDirty() {
	for i := range s.dirty {
		s.dirty[i] = true
	}
	s.shift = 0
	if s.bidi.on {
		s.staleOrders()
	}
}

// Resize changes the grid size. When the width changes, the primary screen
// and its history are reflowed: wrapped lines are joined
// and wrapped again, and the cursor stays on its character. The alternate
// screen is truncated or padded, and so is the primary screen when only
// the height changes: if the cursor would fall off the bottom then, the
// content scrolls up so the cursor line stays visible. A taller screen
// whose text reached the bottom row takes lines back from the history,
// so the text stays at the bottom, as it does when the width changes.
//
// Reflowing renumbers lines, so a Pos from before means something else
// after. Pass pointers to the positions to keep (each once): they are
// changed to where their text is now. Lines that scroll into history
// during a reflow are not counted by TakeScrolled; pass the position of the
// top of a scrolled-back view instead.
func (s *Screen) Resize(cols, rows int, track ...*Pos) {
	s.prompt.copyFrom, s.prompt.copyTo, s.prompt.copyLen, s.prompt.copyBurst = 0, 0, 0, false // the lines are numbered anew
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	s.settleCleared(0)
	s.repaintDrop()
	if s.repaints && s.pend.armed {
		s.pend.cols, s.pend.rows = cols, rows // nobody asked for that one: see switchScreen
	}
	s.above = lineAbove{}
	// Rows that a Resize cut under a shell which now will not draw them
	// again (see ResizeAtRedraw) are laid out whole again, whatever changes.
	cut := s.editStash != nil && s.edit.redraw && !s.shellEditing && !s.repaints && s.buf == s.primary
	if cols == s.cols && rows == s.rows && !cut {
		return
	}
	if s.edit.step == 3 {
		s.rowBreak() // the last row of the line is empty
	}
	waits := s.cur.wrapNext
	s.countLine()
	switch s.edit.step { // the row may be elsewhere now
	case 1, 3, stepResized:
		s.edit.step = stepResized
	default:
		s.edit.step = 0
	}
	s.edit.start = false
	s.up = upMove{}
	s.prompt.zshCleared = 0
	s.joinCutLine()
	// A taller screen goes through the reflow too when there is history
	// for it to take rows back from. With the width unchanged that leaves
	// the history alone but for its newest rows.
	oldTotal := s.hist.total
	reflowed := cut || cols != s.cols || rows > s.rows && s.hist.n > 0 && !s.repaints && s.buf == s.primary
	// A height-only drag can cut a hard line below the cursor in
	// a multiline prompt. resizeBuffer only saves soft continuations.
	// Use the same stash as a width change, even with no history to
	// pull back when the screen grows again.
	if !reflowed && s.buf == s.primary && s.shellEditing && !s.repaints && !s.commandRuns() {
		if rows > s.rows {
			reflowed = s.editStash != nil && s.edit.redraw
		} else if s.prompt.set && !s.prompt.partial && s.prompt.at.Line <= s.hist.total+int64(s.cur.y) {
			for _, line := range s.primary.lines[max(rows, s.cur.y+1):] {
				if !blankRow(line) {
					reflowed = true
					break
				}
			}
		}
	}
	if reflowed {
		s.reflow(cols, rows, track, nil, nil)
	} else {
		s.resizeBuffer(s.primary, cols, rows)
	}
	shift := s.resizeBuffer(s.alt, cols, rows)
	if s.buf == s.alt {
		// Alternate rows are numbered from the end of primary history.
		// Account for the rows dropped above the cursor before clamping.
		delta := s.hist.total - oldTotal - int64(shift)
		for _, p := range track {
			y := p.Line - oldTotal - int64(shift)
			p.Line = s.hist.total + min(max(y, 0), int64(rows-1))
			p.Col = clamp(p.Col, 0, cols-1)
		}
		// An image may straddle the new top. Move its anchor with the
		// text and discard it only when all its rows have gone.
		s.gfx.empty = emptyRows{}
		s.deletePlacements(func(p *Placement) bool {
			if !p.alt {
				return false
			}
			p.line += delta
			y := p.line - s.hist.total
			return y+int64(p.Rows) <= 0 || y >= int64(rows)
		})
	}
	s.cols, s.rows = cols, rows
	s.tellCols(cols, false)
	s.altSized = s.buf == s.alt
	s.top, s.bot = 0, rows-1
	s.resetColumns()
	s.growTabs()
	s.dirty = make([]bool, rows)
	s.markAllDirty()
	s.cur.y = clamp(s.cur.y, 0, rows-1)
	if s.sized.any && s.cur.x > s.edge() {
		full := waits && s.cur.x == s.edge()+1 // it still is at the end of the text
		s.settleX()
		s.cur.wrapNext = full && s.autowrap
		s.lastAtEdge = s.cur.wrapNext
	}
}

// resizeBuffer truncates or pads b's lines to the new size.
// It returns the number of rows removed from the top.
func (s *Screen) resizeBuffer(b *buffer, cols, rows int) int {
	cur := s.cursorOf(b)
	shift := 0
	if cur != nil && cur.y >= rows {
		shift = cur.y - rows + 1
	}
	if b == s.primary && cur != nil && len(b.lines) > rows+shift {
		s.cutCursorLine(b.lines[shift:], cur.y-shift, rows, false)
	}
	if b == s.primary {
		for y := 0; y < shift; y++ {
			s.hist.push(b.lines[y])
		}
		s.scrolled += shift
	}
	lines := make([][]Cell, rows)
	for y := range lines {
		src := y + shift
		if src < len(b.lines) {
			l := b.lines[src]
			if b == s.alt && len(l) < cols && wrappedLine(l) {
				// The old edge is now inside the row. The alternate
				// screen pads its rows without rewrapping them.
				last := &l[len(l)-1]
				if isSpacer(*last) {
					*last = blank(last.Style)
				}
				last.Wrapped = false
			}
			if s.sized.any && lineSize(l) != LineNormal && len(l) != cols {
				if wide, ok := resizeWide(l, cols); ok {
					lines[y] = wide
					continue
				}
				l = plainLine(l)
			}
			if len(l) > cols {
				l = l[:cols]
				if l[cols-1].Width == 2 {
					l[cols-1] = blank(l[cols-1].Style)
				}
			} else {
				for len(l) < cols {
					l = append(l, blank(Style{}))
				}
			}
			lines[y] = l
		} else {
			lines[y] = blankLine(cols, Style{})
		}
	}
	b.lines = lines
	// In mode 1049 the hidden primary's saved cursor is cur itself.
	if cur != &b.saved {
		b.saved.y = clamp(b.saved.y-shift, 0, rows-1)
	}
	if b == s.alt && cols != s.cols {
		// The alternate screen pads or clips each row in place. A
		// pending wrap at the old edge moves into the padding on growth.
		b.saved.setReflowCol(b.saved.reflowCol(s.cols), cols, false)
		if cur != nil {
			cur.setReflowCol(cur.reflowCol(s.cols), cols, false)
		}
	}
	if cur != nil {
		cur.y -= shift
	}
	return shift
}

// cursorOf returns the cursor that belongs to b: the cursor, or for the
// primary screen behind the alternate one, the cursor saved on the way
// there (mode 1049). It is nil when b is not shown and has none.
func (s *Screen) cursorOf(b *buffer) *cursor {
	switch {
	case b == s.buf:
		return &s.cur
	case b == s.primary && s.altSaved:
		return &b.saved
	}
	return nil
}
