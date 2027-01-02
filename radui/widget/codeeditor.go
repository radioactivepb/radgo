package widget

import (
	"bytes"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/undojoin"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DefaultCodeTabWidth is the tab width of a CodeEditor whose TabWidth is
// zero, in columns.
const DefaultCodeTabWidth = 4

// DefaultCodeUndoLimit is the number of undo steps a new CodeEditor
// keeps (its buffer's UndoLimit).
const DefaultCodeUndoLimit = 10000

// lazyLookahead is how many lines past a LazyStyler's styled lines a
// CodeEditor styles while painting, about 20 ms of TextMate tokenizing;
// lines further on show plain until idle-time styling reaches them.
const lazyLookahead = 300

// lazyIdleStep is how many lines a LazyStyler styles in one idle step,
// a few milliseconds, so typing during catch-up does not stall.
const lazyIdleStep = 100

// lazyIdleTime is how long an idle step may take: one may run before each
// frame while the user drags the bar, and a frame has 6.9 ms at 144 Hz.
const lazyIdleTime = 2 * time.Millisecond

// advanceIdle has ls style lines for one idle step, and reports whether all
// are styled.
func advanceIdle(ls LazyStyler) bool {
	const few = 10
	start := time.Now()
	for n := 0; n < lazyIdleStep; n += few {
		if ls.Advance(few) {
			return true
		}
		if time.Since(start) >= lazyIdleTime {
			break
		}
	}
	return false
}

// LazyStyler is a TextStyler that styles lines in order and remembers
// what it has done, such as widget/syntax's Highlighter. A CodeEditor
// asks it how far it has got: lines far past that show plain at first
// and are styled a slice at a time between frames, so jumping to the
// end of a large file does not stall the UI. Its methods are called on
// the UI goroutine.
type LazyStyler interface {
	TextStyler
	// StyledLines returns how many leading lines are styled already:
	// StyleLine is quick for them.
	StyledLines() int
	// Advance styles up to n more lines and reports whether every line
	// is now styled.
	Advance(n int) bool
}

// CodeEditor is a text editor for source code, backed by radlib-go's
// text/buffer, a piece table, so edits cost the same in a large file as
// in a small one. It lays out one line at a time in the theme's
// monospace font, and only the lines in view: opening or scrolling a
// file of a hundred thousand lines does not lay out the rest.
//
// It has a line-number gutter, a highlight on the caret's line, tab
// stops every TabWidth columns, Tab and Shift+Tab to indent and outdent
// (lines of a selection together), Enter that keeps the line's
// indentation (one level more after an opening bracket), Backspace that
// removes a whole indent level of spaces, Home that goes to the first
// non-blank character and then to the line start, undo and redo,
// selection, the clipboard, the primary selection, drag and drop of
// text, input methods and a context menu, as TextArea has. Lines do not
// wrap; long lines scroll sideways.
//
// Colouring comes from a TextStyler (SetStyler), usually widget/syntax's
// Highlighter over radlib-go's text/highlight. A styler that is also a
// LazyStyler, as that Highlighter is, is asked only for the lines in
// view and styles the lines up to them between frames. The Highlighter
// keeps its own copy of the text, fed by the editor's changes, so a
// highlighted file is held in memory twice.
//
// What a language-server client, a debugger or version control shows
// goes through hooks; the editor speaks no protocol itself. Gutter
// marks (SetGutterMarks, with MarkerColumn and OnGutterClick) show
// breakpoints, diagnostics and change bars; decorations
// (SetDecorations) underline or colour ranges and fill whole lines;
// both follow edits and show their tips when the pointer rests on
// them. SetTokens colours names by their meaning, over the styler's
// colours. OnComplete and ShowCompletions show a completion list, which
// can be filled later by an asynchronous server. A completion can be a
// snippet with tab stops to fill in (InsertSnippet). The bracket next to the
// caret and its match are boxed (MatchingBracket), and GoToLine and
// ShowGoToLine move to a line. Offsets convert to a language server's
// UTF-16 positions with Buffer().Snapshot().PosUnits and OffsetUnits.
// OnRest, OnTyped and OnTextClick report where the pointer rests, what
// was typed and modified clicks, ShowInfo shows hover text or a
// signature next to the text, and OffsetAt and OffsetRect map between
// points and offsets: widget/lspedit binds a language server through
// them.
//
// Lines can be folded away over ranges the program gives
// (SetFoldRanges): the gutter then has a column of chevrons, and a
// closed fold shows "…" after its first line, with the errors, warnings
// and notes of the folded lines (SetGutterMarks). The caret is never
// hidden; going into a fold opens it. Assistive technology is given the text
// without the folded lines, with "…" where they are; a whole value it
// sets back keeps the lines of every "…" it still has.
//
// Inlay hints (SetInlayHints) show types and parameter names inside
// lines; they are not part of the text. Code lenses (SetCodeLenses) are
// small lines of text above a line, which can be clicked.
//
// When a font change makes the lines taller or shorter, the line at the
// top of the view stays there, and the caret stays in view if it was.
//
// It can have several cursors at once, which type, delete, move and select
// together; an undo step takes back what all of them did and puts them
// back. Ctrl+D (Command+D on macOS) selects the word at the caret and then
// adds the next place with the same text, Ctrl+Shift+L adds all of them,
// Ctrl+Alt+Up and Ctrl+Alt+Down add a caret on the next line, as
// Shift+Alt+Up and Shift+Alt+Down do (Windows' Narrator takes Ctrl+Alt
// with the arrows for its own table commands), Alt+click
// adds one or takes it away, and dragging with Shift+Alt selects a box,
// from the caret to the pointer. Escape or a plain click goes back to one.
// A shortcut of the program on one of these keys wins, and NoMultiCursor
// turns them off. Text copied from several cursors is pasted back one part
// for each when there are as many, as is text with as many lines. One
// cursor is the main one, the last added: Selection, OnSelect, completion,
// assistive technology and an input method's text while it is composed go
// by it, and there is no completion list while there are others. See
// SetSelections, SelectNextMatch, SelectAllMatches and SelectColumns.
//
// Not supported: a minimap, soft wrapping, and
// right-to-left lines beyond what the text layout does on its own (each
// line is laid out left to right). In a right-to-left layout the gutter
// stays at the left; the vertical scroll bar is at the left edge too,
// and the gutter starts clear of it.
//
// A line longer than a few kilobytes (minified code, a data URL) is laid
// out in chunks of one to four kilobytes, cut where the content says so
// that an edit lays out only the chunks around it, and only the chunks
// in view are drawn and keep their layouts. Typing, deleting, or moving
// the caret by character or word anywhere in a 5 MB line costs about
// what it costs in a short line (radui-go issues #114 and #115): an
// edit reads only the text from the chunk before it to the next
// unchanged chunk boundary. Opening such a line shapes it once (about
// half a second for 5 MB). A styler's StyleLine still gets the whole
// line after each edit in it, but only the chunks whose styles changed
// are laid out again. An edit in a line holding tabs reads the
// whole line again (a few milliseconds per megabyte; unchanged chunks
// still come from the cache), and one before a long run of text that is
// not ASCII, whose chunks are all cut at four kilobytes, lays out again
// every chunk of that run after the edit, as the cuts move. Chunks are
// shaped on their own: kerning and right-to-left reordering do not
// cross a chunk boundary, which only falls between two ASCII characters
// that are not both punctuation (or, in a stretch of more than four
// kilobytes of other text, at any grapheme cluster boundary).
//
// Find and ReplaceAll search with a regexp where the buffer keeps the
// text, a line at a time, so a find bar can search a large file on
// every keystroke without copying it; MatchStyler marks the same
// matches. For assistive technology the text is copied once per change
// and a long line in view is described only where it shows.
//
// For the files it edits, see [DocumentController], which opens and saves
// them, titles the window and asks about unsaved changes, and follows the
// editor's MarkSaved and Modified (DocumentController.SetEditor). Put a
// [FindBar] around it to find and replace.
//
// Offsets in the API are byte offsets into the UTF-8 text, not counts of
// characters: "é" takes two bytes or three, an emoji often more than ten.
// For a line and column to show people, Buffer().Snapshot().PosUnits(offset,
// buffer.Graphemes) counts what a reader sees as characters, both from
// zero, and OffsetUnits goes back. Column of the same Snapshot counts the
// cells of a monospace grid instead, with tabs and wide characters.
//
// Use a CodeEditor from the UI goroutine. Make one with NewCodeEditor; the
// zero CodeEditor is not usable.
type CodeEditor struct {
	Base
	// TabWidth is the distance between tab stops, in columns, and the
	// width of one indent level. Zero means DefaultCodeTabWidth. Call
	// Invalidate after changing it, or HideLineNumbers or
	// HideCurrentLine, on a CodeEditor already shown.
	TabWidth int
	// UseTabs makes Tab and automatic indentation insert tab characters
	// instead of TabWidth spaces.
	UseTabs bool
	// HideLineNumbers hides the line-number gutter.
	HideLineNumbers bool
	// HideCurrentLine turns off the highlight on the caret's line.
	HideCurrentLine bool
	// NoAutoIndent makes Enter insert a bare line break, without the
	// current line's indentation.
	NoAutoIndent bool
	// ContinueLists makes Enter on a Markdown list item or block quote
	// line ("- ", "1. ", "- [ ] ", "> ") start the next item, numbered
	// one more and with its task box unticked; Enter on an empty item
	// ends the list, taking its marker off. It looks at the caret's line
	// only, so a list-like line inside a fenced code block continues too.
	ContinueLists bool
	// Lines is the preferred height in lines; zero means 20.
	Lines int
	// NoMultiCursor turns off the keys and mouse presses that add cursors.
	// The methods that do still work.
	//
	// Experimental: new in 1.4.
	NoMultiCursor bool
	// OnChange, if set, is called after every change to the text made
	// through the editor: typing, editing keys, the methods of
	// CodeEditor, undo and redo. Edits made directly on Buffer are not
	// reported. It gets no text, as copying a large file for every
	// keystroke would be slow: call Text or Buffer().Snapshot() when
	// needed.
	OnChange func()
	// OnSelect, if set, is called when the caret or selection moves,
	// with the selection's byte range (start equals end for a bare
	// caret). Buffer().Pos(start) gives the line and the column in bytes;
	// for a "Ln, Col" to show, count the column in characters with
	// Buffer().Snapshot().PosUnits(start, buffer.Graphemes). With several
	// cursors it is the main one's range, and it is called too when the
	// others move (Selections).
	OnSelect func(start, end int)
	// OnScroll, if set, is called with the new offset whenever the text
	// scrolls.
	OnScroll func(offset gfx.Point)
	// MarkerColumn adds a column at the left of the gutter for the
	// breakpoints and diagnostics of SetGutterMarks, where a press calls
	// OnGutterClick.
	MarkerColumn bool
	// OnGutterClick, if set, is called with the zero-based line and the
	// button when a button is pressed in the marker column (MarkerColumn),
	// such as to toggle a breakpoint.
	OnGutterClick func(line int, button window.Button)
	// NoBracketMatch turns off the box drawn around the bracket next to
	// the caret and the one that matches it (MatchingBracket).
	NoBracketMatch bool
	// OnComplete, if set, returns the completions at offset, the caret.
	// Ctrl+Space asks for them, as does typing one of the characters of
	// CompleteOn or, with AutoComplete, the first letter of a word. See
	// CompletionItem and ShowCompletions, which shows completions that
	// come later, such as from a language server.
	OnComplete func(offset int) []CompletionItem
	// CompleteOn holds the characters that ask OnComplete for
	// completions after they are typed, such as "." (a language
	// server's trigger characters).
	CompleteOn string
	// AutoComplete asks OnComplete for completions as a word is begun:
	// when a letter, digit or underscore is typed after a character that
	// is none of those.
	AutoComplete bool
	// OnCompleted, if set, is called after a completion was chosen and
	// inserted, such as to apply a language server's additional edits
	// (an import) or resolve the item.
	OnCompleted func(item CompletionItem)
	// OnRest, if set, is called with the offset of the character under
	// the pointer when the pointer rests over the text for the tip delay
	// (600 ms), such as to ask a language server for hover text and show
	// it with ShowInfo. Not over the gutter, past the end of a line or
	// while a button is held.
	OnRest func(offset int)
	// OnTyped, if set, is called after the user typed text at the caret:
	// keys and input-method commits, not paste, drop or a program's
	// edits. A language-server client asks for signature help on its
	// trigger characters here.
	OnTyped func(text string)
	// OnTextClick, if set, sees a press of the primary button over the
	// text, with the offset nearest the pointer and the modifiers, before
	// the editor does; returning true consumes it. A language-server
	// client goes to a definition on Ctrl+click (Command+click on macOS)
	// here.
	OnTextClick func(offset int, mods window.Mods) bool

	buf           *buffer.Buffer
	caret, anchor *buffer.Mark
	pending       []buffer.Change
	whole         string // the text while SetText sets it
	styler        TextStyler
	findMarks     TextStyler // a FindBar's matches, layered over styler
	readOnly      bool

	s         scrollState
	lastOffX  float64
	preferCol int
	hasPrefer bool

	preedit       string
	preeditCursor int
	preeditCols   int // columns of the caret's line with preedit in it
	after         int // the caret offset that belongs to the character before it (editor.after)
	held          string

	saved savedWatch // WatchModified; the mark itself is the buffer's

	sets uint64 // counts SetText's calls: a paste on its way is for the text it was asked for

	blinkOn   bool
	blinkStop func()
	dragUnit  int
	dragWord  [2]int
	tabEsc    bool
	lastSel   [2]int

	// Line layouts: rows holds the lines that are current (no edit or
	// restyle since they were laid out); pool holds the rest by content,
	// so a line that only moved (lines inserted above it) is reused.
	rows    map[int]*codeRow
	pool    map[string]*codeRow
	rowFace *text.Face
	rowTab  int
	digits  [10]*text.Layout
	maxCols int // widest line seen, in columns (grows until SetText)
	// revealDue is a scroll to the caret asked for before there was a
	// layout to do it in.
	revealDue bool
	place     codePlace // the reader's place, kept across a font change
	idleStop  func()
	idleOn    *Root // whose timer idleStop stops
	// chunks holds the laid-out chunks of long lines by content (see
	// codelong.go). chunkLays, longLays, chunksDrawn and marksPlaced
	// count chunk layouts, whole long-line layouts, chunk draws and the
	// offsets of wavy marks placed in long lines; noCull draws every
	// chunk and noChunks lays every line out whole, for tests.
	// chunksNew counts chunks added since trimChunks last ran.
	chunks      map[string]*codeChunk
	laidOut     []*codeChunk // the chunks that hold a layout
	paints      uint64       // Paint calls, to age chunk layouts
	chunksNew   int
	chunkLays   int
	longLays    int
	chunksDrawn int
	marksPlaced int
	noCull      bool
	noChunks    bool
	// accText is the text as last given to assistive technology, at
	// buffer version accVer (valid when accOK).
	accText string
	accVer  uint64
	accOK   bool

	// Gutter marks and decorations by set (codemarks.go), the last
	// MatchingBracket answer, the tip under the pointer, the go-to-line
	// field's close function and the completion list (codecomplete.go).
	markSets  []*codeMarkSet
	decoSets  []*codeDecoSet
	tokens    *codeTokens // SetTokens (codetokens.go), nil for none
	brk       codeBracketCache
	tipText   string
	tipMuted  string // the mark tip kept away, as after a press
	goClose   func()
	comp      *codeComp
	compByKey bool    // Ctrl+Space opened the list, not typing
	compPoint bool    // Ctrl+Space waits for its list: a screen reader goes to it
	compAsk   codeAsk // where Complete last asked (ShowCompletions)
	ownEdit   bool    // replace is changing the buffer for the user

	// Folding (codefold.go): the ranges by first line, how many are
	// closed, the hidden lines they make (codeview.go; valid while
	// viewOK), and a count of changes to them. accCut are the hidden
	// stretches left out of accText.
	folds    []codeFold
	foldWant []int // line starts SetFolded holds for the next ranges
	nClosed  int
	vw       codeView
	viewOK   bool
	foldGen  uint64
	accGen   uint64
	accCut   []codeHidden
	ellipsis *text.Layout
	// Inlay hints by offset (codehint.go), and the width in columns of the
	// widest line with them.
	hints    []codeHint
	hintCols int
	// moved are the changes the folds, hints and lenses have not taken
	// yet (codemoves.go).
	moved []buffer.Change
	// Code lenses by line (codelens.go), the one under the pointer and
	// the one pressed, and how far right those drawn reach.
	lenses            []*codeLens
	lensHot, lensDown *codeLens
	lensRight         float64
	// hot says the pointer is over something to click (a chevron, a "…"),
	// for the pointer's shape.
	hot   bool
	hotAt gfx.Point
	snip  *codeSnippet // snippet mode (codesnippet.go), nil when off

	// The info boxes of ShowInfo, and the pointer's rest (OnRest)
	// (codeinfo.go).
	infos      []*codeInfo
	restCancel func()
	restAt     gfx.Point
	resting    bool
	// viewHook is called when the lines in view change (viewhook.go), and
	// viewSeen is what was in view at its last call.
	viewHook func()
	viewSeen codeSeen

	// The cursors beside the main one (codecursors.go), in the order of the
	// text, and a count of the changes to them, with its value when OnSelect
	// was last called. sweeping says that each is being moved in the place of
	// the main one, and cursorEdit that an edit is being made at all of them.
	more        []codeCursor
	cursorGen   uint64
	cursorSeen  uint64
	sweeping    bool
	cursorEdit  bool
	cursorsSaid int // as last announced, 0 for never
	copied      *codeCopied
	wordSel     codeWordSel
	// Where a drag that selects a box began, and whether the last press with
	// Alt took a cursor away.
	boxLine, boxCol int
	cursorGone      bool
}

// codeRow is one line laid out for display.
type codeRow struct {
	key   string
	lay   *text.Layout
	rich  *text.RichLayout
	marks []wavyMark
	// tabs maps the source line to the displayed one, where each tab
	// is expanded to spaces up to the next tab stop: a tab at source
	// byte src is followed by extra more display bytes than source.
	tabs []codeTab
	// ins are the inlay hints put into the displayed line.
	ins []codeInsert
	// shift is the length of the preedit shown at byte at of the source
	// line (the composing line only).
	at, shift int
	lazy      bool // shown plain until a LazyStyler reaches it
	// pieces is set, and lay and rich are not, for a line longer than
	// codeLongLine, laid out in chunks (codelong.go); asc, h and width
	// are then its text's ascent, height and width, and marks are in
	// the line's display offsets.
	pieces        []codePiece
	asc, h, width float64
	styled        bool // laid out with styles (a long line only)
}

type codeTab struct{ src, extra int }

// NewCodeEditor returns an empty code editor.
func NewCodeEditor() *CodeEditor {
	c := &CodeEditor{}
	c.buf = buffer.NewString("")
	c.buf.UndoLimit = DefaultCodeUndoLimit
	c.buf.MergeTyping = true
	c.caret = c.buf.NewMark(0, buffer.After)
	c.anchor = c.buf.NewMark(0, buffer.After)
	c.buf.Watch(c.watch)
	c.buf.WatchEdits(func([]buffer.Change) {
		c.settle()
		c.saved.update(c.Modified())
	})
	c.ContextMenu = c.EditMenu
	c.s.owner = &c.Base
	c.s.v, c.s.h = true, true
	c.s.area = c.scrollArea
	c.s.onScroll = func() {
		c.placeCompletions()
		if c.OnScroll != nil {
			c.OnScroll(c.s.off)
		}
		c.noteView()
	}
	c.SetFocusable(true)
	return c
}

// Buffer returns the text buffer. Reading it is the cheap way to get at
// a large text (Snapshot, Line, Pos, WriteTo). Edits made on it show in
// the editor and join its undo history; OnChange is not called for
// them. Use it from the UI goroutine. The editor sets MergeTyping and
// UndoLimit (DefaultCodeUndoLimit); changing UndoLimit is fine.
func (c *CodeEditor) Buffer() *buffer.Buffer { return c.buf }

// Text returns the text. For a large text, Buffer().Snapshot() avoids
// the copy.
func (c *CodeEditor) Text() string { return c.slice(0, c.buf.Len()) }

// SetText replaces the text, puts the caret at the start, scrolls to the
// top and clears the undo history. OnChange is called.
func (c *CodeEditor) SetText(s string) {
	c.preedit, c.held = "", ""
	c.snip = nil
	c.collapse()
	c.sets++
	c.maxCols = 0 // flush measures the new text
	c.CloseCompletions()
	c.compAsk.reset = true // an answer to an earlier ask is for other text
	c.whole = s
	c.buf.ReplaceString(0, c.buf.Len(), s)
	c.clearMarks()
	c.buf.ClearHistory()
	c.caret.Set(0)
	c.anchor.Set(0)
	c.flush()
	c.whole = ""
	c.ScrollTo(gfx.Point{})
	c.edited()
}

// Replace replaces bytes [start, end) of the text with s as one undo
// step, as a program's edit: the caret and selection stay where they
// were, moved by the change when they are at or after start. OnChange is
// called. An offset inside a multi-byte character moves back to its
// start, so the text stays valid UTF-8.
func (c *CodeEditor) Replace(start, end int, s string) {
	start, end = c.runeOff(min(start, end)), c.runeOff(max(start, end))
	c.buf.Seal()
	c.buf.ReplaceString(start, end-start, s)
	c.buf.Seal()
	c.edited()
	c.sync(false)
}

// SelectedText returns the selected text, the main cursor's when there are
// several.
func (c *CodeEditor) SelectedText() string {
	a, b := c.Selection()
	return c.slice(a, b)
}

// slice returns bytes [a, b) of the text as a string, copied once (not
// to a byte slice and then to a string): a large selection or line is
// megabytes.
func (c *CodeEditor) slice(a, b int) string {
	var sb strings.Builder
	sb.Grow(max(0, b-a))
	for ch := range c.buf.Snapshot().Chunks(a, b) {
		sb.Write(ch)
	}
	return sb.String()
}

// Selection returns the selected byte range; start equals end for a bare
// caret. With several cursors it is the main one's; see Selections.
func (c *CodeEditor) Selection() (start, end int) {
	a, b := c.anchor.Offset(), c.caret.Offset()
	return min(a, b), max(a, b)
}

// Select sets the selection: anchor is the fixed end, caret the end
// that moves. Both are byte offsets, moved back to a character boundary.
// It scrolls the caret into view. Other cursors go away.
func (c *CodeEditor) Select(anchor, caret int) {
	c.flush()
	c.collapse()
	c.anchor.Set(c.snapOff(anchor))
	c.caret.Set(c.snapOff(caret))
	c.after = 0
	c.hasPrefer = false
	c.buf.Seal()
	c.checkCompletions() // the list is for the word the caret was in
	c.sync(true)
}

// SelectAll selects the whole text.
func (c *CodeEditor) SelectAll() {
	c.collapse()
	c.anchor.Set(0)
	c.caret.Set(c.buf.Len())
	c.hasPrefer = false
	c.checkCompletions()
	c.publishPrimary()
	c.Invalidate()
	c.selMoved()
}

// SetReadOnly stops edits but allows selecting and copying.
func (c *CodeEditor) SetReadOnly(ro bool) {
	c.readOnly = ro
	if ro {
		c.EndSnippet()
	}
	c.Invalidate()
}

// ReadOnly reports whether edits are stopped (see SetReadOnly).
func (c *CodeEditor) ReadOnly() bool { return c.readOnly }

// CanUndo reports whether there is an edit to undo.
func (c *CodeEditor) CanUndo() bool { return !c.readOnly && c.buf.CanUndo() }

// CanRedo reports whether there is an undone edit to redo.
func (c *CodeEditor) CanRedo() bool { return !c.readOnly && c.buf.CanRedo() }

// Undo undoes the last edit, as Ctrl+Z does, and puts the caret where
// it was made, or every cursor back when several made it. OnChange is
// called.
func (c *CodeEditor) Undo() { c.undo(false) }

// Redo redoes the last undone edit, as Ctrl+Shift+Z does.
func (c *CodeEditor) Redo() { c.undo(true) }

func (c *CodeEditor) undo(redo bool) {
	if c.readOnly {
		return
	}
	c.finishPreedit()
	if !redo && c.buf.CanUndo() || redo && c.buf.CanRedo() {
		c.collapse()
	}
	tag := undojoin.Tag(c.buf, redo)
	done := c.snippetHistory(redo)
	var ch []buffer.Change
	if redo {
		ch = c.buf.Redo()
	} else {
		ch = c.buf.Undo()
	}
	done()
	if len(ch) == 0 {
		return
	}
	if !c.restoreCursors(tag, redo) {
		last := ch[len(ch)-1]
		c.caret.Set(last.Off + last.Inserted)
		c.after = last.Off + last.Inserted
		c.anchor.Set(last.Off + last.Inserted)
	}
	c.edited()
	c.sync(true)
}

// MarkSaved marks the text as saved: call it after saving or loading the
// document, or let a DocumentController do so (DocumentController.SetEditor).
// Modified then reports false until the text changes, and again when undo
// or redo brings this state back. Typing that follows is an undo step of
// its own. OnChange is not called. The mark is the buffer's
// (buffer.Buffer.SetClean) and keeps no copy of the text.
//
// Experimental: new in 1.4.
func (c *CodeEditor) MarkSaved() {
	c.buf.SetClean()
	c.saved.update(false)
}

// Modified reports whether the text is in another state than MarkSaved
// marked last; a new, empty editor is not modified. It follows the undo
// history, and the edits made directly on Buffer, rather than comparing the
// text, so it is as quick for a large file as for a small one, and text
// that is typed again by hand counts as modified.
//
// Experimental: new in 1.4.
func (c *CodeEditor) Modified() bool { return !c.buf.IsClean() }

// WatchModified calls f with Modified's new value whenever it changes, by
// an edit (one made directly on Buffer too), undo or redo, SetText or
// MarkSaved, until cancel is called. f runs before OnChange and must not
// change the text.
//
// Experimental: new in 1.4.
func (c *CodeEditor) WatchModified(f func(modified bool)) (cancel func()) { return c.saved.watch(f) }

// Cut moves the selection to the clipboard, as Ctrl+X does. It needs
// the editor to be in a Root.
func (c *CodeEditor) Cut() {
	r := c.root
	if r == nil || c.readOnly || !c.selecting() {
		return
	}
	c.Copy()
	c.insert("")
	c.sync(true)
}

// Copy puts the selection on the clipboard, as Ctrl+C does. The selections
// of several cursors go there each on a line of its own.
func (c *CodeEditor) Copy() {
	r := c.root
	if r == nil || !c.selecting() {
		return
	}
	s := c.copyText()
	c.copied = nil
	if parts := c.selectedParts(); len(parts) > 1 {
		c.copied = &codeCopied{all: strings.ReplaceAll(s, "\r\n", "\n"), parts: parts}
	}
	r.SetClipboard(s)
}

// Paste inserts the clipboard's text at the caret, as Ctrl+V does. On
// Linux, text that another program copied goes in after Paste returned,
// when that program has sent it.
func (c *CodeEditor) Paste() {
	if c.root != nil && !c.readOnly {
		c.askPaste(false)
		c.sync(true)
	}
}

// askPaste pastes the clipboard's text, or the primary selection's, once
// it is there (Root.paste).
func (c *CodeEditor) askPaste(primary bool) {
	if c.root == nil || c.readOnly {
		return
	}
	sets := c.sets
	c.root.paste(&pasteWait{
		w: &c.Base, primary: primary,
		apply: func(e window.ClipboardEvent) []string {
			c.paste(string(e.Data))
			return nil
		},
		late: func(paste func()) { // as Event does
			c.flush()
			paste()
			c.hasPrefer = false
			c.sync(true)
			c.selMoved()
			c.checkCompletions()
		},
		still: func() bool { return !c.readOnly && c.sets == sets },
	})
}

// SetStyler sets the styler that colours the text, or nil for plain
// text. It is told the current text at once: with ResetText if it is a
// TextResetter, else as inserted at 0. A LazyStyler is asked only for
// the lines in view.
func (c *CodeEditor) SetStyler(s TextStyler) {
	c.flush()
	c.styler = s
	if s != nil {
		resetText(s, c.slice(0, c.buf.Len()))
	}
	c.Restyle()
}

// Styler returns the styler set with SetStyler.
func (c *CodeEditor) Styler() TextStyler { return c.styler }

// Restyle asks the styler for the lines' styles again, after they
// changed without an edit (the colour theme changed, say).
func (c *CodeEditor) Restyle() {
	c.flush()
	c.dropRows(0)
	c.Invalidate()
}

// Offset returns how far the text is scrolled, in logical pixels.
func (c *CodeEditor) Offset() gfx.Point { return c.s.off }

// ScrollTo scrolls the text to p, in logical pixels, immediately
// (clamped to the text and rounded to the nearest device pixel).
func (c *CodeEditor) ScrollTo(p gfx.Point) {
	c.sync(false)
	c.revealDue = false // the later scroll wins
	c.s.target = p
	c.s.setOffset(p)
}

// LineHeight returns the height of a line in logical pixels, or 0 before
// the editor has a theme.
func (c *CodeEditor) LineHeight() float64 {
	if c.Theme() == nil {
		return 0
	}
	return c.lineH()
}

// ThemeChanged drops the cached line layouts (ThemeChanger).
func (c *CodeEditor) ThemeChanged() {
	c.rows, c.pool, c.rowFace, c.chunks, c.laidOut = nil, nil, nil, nil, nil
	c.digits = [10]*text.Layout{}
	c.ellipsis = nil
	c.sizeCompletions() // an open list's rows are as tall as the lines
}

// --- text helpers ---

func (c *CodeEditor) tabWidth() int {
	if c.TabWidth > 0 {
		return c.TabWidth
	}
	return DefaultCodeTabWidth
}

// indentUnit is one level of indentation.
func (c *CodeEditor) indentUnit() string {
	if c.UseTabs {
		return "\t"
	}
	return strings.Repeat(" ", c.tabWidth())
}

// newline is the line break the text uses: "\r\n" when its first line
// ends with one, else "\n".
func (c *CodeEditor) newline() string {
	if c.buf.LineCount() > 1 && c.buf.LineEnd(0)+2 == c.buf.LineStart(1) {
		return "\r\n"
	}
	return "\n"
}

func (c *CodeEditor) clampOff(i int) int { return max(0, min(i, c.buf.Len())) }

// runeOff clamps i and moves it back to the start of the character
// (UTF-8 sequence) holding it; unlike snapOff it never reads the line.
func (c *CodeEditor) runeOff(i int) int {
	i = c.clampOff(i)
	for k := 0; k < utf8.UTFMax && i > 0 && i < c.buf.Len(); k++ {
		if b := c.buf.Slice(i, i+1); len(b) == 1 && utf8.RuneStart(b[0]) {
			break
		}
		i--
	}
	return i
}

// unsplitCRLF moves the caret and the anchor out of the middle of a
// "\r\n" pair, to the line end. An edit can leave them there: deleting
// the text between a lone "\r" and a "\n" joins the two into one line
// break with the caret between them, and an undo can restore such an
// offset (radui-go issue #216). Every other part of the editor takes
// an offset at most the line end. It is called after every change to
// the buffer (flush) and every edit (edited).
func (c *CodeEditor) unsplitCRLF() {
	n := c.buf.Len()
	for _, m := range [...]*buffer.Mark{c.caret, c.anchor} {
		if o := m.Offset(); o > 0 && o < n {
			if le := c.buf.LineEnd(c.buf.LineOf(o)); o > le {
				m.Set(le)
			}
		}
	}
}

// snapOff clamps i and moves it back to the start of the grapheme
// cluster holding it.
func (c *CodeEditor) snapOff(i int) int {
	i = c.clampOff(i)
	if i == 0 || i == c.buf.Len() {
		return i
	}
	ls := c.buf.LineStart(c.buf.LineOf(i))
	if i <= ls {
		return i
	}
	if le := c.buf.LineEnd(c.buf.LineOf(i)); i > le {
		return le // inside "\r\n"
	}
	if i-ls > codeNavReach {
		// In a long line, segment from a place near i where clusters
		// provably start afresh (codeRestart), not from the line start.
		a := i - codeNavReach
		w := string(c.buf.Slice(a, i))
		for q := 1; q < len(w); q++ {
			if codeRestart(w, q, false) {
				ls = a + q
				break
			}
		}
	}
	line := string(c.buf.Slice(ls, i+min(32, c.buf.Len()-i)))
	p := 0
	for p < i-ls {
		n := segment.FirstGrapheme(line[p:])
		if n == 0 || p+n > i-ls {
			break
		}
		p += n
	}
	return ls + p
}

func (c *CodeEditor) hasSelection() bool { return c.caret.Offset() != c.anchor.Offset() }

// lineText returns line i's content without its line break.
func (c *CodeEditor) lineText(i int) string {
	return c.slice(c.buf.LineStart(i), c.buf.LineEnd(i))
}

// columns counts the display columns of s, tabs going to the next stop.
func columns(s string, tw int) int {
	col := 0
	for len(s) > 0 {
		if asciiCell(s, 0) { // the common case, without segmenting
			col++
			s = s[1:]
			continue
		}
		n := segment.FirstGrapheme(s)
		if n == 0 {
			break
		}
		if s[0] == '\t' {
			col += tw - col%tw
		} else {
			col += width.String(s[:n])
		}
		s = s[n:]
	}
	return col
}

// measureRange widens maxCols for the lines in [start, end) of the
// text, where start is a line start. It reads the text where the buffer
// keeps it, without copying, and counts a line's columns only when its
// length could make it the widest: a line has no more columns than
// bytes, but for its tabs' extra columns.
func (c *CodeEditor) measureRange(start, end int) {
	tw := c.tabWidth()
	snap := c.buf.Snapshot()
	ls, n, tabs := start, 0, 0 // the line's start, bytes and tabs so far
	measure := func(le int) {
		if n+(tw-1)*tabs > c.maxCols {
			c.maxCols = max(c.maxCols, columns(c.slice(ls, le), tw))
		}
	}
	off := start
	for ch := range snap.Chunks(start, end) {
		for len(ch) > 0 {
			part, i := ch, bytes.IndexByte(ch, '\n')
			if i >= 0 {
				part = ch[:i]
			}
			n += len(part)
			tabs += bytes.Count(part, codeTabByte)
			if i < 0 {
				off += len(ch)
				break
			}
			measure(off + i)
			off += i + 1
			ch = ch[i+1:]
			ls, n, tabs = off, 0, 0
		}
	}
	if n > 0 {
		measure(end)
	}
}

var codeTabByte = []byte{'\t'}

// --- change tracking ---

// watch records a change to the buffer, whoever made it.
func (c *CodeEditor) watch(ch buffer.Change) {
	c.pending = append(c.pending, ch)
	c.adjustMarks(ch)
	c.adjustCompletions(ch)
	if len(c.folds) > 0 || len(c.foldWant) > 0 || len(c.hints) > 0 || len(c.lenses) > 0 {
		c.moved = append(c.moved, ch)
	}
	c.viewOK = false
	c.adjustCursors(ch)
	c.adjustSnippet(ch)
	if c.dragUnit > 1 {
		// The offsets of the double- or triple-clicked word (dragWord)
		// are of the old text, and may now be inside a character. A drag
		// still held goes on by characters, as in the other editors
		// (issues #180, #184).
		c.dragUnit = 1
	}
	c.Invalidate()
}

// flush brings the styler, the line layouts and the width up to date
// with the changes since the last flush. It reports whether there were
// any.
func (c *CodeEditor) flush() bool {
	c.settle()
	if len(c.pending) == 0 {
		return false
	}
	// Join the changes into one: bytes [lo, hi) of the text now replace
	// bytes [lo, hi-delta) of the text at the last flush. Each change is
	// relative to the text after the ones before it.
	lo, hi, delta := -1, 0, 0
	breaks := false // a line break came or went
	only := len(c.pending) == 1
	for _, ch := range c.pending {
		if lo < 0 {
			lo, hi = ch.Off, ch.Off+ch.Inserted
		} else {
			end := max(hi, ch.Off+ch.Removed)
			lo = min(lo, ch.Off)
			hi = end + ch.Inserted - ch.Removed
		}
		delta += ch.Inserted - ch.Removed
		breaks = breaks || ch.InsertedLines != 0 || ch.RemovedLines != 0
	}
	c.pending = c.pending[:0]
	c.unsplitCRLF()
	c.tidyCursors()
	lo, hi = c.clampOff(lo), c.clampOff(hi)
	if c.styler != nil {
		s := c.whole
		if !only || lo != 0 || hi != len(s) || hi != c.buf.Len() {
			s = c.slice(lo, hi)
		}
		c.styler.TextChanged(lo, hi-delta, s)
	}
	first := c.buf.LineOf(lo)
	if !breaks && c.buf.LineOf(hi) == first {
		c.lineEdited(first, lo, hi, delta)
	} else {
		c.dropRows(first)
		c.measureRange(c.buf.LineStart(first), c.buf.Snapshot().LineEndFull(c.buf.LineOf(hi)))
	}
	c.showCaret() // an edit can move the caret into a fold
	return true
}

// lineEdited brings the layouts and the width up to date after an edit
// inside line ln that added or removed no line break: bytes [lo, hi) of
// the text replace hi-lo-delta bytes. Only that line changed, so the
// layouts of the others stay (but for a styler, whose styles for later
// lines may change). A long line laid out in chunks is laid out again
// from the chunks around the edit (patchLong), and its width is taken
// from its layout, so neither reads the whole line.
func (c *CodeEditor) lineEdited(ln, lo, hi, delta int) {
	if c.styler != nil {
		c.dropRows(ln + 1)
	}
	ls := c.buf.LineStart(ln)
	if c.buf.LineEnd(ln)-ls <= codeLongLine {
		c.dropRow(ln)
		c.measureRange(ls, c.buf.LineEnd(ln))
		return
	}
	r := c.rows[ln]
	delete(c.rows, ln)
	if r == nil || r.pieces == nil || r.tabs != nil || r.shift != 0 || c.Theme() == nil || c.rowFace != c.face() {
		return // laid out whole when it comes into view
	}
	var styles []TextStyle
	if c.styler != nil || c.findMarks != nil || len(c.decoSets) > 0 || c.tokens != nil {
		st, lazy := c.lineStyles(ln, c.lineText(ln))
		if lazy {
			return
		}
		styles = st
	}
	if nr := c.patchLong(ln, r, lo-ls, hi-ls, delta, styles, c.rowFace); nr != nil {
		nr.styled = len(styles) > 0
		if c.rows == nil {
			c.rows = map[int]*codeRow{}
		}
		c.rows[ln] = nr
		c.longCols(nr)
	}
	if c.chunksNew > codeChunkSlack {
		c.trimChunkCache() // also with no paint (radui-go issue #174)
	}
}

// longCols widens maxCols for a line laid out in chunks, from its
// layout's width: measuring its columns would read the whole line.
func (c *CodeEditor) longCols(r *codeRow) {
	c.maxCols = max(c.maxCols, int(math.Ceil(r.width/c.cellW())))
}

// edited finishes an edit made through the editor.
func (c *CodeEditor) edited() {
	c.flush()
	c.unsplitCRLF()
	c.hasPrefer = false
	c.Invalidate()
	c.resetBlink()
	if c.OnChange != nil {
		c.OnChange()
	}
}

// dropRows moves the layouts of lines from on to the pool.
func (c *CodeEditor) dropRows(from int) {
	for i := range c.rows {
		if i >= from {
			c.dropRow(i)
		}
	}
}

// dropRow moves the layout of line i, if any, to the pool.
func (c *CodeEditor) dropRow(i int) {
	r, ok := c.rows[i]
	if !ok {
		return
	}
	if !r.lazy && r.shift == 0 && r.pieces == nil {
		if c.pool == nil {
			c.pool = map[string]*codeRow{}
		}
		c.pool[r.key] = r
	}
	delete(c.rows, i)
}

// --- editing ---

// replace replaces [a, b) with s and leaves a bare caret after it.
func (c *CodeEditor) replace(a, b int, s string) {
	if c.readOnly || (a == b && s == "") {
		return
	}
	// An edit that reaches into folded lines shows them: Delete at the
	// end of a fold's first line, or Backspace after the fold.
	if c.nClosed > 0 {
		c.openFolds(c.buf.LineOf(a))
		c.openFolds(c.buf.LineOf(b))
	}
	done := c.snippetEdit(a, b)
	// Insert and Delete let the buffer merge a run of typing or
	// deleting into one undo step (MergeTyping). Text over other text
	// begins a step that typing goes on in, as in the other editors; what
	// is not typed, such as a paste, seals the buffer after it.
	c.ownEdit = true
	switch {
	case a == b:
		c.buf.InsertString(a, s)
	case s == "":
		sel := c.hasSelection()
		if sel {
			c.buf.Seal()
		}
		c.buf.Delete(a, b-a)
		if sel {
			c.buf.Seal() // a Backspace after it is a step of its own
		}
	default:
		undojoin.Type(c.buf, a, b-a, s)
	}
	c.ownEdit = false
	c.caret.Set(a + len(s))
	c.after = a + len(s)
	c.anchor.Set(a + len(s))
	done() // a snippet's mirrors
	c.edited()
}

// insert replaces the selection with s, every cursor's when there are
// several.
func (c *CodeEditor) insert(s string) {
	if len(c.more) > 0 {
		c.editCursors(s == "", func(_ int, k codeCursor) codeCursorEdit { return typeAt(k, s) })
		return
	}
	a, b := c.Selection()
	c.replace(a, b, s)
}

func (c *CodeEditor) paste(s string) {
	if s == "" || c.readOnly {
		return
	}
	if len(c.more) > 0 {
		c.pasteAtCursors(s)
		return
	}
	c.buf.Seal()
	c.insert(c.lineBreaks(s))
	c.buf.Seal()
}

// lineBreaks returns s with its line breaks (CRLF, LF or a lone CR)
// turned into the document's own (newline), so that pasted, typed and
// input-method text keeps a CRLF file CRLF.
func (c *CodeEditor) lineBreaks(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	if nl := c.newline(); nl != "\n" {
		s = strings.ReplaceAll(s, "\n", nl)
	}
	return s
}

func (c *CodeEditor) publishPrimary() {
	if c.root != nil && !c.sweeping && c.selecting() {
		c.root.SetPrimarySelection(c.copyText())
	}
}

// indentEnd returns where the spaces and tabs that start the text at ls
// end, at most at end. It reads the text a piece at a time, so that it
// costs the indentation, not the line.
func (c *CodeEditor) indentEnd(ls, end int) int {
	for p, n := ls, 64; p < end; n *= 2 {
		b := c.buf.Slice(p, min(end, p+n))
		if k := len(b) - len(bytes.TrimLeft(b, " \t")); k < len(b) {
			return p + k
		}
		p += len(b)
	}
	return end
}

// leading returns the white space a line starts with.
func leading(s string) string { return s[:len(s)-len(strings.TrimLeft(s, " \t"))] }

// enter breaks the line at the caret, keeping the indentation.
func (c *CodeEditor) enter() {
	if len(c.more) > 0 {
		c.enterAtCursors()
		return
	}
	if c.ContinueLists && continueList(c) {
		return
	}
	nl := c.newline()
	if c.NoAutoIndent {
		c.buf.Seal()
		c.insert(nl)
		return
	}
	a, b := c.Selection()
	s, caretAt := c.enterText(a, b)
	c.buf.Seal()
	c.replace(a, b, s)
	if c.snip != nil {
		a = c.caret.Offset() - len(s) // mirrors before it have grown too
	}
	c.caret.Set(a + caretAt)
	c.anchor.Set(a + caretAt)
	c.buf.Seal()
}

// enterText returns what Enter puts in place of [a, b), and where in it
// the caret goes.
func (c *CodeEditor) enterText(a, b int) (s string, caretAt int) {
	nl := c.newline()
	ln := c.buf.LineOf(a)
	ls := c.buf.LineStart(ln)
	line := c.lineText(ln)
	before := line[:min(a-ls, len(line))]
	ind := leading(line)
	if len(ind) > len(before) {
		ind = before // the caret is inside the indentation
	}
	s = nl + ind
	caretAt = len(s)
	// One level more after an opening bracket; with its closer right
	// after the caret, the closer goes on a line of its own.
	if t := strings.TrimRight(before, " \t"); t != "" && strings.ContainsRune("{([", rune(t[len(t)-1])) {
		s += c.indentUnit()
		caretAt = len(s)
		le := c.buf.LineEnd(c.buf.LineOf(b))
		after := string(c.buf.Slice(b, le))
		if r := strings.TrimLeft(after, " \t"); r != "" && r[0] == closer(t[len(t)-1]) {
			s += nl + ind
		}
	}
	return s, caretAt
}

func closer(open byte) byte {
	switch open {
	case '{':
		return '}'
	case '(':
		return ')'
	}
	return ']'
}

// tab handles Tab (out false) and Shift+Tab (out true).
func (c *CodeEditor) tab(out bool) {
	c.finishPreedit()
	if len(c.more) > 0 {
		c.tabAtCursors(out)
		return
	}
	a, b := c.Selection()
	la, lb, whole := c.tabLines(a, b)
	withBreak := b > a && c.buf.LineOf(b) > lb
	if !out && !whole {
		c.buf.Seal()
		c.insert(c.tabText(a))
		c.buf.Seal()
		return
	}
	edits := c.indentEdits(nil, la, lb, out)
	if len(edits) == 0 || c.readOnly {
		return
	}
	wasSel := a != b
	c.buf.Seal()
	if err := c.buf.Apply(edits); err != nil {
		return
	}
	c.buf.Seal()
	if wasSel {
		// Keep the edited lines selected, whole.
		c.anchor.Set(c.buf.LineStart(la))
		c.caret.Set(c.buf.LineEnd(lb))
		if withBreak && c.lineHidden(lb) {
			c.caret.Set(c.buf.LineStart(lb + 1)) // past the fold, which stays closed
		}
	}
	c.edited()
}

// tabLines returns the first and last line that a selection [a, b)
// touches, and whether Tab indents them instead of replacing it: it has
// more than a line, or a whole one.
func (c *CodeEditor) tabLines(a, b int) (la, lb int, whole bool) {
	la, lb = c.buf.LineOf(a), c.buf.LineOf(b)
	withBreak := false
	if lb > la && b == c.buf.LineStart(lb) {
		lb-- // a selection ending at a line start leaves that line out
		withBreak = true
	}
	// A whole line, with or without its break (triple-click and a click
	// on the line number take the break too), is indented, not replaced.
	whole = lb > la || a != b && a == c.buf.LineStart(la) && (b == c.buf.LineEnd(la) || withBreak)
	return la, lb, whole
}

// tabText is what Tab inserts at p.
func (c *CodeEditor) tabText(p int) string {
	if c.UseTabs {
		return "\t"
	}
	tw := c.tabWidth()
	col := columns(string(c.buf.Slice(c.buf.LineStart(c.buf.LineOf(p)), p)), tw)
	return strings.Repeat(" ", tw-col%tw)
}

// indentEdits adds to edits those that indent lines la to lb by a level,
// or with out take one off.
func (c *CodeEditor) indentEdits(edits []buffer.Edit, la, lb int, out bool) []buffer.Edit {
	unit := c.indentUnit()
	for ln := la; ln <= lb; ln++ {
		st := c.buf.LineStart(ln)
		line := c.lineText(ln)
		if !out {
			if line != "" {
				edits = append(edits, buffer.Edit{Off: st, Text: []byte(unit)})
			}
			continue
		}
		n := 0
		switch {
		case strings.HasPrefix(line, "\t"):
			n = 1
		default:
			for n < len(line) && n < c.tabWidth() && line[n] == ' ' {
				n++
			}
			if n < len(line) && n < c.tabWidth() && line[n] == '\t' {
				n++
			}
		}
		if n > 0 {
			edits = append(edits, buffer.Edit{Off: st, Len: n})
		}
	}
	return edits
}

// backspace deletes before the caret: a whole indent level of spaces in
// the indentation, the last code point of a cluster elsewhere.
func (c *CodeEditor) backspace(word bool) {
	if len(c.more) > 0 {
		c.deleteAtCursors(func(p int) (int, int) { return c.backspaceFrom(p, word), p })
		return
	}
	if c.hasSelection() {
		c.insert("")
		return
	}
	p := c.caret.Offset()
	c.replace(c.backspaceFrom(p, word), p, "")
}

// backspaceFrom is where the text starts that Backspace deletes before p.
func (c *CodeEditor) backspaceFrom(p int, word bool) int {
	if p == 0 {
		return 0
	}
	from := c.prevGrapheme(p)
	ls := c.buf.LineStart(c.buf.LineOf(p))
	switch {
	case word:
		from = c.prevWord(p)
	case p > ls && !c.UseTabs && c.indentEnd(ls, p) == p && !bytes.ContainsRune(c.buf.Slice(ls, p), '\t'):
		tw := c.tabWidth()
		n := (p - ls) % tw
		if n == 0 {
			n = tw
		}
		from = p - n
	case p-from > 1 && string(c.buf.Slice(from, p)) != "\r\n":
		// Backspace takes back the last code point typed, not a whole
		// cluster: "e" + combining accent loses the accent.
		_, sz := c.buf.Snapshot().RuneBefore(p)
		from = p - sz
	}
	return from
}

// deleteTo is where the text ends that Delete deletes after p.
func (c *CodeEditor) deleteTo(p int, word bool) int {
	if p >= c.buf.Len() {
		return p
	}
	if word {
		return c.nextWord(p)
	}
	if ln := c.buf.LineOf(p); p == c.buf.LineEnd(ln) && ln+1 < c.buf.LineCount() {
		return c.buf.LineStart(ln + 1)
	}
	return c.nextGrapheme(p)
}

// --- movement ---

// move moves the caret, and the anchor with it unless extend is set. Up
// and Down go on from the column it gets there (vertical keeps the old one).
func (c *CodeEditor) move(to int, extend bool) {
	to = c.clampOff(to)
	c.hasPrefer = false
	c.buf.Seal()
	if c.after != 0 {
		c.after = 0
		c.Invalidate()
	}
	if c.caret.Offset() == to && (extend || c.anchor.Offset() == to) {
		return
	}
	c.caret.Set(to)
	if !extend {
		c.anchor.Set(to)
	}
	c.Invalidate()
	c.resetBlink()
}

// forward moves the caret on to offset to, past the character before it.
func (c *CodeEditor) forward(to int, extend bool) {
	c.move(to, extend)
	c.after = c.caret.Offset()
}

// moveNear moves the caret to the offset i that offsetAt gave for the
// point p, on the side where it is nearer to p.
func (c *CodeEditor) moveNear(i int, p gfx.Point, extend bool) {
	c.move(i, extend)
	i = c.caret.Offset()
	ln := c.buf.LineOf(i)
	r := c.row(ln)
	ox, _ := c.origin()
	d := c.srcToDisp(r, ln, i)
	if x := p.X - ox; absf(r.caretAfter(d)-x) < absf(r.caretAt(d)-x) {
		c.after = i
	}
}

// vertical moves the caret n lines down (up when negative), keeping
// the column it started from.
func (c *CodeEditor) vertical(n int, extend bool) {
	p := c.caret.Offset()
	tw := c.tabWidth()
	if !c.hasPrefer {
		c.preferCol, c.hasPrefer = c.shownColumn(p, tw), true
	}
	ln := c.buf.LineOf(p) + n
	col := c.preferCol
	if c.nClosed > 0 {
		// n rows of the lines shown.
		switch k := c.lineIndex(c.shownLine(c.buf.LineOf(p))) + n; {
		case k < 0:
			ln = -1
		case k >= c.shownCount():
			if last := c.indexLine(c.shownCount() - 1); last < c.buf.LineCount()-1 {
				c.move(c.buf.LineEnd(last), extend) // the end is folded
				c.preferCol, c.hasPrefer = col, true
				return
			}
			ln = c.buf.LineCount()
		default:
			ln = c.indexLine(k)
		}
	}
	switch {
	case ln < 0:
		c.move(0, extend)
	case ln >= c.buf.LineCount():
		c.move(c.buf.Len(), extend)
	default:
		c.move(c.offsetShownAt(ln, col, tw), extend)
	}
	c.preferCol, c.hasPrefer = col, true
}

// page moves the caret and the view a page down, or up, keeping about a
// line of what was in view.
func (c *CodeEditor) page(up, extend bool) {
	_, dy := c.pageBy(up)
	c.eachCursor(func() {
		n, _ := c.pageBy(up)
		c.vertical(n, extend)
	})
	c.s.reveal(gfx.Rect{X: c.s.off.X, Y: c.s.off.Y + dy, W: 1, H: c.rect.H})
}

// pageBy is how many lines the caret moves for a page down, or up, and how
// far the view does.
func (c *CodeEditor) pageBy(up bool) (n int, dy float64) {
	lh := c.lineH()
	n = max(1, int(c.rect.H/lh)-1)
	dy = float64(n) * lh
	if up {
		n, dy = -n, -dy
	}
	if len(c.lenses) > 0 {
		// Rows of lenses take some of the page: go by height, not by
		// lines, or lines would be passed without having been in view.
		dy = max(lh, c.rect.H-lh-c.lensH())
		if up {
			dy = -dy
		}
		n = c.linesBy(c.shownLine(c.buf.LineOf(c.caret.Offset())), dy)
	}
	return n, dy
}

// linesBy is how many shown lines the shown line at is from the furthest
// one whose top is within dy of its own, at least one; past the text, it
// is one more than there are.
func (c *CodeEditor) linesBy(at int, dy float64) int {
	y, k := c.lineTop(at)+dy, c.lineIndex(at)
	switch {
	case y < 0:
		return -(k + 1)
	case y >= c.textHeight():
		return c.shownCount() - k
	}
	// The row at y may be that of a line's lenses, or start above y.
	to, _ := c.rowAt(y)
	j := c.lineIndex(to)
	if dy > 0 {
		if c.lineTop(to) > y {
			j--
		}
		return max(1, j-k)
	}
	if c.lineTop(to) < y {
		j++
	}
	return min(-1, j-k)
}

// home goes to the first non-blank character of the line, or to the
// line start when already there.
func (c *CodeEditor) home(extend bool) {
	p := c.caret.Offset()
	ln := c.buf.LineOf(p)
	ls := c.buf.LineStart(ln)
	first := c.indentEnd(ls, c.buf.LineEnd(ln))
	if p == first {
		first = ls
	}
	c.move(first, extend)
}

// --- blinking caret ---

func (c *CodeEditor) resetBlink() {
	if c.sweeping {
		return // once, when all cursors have moved
	}
	c.blinkOn = true
	if c.blinkStop != nil {
		c.blinkStop()
		c.blinkStop = nil
	}
	r := c.root
	if r == nil || !c.focused {
		return
	}
	var tick func()
	tick = func() {
		if !c.focused || c.root != r {
			c.blinkStop = nil
			return
		}
		c.blinkOn = !c.blinkOn
		c.Invalidate()
		c.blinkStop = r.After(530*time.Millisecond, tick)
	}
	c.blinkStop = r.After(530*time.Millisecond, tick)
}

// --- geometry ---

func (c *CodeEditor) face() *text.Face { return c.Theme().Face(Mono, 0) }

func (c *CodeEditor) lineH() float64 { return math.Ceil(c.face().Metrics().LineHeight()) }

func (c *CodeEditor) cellW() float64 { return c.face().Advance("0") }

func (c *CodeEditor) pad() float64 { return c.Theme().Padding * 0.5 }

// gutterW is the right edge of the line-number gutter, border
// included. Right to left it takes in the vertical scroll bar's strip
// at the left edge, so the bar never covers a line number.
func (c *CodeEditor) gutterW() float64 {
	lead := c.markerX() + c.markerW() + c.foldColW()
	if c.HideLineNumbers {
		return lead + 1
	}
	d := max(3, len(strconv.Itoa(c.buf.LineCount())))
	return lead + 1 + math.Ceil(float64(d+2)*c.cellW())
}

// textLeft is where the text starts, in the editor's coordinates,
// before scrolling.
func (c *CodeEditor) textLeft() float64 { return c.gutterW() + math.Ceil(c.cellW()*0.6) }

// origin returns the top left of line 0's layout in the editor's
// coordinates as scrolled.
func (c *CodeEditor) origin() (float64, float64) {
	return c.textLeft() - c.s.off.X, c.pad() - c.s.off.Y
}

// scrollArea is the part that moves rigidly when the text scrolls: the
// inside for a vertical scroll (scrollState.copyArea leaves the
// scroll bars out), nothing for a sideways one (the gutter stays
// put).
func (c *CodeEditor) scrollArea() gfx.Rect {
	if c.s.off.X != c.lastOffX {
		c.lastOffX = c.s.off.X
		return gfx.Rect{}
	}
	return fieldScrollArea(&c.Base)
}

// lineAtY returns the line at height y of the editor's coordinates.
func (c *CodeEditor) lineAtY(y float64) int {
	_, oy := c.origin()
	ln, _ := c.rowAt(y - oy)
	return ln
}

// Measure returns the size the CodeEditor wants within c (Widget).
func (c *CodeEditor) Measure(cs Constraints) Size {
	n := c.Lines
	if n <= 0 {
		n = 20
	}
	return cs.Clamp(Size{max(cs.MinW, 400), float64(n)*c.lineH() + 2*c.pad()})
}

// Arrange places the CodeEditor's children in its bounds (Widget).
func (c *CodeEditor) Arrange() { c.sync(false) }

// Cursor returns the pointer shape over the CodeEditor (Cursorer).
func (c *CodeEditor) Cursor() window.Cursor {
	if c.s.hoverBar != 0 || c.s.dragBar != 0 {
		return window.CursorDefault
	}
	if c.hot {
		return window.CursorPointer
	}
	return window.CursorText
}

// Overflows reports that the CodeEditor draws outside its rectangle
// (its focus ring) (Overflower).
func (c *CodeEditor) Overflows() bool { return true }

// sync updates the scroll range and, if reveal is set, scrolls the caret
// into view.
func (c *CodeEditor) sync(reveal bool) {
	c.flush()
	c.showCaret()
	if c.Theme() == nil || c.rect.Empty() {
		c.revealDue = c.revealDue || reveal // at the first layout
		c.selMoved()
		return
	}
	reveal, c.revealDue = reveal || c.revealDue, false
	lh, pad := c.lineH(), c.pad()
	var ln int
	var x float64
	if reveal {
		p := c.caret.Offset()
		ln = c.buf.LineOf(p)
		x = c.cursorX(ln) // lays the line out, so its width is known
	}
	was := c.s.view
	c.setScrollSize()
	if p, ok := c.restorePlace(was); ok {
		c.s.jump(p)
		c.place.held.off = c.s.off
	} else {
		c.s.clampNow()
	}
	if reveal && c.root != nil { // OnScroll may have removed it
		m := 2 * c.cellW()
		up := c.lensAbove(ln) // its lenses come into view with it
		c.s.reveal(gfx.Rect{X: x - m, Y: c.lineTop(ln) - up, W: 2*m + c.textLeft() + barWide, H: up + lh + 2*pad + barWide})
	}
	c.noteView() // a taller view shows more lines
	c.Invalidate()
	c.selMoved()
}

// scrollRange sets the scrolled view's size and the text's, and clamps
// the offset to them.
func (c *CodeEditor) scrollRange() {
	c.setScrollSize()
	c.s.clampNow()
}

func (c *CodeEditor) setScrollSize() {
	c.s.view = Size{c.rect.W, c.rect.H}
	cols := max(c.maxCols, c.hintCols) + 2
	if c.nClosed > 0 {
		cols += 2 // the "…" after a long line
	}
	if c.preedit != "" {
		cols = max(cols, c.preeditCols+2)
	}
	c.s.content = Size{
		W: c.textLeft() + max(float64(cols)*c.cellW(), c.lensRight) + barWide,
		H: c.textHeight() + 2*c.pad() + barWide,
	}
}

func (c *CodeEditor) selMoved() {
	c.showCaret()
	c.checkSnippet()
	if c.OnSelect == nil {
		return
	}
	s, e := c.Selection()
	if [2]int{s, e} != c.lastSel || c.cursorGen != c.cursorSeen {
		c.lastSel, c.cursorSeen = [2]int{s, e}, c.cursorGen
		c.OnSelect(s, e)
	}
}

// --- line layout ---

// row returns line i laid out, from the cache when it is current.
func (c *CodeEditor) row(i int) *codeRow {
	f := c.face()
	if f != c.rowFace || c.tabWidth() != c.rowTab {
		c.rows, c.pool, c.chunks, c.laidOut, c.rowFace, c.rowTab = nil, nil, nil, nil, f, c.tabWidth()
	}
	composing := c.preedit != "" && i == c.buf.LineOf(c.caret.Offset())
	if r, ok := c.rows[i]; ok && !composing {
		return r
	}
	src := c.lineText(i)
	at, shift := 0, 0
	if composing {
		// Clamped as a backstop: a caret inside "\r\n" is past the
		// line's text (see unsplitCRLF).
		at = max(0, min(c.caret.Offset()-c.buf.LineStart(i), len(src)))
		shift = len(c.preedit)
		src = src[:at] + c.preedit + src[at:]
	}
	var styles []TextStyle
	lazy := false
	if !composing {
		styles, lazy = c.lineStyles(i, src)
	}
	disp, tabs := codeExpandTabs(src, c.tabWidth())
	if len(styles) > 0 {
		styles = mapStyles(styles, tabs)
	}
	var ins []codeInsert
	if len(c.hints) > 0 && len(disp) <= codeLongLine {
		disp, styles, ins = c.withHints(i, disp, tabs, styles, at, shift)
	}
	if len(disp) > codeLongLine && ins == nil && !c.noChunks {
		// Laid out in chunks, which are cached; the row itself is not
		// pooled, as its key would be the whole line.
		r := c.longRow(disp, styles, f)
		r.tabs, r.at, r.shift, r.lazy, r.styled = tabs, at, shift, lazy, len(styles) > 0
		c.longCols(r)
		if composing || lazy {
			return r
		}
		if c.rows == nil {
			c.rows = map[int]*codeRow{}
		}
		c.rows[i] = r
		return r
	}
	key := paraKey(disp, styles)
	r := c.pool[key]
	if r == nil || composing {
		r = &codeRow{key: key, tabs: tabs}
		o := text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight}
		if len(styles) > 0 {
			spans, marks := styledSpans(disp, styles, f, func(bool, bool) *text.Face { return f })
			r.rich = text.LayoutRich(spans, o)
			r.lay, r.marks = r.rich.Layout, marks
		} else {
			r.lay = f.Layout(disp, o)
		}
	}
	// A pooled row matched on the display text only: "\tx" and "    x"
	// share one layout but not the map from source to display bytes.
	r.tabs, r.ins, r.at, r.shift, r.lazy = tabs, ins, at, shift, lazy
	c.widenForHints(r)
	if composing {
		return r
	}
	if lazy {
		// Not current (its styles are to come), but kept for the
		// frames until they do.
		if c.pool == nil {
			c.pool = map[string]*codeRow{}
		}
		c.pool[key] = r
		return r
	}
	delete(c.pool, key)
	if c.rows == nil {
		c.rows = map[int]*codeRow{}
	}
	c.rows[i] = r
	return r
}

