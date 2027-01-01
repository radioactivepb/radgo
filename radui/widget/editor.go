package widget

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// editor is the text editing core of TextField and TextArea: the text,
// caret and selection, undo history, the layout, and the key and pointer
// bindings. Offsets are bytes into the text and always fall on grapheme
// cluster boundaries.
type editor struct {
	rev uint64 // counts the changes, for what is cached about the text

	owner     *Base
	multiline bool
	text      string
	caret     int
	anchor    int // other end of the selection; == caret when none
	preferX   float64
	hasPrefer bool
	// after is the caret offset that belongs to the character before it
	// (see afterEdge); it says nothing about any other offset, nor at 0.
	after int

	// IME composition shown at the caret, not yet part of the text.
	preedit       string
	preeditCursor int
	// held is the preedit Root took when the composition ended (see
	// holdPreedit), until Root delivers it as a commit. Replacing the
	// text (SetText) clears it, so the commit is dropped.
	held string

	undo, redo []edit
	// stateID names the state the text is in. Every edit makes a new one,
	// and undo and redo bring back that of the state they return to, so two
	// equal IDs are the same text. savedID is the ID that markSaved marked.
	stateID, lastID, savedID uint64
	saved                    savedWatch

	coalesce time.Time // typing within a moment merges into one undo step
	lastKind int

	password bool
	revealed bool // a password shown as it is (TextField.SetRevealButton)
	mono     bool
	readOnly bool
	maxLen   int
	// programEdit marks the next replace as a program's edit (replaceKeep):
	// it applies to a read-only editor and is not cut to maxLen. replace
	// clears it on entry, so OnChange and bound subscribers, which replace
	// runs, see the real readOnly and maxLen, and a nested edit is checked.
	programEdit bool
	// filter points at the owner's Filter field: when it holds a func,
	// only runes it accepts are typed, pasted, dropped or committed.
	filter *func(rune) bool

	lay     *paraLayout
	pcache  paraCache
	layText string
	layW    float64
	layRTL  bool // laid out for a right-to-left owner
	layOK   bool
	dropped bool // releaseFonts dropped a layout (current)

	blinkOn   bool
	blinkStop func()
	dragWord  [2]int // word or line selected by the double/triple click that started a drag
	dragUnit  int    // 1 chars, 2 words, 3 lines

	onChange func(string)
	// releasing, if set, is called before the layout is let go of.
	releasing func()
	styler    TextStyler
	// findMarks are a FindBar's matches, layered over styler; findHook,
	// if set, is told of every change to the text.
	findMarks TextStyler
	findHook  func()

	indent string // inserted by Tab in a multiline editor; "" leaves Tab to focus traversal
	tabEsc bool   // Escape was just pressed: the next Tab moves focus

	// sets counts setText's calls: a paste on its way (askPaste) is for
	// the text it was asked for. late, if set, is its pasteWait.late.
	sets uint64
	late func(apply func())

	// rich, if set, makes this the core of a RichEditor (richHook).
	rich *richHook
}

// state is the editState of a widget that edits with e.
func (e *editor) state() editState {
	return editState{anchor: e.anchor, caret: e.caret, text: e.text, preedit: e.preedit}
}

type edit struct {
	pos           int
	del, ins      string
	before, after [2]int // caret and anchor
	// otherID is the stateID on the far side of the step: from before it
	// while it is in undo, from after it while it is in redo.
	otherID uint64
	// sBefore and sAfter are the rich model's state around the edit
	// (richHook.state), restored by undo and redo.
	sBefore, sAfter any
}

// richHook is how a RichEditor rides on the editor: its paragraphs are
// laid out from its own spans, it follows every change of the text, and
// each undo step carries its model's state. TextField, TextArea and
// CodeEditor leave it nil.
type richHook struct {
	// para gives paragraph i of the displayed text (preedit included)
	// its spans, indent and spacing; nil means plain.
	para func(i int, para string) *richPara
	// changed is told that text[a:b] became s, after the editor changed
	// its text and before it calls its own callbacks, for every change
	// (undo and redo included).
	changed func(a, b int, s string)
	// fit, if set, may widen an edit of text[a:b] into s before it is
	// made: it returns the end and the text to use, and how much of that
	// text stands for s: the caret goes after it. changed follows at once.
	fit func(a, b int, s string) (end int, wide string, n int)
	// plain returns text[a:b] as other programs get it, for the primary
	// selection.
	plain func(a, b int) string
	// state returns the model's state, kept in undo steps; restore puts
	// one back, after undo or redo has set the text it belongs to.
	state   func() any
	restore func(any)
	// size is about how many bytes a state takes; nil means none.
	size func(any) int
	// access, if set, adds the text's attributes and links to the
	// accessibility node, and follow carries out a request on a link.
	access func(c *AccessContext)
	follow func(key int, r a11y.Request) bool
	// setText, if set, makes the text s as a screen reader or automation
	// tool asks, keeping the model of what stays; it reports whether the
	// text changed.
	setText func(s string) bool
	// typed, if set, is told that the user typed s, which went in before
	// the caret: not a paste or a drop, and not while an input method is
	// composing.
	typed func(s string)
}

// The undo history is at most maxUndo steps, and fewer when they take
// more than maxUndoBytes; the last step always stays.
const (
	maxUndo      = 500
	maxUndoBytes = 64 << 20
)

// pushUndo adds e to the undo history and drops the steps over its
// limits, oldest first.
func (ed *editor) pushUndo(e edit) {
	e.otherID = ed.stateID
	ed.newState()
	ed.undo = append(ed.undo, e)
	n, bytes := len(ed.undo), 0
	i := n - 1
	for ; i >= 0 && n-i <= maxUndo; i-- {
		u := &ed.undo[i]
		bytes += len(u.del) + len(u.ins)
		if ed.rich != nil && ed.rich.size != nil {
			bytes += ed.rich.size(u.sBefore) + ed.rich.size(u.sAfter)
		}
		if bytes > maxUndoBytes && i < n-1 {
			break
		}
	}
	if i >= 0 {
		ed.undo = slices.Delete(ed.undo, 0, i+1)
	}
}

// newState gives the text a stateID it never had.
func (ed *editor) newState() {
	ed.lastID++
	ed.stateID = ed.lastID
}

// markSaved marks the current state as the saved one. Typing that follows
// is an undo step of its own, so that undo stops here.
func (ed *editor) markSaved() {
	ed.savedID = ed.stateID
	ed.lastKind = kindNone
	ed.saved.update(false)
}

func (ed *editor) modified() bool { return ed.stateID != ed.savedID }