// lineStyles returns the styler's styles for line i, whose text is src,
// with the tokens', decorations' and FindBar's over them, or reports that
// the line is to show plain for now (lazy) as a LazyStyler has not got
// that far.
func (c *CodeEditor) lineStyles(i int, src string) (styles []TextStyle, lazy bool) {
	if c.styler != nil {
		if ls, ok := c.styler.(LazyStyler); ok && i >= ls.StyledLines()+lazyLookahead {
			lazy = true
		} else {
			styles = c.styler.StyleLine(i, src)
		}
	}
	if ts := c.tokens.styles(c.buf.LineStart(i), src); len(ts) > 0 {
		if len(styles) == 0 {
			styles = ts
		} else {
			styles = layerStyles(src, [][]TextStyle{styles, ts})
		}
	}
	return withFindMarks(c.findMarks, i, src, c.decoStyles(i, src, styles)), lazy
}

// codeExpandTabs replaces each tab in s with spaces up to the next tab
// stop, and each line break that is not "\n" with a blank of the same
// length (codeNoBreaks).
func codeExpandTabs(s string, tw int) (string, []codeTab) {
	s = codeNoBreaks(s)
	if strings.IndexByte(s, '\t') < 0 {
		return s, nil
	}
	var b strings.Builder
	b.Grow(len(s))
	var tabs []codeTab
	col := 0
	for i := 0; i < len(s); {
		if asciiCell(s, i) { // the common case, without segmenting
			b.WriteByte(s[i])
			col++
			i++
			continue
		}
		n := segment.FirstGrapheme(s[i:])
		if n == 0 {
			n = 1
		}
		if s[i] == '\t' {
			k := tw - col%tw
			b.WriteString(strings.Repeat(" ", k))
			tabs = append(tabs, codeTab{src: i, extra: k - 1})
			col += k
		} else {
			b.WriteString(s[i : i+n])
			col += width.String(s[i : i+n])
		}
		i += n
	}
	return b.String(), tabs
}

// codeBreaks are the line breaks other than "\n" that text layout
// breaks a line at, and codeBlanks what codeNoBreaks shows for each: a
// blank of the same byte length, so display offsets stay source
// offsets.
var (
	codeBreaks = "\r\v\f\u0085\u2028\u2029"
	codeBlanks = strings.NewReplacer("\r", " ", "\v", " ", "\f", " ",
		"\u0085", "\u00a0", "\u2028", "\u2007", "\u2029", "\u2007")
)

// codeNoBreaks returns the line s for display with each CR, VT, FF,
// NEL, U+2028 and U+2029 replaced by a blank of the same length. The
// buffer ends a line only at "\n", but the text layout would break the
// row at these too, drawing its second half over the next line
// (radui-go issue #173).
func codeNoBreaks(s string) string {
	if !strings.ContainsAny(s, codeBreaks) {
		return s
	}
	return codeBlanks.Replace(s)
}

// fromDisp maps a displayed offset back to the source line; an offset
// inside a tab's spaces goes to the nearer edge of the tab.
func (r *codeRow) fromDisp(d int) int {
	return r.fromTabs(r.unhint(d))
}

// fromTabs is fromDisp for an offset without hints.
func (r *codeRow) fromTabs(d int) int {
	shift := 0
	for _, t := range r.tabs {
		ds := t.src + shift // the tab's first display byte
		if d <= ds {
			break
		}
		if d <= ds+t.extra+1 {
			if d-ds <= (t.extra+1)/2 {
				return t.src
			}
			return t.src + 1
		}
		shift += t.extra
	}
	return d - shift
}