const (
	kindNone = iota
	kindType
	kindDelete
)

func (ed *editor) selection() (int, int) {
	return min(ed.caret, ed.anchor), max(ed.caret, ed.anchor)
}

func (ed *editor) hasSelection() bool { return ed.caret != ed.anchor }

func (ed *editor) selectedText() string {
	a, b := ed.selection()
	return ed.text[a:b]
}

// masked reports whether the text shows as bullets: a password not
// revealed.
func (ed *editor) masked() bool { return ed.password && !ed.revealed }

// displayText is what is laid out: the text with the preedit at the
// caret, masked for passwords.
func (ed *editor) displayText() string {
	s := ed.text
	if ed.preedit != "" {
		s = s[:ed.caret] + ed.preedit + s[ed.caret:]
	}
	if ed.masked() {
		return strings.Repeat("•", utf8.RuneCountInString(s))
	}
	return s
}

// toDisplay maps a text offset to the displayed string.
func (ed *editor) toDisplay(i int) int {
	if ed.preedit != "" && i > ed.caret {
		i += len(ed.preedit)
	}
	if ed.masked() {
		var s string
		if ed.preedit != "" && i > ed.caret {
			s = ed.text[:ed.caret] + ed.preedit + ed.text[ed.caret:i-len(ed.preedit)]
		} else {
			s = ed.text[:min(i, len(ed.text))]
		}
		return utf8.RuneCountInString(s) * len("•")
	}
	return i
}

// preeditDisplay maps an offset in the preedit to how far it is past the
// preedit's start in the displayed string: the same offset, or one bullet
// for each rune before it in a password field.
func (ed *editor) preeditDisplay(n int) int {
	n = max(0, min(n, len(ed.preedit)))
	if ed.masked() {
		return utf8.RuneCountInString(ed.preedit[:n]) * len("•")
	}
	return n
}

// fromDisplay maps a displayed offset back to the text, snapping to a
// grapheme boundary.
func (ed *editor) fromDisplay(d int) int {
	if ed.masked() {
		n := d / len("•")
		i := 0
		for k := 0; k < n && i < len(ed.text); k++ {
			_, sz := utf8.DecodeRuneInString(ed.text[i:])
			i += sz
		}
		return ed.snap(i)
	}
	if ed.preedit != "" && d > ed.caret {
		d = max(ed.caret, d-len(ed.preedit))
	}
	return ed.snap(min(d, len(ed.text)))
}

// snap moves i back to the start of the grapheme cluster holding it.
func (ed *editor) snap(i int) int { return clusterStart(ed.text, i) }

// clusterStart returns the start of the grapheme cluster of s that holds
// byte i, or len(s).
func clusterStart(s string, i int) int {
	if i <= 0 {
		return 0
	}
	if i >= len(s) {
		return len(s)
	}
	// Walk clusters from a safe point: the start of the line.
	p := strings.LastIndexByte(s[:i], '\n') + 1
	for p < i {
		n := segment.FirstGrapheme(s[p:])
		if p+n > i {
			return p
		}
		p += n
	}
	return p
}

func (ed *editor) face() *text.Face {
	return ed.faceIn(ed.owner.Theme())
}

// faceIn is the face the text has in theme t, nil without one.
func (ed *editor) faceIn(t *Theme) *text.Face {
	if t == nil {
		return nil
	}
	if ed.mono {
		return t.Face(Mono, 0)
	}
	return t.Body()
}

// layout returns the layout of the displayed text at width w (Inf for
// one line).
func (ed *editor) layout(w float64) *paraLayout {
	s := ed.displayText()
	rtl := ed.owner.rtl()
	if ed.layOK && ed.lay != nil && ed.layText == s && ed.layW == w && ed.layRTL == rtl {
		return ed.lay
	}
	ed.pcache.neutral = neutralLTR
	if rtl {
		// A field holds one value, often a number ("-5", a phone
		// number): keep text with no letters left to right, as HTML's
		// dir=auto does. A text area is running text whose number or
		// empty lines belong to the right-to-left document.
		ed.pcache.neutral = neutralRTLEmpty
		if ed.multiline {
			ed.pcache.neutral = neutralRTLAll
		}
	}
	o := text.Options{Align: text.AlignLeft}
	if ed.multiline && w < Inf {
		o.MaxWidth = w
		o.Align = text.AlignStart // right-to-left paragraphs sit at the right
	}
	ed.lay = ed.pcache.layout(ed.face(), s, o, ed.paraStyle())
	ed.layText, ed.layW, ed.layOK, ed.layRTL = s, w, true, rtl
	return ed.lay
}

// paraStyle returns the styling for the layout, or nil without a
// styler. The paragraph being composed in (preedit) is left plain, as
// its offsets do not match the text the styler knows.
func (ed *editor) paraStyle() *paraStyle {
	if ed.rich != nil {
		return &paraStyle{rich: ed.rich.para}
	}
	if (ed.styler == nil && ed.findMarks == nil) || ed.password {
		return nil
	}
	t := ed.owner.Theme()
	composing := -1
	if ed.preedit != "" {
		composing = strings.Count(ed.text[:ed.caret], "\n")
	}
	return &paraStyle{
		styles: func(i int, para string) []TextStyle {
			if i == composing {
				return nil
			}
			var st []TextStyle
			if ed.styler != nil {
				st = ed.styler.StyleLine(i, para)
			}
			return withFindMarks(ed.findMarks, i, para, st)
		},
		faceFor: func(bold, italic bool) *text.Face {
			switch {
			case ed.mono:
				return t.Face(Mono, 0)
			case bold && italic:
				return t.Face(BoldItalic, 0)
			case bold:
				return t.Face(Bold, 0)
			}
			return t.Face(Italic, 0)
		},
	}
}

// textChanged tells the styler that text[a:b] became s.
func (ed *editor) textChanged(a, b int, s string) {
	if ed.dragUnit > 1 {
		// The offsets of the double- or triple-clicked word are of the
		// old text. A drag still held goes on by characters.
		ed.dragUnit = 1
	}
	if ed.styler != nil {
		ed.styler.TextChanged(a, b, s)
	}
	if ed.rich != nil {
		ed.rich.changed(a, b, s)
	}
}

func (ed *editor) changed() {
	ed.rev++
	ed.layOK = false
	ed.hasPrefer = false
	ed.owner.Invalidate()
	ed.resetBlink()
	ed.saved.update(ed.modified())
	if ed.findHook != nil {
		ed.findHook()
	}
	if ed.onChange != nil {
		ed.onChange(ed.text)
	}
}

// replace replaces text[a:b] with s, recording undo. It reports whether
// the text was edited: not when the editor is read-only or nothing changes.
func (ed *editor) replace(a, b int, s string, kind int) bool {
	prog := ed.programEdit
	ed.programEdit = false
	if ed.readOnly && !prog {
		return false
	}
	if ed.maxLen > 0 && !prog {
		room := ed.maxLen - (utf8.RuneCountInString(ed.text) - utf8.RuneCountInString(ed.text[a:b]))
		if s != "" && utf8.RuneCountInString(s) > room {
			if s = cutGraphemes(s, max(0, room)); s == "" {
				// Nothing of it fits: keep the selection rather than
				// delete it and insert nothing. A deletion (s empty
				// from the start) always goes through.
				return false
			}
		}
	}
	if a == b && s == "" {
		return false
	}
	to := a + len(s) // where the caret goes
	if ed.rich != nil && ed.rich.fit != nil {
		var n int
		b, s, n = ed.rich.fit(a, b, s)
		to = a + n
	}
	// A clone: a slice would keep the whole old text for the step's life.
	e := edit{pos: a, del: strings.Clone(ed.text[a:b]), ins: s, before: [2]int{ed.caret, ed.anchor}}
	if ed.rich != nil {
		e.sBefore = ed.rich.state()
	}
	ed.text = ed.text[:a] + s + ed.text[b:]
	ed.textChanged(a, b, s)
	ed.caret, ed.anchor = to, to
	ed.after = to
	e.after = [2]int{ed.caret, ed.anchor}
	if ed.rich != nil {
		e.sAfter = ed.rich.state()
	}
	now := time.Now()
	if n := len(ed.undo); n > 0 && kind != kindNone && kind == ed.lastKind && now.Sub(ed.coalesce) < time.Second {
		// Merge with the previous step when it continues it.
		p := &ed.undo[n-1]
		switch {
		case kind == kindType && p.pos+len(p.ins) == a && e.del == "" && !strings.ContainsAny(s, " \n"):
			p.ins += s
			ed.newState()
			p.after, p.sAfter = e.after, e.sAfter
			ed.coalesce = now
			ed.redo = ed.redo[:0]
			ed.changed()
			return true
		case kind == kindDelete && e.ins == "" && p.ins == "" && b == p.pos:
			p.pos, p.del = a, e.del+p.del
			ed.newState()
			p.after, p.sAfter = e.after, e.sAfter
			ed.coalesce = now
			ed.redo = ed.redo[:0]
			ed.changed()
			return true
		}
	}
	ed.pushUndo(e)
	ed.redo = ed.redo[:0]
	ed.lastKind, ed.coalesce = kind, now
	ed.changed()
	return true
}

// cutGraphemes returns the longest start of s that has at most room
// code points and ends at a grapheme cluster boundary, so a cut never
// leaves part of an emoji sequence, a flag or a letter with its marks.
func cutGraphemes(s string, room int) string {
	n, end := 0, 0
	for end < len(s) {
		k := segment.FirstGrapheme(s[end:])
		if k <= 0 {
			break
		}
		c := utf8.RuneCountInString(s[end : end+k])
		if n+c > room {
			break
		}
		n += c
		end += k
	}
	return s[:end]
}

// fits reports whether replacing text[a:b] with s keeps the text within
// the max length: the result is no longer than maxLen, or no longer than
// the text already is (SetText is not limited, and an edit that does not
// lengthen an over-long text is let through).
func (ed *editor) fits(a, b int, s string) bool {
	if ed.maxLen <= 0 {
		return true
	}
	old := utf8.RuneCountInString(ed.text)
	n := old - utf8.RuneCountInString(ed.text[a:b]) + utf8.RuneCountInString(s)
	return n <= ed.maxLen || n <= old
}

// replaceKeep replaces text[a:b] with s as one undo step, leaving the
// caret and anchor where they were (shifted when after the edit). It
// edits a read-only editor too. An edit that does not fit the max
// length is refused whole, never cut (a program's span rewrite cut at
// its end would delete the user's text): it reports false and changes
// nothing. It also reports false when nothing changes.
func (ed *editor) replaceKeep(a, b int, s string) bool {
	a, b = ed.snap(min(a, b)), ed.snap(max(a, b))
	if !ed.fits(a, b, s) {
		return false
	}
	c, an, after := ed.caret, ed.anchor, ed.after == ed.caret
	before := len(ed.text)
	var ins int // bytes that went in, measured, not asked
	shift := func(i int) int {
		switch {
		case i >= b:
			return i + ins - (b - a)
		case i > a:
			return a + min(i-a, ins)
		}
		return i
	}
	// A program's edit, as SetText is: it applies to a read-only editor too.
	// fits has checked the limit: replace must not cut s (an edit that
	// does not lengthen an over-long text would otherwise lose s).
	// The flag, not readOnly/maxLen, so the callbacks replace runs see the
	// real fields and setters called from them are kept (#334).
	ed.programEdit = true
	ok := ed.replace(a, b, s, kindNone)
	if !ok {
		return false // nothing changed: caret, anchor and undo stay as they were
	}
	ins = len(ed.text) - before + (b - a)
	ed.caret, ed.anchor, ed.after = ed.snap(shift(c)), ed.snap(shift(an)), 0
	if after {
		ed.after = ed.caret
	}
	if n := len(ed.undo); n > 0 {
		ed.undo[n-1].after = [2]int{ed.caret, ed.anchor}
	}
	return true
}

func (ed *editor) insert(s string, kind int) bool {
	a, b := ed.selection()
	return ed.replace(a, b, s, kind)
}

// userInsert inserts text the user typed, pasted, dropped or composed,
// after dropping the runes the filter rejects. Text the filter rejects
// whole leaves the text and selection as they were. It reports whether
// the text changed.
func (ed *editor) userInsert(s string, kind int) bool {
	a, b := ed.selection()
	return ed.userReplace(a, b, s, kind)
}

// userReplace is userInsert over text[a:b].
func (ed *editor) userReplace(a, b int, s string, kind int) bool {
	if ed.filter != nil && *ed.filter != nil && s != "" {
		f := *ed.filter
		s = strings.Map(func(r rune) rune {
			if f(r) {
				return r
			}
			return -1
		}, s)
		if s == "" {
			return false
		}
	}
	return ed.replace(a, b, s, kind)
}