// holder maps an offset of the displayed line to the source character that
// it is part of: any place in a tab is the tab.
func (r *codeRow) holder(d int) int {
	d = r.unhint(d)
	shift := 0
	for _, t := range r.tabs {
		if d <= t.src+shift+t.extra {
			return min(d-shift, t.src)
		}
		shift += t.extra
	}
	return d - shift
}

// mapStyles moves styles of a source line onto its displayed line.
func mapStyles(st []TextStyle, tabs []codeTab) []TextStyle {
	if len(tabs) == 0 {
		return st
	}
	// cum[k] is the extra width of the first k tabs, so each offset costs
	// one binary search instead of a pass over the line's tabs.
	cum := make([]int, len(tabs)+1)
	for k, t := range tabs {
		cum[k+1] = cum[k] + t.extra
	}
	disp := func(i int) int {
		k := sort.Search(len(tabs), func(k int) bool { return tabs[k].src >= i })
		return i + cum[k]
	}
	out := make([]TextStyle, len(st))
	for k, s := range st {
		s.Start, s.End = disp(s.Start), disp(s.End)
		out[k] = s
	}
	return out
}

// srcToDisp maps a text offset in line ln to the line's display offset.
func (c *CodeEditor) srcToDisp(r *codeRow, ln, off int) int {
	return r.toDisp(c.lineByte(r, ln, off))
}