func (ed *editor) doUndo(redo bool) {
	ed.finishPreedit()
	from, to := &ed.undo, &ed.redo
	if redo {
		from, to = to, from
	}
	if len(*from) == 0 || ed.readOnly {
		return
	}
	e := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	if !redo {
		ed.text = ed.text[:e.pos] + e.del + ed.text[e.pos+len(e.ins):]
		ed.textChanged(e.pos, e.pos+len(e.ins), e.del)
		ed.caret, ed.anchor = e.before[0], e.before[1]
	} else {
		ed.text = ed.text[:e.pos] + e.ins + ed.text[e.pos+len(e.del):]
		ed.textChanged(e.pos, e.pos+len(e.del), e.ins)
		ed.caret, ed.anchor = e.after[0], e.after[1]
	}
	ed.after = ed.caret
	e.otherID, ed.stateID = ed.stateID, e.otherID
	if ed.rich != nil {
		if redo {
			ed.rich.restore(e.sAfter)
		} else {
			ed.rich.restore(e.sBefore)
		}
	}
	*to = append(*to, e)
	ed.lastKind = kindNone
	ed.changed()
}

// stateStep records a change of the rich model alone (a format) as an
// undo step: before is the state from before it.
func (ed *editor) stateStep(before any) {
	e := edit{pos: ed.caret, before: [2]int{ed.caret, ed.anchor}, after: [2]int{ed.caret, ed.anchor}, sBefore: before}
	e.sAfter = ed.rich.state()
	ed.pushUndo(e)
	ed.redo = ed.redo[:0]
	ed.lastKind = kindNone
	ed.changed()
}

// setText replaces everything and clears the history.
// oneLine replaces every line break in s (CR LF, CR, LF, VT, FF, NEL,
// U+2028 and U+2029: all that text.Layout breaks a line at) with one space, for a single-line field, whose layout would
// otherwise break the line there.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n\v\f\u0085\u2028\u2029") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", " ")
	return strings.NewReplacer("\r", " ", "\n", " ", "\v", " ", "\f", " ", "\u0085", " ", "\u2028", " ", "\u2029", " ").Replace(s)
}

func (ed *editor) setText(s string) {
	if !ed.multiline {
		s = oneLine(s)
	}
	old := len(ed.text)
	if s != ed.text || ed.rich != nil {
		ed.newState() // a RichEditor's formats may differ where its text does not
	}
	ed.text = s
	ed.sets++
	ed.textChanged(0, old, s)
	ed.caret, ed.anchor, ed.after = len(s), len(s), 0
	ed.undo, ed.redo = nil, nil
	ed.preedit, ed.held = "", ""
	ed.changed()
}

// --- movement ---

func (ed *editor) nextGrapheme(i int) int {
	if i >= len(ed.text) {
		return len(ed.text)
	}
	return i + segment.FirstGrapheme(ed.text[i:])
}

func (ed *editor) prevGrapheme(i int) int {
	if i <= 0 {
		return 0
	}
	return ed.snap(i - 1)
}

// nextWord returns the end of the next word after i.
func (ed *editor) nextWord(i int) int {
	if ed.password {
		return len(ed.text)
	}
	return words.Next(ed.text, i)
}

// prevWord returns the start of the word before i.
func (ed *editor) prevWord(i int) int {
	if ed.password {
		return 0
	}
	return words.Prev(ed.text, i)
}

func (ed *editor) lineStart(i int) int {
	if l := ed.lay; l != nil && ed.layOK && !ed.password && ed.preedit == "" {
		return l.lineAt(i).Start
	}
	return strings.LastIndexByte(ed.text[:i], '\n') + 1
}

func (ed *editor) lineEnd(i int) int {
	if l := ed.lay; l != nil && ed.layOK && !ed.password && ed.preedit == "" {
		{
			ln := l.lineAt(i)
			e := ln.End
			switch {
			case e > ln.Start && ed.text[e-1] == '\n':
				e-- // before the line break
			case e < len(ed.text):
				// A soft wrap. The caret cannot sit after the last
				// character without showing on the next line, so it goes
				// before the white space the line hangs, or before the
				// last cluster of a word broken in two.
				t := strings.TrimRight(ed.text[ln.Start:e], " \t")
				if ln.Start+len(t) < e {
					e = ln.Start + len(t)
				} else {
					e = ed.prevGrapheme(e)
				}
			}
			return max(e, min(i, e))
		}
	}
	if j := strings.IndexByte(ed.text[i:], '\n'); j >= 0 {
		return i + j
	}
	return len(ed.text)
}

// move moves the caret, and the anchor with it unless extend is set. Up
// and Down go on from the column it gets there (vertical keeps the old one).
func (ed *editor) move(to int, extend bool) {
	to = max(0, min(to, len(ed.text)))
	ed.hasPrefer = false
	if ed.after != 0 {
		ed.after = 0
		ed.owner.Invalidate()
	}
	if ed.caret == to && (extend || ed.anchor == to) {
		return
	}
	ed.caret = to
	if !extend {
		ed.anchor = to
	}
	ed.owner.Invalidate()
	ed.resetBlink()
}

// forward moves the caret on to offset to, past the character before it.
func (ed *editor) forward(to int, extend bool) {
	ed.move(to, extend)
	ed.after = ed.caret
}

// moveNear moves the caret to the offset i that Index gave for the layout
// x, on the side where it is nearer to x.
func (ed *editor) moveNear(i int, x float64, extend bool) {
	ed.move(i, extend)
	if l := ed.current(); l != nil {
		d := ed.toDisplay(ed.caret)
		before, _, _ := l.Caret(d)
		if after, _, _ := l.CaretAfter(d); absf(after-x) < absf(before-x) {
			ed.after = ed.caret
		}
	}
}

// vertical moves the caret a line up (-1) or down (+1), keeping the
// column it started from.
func (ed *editor) vertical(dir int, extend bool) {
	l := ed.current()
	if l == nil {
		return
	}
	x, top, bottom := ed.caretIn(l)
	if !ed.hasPrefer {
		ed.preferX = x
	}
	defer func() { ed.hasPrefer = true }() // move forgets it
	if ed.rich != nil {
		// Rich paragraphs have space between them, where a probe just
		// above or below the line would land in the same paragraph:
		// step to the next line by its index instead.
		lines := l.Lines()
		cur := l.lineAt(ed.toDisplay(ed.caret))
		k := sort.Search(len(lines), func(k int) bool { return lines[k].Start > cur.Start }) - 1
		k += dir
		switch {
		case k < 0:
			ed.move(0, extend)
		case k >= len(lines):
			ed.move(len(ed.text), extend)
		default:
			ed.moveNear(ed.fromDisplay(l.Index(ed.preferX, lines[k].Y)), ed.preferX, extend)
		}
		return
	}
	var y float64
	if dir < 0 {
		y = top - 2
		if y < 0 {
			ed.move(0, extend)
			return
		}
	} else {
		y = bottom + 2
		if y > l.Height {
			ed.move(len(ed.text), extend)
			return
		}
	}
	ed.moveNear(ed.fromDisplay(l.Index(ed.preferX, y)), ed.preferX, extend)
}

// --- blinking caret ---

func (ed *editor) resetBlink() {
	ed.blinkOn = true
	if ed.blinkStop != nil {
		ed.blinkStop()
		ed.blinkStop = nil
	}
	r := ed.owner.root
	if r == nil || !ed.owner.focused {
		return
	}
	var tick func()
	tick = func() {
		if !ed.owner.focused || ed.owner.root != r {
			ed.blinkStop = nil
			return
		}
		ed.blinkOn = !ed.blinkOn
		ed.owner.Invalidate()
		ed.blinkStop = r.After(530*time.Millisecond, tick)
	}
	ed.blinkStop = r.After(530*time.Millisecond, tick)
}

// --- input ---

// key handles a key press; lineH is the height of a line for paging.
func (ed *editor) key(e *KeyEvent, pageH float64) bool {
	if !e.Pressed {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	shift := m.Has(window.ModShift)
	m &^= window.ModShift
	word := m == ModWord
	if endsPreedit(e) && ed.finishPreedit() {
		return true
	}
	r := ed.owner.root
	esc := ed.tabEsc
	ed.tabEsc = e.Key == window.KeyEscape
	// The rest is about the order of the text: Left and Right go back and
	// on in it. In a right-to-left paragraph on is to the left. (Within a
	// word of the other direction both go the way the paragraph does, as in
	// Qt and Windows.)
	key := e.Key
	if l := ed.current(); l != nil && l.lineAt(ed.toDisplay(ed.caret)).RTL {
		key = mirrorKey(key)
	}
	switch {
	case e.Key == window.KeyTab && m == 0 && ed.multiline && ed.indent != "" && !esc:
		if ed.readOnly {
			return false
		}
		ed.tabKey(shift)
	case key == window.KeyLeft && (m == 0 || word || (macKeys && m == window.ModSuper)):
		switch {
		case macKeys && m == window.ModSuper:
			ed.move(ed.lineStart(ed.caret), shift)
		case word:
			ed.move(ed.prevWord(ed.caret), shift)
		case ed.hasSelection() && !shift:
			a, _ := ed.selection()
			ed.move(a, false)
		default:
			ed.move(ed.prevGrapheme(ed.caret), shift)
		}
	case key == window.KeyRight && (m == 0 || word || (macKeys && m == window.ModSuper)):
		switch {
		case macKeys && m == window.ModSuper:
			ed.move(ed.lineEnd(ed.caret), shift)
		case word:
			ed.forward(ed.nextWord(ed.caret), shift)
		case ed.hasSelection() && !shift:
			_, b := ed.selection()
			ed.move(b, false)
		default:
			ed.forward(ed.nextGrapheme(ed.caret), shift)
		}
	case (e.Key == window.KeyUp || e.Key == window.KeyDown) && m == 0:
		if !ed.multiline {
			if e.Key == window.KeyUp {
				ed.move(0, shift)
			} else {
				ed.move(len(ed.text), shift)
			}
			return true
		}
		dir := 1
		if e.Key == window.KeyUp {
			dir = -1
		}
		ed.vertical(dir, shift)
	case (e.Key == window.KeyUp || e.Key == window.KeyDown) && macKeys && m == window.ModSuper:
		if e.Key == window.KeyUp {
			ed.move(0, shift)
		} else {
			ed.move(len(ed.text), shift)
		}
	case (e.Key == window.KeyPageUp || e.Key == window.KeyPageDown) && m == 0 && ed.multiline:
		dir := 1
		if e.Key == window.KeyPageUp {
			dir = -1
		}
		n := max(1, int(pageH/ed.face().Metrics().LineHeight())-1)
		for i := 0; i < n; i++ {
			ed.vertical(dir, shift)
		}
	case e.Key == window.KeyHome && m == 0:
		ed.move(ed.lineStart(ed.caret), shift)
	case e.Key == window.KeyEnd && m == 0:
		ed.move(ed.lineEnd(ed.caret), shift)
	case e.Key == window.KeyHome && m == window.ModPrimary:
		ed.move(0, shift)
	case e.Key == window.KeyEnd && m == window.ModPrimary:
		ed.move(len(ed.text), shift)
	case e.Key == window.KeyBackspace && (m == 0 || word):
		if ed.hasSelection() {
			ed.insert("", kindDelete)
		} else if ed.caret > 0 {
			from := ed.prevGrapheme(ed.caret)
			if word {
				from = ed.prevWord(ed.caret)
			} else if c := ed.text[from:ed.caret]; len(c) > 1 {
				// Backspace takes back the last character typed, not a
				// whole cluster: "e" + combining accent loses the accent.
				_, sz := utf8.DecodeLastRuneInString(c)
				from = ed.caret - sz
			}
			ed.replace(from, ed.caret, "", kindDelete)
		}
	case e.Key == window.KeyDelete && (m == 0 || word):
		if ed.hasSelection() {
			ed.insert("", kindDelete)
		} else if ed.caret < len(ed.text) {
			to := ed.nextGrapheme(ed.caret)
			if word {
				to = ed.nextWord(ed.caret)
			}
			ed.replace(ed.caret, to, "", kindNone)
		}
	case e.Key == window.KeyA && m == window.ModPrimary:
		ed.anchor, ed.caret, ed.hasPrefer = 0, len(ed.text), false
		ed.owner.Invalidate()
	case e.Key == window.KeyC && m == window.ModPrimary, e.Key == window.KeyInsert && m == window.ModCtrl:
		if ed.hasSelection() && !ed.password && r != nil {
			r.SetClipboard(ed.selectedText())
		}
	case e.Key == window.KeyX && m == window.ModPrimary:
		if ed.hasSelection() && !ed.password && !ed.readOnly && r != nil {
			r.SetClipboard(ed.selectedText())
			ed.insert("", kindNone)
		}
	case e.Key == window.KeyV && m == window.ModPrimary, e.Key == window.KeyInsert && m == 0 && shift:
		ed.askPaste(false)
	case e.Key == window.KeyZ && m == window.ModPrimary:
		ed.doUndo(shift)
	case e.Key == window.KeyY && m == window.ModPrimary && !macKeys:
		ed.doUndo(true)
	case (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) && m == 0 && ed.multiline && !shift:
		ed.userInsert("\n", kindNone)
	default:
		return false
	}
	if shift || (e.Key == window.KeyA && m == window.ModPrimary) {
		ed.publishPrimary()
	}
	return true
}

// publishPrimary offers the selection as the primary selection.
func (ed *editor) publishPrimary() {
	if !ed.hasSelection() || ed.password || ed.owner.root == nil {
		return
	}
	s := ed.selectedText()
	if ed.rich != nil && ed.rich.plain != nil {
		if s = ed.rich.plain(ed.selection()); s == "" {
			return // a picture without alternative text
		}
	}
	ed.owner.root.SetPrimarySelection(s)
}

// askPaste pastes the clipboard's text, or the primary selection's, once
// it is there (Root.paste).
func (ed *editor) askPaste(primary bool) {
	ed.await(primary, func(e window.ClipboardEvent) []string {
		ed.paste(string(e.Data))
		return nil
	})
}

// await has apply called with the clipboard's data of one of types (none
// means text), unless the text can't be edited or is replaced first.
func (ed *editor) await(primary bool, apply func(window.ClipboardEvent) (again []string), types ...string) {
	r := ed.owner.root
	if r == nil || ed.readOnly {
		return
	}
	sets := ed.sets
	r.paste(&pasteWait{
		w: ed.owner, primary: primary, apply: apply, late: ed.late,
		still: func() bool { return !ed.readOnly && ed.sets == sets },
	}, types...)
}

func (ed *editor) paste(s string) {
	if s == "" {
		return
	}
	if ed.multiline {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	} else {
		s = oneLine(s)
	}
	ed.userInsert(s, kindNone)
}

func (ed *editor) typed(s string) bool {
	if ed.readOnly {
		return false
	}
	if !ed.multiline && strings.ContainsAny(s, "\r\n") {
		return false
	}
	ed.preedit, ed.held = "", ""
	if ed.userInsert(s, kindType) && ed.rich != nil && ed.rich.typed != nil {
		ed.rich.typed(s)
	}
	return true
}

// wordUnder returns the word at p in layout coordinates: that of the
// character drawn there or, past the end of a line, of the last one in it.
func (ed *editor) wordUnder(p gfx.Point) (int, int) {
	if ed.password {
		return 0, len(ed.text)
	}
	if d, _, ok := ed.lay.ClusterAt(p.X, p.Y); ok {
		return words.At(ed.text, ed.fromDisplay(d))
	}
	i := lineLast(ed.lay, ed.lay.Text, ed.lay.Index(p.X, p.Y), p.Y)
	return words.Around(ed.text, ed.fromDisplay(i))
}

// lineLast returns i, the offset that l.Index gives at the height y, or the
// start of the character before it when i starts the next line: a line
// wrapped without a space ends where that one starts.
func lineLast(l interface {
	Caret(i int) (x, top, bottom float64)
}, s string, i int, y float64) int {
	if k := clusterStart(s, i-1); k < i {
		_, top, bottom := l.Caret(k)
		if _, t, _ := l.Caret(i); t != top && y < bottom {
			return k
		}
	}
	return i
}

// pointer handles a press, drag or release at p in layout coordinates.
func (ed *editor) pointer(e *PointerEvent, p gfx.Point) bool {
	if e.Kind == PointerDown && ed.finishPreedit() {
		return true
	}
	l := ed.current()
	if l == nil {
		return false
	}
	at := func() int { return ed.fromDisplay(l.Index(p.X, p.Y)) }
	switch e.Kind {
	case PointerDown:
		if e.Button == window.ButtonRight {
			// A right click outside the selection moves the caret there,
			// so a context menu acts on the word clicked.
			i := at()
			if a, b := ed.selection(); i < a || i > b || a == b {
				ed.move(i, false)
			}
			return false
		}
		if e.Button != window.ButtonLeft {
			return e.Button == window.ButtonMiddle
		}
		i := at()
		switch {
		case e.Clicks == 2:
			a, b := ed.wordUnder(p)
			ed.dragWord, ed.dragUnit = [2]int{a, b}, 2
			ed.anchor, ed.caret = a, b
		case e.Clicks >= 3:
			a, b := ed.lineStart(i), ed.lineEnd(i)
			if !ed.multiline {
				a, b = 0, len(ed.text)
			}
			ed.dragWord, ed.dragUnit = [2]int{a, b}, 3
			ed.anchor, ed.caret = a, b
		default:
			ed.dragUnit = 1
			ed.moveNear(i, p.X, e.Mods.Has(window.ModShift))
		}
		ed.hasPrefer = false
		ed.owner.Invalidate()
		ed.resetBlink()
		return true
	case PointerMove:
		if !ed.owner.pressed || ed.dragUnit == 0 {
			return false
		}
		i := at()
		switch ed.dragUnit {
		case 2, 3:
			a, b := ed.wordUnder(p)
			if ed.dragUnit == 3 {
				a, b = ed.lineStart(i), ed.lineEnd(i)
			}
			if a < ed.dragWord[0] {
				ed.anchor, ed.caret = ed.dragWord[1], a
			} else {
				ed.anchor, ed.caret = ed.dragWord[0], max(b, ed.dragWord[1])
			}
			ed.owner.Invalidate()
		default:
			ed.moveNear(i, p.X, true)
		}
		return true
	case PointerUp:
		if e.Button == window.ButtonMiddle && ed.owner.root != nil && !ed.readOnly {
			ed.moveNear(at(), p.X, false)
			ed.askPaste(true)
		}
		ed.dragUnit = 0
		ed.publishPrimary()
		return true
	}
	return false
}

// paint draws the selection, text, preedit underline and caret with the
// layout's top left at (x, y). Only the band [top, bottom) of layout
// coordinates is drawn: the part in view.
func (ed *editor) paint(p *Painter, x, y float64, placeholder string, top, bottom float64) {
	t := p.Theme
	l := ed.current()
	if l == nil {
		return
	}
	focused := ed.owner.focused && ed.owner.root != nil && ed.owner.root.WindowFocused()
	var da, db int // the selection, as displayed
	var sel gfx.Color
	if a, b := ed.selection(); a != b {
		da, db = ed.toDisplay(a), ed.toDisplay(b)
		sel = t.Selection
		if !focused {
			sel = t.SelectionInactive
			if sel.A == 0 {
				sel = Mix(t.Selection, t.Field, 0.45)
			}
		}
		l.visible(top, bottom, func(pi int) {
			for k := range l.paras[pi].lay.Lines {
				ed.paintSelLine(p, l.line(pi, k), l.paras[pi].start, x, y, da, db, sel)
			}
		})
	}
	col := t.Text
	if ed.owner.Disabled() {
		col = t.TextDisabled
	}
	if ed.text == "" && ed.preedit == "" && placeholder != "" {
		pl := ed.face().Layout(placeholder, text.Options{Align: text.AlignLeft})
		px := x
		if ed.owner.rtl() && (!ed.multiline || ed.layW < Inf) { // not an unwrapped TextArea, which starts at the left
			px = x + l.Width - pl.Width // at the start, the right
		}
		p.DrawLayout(pl, px, y, t.TextMuted)
	} else {
		var draw func(*text.RichLayout, float64, float64, int)
		if da < db {
			// A RichEditor's links may not read on the selection.
			draw = func(rich *text.RichLayout, x, y float64, start int) {
				own := func(k int) bool {
					st := &rich.Spans[k].Style
					return st.Color == p.links.on(t, over(st.Background, t.Field))
				}
				f := textFills{page: t.Field, sel: sel, a: da - start, b: db - start}
				t.drawFilledRich(p, rich, x, y, col, f, own)
			}
		}
		l.draw(p, x, y, col, top, bottom, draw)
	}
	if ed.preedit != "" {
		a := ed.toDisplay(ed.caret)
		b := a + ed.preeditDisplay(len(ed.preedit))
		l.visible(top, bottom, func(pi int) {
			box := &l.paras[pi]
			for k := range box.lay.Lines {
				ln := &box.lay.Lines[k]
				for _, s := range lineSpans(ln, a-box.start, b-box.start, func(i int) float64 { x, _, _ := box.lay.Caret(i); return x }) {
					p.Fill(gfx.Rect{X: x + box.x + s.lo, Y: y + box.y + ln.Y + ln.Descent - 2, W: s.hi - s.lo, H: 1}, col)
				}
			}
		})
	}
	if focused && ed.blinkOn && !ed.readOnly {
		cx, top, bot := ed.cursorIn(l)
		p.Fill(gfx.Rect{X: x + cx - 0.5, Y: y + top, W: 1.5, H: bot - top}, t.Text)
	}
}

// caretIn returns where the caret is in l, the current layout; while an
// input method is composing, where the composed text starts.
func (ed *editor) caretIn(l *paraLayout) (x, top, bottom float64) {
	d := ed.toDisplay(ed.caret)
	if ed.after == ed.caret && ed.caret > 0 {
		return l.CaretAfter(d)
	}
	return l.Caret(d)
}

// cursorIn is caretIn, but the input method's cursor while it is composing.
func (ed *editor) cursorIn(l *paraLayout) (x, top, bottom float64) {
	if n := ed.preeditDisplay(ed.preeditCursor); ed.preedit != "" && n > 0 {
		return l.CaretAfter(ed.toDisplay(ed.caret) + n)
	}
	return ed.caretIn(l)
}

// caretRect returns the caret rectangle in layout coordinates.
func (ed *editor) caretRect() gfx.Rect {
	if ed.current() == nil {
		return gfx.Rect{}
	}
	cx, top, bot := ed.caretIn(ed.lay)
	return gfx.Rect{X: cx, Y: top, W: 1, H: bot - top}
}

// spec describes the editor to the input method; (ox, oy) is the
// layout's origin in window coordinates.
func (ed *editor) spec(ox, oy float64) window.TextInputSpec {
	cr := ed.caretRect()
	sp := window.TextInputSpec{
		CaretX: ox + cr.X, CaretY: oy + cr.Y, CaretW: max(1, cr.W), CaretH: cr.H,
		Multiline: ed.multiline, Password: ed.password,
	}
	if !ed.password {
		sp.Surrounding, sp.Cursor, sp.Anchor = ed.text, ed.caret, ed.anchor
	}
	return sp
}

// finishPreedit ends a composition where it is, before the user moves the
// caret or edits some other way: what shows is committed there, as native
// fields do, and the input method starts afresh. Else the text would go
// along with the caret. gone is true when OnChange took the widget out of
// the tree: there is nothing more to do in it.
func (ed *editor) finishPreedit() (gone bool) {
	pre, r := ed.preedit, ed.owner.root
	if pre == "" {
		return false
	}
	ed.preedit, ed.held = "", ""
	r.cancelComposition(ed.owner)
	ed.ime(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1})
	if ed.lay != nil && ed.owner.Theme() != nil {
		ed.layout(ed.layW)
	}
	return ed.owner.root != r
}