// lineByte is the byte of line ln as laid out in r that offset off is at.
func (c *CodeEditor) lineByte(r *codeRow, ln, off int) int {
	i := off - c.buf.LineStart(ln)
	i = max(0, min(i, c.buf.LineEnd(ln)-c.buf.LineStart(ln)))
	if r.shift > 0 && i > r.at {
		i += r.shift
	}
	return i
}

// spans returns where the text [a, b) of line ln is drawn, in layout
// coordinates, without the hints before and after it.
func (c *CodeEditor) spans(r *codeRow, ln, a, b int) []xSpan {
	i, j := c.lineByte(r, ln, a), c.lineByte(r, ln, b)
	if j <= i {
		return nil
	}
	return r.spans(r.leftEdge(i), r.rightEdge(j))
}

// spanX returns the left and right ends of what spans gives: the box
// around the text [a, b) of line ln. With no text in it both are where it
// would go.
func (c *CodeEditor) spanX(r *codeRow, ln, a, b int) (x0, x1 float64) {
	if s := c.spans(r, ln, a, b); len(s) > 0 {
		return s[0].lo, s[len(s)-1].hi
	}
	x0 = r.caretAt(r.leftEdge(c.lineByte(r, ln, a)))
	return x0, x0
}

// caretX returns the x of offset off in line ln, in layout coordinates.
func (c *CodeEditor) caretX(ln, off int) float64 {
	r := c.row(ln)
	return r.caretAt(c.srcToDisp(r, ln, off))
}