// endsPreedit reports whether the key press e moves the caret or edits the
// text of an editor, so that a composition it was not part of has to end
// first (finishPreedit). An input method keeps the keys it uses. Widgets
// ask before anything of theirs acts on the key: a list of completions,
// Enter in a list item or a heading.
func endsPreedit(e *KeyEvent) bool {
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch e.Key {
	case window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown, window.KeyHome, window.KeyEnd,
		window.KeyPageUp, window.KeyPageDown, window.KeyBackspace, window.KeyDelete, window.KeyEnter, window.KeyKPEnter:
		return e.Pressed
	case window.KeyA, window.KeyX, window.KeyV, window.KeyZ, window.KeyY:
		return e.Pressed && m&^window.ModShift == window.ModPrimary
	case window.KeyInsert:
		return e.Pressed && m == window.ModShift
	}
	return false
}

// imeCount clamps an input method's delete count n to 0..room: a
// negative count deletes nothing, and one past the text stops at its
// end.
func imeCount(n, room int) int { return max(0, min(n, room)) }

// ime applies an input method update.
func (ed *editor) ime(e window.IMEEvent) {
	if ed.readOnly {
		return
	}
	// What it deletes and what it commits in its place are one edit, a
	// correction that one Undo takes back.
	from, to := ed.selection()
	del := e.DeleteBefore > 0 || e.DeleteAfter > 0
	if del {
		a, b := from, to
		// Clamp the counts before adding, so a huge or negative count
		// cannot overflow (radui-go issue #176).
		from, to = a-imeCount(e.DeleteBefore, a), b+imeCount(e.DeleteAfter, len(ed.text)-b)
		for from > 0 && from < len(ed.text) && !utf8.RuneStart(ed.text[from]) {
			from--
		}
		for to < len(ed.text) && !utf8.RuneStart(ed.text[to]) {
			to++
		}
	}
	committed := false
	if e.Commit != "" {
		s := e.Commit
		if !ed.multiline {
			s = oneLine(s)
		}
		committed = ed.userReplace(from, to, s, kindType)
	}
	if del && !committed {
		ed.replace(from, to, "", kindNone)
	}
	ed.preedit = e.Preedit
	ed.preeditCursor = len(e.Preedit)
	if e.CursorBegin >= 0 && e.CursorBegin <= len(e.Preedit) {
		ed.preeditCursor = e.CursorBegin
	}
	if committed && ed.preedit == "" && ed.rich != nil && ed.rich.typed != nil {
		// Some input methods commit every key; the composition is over.
		ed.rich.typed(e.Commit)
	}
	ed.layOK = false
	ed.owner.Invalidate()
	ed.resetBlink()
}

// paintSelLine fills the selected part [da, db) of one line; base is
// the offset of the line's paragraph, which glyph clusters count from.
func (ed *editor) paintSelLine(p *Painter, ln text.Line, base int, x, y float64, da, db int, sel gfx.Color) {
	if ln.End <= da || ln.Start >= db {
		return
	}
	// One rectangle for all glyphs that touch: with one each, the shared
	// pixel at every fractional edge would show as a faint line.
	var x0, x1 float64
	flush := func() {
		if x1 > x0 {
			p.Fill(gfx.Rect{X: x + ln.X + x0, Y: y + ln.Y - ln.Ascent, W: x1 - x0, H: ln.Ascent + ln.Descent}, sel)
		}
		x0, x1 = 0, 0
	}
	for _, run := range ln.Runs {
		for _, g := range run.Glyphs {
			if c := base + g.Cluster; c < da || c >= db || g.Advance <= 0 { // marks have no width
				continue
			}
			l := run.X + g.X
			if x1 <= x0 || absf(l-x1) > 1.0/64 {
				flush()
				x0 = l
			}
			x1 = l + g.Advance
		}
	}
	flush()
	if t := ed.lay.Text; db > ln.End-1 && ln.End > ln.Start && ln.End <= len(t) && t[ln.End-1] == '\n' {
		// The newline itself: a sliver at the line end, past any
		// trailing white space (issue #83): at the left of a
		// right-to-left line.
		const w = 5
		end, _, _ := ed.lay.Caret(ln.End - 1)
		if ln.RTL {
			end -= w
		}
		p.Fill(gfx.Rect{X: x + end, Y: y + ln.Y - ln.Ascent, W: w, H: ln.Ascent + ln.Descent}, sel)
	}
}