// caretLineX returns the x of the caret, which is in line ln, in layout
// coordinates; while an input method is composing, where the composed text
// starts.
func (c *CodeEditor) caretLineX(ln int) float64 {
	return c.caretXAt(ln, c.caret.Offset(), c.after)
}

// caretXAt is caretLineX for a caret at p, with after its CodeEditor.after.
func (c *CodeEditor) caretXAt(ln, p, after int) float64 {
	r := c.row(ln)
	d := c.srcToDisp(r, ln, p)
	if after == p && p > c.buf.LineStart(ln) {
		return r.caretAfter(d)
	}
	return r.caretAt(d)
}

// cursorX is caretLineX, but the input method's cursor while it is
// composing.
func (c *CodeEditor) cursorX(ln int) float64 {
	if c.preedit != "" && c.preeditCursor > 0 {
		r := c.row(ln)
		return r.caretAfter(r.toDisp(r.at + min(c.preeditCursor, r.shift)))
	}
	return c.caretLineX(ln)
}

// offsetAt returns the text offset nearest the point p of the editor's
// coordinates.
func (c *CodeEditor) offsetAt(p gfx.Point) int {
	ln := c.lineAtY(p.Y)
	r := c.row(ln)
	ox, _ := c.origin()
	d := r.indexAt(p.X-ox, c.lineH()/2)
	return c.rowOffset(r, ln, r.fromDisp(d))
}

// rowOffset returns the text offset of byte i of line ln as it is shown,
// with the text being composed in it.
func (c *CodeEditor) rowOffset(r *codeRow, ln, i int) int {
	if r.shift > 0 && i > r.at {
		i = max(r.at, i-r.shift)
	}
	return c.snapOff(c.buf.LineStart(ln) + i)
}

// wordUnder returns the word at the point p of the editor's coordinates:
// that of the character drawn there, or else of the nearest caret position.
func (c *CodeEditor) wordUnder(p gfx.Point) (int, int) {
	ln := c.lineAtY(p.Y)
	r := c.row(ln)
	ox, _ := c.origin()
	if d, ok := r.clusterAt(p.X-ox, c.lineH()/2); ok {
		return c.wordAt(c.rowOffset(r, ln, r.holder(d)))
	}
	return c.wordAt(c.offsetAt(p))
}

// --- painting ---

// Paint draws the CodeEditor (Widget).
func (c *CodeEditor) Paint(p *Painter) {
	c.paints++
	c.flush()
	c.scrollRange() // the fields (TabWidth, HideLineNumbers) may have changed
	c.noteView()
	t := p.Theme
	r := c.Bounds()
	bg, border := t.Field, t.BorderStrong
	focused := c.focused && c.root != nil && c.root.WindowFocused()
	if c.Disabled() {
		bg, border = Mix(t.Field, t.Window, 0.6), t.Border
	} else if focused {
		border = t.Accent
	}
	p.FillRound(r, t.Radius, bg)
	inner := r.Inset(1)
	p.Save()
	p.Clip(inner)

	lh := c.lineH()
	ox, oy := c.origin()
	first := c.lineAtY(0)
	last := c.lineAtY(r.H)
	gw := c.gutterW()
	caret := c.caret.Offset()
	caretLine := c.buf.LineOf(caret)
	cursors := c.cursorsIn(c.buf.LineStart(first), c.buf.Snapshot().LineEndFull(last))
	selecting := c.selecting()
	col := t.Text
	if c.Disabled() {
		col = t.TextDisabled
	}

	// Gutter.
	if !c.HideLineNumbers || c.MarkerColumn || len(c.folds) > 0 {
		p.Fill(gfx.Rect{X: 0, Y: 0, W: gw - 1, H: r.H}, Mix(t.Field, t.Window, 0.5))
		p.Fill(gfx.Rect{X: gw - 1, Y: 0, W: 1, H: r.H}, t.Border)
	}
	// Text, clipped clear of the gutter.
	p.Save()
	p.Clip(gfx.Rect{X: gw, Y: inner.Y, W: max(0, inner.X+inner.W-gw), H: inner.H})
	lazyShown := false
	sel := t.Selection
	if !focused {
		sel = t.SelectionInactive
		if sel.A == 0 {
			sel = Mix(t.Selection, t.Field, 0.45)
		}
	}
	bands := c.lineBands(first, last)
	view := p.view()
	bo, bc, bok := 0, 0, false
	if !c.NoBracketMatch {
		bo, bc, bok = c.MatchingBracket()
	}
	for ln, k := first, 0; ln <= last; ln, k = c.nextLine(ln), k+1 {
		y := oy + c.lineTop(ln)
		row := c.row(ln)
		lazyShown = lazyShown || row.lazy
		if y-c.lensAbove(ln)-overflowMargin >= view.Y+view.H || y+lh+overflowMargin <= view.Y {
			continue
		}
		if bands != nil && bands[k].A != 0 {
			p.Fill(gfx.Rect{X: gw, Y: y, W: r.W - gw, H: lh}, bands[k])
		}
		if ln == caretLine && !c.HideCurrentLine && !selecting {
			p.Fill(gfx.Rect{X: gw, Y: y, W: r.W - gw, H: lh}, t.Text.WithAlpha(14))
		}
		ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
		for _, k := range cursors {
			sa, sb := k.lo(), k.hi()
			a, b := max(sa, ls), min(sb, le)
			if sa == sb || a > b {
				continue
			}
			spans := c.spans(row, ln, a, b)
			if sb > le && ln < c.buf.LineCount()-1 {
				// The line break, after any hints at the line's end.
				i := c.lineByte(row, ln, le)
				x1 := row.caretAt(row.leftEdge(i))
				x0 := x1
				if a < b {
					x0 = min(x0, row.caretAt(row.rightEdge(i)))
				}
				spans = addSpan(spans, xSpan{x0, x1 + c.cellW()*0.6})
			}
			for _, s := range spans {
				p.Fill(gfx.Rect{X: ox + s.lo, Y: y, W: s.hi - s.lo, H: lh}, sel)
			}
		}
		c.paintSnippet(p, row, ln, ox, y)
		if bok {
			for _, b := range [2]int{bo, bc} {
				if c.buf.LineOf(b) == ln {
					c.paintBracket(p, row, ln, b, ox, y)
				}
			}
		}
		ty := y + (lh-row.height())/2
		switch {
		case row.pieces != nil:
			c.drawLong(p, row, ox, ty, gw-ox, r.W-ox, col)
		case row.rich != nil:
			p.Text.DrawRich(p.Canvas, row.rich, ox, ty, col)
			c.drawMarks(p, row.lay, row.rich, row.marks, ox, ty)
		default:
			p.DrawLayout(row.lay, ox, ty, col)
		}
		if ln == caretLine && c.preedit != "" {
			for _, s := range row.spans(row.leftEdge(row.at), row.rightEdge(row.at+row.shift)) {
				p.Fill(gfx.Rect{X: ox + s.lo, Y: y + lh - 2, W: s.hi - s.lo, H: 1}, col)
			}
		}
		if c.closedAt(ln) {
			// Selected with the lines it stands for.
			end := c.buf.LineEnd(c.nextLine(ln) - 1)
			if slices.ContainsFunc(cursors, func(k codeCursor) bool { return !k.bare() && k.hi() > le && k.lo() < end }) {
				m := c.foldMark(ln)
				p.Fill(gfx.Rect{X: m.X, Y: y, W: m.W, H: lh}, sel)
			}
			c.paintFoldMark(p, ln)
		}
		if len(c.lenses) > 0 {
			c.paintLenses(p, ln)
		}
	}
	if focused && c.blinkOn && !c.readOnly {
		for _, k := range cursors {
			ln, cx := caretLine, 0.0
			if k.main {
				cx = c.cursorX(ln)
			} else {
				ln = c.buf.LineOf(k.caret)
				if ln < first || ln > last || c.lineHidden(ln) {
					continue
				}
				cx = c.caretXAt(ln, k.caret, k.after)
			}
			p.Fill(gfx.Rect{X: ox + cx - 0.5, Y: oy + c.lineTop(ln), W: 1.5, H: lh}, t.Text)
		}
	}
	p.Restore()

	// Gutter marks, then line numbers, right-aligned, drawn digit by
	// digit from cached layouts.
	view = p.view() // without the clip of the text
	marks := c.gutterMarks(t, first, last)
	if marks != nil {
		c.paintGutterMarks(p, marks, first, oy)
	}
	if !c.HideLineNumbers {
		cw := c.cellW()
		right := gw - 1 - c.foldColW() - cw
		for ln, row := first, 0; ln <= last; ln, row = c.nextLine(ln), row+1 {
			nc := t.TextMuted
			if ln == caretLine {
				nc = t.Text
			}
			if marks != nil && !c.MarkerColumn && marks[row].icon != 0 {
				nc = marks[row].iconCol
			}
			s := strconv.Itoa(ln + 1)
			x := right - float64(len(s))*cw
			y := oy + c.lineTop(ln)
			if !touches(view, gfx.Rect{X: x, Y: y, W: right - x, H: lh}, lh) {
				continue
			}
			for k := 0; k < len(s); k++ {
				d := c.digit(s[k] - '0')
				p.DrawLayout(d, x+float64(k)*cw, y+(lh-d.Height)/2, nc)
			}
		}
	}
	if len(c.folds) > 0 {
		for ln := first; ln <= last; ln = c.nextLine(ln) {
			c.paintFoldChevron(p, ln, oy+c.lineTop(ln))
		}
	}
	p.Restore()
	p.StrokeRound(r, t.Radius, t.BorderWidth, border)
	if focused {
		p.StrokeRound(r, t.Radius, t.FocusWidth, t.Accent.WithAlpha(110))
	}
	c.s.paintBars(p)
	c.trimRows(first, last)
	if lazyShown {
		c.styleLater()
	}
}