// editMenu returns the standard editing commands for a context menu.
func (ed *editor) editMenu(after func()) []*MenuItem {
	r := ed.owner.root
	str := r.Strings()
	sel := ed.hasSelection() && !ed.password
	ro := ed.readOnly
	run := func(f func()) func() {
		return func() {
			f()
			if after != nil {
				after()
			}
		}
	}
	return []*MenuItem{
		{Label: str.Undo, Shortcut: "Primary+Z", Disabled: ro || len(ed.undo) == 0, Action: run(func() { ed.doUndo(false) })},
		{Label: str.Redo, Shortcut: "Primary+Shift+Z", Disabled: ro || len(ed.redo) == 0, Action: run(func() { ed.doUndo(true) })},
		Sep(),
		{Label: str.Cut, Shortcut: "Primary+X", Disabled: ro || !sel || r == nil, Action: run(func() {
			// The program may have set the text while the menu was open.
			if ed.hasSelection() {
				r.SetClipboard(ed.selectedText())
				ed.insert("", kindNone)
			}
		})},
		{Label: str.Copy, Shortcut: "Primary+C", Disabled: !sel || r == nil, Action: run(func() {
			if ed.hasSelection() {
				r.SetClipboard(ed.selectedText())
			}
		})},
		{Label: str.Paste, Shortcut: "Primary+V", Disabled: ro || r == nil, Action: run(func() { ed.askPaste(false) })},
		Sep(),
		{Label: str.SelectAll, Shortcut: "Primary+A", Action: func() {
			ed.anchor, ed.caret, ed.hasPrefer = 0, len(ed.text), false
			ed.owner.Invalidate()
			ed.publishPrimary()
		}},
	}
}

// tabKey handles Tab (outdent false) or Shift+Tab (outdent true): a bare
// caret gets the indent string, or loses one on outdent; a selection
// spanning lines has every line indented or outdented.
func (ed *editor) tabKey(outdent bool) {
	ed.finishPreedit()
	a, b := ed.selection()
	multi := strings.Contains(ed.text[a:b], "\n")
	if !outdent && !multi {
		ed.insert(ed.indent, kindNone)
		return
	}
	start := strings.LastIndexByte(ed.text[:a], '\n') + 1
	end := b
	if b > a && ed.text[b-1] == '\n' {
		end = b - 1 // a selection ending at a line start excludes that line
	}
	if i := strings.IndexByte(ed.text[end:], '\n'); i >= 0 {
		end += i
	} else {
		end = len(ed.text)
	}
	var sb strings.Builder
	for i, ln := range strings.Split(ed.text[start:end], "\n") {
		if i > 0 {
			sb.WriteByte('\n')
		}
		switch {
		case !outdent:
			if ln != "" {
				sb.WriteString(ed.indent)
			}
			sb.WriteString(ln)
		case strings.HasPrefix(ln, ed.indent):
			sb.WriteString(ln[len(ed.indent):])
		case strings.HasPrefix(ln, "\t"):
			sb.WriteString(ln[1:])
		default:
			n := min(len(ed.indent), len(ln)-len(strings.TrimLeft(ln, " ")))
			sb.WriteString(ln[n:])
		}
	}
	out := sb.String()
	if out == ed.text[start:end] {
		return
	}
	// Refused whole when it does not fit, never cut: a cut would drop
	// the end of the lines.
	if !ed.fits(start, end, out) {
		return
	}
	ed.programEdit = true // checked here: replace must not cut out
	if !ed.replace(start, end, out, kindNone) {
		return
	}
	ed.anchor, ed.caret = start, start+len(out)
	if n := len(ed.undo); n > 0 {
		ed.undo[n-1].after = [2]int{ed.caret, ed.anchor}
	}
}

// holdPreedit returns the preedit the editor shows and remembers it as
// held, for Root.endComposition. The preedit stays on screen. With no
// preedit shown it keeps the held one: a TextField clears its preedit
// when it loses the focus, so a second focus loss in the same event
// must not forget the commit still queued from the first (#62 review
// 6157 S1).
func (ed *editor) holdPreedit() string {
	if ed.preedit != "" {
		ed.held = ed.preedit
	}
	return ed.preedit
}

// heldIs reports whether pre is still the held preedit, and forgets it
// if so. It is false once the text was replaced (SetText: a List row
// bound to another row, a form cleared) or the user typed since the
// composition ended: the field no longer shows that composition, so
// committing it would insert text the user does not see there.
func (ed *editor) heldIs(pre string) bool {
	if pre == "" || ed.held != pre {
		return false
	}
	ed.held = ""
	return true
}