func (c *CodeEditor) digit(d byte) *text.Layout {
	if c.digits[d] == nil {
		c.digits[d] = c.face().Layout(string('0'+rune(d)), text.Options{Align: text.AlignLeft})
	}
	return c.digits[d]
}

// drawMarks draws the wavy underlines of a row or chunk.
func (c *CodeEditor) drawMarks(p *Painter, lay *text.Layout, rich *text.RichLayout, marks []wavyMark, x, y float64) {
	if len(marks) == 0 {
		return
	}
	pl := &paraLayout{paras: []paraBox{{paraEntry: paraEntry{lay: lay, rich: rich, marks: marks}}}}
	pl.drawWavy(p, x, y, 0)
}

// trimRows keeps the cache to about the lines in view, so a long
// scroll does not keep every line it passed.
func (c *CodeEditor) trimRows(first, last int) {
	n := c.lineIndex(last) - c.lineIndex(first) + 1
	if len(c.rows) > 4*n+64 {
		for i := range c.rows {
			if i < first-n || i > last+n || c.lineHidden(i) {
				delete(c.rows, i)
			}
		}
	}
	if len(c.pool) > 2*n+64 {
		c.pool = nil
	}
	c.trimChunks()
}

// styleLater styles lines between frames until the lines in view are
// styled, for a LazyStyler.
func (c *CodeEditor) styleLater() {
	r := c.root
	if r == nil || c.idleStop != nil && c.idleOn == r {
		return // a step on a window since closed never runs
	}
	c.idleOn = r
	var step func()
	step = func() {
		c.idleStop = nil
		ls, ok := c.styler.(LazyStyler)
		if !ok || c.root != r {
			return
		}
		c.flush()
		done := advanceIdle(ls)
		last := c.lineAtY(c.rect.H)
		if ls.StyledLines()+lazyLookahead > last || done {
			c.Invalidate() // the plain rows in view get their styles
			return
		}
		c.idleStop = r.After(time.Millisecond, step)
	}
	c.idleStop = r.After(time.Millisecond, step)
}

// --- input ---

// Event handles an input event for the CodeEditor and reports whether
// it used it (Widget).
func (c *CodeEditor) Event(e Event) bool {
	c.flush()
	if c.infoEvent(e) {
		return true
	}
	scrolled, ver := c.s.off, c.buf.Version()
	used := c.event(e)
	c.trackPointer(e)
	if c.s.off != scrolled && c.buf.Version() == ver {
		c.closeInfos(false) // scrolled, not by an edit (typing keeps them)
	}
	c.selMoved()
	c.checkCompletions()
	return used
}

func (c *CodeEditor) event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch {
		case e.Kind == PointerMove && !c.pressed:
			c.hoverTip(e.Pos)
		case e.Kind == PointerLeave:
			c.tipText = ""
		case e.Kind == PointerDown:
			c.CloseCompletions()
		}
		if c.s.event(e) {
			return true
		}
		if e.Kind == PointerScroll || c.Theme() == nil {
			return false
		}
		if (len(c.lenses) > 0 || c.lensDown != nil) && c.lensEvent(e) {
			return true
		}
		if e.Kind == PointerDown && e.Button == window.ButtonLeft && e.Clicks <= 1 && c.OnTextClick != nil &&
			e.Pos.X >= c.gutterW() && c.OnTextClick(c.offsetAt(e.Pos), e.Mods) {
			return true // consumed: the caret and the view stay
		}
		if c.root == nil {
			return true // OnTextClick removed it
		}
		if e.Kind == PointerDown && e.Button == window.ButtonLeft {
			if ln, ok := c.foldHit(e.Pos); ok {
				c.dragUnit = 0
				c.ToggleFold(ln)
				return true // the view stays, also with the caret out of it
			}
		}
		if c.pointer(e) {
			if e.Kind != PointerUp {
				c.sync(true)
			}
			return true
		}
	case *KeyEvent:
		if endsPreedit(e) && c.finishPreedit() {
			return true
		}
		if c.completionKey(e) || c.snippetKey(e) {
			return true
		}
		if c.key(e) {
			c.sync(true)
			return true
		}
	case *TextEvent:
		if c.readOnly || e.Text == "" {
			return false
		}
		c.preedit, c.held = "", ""
		s := e.Text
		if s == "\n" || s == "\r" || s == "\r\n" {
			c.enter()
		} else {
			c.insert(c.lineBreaks(s))
		}
		c.sync(true)
		c.typedForCompletion(s)
		if c.OnTyped != nil {
			c.OnTyped(s)
		}
		return true
	case *FocusEvent:
		c.resetBlink()
		if !e.Focused {
			c.focusLost()
		}
	}
	return false
}

func (c *CodeEditor) key(e *KeyEvent) bool {
	if !e.Pressed {
		return false
	}
	if c.foldKey(e) || c.cursorsKey(e) {
		return true
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	shift := m.Has(window.ModShift)
	m &^= window.ModShift
	word := m == ModWord
	esc := c.tabEsc
	c.tabEsc = e.Key == window.KeyEscape
	p := c.caret.Offset()
	switch {
	case e.Key == window.KeyTab && m == 0 && !esc:
		if c.readOnly {
			return false
		}
		c.tab(shift)
	case e.Key == window.KeyLeft && (m == 0 || word || (macKeys && m == window.ModSuper)):
		switch {
		case macKeys && m == window.ModSuper:
			c.home(shift)
		case word:
			c.move(c.skipFolds(p, c.prevWord(p)), shift)
		case c.hasSelection() && !shift:
			a, _ := c.Selection()
			c.move(a, false)
		default:
			c.move(c.skipFolds(p, c.prevGrapheme(p)), shift)
		}
	case e.Key == window.KeyRight && (m == 0 || word || (macKeys && m == window.ModSuper)):
		switch {
		case macKeys && m == window.ModSuper:
			c.move(c.buf.LineEnd(c.buf.LineOf(p)), shift)
		case word:
			c.forward(c.skipFolds(p, c.nextWord(p)), shift)
		case c.hasSelection() && !shift:
			_, b := c.Selection()
			c.move(b, false)
		default:
			n := c.nextGrapheme(p)
			if ln := c.buf.LineOf(p); p == c.buf.LineEnd(ln) && ln+1 < c.buf.LineCount() {
				n = c.buf.LineStart(ln + 1) // over "\r\n" in one step
			}
			c.forward(c.skipFolds(p, n), shift)
		}
	case (e.Key == window.KeyUp || e.Key == window.KeyDown) && m == 0:
		n := 1
		if e.Key == window.KeyUp {
			n = -1
		}
		c.vertical(n, shift)
	case (e.Key == window.KeyUp || e.Key == window.KeyDown) && macKeys && m == window.ModSuper,
		(e.Key == window.KeyHome || e.Key == window.KeyEnd) && m == window.ModPrimary:
		if e.Key == window.KeyUp || e.Key == window.KeyHome {
			c.move(0, shift)
		} else {
			c.move(c.buf.Len(), shift)
		}
	case (e.Key == window.KeyPageUp || e.Key == window.KeyPageDown) && m == 0:
		c.page(e.Key == window.KeyPageUp, shift)
	case e.Key == window.KeyHome && m == 0:
		c.home(shift)
	case e.Key == window.KeyEnd && m == 0:
		c.move(c.buf.LineEnd(c.buf.LineOf(p)), shift)
	case e.Key == window.KeyBackspace && (m == 0 || word):
		if c.readOnly {
			return true
		}
		c.backspace(word)
	case e.Key == window.KeyDelete && (m == 0 || word):
		if c.readOnly {
			return true
		}
		switch {
		case len(c.more) > 0:
			c.deleteAtCursors(func(p int) (int, int) { return p, c.deleteTo(p, word) })
		case c.hasSelection():
			c.insert("")
		default:
			c.replace(p, c.deleteTo(p, word), "")
		}
	case e.Key == window.KeyA && m == window.ModPrimary:
		c.SelectAll()
		return true
	case e.Key == window.KeyC && m == window.ModPrimary, e.Key == window.KeyInsert && m == window.ModCtrl:
		c.Copy()
	case e.Key == window.KeyX && m == window.ModPrimary:
		c.Cut()
	case e.Key == window.KeyV && m == window.ModPrimary, e.Key == window.KeyInsert && m == 0 && shift:
		c.askPaste(false)
	case e.Key == window.KeyZ && m == window.ModPrimary:
		c.undo(shift)
	case e.Key == window.KeyY && m == window.ModPrimary && !macKeys:
		c.undo(true)
	case (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) && m == 0:
		if c.readOnly {
			return true
		}
		c.enter()
	default:
		return false
	}
	switch e.Key {
	case window.KeyUp, window.KeyDown, window.KeyPageUp, window.KeyPageDown:
	default:
		c.hasPrefer = false
	}
	if shift {
		c.publishPrimary()
	}
	return true
}

// pointer handles a press, drag or release.
func (c *CodeEditor) pointer(e *PointerEvent) bool {
	if e.Kind == PointerDown && c.finishPreedit() {
		return true
	}
	at := func() int { return c.offsetAt(e.Pos) }
	switch e.Kind {
	case PointerDown:
		if e.Pos.X < c.gutterW() && c.gutterClick(e) {
			return true
		}
		if e.Pos.X < c.gutterW() && !c.HideLineNumbers && e.Button == window.ButtonLeft {
			// A click on a line number selects the line.
			a, end := c.lineBounds(c.buf.LineStart(c.lineAtY(e.Pos.Y)))
			c.collapse()
			c.buf.Seal()
			c.anchor.Set(a)
			c.caret.Set(end)
			c.dragUnit, c.dragWord = 3, [2]int{a, end}
			c.hasPrefer = false
			c.publishPrimary()
			c.Invalidate()
			return true
		}
		if e.Button == window.ButtonRight {
			i := at()
			if !slices.ContainsFunc(c.cursors(), func(k codeCursor) bool { return !k.bare() && k.lo() <= i && i <= k.hi() }) {
				c.collapse()
				c.move(i, false)
			}
			return false
		}
		if e.Button != window.ButtonLeft {
			return e.Button == window.ButtonMiddle
		}
		i := at()
		switch {
		case c.cursorPress(e, i):
		case e.Clicks == 2:
			a, b := c.wordUnder(e.Pos)
			c.dragWord, c.dragUnit = [2]int{a, b}, 2
			c.anchor.Set(a)
			c.caret.Set(b)
		case e.Clicks >= 3:
			a, b := c.lineBounds(i)
			c.dragWord, c.dragUnit = [2]int{a, b}, 3
			c.anchor.Set(a)
			c.caret.Set(b)
		default:
			c.dragUnit = 1
			c.moveNear(i, e.Pos, e.Mods.Has(window.ModShift))
		}
		c.buf.Seal()
		c.hasPrefer = false
		c.Invalidate()
		c.resetBlink()
		return true
	case PointerMove:
		if !c.pressed || c.dragUnit == 0 {
			return false
		}
		i := at()
		switch c.dragUnit {
		case codeDragBox:
			c.dragBox(e)
		case 2, 3:
			a, b := c.wordUnder(e.Pos)
			if c.dragUnit == 3 {
				a, b = c.lineBounds(i)
			}
			if a < c.dragWord[0] {
				c.anchor.Set(c.dragWord[1])
				c.caret.Set(a)
			} else {
				c.anchor.Set(c.dragWord[0])
				c.caret.Set(max(b, c.dragWord[1]))
			}
			c.Invalidate()
		default:
			c.moveNear(i, e.Pos, true)
		}
		return true
	case PointerUp:
		if e.Button == window.ButtonMiddle && c.root != nil && !c.readOnly {
			c.collapse()
			c.moveNear(at(), e.Pos, false)
			c.askPaste(true)
		}
		c.dragUnit = 0
		c.cursorsDropped()
		c.publishPrimary()
		return true
	}
	return false
}

// lineBounds returns line i's start and the start of the next line (or
// the end of the text): a whole line, its break included.
func (c *CodeEditor) lineBounds(i int) (int, int) {
	ln := c.buf.LineOf(i)
	next := c.nextLine(ln) // over a closed fold that ln starts
	switch {
	case next < c.buf.LineCount():
		return c.buf.LineStart(ln), c.buf.LineStart(next)
	case next > ln+1 && c.lineHidden(c.buf.LineCount()-1):
		return c.buf.LineStart(ln), c.buf.LineEnd(ln) // the rest is folded
	}
	return c.buf.LineStart(ln), c.buf.Len()
}

// EditMenu returns Undo, Redo, Cut, Copy, Paste and Select All, as the
// editor's context menu shows by default. Set Base.ContextMenu to a
// function that adds items of its own to these.
func (c *CodeEditor) EditMenu() []*MenuItem {
	sel := c.selecting()
	ro := c.readOnly
	r := c.root
	str := r.Strings()
	after := func(f func()) func() { return func() { f(); c.sync(true) } }
	return []*MenuItem{
		{Label: str.Undo, Shortcut: "Primary+Z", Disabled: !c.CanUndo(), Action: after(c.Undo)},
		{Label: str.Redo, Shortcut: "Primary+Shift+Z", Disabled: !c.CanRedo(), Action: after(c.Redo)},
		Sep(),
		{Label: str.Cut, Shortcut: "Primary+X", Disabled: ro || !sel || r == nil, Action: after(c.Cut)},
		{Label: str.Copy, Shortcut: "Primary+C", Disabled: !sel || r == nil, Action: c.Copy},
		{Label: str.Paste, Shortcut: "Primary+V", Disabled: ro || r == nil, Action: after(c.Paste)},
		Sep(),
		{Label: str.SelectAll, Shortcut: "Primary+A", Action: c.SelectAll},
	}
}

// AcceptDrop takes dropped text, or files as their paths.
func (c *CodeEditor) AcceptDrop(mimes []string, _ gfx.Point) string {
	if c.readOnly {
		return ""
	}
	return acceptText(mimes)
}

// Drop inserts dropped text where it was dropped. Dropped files insert
// their paths, one per line.
func (c *CodeEditor) Drop(mime string, data []byte, pos gfx.Point) {
	c.flush()
	// Dropped text is not the completion being typed.
	c.CloseCompletions()
	c.compAsk.reset = true
	c.collapse()
	c.move(c.offsetAt(pos), false)
	c.paste(dropText(mime, data, "\n"))
	c.Focus()
	c.sync(true)
}

// --- input methods ---

func (c *CodeEditor) editState() editState {
	return editState{anchor: c.anchor.Offset(), caret: c.caret.Offset(), version: c.buf.Version(), preedit: c.preedit}
}

// CaretRect returns the caret in window coordinates.
func (c *CodeEditor) CaretRect() gfx.Rect {
	if c.Theme() == nil {
		return gfx.Rect{}
	}
	c.flush()
	p := c.caret.Offset()
	ln := c.buf.LineOf(p)
	ox, oy := c.origin()
	w := c.WindowRect()
	return gfx.Rect{X: w.X + ox + c.caretLineX(ln), Y: w.Y + oy + c.lineTop(ln), W: 1, H: c.lineH()}
}

// TextInputSpec describes the editor to the input method. The
// surrounding text is the caret's line, as offsets into the whole text
// would make the input method copy a large file for every keystroke;
// in a line longer than a few kilobytes, it is the codeNavReach bytes
// either side of the caret.
func (c *CodeEditor) TextInputSpec() window.TextInputSpec {
	cr := c.CaretRect()
	sp := window.TextInputSpec{CaretX: cr.X, CaretY: cr.Y, CaretW: max(1, cr.W), CaretH: cr.H, Multiline: true}
	a, b := c.anchor.Offset(), c.caret.Offset()
	ln := c.buf.LineOf(b)
	ls := c.buf.LineStart(ln)
	le := c.buf.LineEnd(ln)
	if le-ls > codeLongLine {
		snap := c.buf.Snapshot()
		ls, le = max(ls, b-codeNavReach), min(le, b+codeNavReach)
		for ls < b && !utf8.RuneStart(snap.ByteAt(ls)) {
			ls++
		}
		for le > b && le < snap.Len() && !utf8.RuneStart(snap.ByteAt(le)) {
			le--
		}
	}
	if a >= ls && a <= le {
		sp.Surrounding, sp.Cursor, sp.Anchor = string(c.buf.Slice(ls, le)), b-ls, a-ls
	}
	return sp
}

// IME applies an input method update.
func (c *CodeEditor) IME(e window.IMEEvent) { c.ime(e, true) }

// ime is IME. live is false for the commit of a composition that something
// else ended, which offers no completions.
func (c *CodeEditor) ime(e window.IMEEvent, live bool) {
	c.flush()
	if c.readOnly {
		return
	}
	// What it deletes and what it commits in its place are one undo step.
	from, to := c.Selection()
	if e.DeleteBefore > 0 || e.DeleteAfter > 0 {
		a, b := from, to
		snap := c.buf.Snapshot()
		from, to = a-imeCount(e.DeleteBefore, a), b+imeCount(e.DeleteAfter, snap.Len()-b)
		for from > 0 && from < snap.Len() && !utf8.RuneStart(snap.ByteAt(from)) {
			from--
		}
		for to < snap.Len() && !utf8.RuneStart(snap.ByteAt(to)) {
			to++
		}
		if e.Commit == "" && len(c.more) == 0 {
			c.replace(from, to, "")
		}
	}
	if len(c.more) > 0 {
		if a, b := c.Selection(); e.Commit != "" || from != a || to != b {
			c.imeAtCursors(from, to, c.lineBreaks(e.Commit))
		}
	} else if e.Commit != "" {
		c.replace(from, to, c.lineBreaks(e.Commit))
	}
	c.preedit = e.Preedit
	c.preeditCursor = len(e.Preedit)
	if e.CursorBegin >= 0 && e.CursorBegin <= len(e.Preedit) {
		c.preeditCursor = e.CursorBegin
	}
	if c.preedit != "" {
		p := c.caret.Offset()
		ln := c.buf.LineOf(p)
		c.preeditCols = columns(c.slice(c.buf.LineStart(ln), p)+c.preedit+c.slice(p, max(p, c.buf.LineEnd(ln))), c.tabWidth())
	}
	c.Invalidate()
	c.resetBlink()
	c.sync(true)
	if e.Commit != "" {
		// As for typed text: some input methods commit every key.
		if live && c.preedit == "" {
			c.typedForCompletion(e.Commit)
		}
		if c.OnTyped != nil {
			c.OnTyped(e.Commit)
		}
	}
	c.checkCompletions()
}

// finishPreedit ends a composition where it is: see editor.finishPreedit.
func (c *CodeEditor) finishPreedit() (gone bool) {
	pre, r := c.preedit, c.root
	if pre == "" {
		return false
	}
	c.preedit, c.held = "", ""
	r.cancelComposition(&c.Base)
	c.ime(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1}, false)
	return c.root != r
}

// holdPreedit and commitHeld are the two halves of Root.endComposition
// (preediter); see TextField.
func (c *CodeEditor) holdPreedit() string {
	if c.preedit != "" {
		c.held = c.preedit
	}
	return c.preedit
}

func (c *CodeEditor) commitHeld(pre string) {
	if pre == "" || c.held != pre {
		return
	}
	c.held = ""
	c.ime(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1}, false)
}

// --- accessibility ---

// Access describes the CodeEditor to assistive technology as a
// multi-line text (Accessible). Line geometry is given for the lines in
// view; a long line laid out in chunks keeps the whole line's offsets
// but gives x positions only for the part in view (a11y.TextLine's
// XStart), one per byte of that part, not of the whole line. The
// text itself is copied once per change to it, not on every update (a
// caret blink or a scroll), as copying a 10 MB file costs milliseconds.
func (c *CodeEditor) Access(ac *AccessContext) {
	c.flush()
	n := ac.Node
	n.Role = a11y.RoleTextArea
	a, b := c.Selection()
	c.accBuild()
	n.Text = &a11y.Text{Value: c.accText, Caret: c.accOff(c.caret.Offset()), SelStart: c.accOff(a), SelEnd: c.accOff(b)}
	if c.readOnly {
		n.States |= a11y.ReadOnly
	} else {
		n.States |= a11y.Editable
	}
	n.States |= a11y.Multiline
	if c.Theme() == nil || c.rect.Empty() {
		return
	}
	wr := c.WindowRect()
	ox, oy := c.origin()
	lh := c.lineH()
	n.Scroll = c.s.access(lh)
	c.lensAccess(ac, c.lineAtY(0), c.lineAtY(c.rect.H))
	for ln, last := c.lineAtY(0), c.lineAtY(c.rect.H); ln <= last; ln = c.nextLine(ln) {
		r := c.row(ln)
		ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
		// The source bytes [s0, s1) of the line to describe: all of
		// it, or of a long line the part in view.
		s0, s1 := 0, le-ls
		if r.pieces != nil {
			mid := r.height() / 2
			s0 = min(s1, r.fromDisp(r.indexAt(c.gutterW()-ox, mid)))
			s1 = max(s0, min(s1, r.fromDisp(r.indexAt(c.rect.W-ox, mid))))
		}
		xs := make([]float64, 0, s1-s0+1)
		car := r.carets()
		ti, extra := 0, 0 // the tabs before i, and their extra display bytes
		hi, added := 0, 0 // the hints before i, and their display bytes
		for i := s0; i <= s1; i++ {
			for ti < len(r.tabs) && r.tabs[ti].src < i {
				extra += r.tabs[ti].extra
				ti++
			}
			for hi < len(r.ins) && r.ins[hi].at < i+extra {
				added += r.ins[hi].n
				hi++
			}
			d := i + extra + added
			for k := hi; k < len(r.ins) && r.precedes(k, i+extra); k++ {
				d += r.ins[k].n // the caret is after it, as toDisp has it
			}
			xs = append(xs, wr.X+ox+car(d))
		}
		bx, bw := wr.X+ox, r.textWidth()
		if r.pieces != nil {
			bx, bw = xs[0], xs[len(xs)-1]-xs[0]
		}
		// Start and End are the whole line, so AT line reading and
		// offsets stay true; X (from XStart) covers only the part
		// described.
		start, end := c.accOff(ls), c.accOff(le)
		xstart := start + s0
		if c.closedAt(ln) {
			// The "…" is part of the line, one place wide.
			end += len(codeEllipsis)
			if s1 == le-ls { // all of the line is described
				m := c.foldMark(ln)
				xs = append(xs, math.NaN(), math.NaN(), wr.X+m.X+m.W)
				bw = max(bw, wr.X+m.X+m.W-bx)
			}
		}
		n.Text.Lines = append(n.Text.Lines, a11y.TextLine{
			Start: start, End: end, XStart: xstart, X: xs,
			Bounds: gfx.Rect{X: bx, Y: wr.Y + oy + c.lineTop(ln), W: bw, H: lh},
		})
	}
}

// AccessRequest carries out an assistive technology request on part key
// of the CodeEditor (AccessActor).
func (c *CodeEditor) AccessRequest(key int, r a11y.Request) bool {
	if c.Disabled() || isScroll(r.Kind) {
		return false // the Root scrolls
	}
	c.flush()
	if key != -1 {
		return c.lensRequest(key, r)
	}
	c.accBuild()
	clampB := func(i int) int {
		i = c.clampOff(c.docOff(max(0, i)))
		for i > 0 && i < c.buf.Len() && !utf8.RuneStart(c.buf.ByteAt(i)) {
			i--
		}
		return i
	}
	switch r.Kind {
	case a11y.SetSelection:
		c.collapse()
		c.anchor.Set(clampB(r.Start))
		c.caret.Set(clampB(r.End))
		c.unsplitCRLF()
		c.hasPrefer = false // Up and Down go from here
		c.buf.Seal()
		c.checkCompletions()
		c.sync(true)
		return true
	}
	if c.readOnly {
		return true
	}
	switch r.Kind {
	case a11y.SetText, a11y.InsertText, a11y.DeleteText:
		// The tool edits where it likes, not where the user types.
		c.collapse()
		c.CloseCompletions()
		c.compAsk.reset = true
	}
	switch r.Kind {
	case a11y.SetText:
		if !c.accSetText(r.Str) {
			return false
		}
	case a11y.InsertText:
		p := clampB(r.Start)
		c.replace(p, p, r.Str)
	case a11y.DeleteText:
		a, b := clampB(r.Start), clampB(r.End)
		c.replace(min(a, b), max(a, b), "")
	default:
		return false
	}
	c.sync(true)
	return true
}
