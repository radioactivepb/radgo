package widget

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radlib/text/diff"
	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DiffMaxLineBytes is the most bytes of one line a DiffView shows; the
// rest of a longer line (minified code, a data URL) is cut and an
// ellipsis shown in its place. Selected lines still carry their whole
// text.
const DiffMaxLineBytes = 4096

// diffMaxWordLine is the longest pair of lines whose changed words a
// DiffView highlights; longer replaced lines are highlighted whole.
const diffMaxWordLine = 2000

// diffWordWork is the diff.Options.MaxWork of the word diff of one pair
// of replaced lines. A pair that needs more is highlighted whole. Word
// diffs run only for lines being painted, so a frame does at most this
// much per pair in view.
const diffWordWork = 50_000

// DiffLine is one line of a DiffView: a line of a hunk with its line
// numbers.
type DiffLine struct {
	// Hunk is the index of the hunk the line belongs to, in
	// FilePatch().Hunks, and Index its index in that hunk's Lines.
	Hunk, Index int
	// Op is diff.Equal for an unchanged (context) line, diff.Delete for
	// a removed one and diff.Insert for an added one.
	Op diff.Op
	// OldLine and NewLine are the 1-based line numbers in the old and
	// the new text; zero on the side the line is not on.
	OldLine, NewLine int
	// Text is the line with its line end, as in diff.Line.
	Text string
}

// DiffAction is a command a DiffView offers on lines, such as Stage,
// Revert or Take Left; see DiffView.HunkActions and LineActions.
type DiffAction struct {
	// Label is the button's or menu item's text.
	Label string
	// Run is called with the lines the command is for, in order:
	// a hunk's changed lines for a hunk action, the selected lines for
	// a line action. Each DiffLine says which hunk it is in.
	Run func(lines []DiffLine)
}

// DiffView shows the differences between two versions of a text:
// a unified view (removed lines over the lines that replaced them, as
// diff -u prints them) or, with SetSideBySide, the old text on the left
// and the new on the right, scrolling together. It is read-only. Lines
// carry their numbers in both versions, removed and added lines are
// tinted, the changed words inside a replaced line are tinted more
// strongly, and the vertical scroll bar's track marks where the changes
// are in the whole diff.
//
// Give it two texts with SetTexts (radlib-go's text/diff compares them)
// or a patch with SetPatch (one diff.FilePatch, as diff.Parse reads it
// from git diff). Each hunk starts with a header row ("@@ -12,7 +12,8
// @@"); the unchanged lines between hunks are not shown. Ask for more
// context, or for the whole file as one hunk, with
// diff.UnifiedOptions.Context.
//
// SetStylers colours the two versions, usually with two widget/syntax
// Highlighters, as a CodeEditor's styler does: the old version's styler
// styles removed lines, the new one's the rest.
//
// NextChange and PrevChange (Alt+Down and Alt+Up, or F7 and Shift+F7)
// step through the changes, a change being a run of removed and added
// lines, and scroll each into view. A screen reader is told the step's
// number and the lines of the change.
//
// Apps act on the diff through HunkActions, shown as buttons on each
// hunk's header row and in the context menu, and LineActions, in the
// context menu, for the lines the user selected: a click selects a
// changed line (in side-by-side view the side clicked), Shift+click
// extends the selection and Ctrl+click (Command on macOS) adds or
// removes a line. A git client stages a hunk or the selected lines;
// a merge view takes the left or the right side. With no line selected,
// line actions get the lines of the current change (NextChange), so
// they can be run from the keyboard with the Menu key.
//
// Code is laid out left to right in the theme's monospace font, whatever
// the layout direction. A line longer than DiffMaxLineBytes is cut.
// The changed words of a replaced line are found when it is first
// painted, within a fixed amount of work per line; a pair of lines that
// needs more is tinted whole.
// Lines do not wrap; long lines scroll sideways, both sides of a
// side-by-side view together.
//
// Not supported yet: a three-way merge view, expanding the unchanged
// lines between hunks, and word wrap.
//
// Use a DiffView from the UI goroutine. Make one with NewDiffView; the
// zero DiffView is not usable.
type DiffView struct {
	Base
	// TabWidth is the distance between tab stops, in columns. Zero
	// means DefaultCodeTabWidth.
	TabWidth int
	// HunkActions are shown as buttons on each hunk's header row and
	// in the context menu; Run gets the hunk's changed lines.
	HunkActions []DiffAction
	// LineActions are shown in the context menu; Run gets the selected
	// lines, or the current change's lines when none is selected.
	LineActions []DiffAction
	// OnSelect is called when the user changes the line selection
	// (click, Shift+click, Ctrl+click, the context menu's right click).
	// SetTexts, SetPatch and ClearSelection do not call it.
	OnSelect func()
	// OnScroll, if set, is called after the view scrolls.
	OnScroll func(gfx.Point)

	s     scrollState
	fp    *diff.FilePatch
	hunks []diffHunk
	side  bool

	oldText, newText string // the texts the stylers are told
	oldSty, newSty   TextStyler

	rows    []diffRow   // the rows of the current layout
	changes []diffRange // runs of changed rows
	cur     int         // current change, or -1
	maxCols int         // widest shown line, in columns
	// revealDue is one more than a change to scroll to once there is a
	// layout to do it in, or 0.
	revealDue int
	// rowH and rowPad are the line height and padding the offset was
	// last laid out with: a font change keeps the same row at the top.
	rowH, rowPad float64

	sel    map[diffKey]bool
	anchor diffKey
	hasAnc bool

	menuHunk int // the hunk a right click was on, or -1

	btnPress  [2]int // header row and button pressed, or -1
	btnHover  [2]int
	cache     map[diffKey]*codeRow
	cacheFace *text.Face
	cacheTab  int
	digits    [10]*text.Layout
	idleStop  func()
	idleOn    *Root // whose timer idleStop stops
	lazyShown bool
	// base[h] is the accessibility key of hunk h's header; its lines
	// follow it.
	base []int
}

type diffHunk struct {
	header string
	lines  []diffShown
}

// diffShown is a line of a hunk as shown.
type diffShown struct {
	op           diff.Op
	oldNo, newNo int
	// oldIdx and newIdx are the line's 0-based index in oldText and
	// newText, the texts the stylers are told, or -1 for none.
	oldIdx, newIdx int
	text           string // the line as given, with its line end
	shown          string // without the line end, cut to DiffMaxLineBytes
	words          [][2]int
	wholeChange    bool // a replaced line with no words in common: tint it all
	pair           int  // the index of the line it replaced or was replaced by, or -1
	wordsDone      bool // words and wholeChange are known (lineWords)
}

// diffKey names a line: its hunk and index there.
type diffKey struct{ h, i int }

// diffRow is one row: a hunk header (a, b < 0, header set) or a line,
// in unified view a, in side-by-side view a on the left and b on the
// right (-1 for an empty side).
type diffRow struct {
	hunk   int
	header bool
	a, b   int
}

type diffRange struct{ first, last int } // rows, last included

// NewDiffView returns an empty DiffView in unified view.
func NewDiffView() *DiffView {
	d := &DiffView{cur: -1, menuHunk: -1, sel: map[diffKey]bool{}}
	d.btnPress = [2]int{-1, -1}
	d.btnHover = [2]int{-1, -1}
	d.s.owner = &d.Base
	d.s.v, d.s.h = true, true
	d.s.onScroll = func() {
		if d.OnScroll != nil {
			d.OnScroll(d.s.off)
		}
	}
	d.SetDirection(DirLTR) // code is laid out left to right
	d.ContextMenu = d.Menu
	d.SetFocusable(true)
	d.SetClip(true)
	return d
}

// SetTexts compares oldText with newText (diff.Unified with opt; nil
// means three lines of context) and shows the result. Names, stamps and
// git options in opt only change FilePatch's header. It returns the
// error of diff.Unified, a *diff.LimitError for inputs over
// opt.MaxElements lines, and then leaves the view as it was. The
// selection is cleared and the view scrolls to the top.
func (d *DiffView) SetTexts(oldText, newText string, opt *diff.UnifiedOptions) error {
	fp, err := diff.Unified("a", "b", []byte(oldText), []byte(newText), opt)
	if err != nil {
		return err
	}
	d.set(fp, oldText, newText, false)
	return nil
}

// SetPatch shows the hunks of fp, a patch of one file such as an entry
// of diff.Parse's Patch.Files; nil shows nothing. The view keeps fp and
// does not modify it; do not change it while it is shown. The stylers
// are given each version rebuilt from the hunks' lines only, with one
// blank line where the patch leaves lines out (before a hunk that does
// not follow on from the previous one), so the texts are no longer than
// the patch. The selection is cleared and the view scrolls to the top.
func (d *DiffView) SetPatch(fp *diff.FilePatch) {
	d.set(fp, "", "", true)
}

// lineBody returns line without its line end.
func lineBody(s string) string {
	s = strings.TrimSuffix(s, "\n")
	return strings.TrimSuffix(s, "\r")
}

// set shows fp. With patch false oldText and newText are the whole
// texts fp was made from, and a line's index in them is its number
// minus one. With patch true they are rebuilt from fp's hunk lines
// (see SetPatch) and each line keeps its index in the rebuilt text, so
// the texts stay as small as the patch whatever its line numbers.
func (d *DiffView) set(fp *diff.FilePatch, oldText, newText string, patch bool) {
	d.fp = fp
	d.hunks = nil
	d.base = d.base[:0]
	d.maxCols = 0
	tw := d.tabWidth()
	var o, n strings.Builder
	oi, ni := 0, 0       // patch: lines written to o and n
	oNext, nNext := 1, 1 // patch: the line number that follows on
	if fp != nil {
		for hi, h := range fp.Hunks {
			dh := diffHunk{header: hunkHeader(h)}
			for _, l := range h.Numbered() {
				sh := diffShown{op: l.Op, oldNo: l.OldLine, newNo: l.NewLine, text: l.Text, shown: shownLine(l.Text), pair: -1, oldIdx: -1, newIdx: -1}
				switch {
				case !patch:
					sh.oldIdx, sh.newIdx = l.OldLine-1, l.NewLine-1
				default:
					if l.OldLine > 0 {
						if l.OldLine != oNext {
							o.WriteByte('\n') // lines left out
							oi++
						}
						o.WriteString(lineBody(l.Text))
						o.WriteByte('\n')
						sh.oldIdx, oNext = oi, l.OldLine+1
						oi++
					}
					if l.NewLine > 0 {
						if l.NewLine != nNext {
							n.WriteByte('\n')
							ni++
						}
						n.WriteString(lineBody(l.Text))
						n.WriteByte('\n')
						sh.newIdx, nNext = ni, l.NewLine+1
						ni++
					}
				}
				dh.lines = append(dh.lines, sh)
				d.maxCols = max(d.maxCols, columns(sh.shown, tw))
			}
			key := 0
			if hi > 0 {
				key = d.base[hi-1] + 1 + len(d.hunks[hi-1].lines)
			}
			d.base = append(d.base, key)
			d.hunks = append(d.hunks, dh)
			d.pairLines(hi)
		}
	}
	if patch {
		oldText, newText = o.String(), n.String()
	}
	d.oldText, d.newText = oldText, newText
	if d.oldSty != nil {
		resetText(d.oldSty, oldText)
	}
	if d.newSty != nil {
		resetText(d.newSty, newText)
	}
	clear(d.sel)
	d.hasAnc = false
	d.menuHunk = -1
	d.btnPress = [2]int{-1, -1}
	d.cache = nil
	d.buildRows()
	d.cur, d.revealDue = -1, 0
	d.s.off, d.s.target = gfx.Point{}, gfx.Point{}
	d.accessChanged()
	d.Relayout()
	d.Invalidate()
}

// hunkHeader returns h's "@@ -a,b +c,d @@ section" line.
func hunkHeader(h *diff.Hunk) string {
	rng := func(start, n int) string {
		if n == 1 {
			return strconv.Itoa(start)
		}
		return strconv.Itoa(start) + "," + strconv.Itoa(n)
	}
	s := "@@ -" + rng(h.OldStart, h.OldLines) + " +" + rng(h.NewStart, h.NewLines) + " @@"
	if h.Section != "" {
		s += " " + shownLine(h.Section)
	}
	return s
}

// shownLine returns the part of a line that is shown: without its line
// end ("\n" or "\r\n") and cut to DiffMaxLineBytes at a character
// boundary.
func shownLine(s string) string {
	s = lineBody(s)
	if len(s) > DiffMaxLineBytes {
		k := DiffMaxLineBytes
		for k > 0 && !utf8.RuneStart(s[k]) {
			k--
		}
		return s[:k] + "…"
	}
	return s
}

// pairLines pairs the removed and added lines of each run of changes
// in hunk hi, as diff.Hunk.SideBySide does; lineWords finds the changed
// words of a pair when one of its lines is first painted.
func (d *DiffView) pairLines(hi int) {
	ls := d.hunks[hi].lines
	for i := 0; i < len(ls); {
		if ls[i].op == diff.Equal {
			i++
			continue
		}
		var del, ins []int
		for ; i < len(ls) && ls[i].op != diff.Equal; i++ {
			if ls[i].op == diff.Delete {
				del = append(del, i)
			} else {
				ins = append(ins, i)
			}
		}
		for k := 0; k < min(len(del), len(ins)); k++ {
			ls[del[k]].pair, ls[ins[k]].pair = ins[k], del[k]
		}
	}
}

// lineWords returns line k with its changed words found: the word diff
// of its pair runs the first time either line is asked for, with
// diffWordWork as its budget.
func (d *DiffView) lineWords(k diffKey) *diffShown {
	ls := d.hunks[k.h].lines
	l := &ls[k.i]
	if l.wordsDone || l.pair < 0 {
		return l
	}
	a, b := l, &ls[l.pair]
	if a.op != diff.Delete {
		a, b = b, a
	}
	a.wordsDone, b.wordsDone = true, true
	if len(a.shown) > diffMaxWordLine || len(b.shown) > diffMaxWordLine {
		return l
	}
	sc, err := diff.Text([]byte(a.shown), []byte(b.shown), diff.Words, &diff.Options{MaxWork: diffWordWork})
	if err != nil {
		return l
	}
	same := false
	var aw, bw [][2]int
	for _, e := range sc.Edits {
		switch e.Op {
		case diff.Equal:
			same = same || strings.TrimSpace(a.shown[e.AStart:e.AEnd]) != ""
		case diff.Delete:
			aw = append(aw, [2]int{e.AStart, e.AEnd})
		case diff.Insert:
			bw = append(bw, [2]int{e.BStart, e.BEnd})
		}
	}
	if !same || !sc.Minimal {
		// Nothing but white space in common (the words would cover the
		// line anyway), or the budget ran out and the words found are
		// not the changed ones: tint the lines whole.
		a.wholeChange, b.wholeChange = true, true
		return l
	}
	a.words, b.words = aw, bw
	return l
}

// buildRows lays the hunks out as rows for the current view and finds
// the changes.
func (d *DiffView) buildRows() {
	d.rows = d.rows[:0]
	d.changes = d.changes[:0]
	for hi, h := range d.hunks {
		d.rows = append(d.rows, diffRow{hunk: hi, header: true, a: -1, b: -1})
		ls := h.lines
		for i := 0; i < len(ls); {
			if ls[i].op == diff.Equal {
				d.rows = append(d.rows, diffRow{hunk: hi, a: i, b: i})
				i++
				continue
			}
			first := len(d.rows)
			if !d.side {
				for ; i < len(ls) && ls[i].op != diff.Equal; i++ {
					d.rows = append(d.rows, diffRow{hunk: hi, a: i, b: -1})
				}
			} else {
				var del, ins []int
				for ; i < len(ls) && ls[i].op != diff.Equal; i++ {
					if ls[i].op == diff.Delete {
						del = append(del, i)
					} else {
						ins = append(ins, i)
					}
				}
				for k := 0; k < max(len(del), len(ins)); k++ {
					r := diffRow{hunk: hi, a: -1, b: -1}
					if k < len(del) {
						r.a = del[k]
					}
					if k < len(ins) {
						r.b = ins[k]
					}
					d.rows = append(d.rows, r)
				}
			}
			d.changes = append(d.changes, diffRange{first, len(d.rows) - 1})
		}
	}
}

// FilePatch returns the diff shown: the one given to SetPatch, or the
// one SetTexts computed (named "a" and "b"). It is nil before either is
// called. Do not modify it.
func (d *DiffView) FilePatch() *diff.FilePatch { return d.fp }

// SetSideBySide switches between the unified view (false, the default)
// and the side-by-side view, keeping the selection and the current
// change.
func (d *DiffView) SetSideBySide(on bool) {
	if on == d.side {
		return
	}
	var curKey diffKey
	hasCur := d.cur >= 0 && d.cur < len(d.changes)
	if hasCur {
		curKey = d.rowKey(d.changes[d.cur].first)
	}
	top := -1
	if d.Theme() != nil {
		top = d.rowAtY(0)
	}
	var topKey diffKey
	var into float64 // how far the view's top is into that row
	if top >= 0 {
		topKey = d.rowKey(top)
		into = d.s.off.Y - (d.pad() + float64(top)*d.lineH())
	}
	d.side = on
	d.buildRows()
	d.cur = -1
	if hasCur {
		d.cur = d.changeOf(curKey)
	}
	d.Relayout()
	d.Invalidate()
	d.accessChanged()
	if top >= 0 && d.Theme() != nil {
		// Keep the line at the top of the view there: the row that
		// holds it, on either side.
		for i := range d.rows {
			if d.rowHas(i, topKey) {
				d.scrollRange()
				d.s.setOffset(gfx.Point{X: d.s.off.X, Y: d.pad() + float64(i)*d.lineH() + into})
				break
			}
		}
	}
}

// SideBySide reports whether the view shows the two versions side by
// side.
func (d *DiffView) SideBySide() bool { return d.side }

// rowKey returns a key for row i that names the same place in either
// view: its first line, or the hunk with index -1 for a header.
func (d *DiffView) rowKey(i int) diffKey {
	r := d.rows[i]
	switch {
	case r.header:
		return diffKey{r.hunk, -1}
	case r.a >= 0:
		return diffKey{r.hunk, r.a}
	default:
		return diffKey{r.hunk, r.b}
	}
}

// rowHas reports whether row i holds line k, on either side, or is the
// header k names (k.i < 0).
func (d *DiffView) rowHas(i int, k diffKey) bool {
	r := d.rows[i]
	if r.hunk != k.h || r.header != (k.i < 0) {
		return false
	}
	return r.header || r.a == k.i || r.b == k.i
}

// changeOf returns the change that holds line k, or -1.
func (d *DiffView) changeOf(k diffKey) int {
	for c, ch := range d.changes {
		for i := ch.first; i <= ch.last; i++ {
			r := d.rows[i]
			if r.hunk == k.h && (r.a == k.i || r.b == k.i) {
				return c
			}
		}
	}
	return -1
}

// SetStylers sets the stylers that colour the old and the new version,
// usually widget/syntax Highlighters for the file's language; nil
// leaves that version plain. Each is told its version's text at once
// (with ResetText if it is a TextResetter) and again on SetTexts and
// SetPatch. One styler must not be given to both sides or to another
// widget at the same time, as it keeps one text.
func (d *DiffView) SetStylers(oldStyler, newStyler TextStyler) {
	d.oldSty, d.newSty = oldStyler, newStyler
	if oldStyler != nil {
		resetText(oldStyler, d.oldText)
	}
	if newStyler != nil {
		resetText(newStyler, d.newText)
	}
	d.Restyle()
}

// Restyle lays the lines out again with fresh styles, for when the
// stylers' styles changed without a new text (their theme changed).
func (d *DiffView) Restyle() {
	d.cache = nil
	d.Invalidate()
}

// ThemeChanged drops layouts made with the old theme (ThemeChanger).
func (d *DiffView) ThemeChanged() {
	d.cache = nil
	d.digits = [10]*text.Layout{}
}

// ChangeCount returns the number of changes: runs of removed and added
// lines.
func (d *DiffView) ChangeCount() int { return len(d.changes) }

// CurrentChange returns the change NextChange, PrevChange or
// SetCurrentChange last went to, counted from 0, or -1.
func (d *DiffView) CurrentChange() int { return d.cur }

// SetCurrentChange makes change i current and scrolls it into view; an
// i outside the changes makes none current.
func (d *DiffView) SetCurrentChange(i int) {
	d.menuHunk = -1 // the menu follows the new current change
	if i < 0 || i >= len(d.changes) {
		d.cur, d.revealDue = -1, 0
		d.Invalidate()
		return
	}
	d.cur = i
	d.revealChange(i)
	d.Invalidate()
	d.accessChanged()
}

// NextChange goes to the change after the current one, or after the
// top of the view when none is current or the current one is out of
// view, and scrolls it into view. It reports false, and does nothing,
// when there is no such change.
func (d *DiffView) NextChange() bool {
	d.menuHunk = -1
	i := d.stepChange(1)
	if i < 0 {
		return false
	}
	d.SetCurrentChange(i)
	d.announceChange()
	return true
}

// PrevChange goes to the change before the current one, as NextChange
// goes forward.
func (d *DiffView) PrevChange() bool {
	d.menuHunk = -1
	i := d.stepChange(-1)
	if i < 0 {
		return false
	}
	d.SetCurrentChange(i)
	d.announceChange()
	return true
}

// diffSpoken is how many lines of a change a screen reader is told.
const diffSpoken = 4

// announceChange has a screen reader say which change a step went to:
// its number and the lines it removes and adds. The accessibility tree
// has only the lines, none of them marked as current.
func (d *DiffView) announceChange() {
	r := d.root
	if r == nil || r.acc == nil || d.cur < 0 {
		return
	}
	str := stringsOf(d)
	ch := d.changes[d.cur]
	var removed, added []string
	// A change may be a whole new file: only as many as are said, and one.
	for i := ch.first; i <= ch.last && len(removed) <= diffSpoken; i++ {
		row := d.rows[i]
		for _, k := range [2]int{row.a, row.b} {
			if k < 0 {
				continue
			}
			switch l := d.hunks[row.hunk].lines[k]; l.op {
			case diff.Delete:
				removed = append(removed, str.LineRemoved+": "+l.shown)
			case diff.Insert:
				if len(added) > diffSpoken {
					break
				}
				added = append(added, str.LineAdded+": "+l.shown)
			}
			if row.a == row.b {
				break
			}
		}
	}
	said := []string{formatString(d, func(s *Strings) string { return s.FindPosition },
		message.Args{"current": d.cur + 1, "total": len(d.changes), "more": ""})}
	lines := append(removed, added...)
	said = append(said, lines[:min(len(lines), diffSpoken)]...)
	if len(lines) > diffSpoken {
		said = append(said, "…")
	}
	r.Announce(oneLine(strings.Join(said, ". ")), a11y.Polite)
}

func (d *DiffView) stepChange(dir int) int {
	if len(d.changes) == 0 {
		return -1
	}
	if d.cur >= 0 && d.changeShown(d.cur) {
		if i := d.cur + dir; i >= 0 && i < len(d.changes) {
			return i
		}
		return -1
	}
	// From the view: the first change below its top, or the last above.
	top := 0
	if d.Theme() != nil {
		top = max(0, d.rowAtY(0))
	}
	if dir > 0 {
		for i, c := range d.changes {
			if c.first >= top {
				return i
			}
		}
		return -1
	}
	for i := len(d.changes) - 1; i >= 0; i-- {
		if d.changes[i].first < top {
			return i
		}
	}
	return -1
}

// changeShown reports whether some row of change i is in view.
func (d *DiffView) changeShown(i int) bool {
	if d.Theme() == nil || d.rect.Empty() {
		return true
	}
	c := d.changes[i]
	return c.last >= d.rowAtY(0) && c.first <= d.rowAtY(d.rect.H-1)
}

// revealChange scrolls change i into view: when it is not wholly in
// view already, a third of the way down, or at the top when it is too
// tall for that.
func (d *DiffView) revealChange(i int) {
	if d.Theme() == nil || d.rect.Empty() {
		d.revealDue = i + 1 // at the first layout
		return
	}
	d.revealDue = 0
	d.scrollRange() // the texts may be new since the last layout
	c := d.changes[i]
	lh := d.lineH()
	top := d.pad() + float64(c.first)*lh
	h := float64(c.last-c.first+1) * lh
	if top >= d.s.off.Y && top+h <= d.s.off.Y+d.rect.H {
		return
	}
	y := top - d.rect.H/3
	if h > d.rect.H*2/3 {
		y = top - lh
	}
	if d.s.stopAnim != nil {
		d.s.stopAnim()
		d.s.stopAnim = nil
	}
	d.s.setOffset(gfx.Point{X: d.s.off.X, Y: y})
	d.s.target = d.s.off
}

// SelectedLines returns the selected lines in order.
func (d *DiffView) SelectedLines() []DiffLine {
	keys := sortedDiffKeys(d.sel)
	out := make([]DiffLine, len(keys))
	for n, k := range keys {
		out[n] = d.line(k)
	}
	return out
}

// ClearSelection unselects every line, without calling OnSelect.
func (d *DiffView) ClearSelection() {
	if len(d.sel) > 0 {
		clear(d.sel)
		d.Invalidate()
		d.accessChanged()
	}
	d.hasAnc = false
}

// SelectLines selects the changed lines among lines (matched by Hunk
// and Index), and only those, without calling OnSelect. Unchanged lines
// and lines not in the diff are ignored.
func (d *DiffView) SelectLines(lines []DiffLine) {
	clear(d.sel)
	for _, l := range lines {
		if d.changed(diffKey{l.Hunk, l.Index}) {
			d.sel[diffKey{l.Hunk, l.Index}] = true
		}
	}
	d.hasAnc = false
	d.Invalidate()
	d.accessChanged()
}

// changed reports whether k names a removed or added line.
func (d *DiffView) changed(k diffKey) bool {
	return k.h >= 0 && k.h < len(d.hunks) && k.i >= 0 && k.i < len(d.hunks[k.h].lines) &&
		d.hunks[k.h].lines[k.i].op != diff.Equal
}

func (d *DiffView) line(k diffKey) DiffLine {
	l := d.hunks[k.h].lines[k.i]
	return DiffLine{Hunk: k.h, Index: k.i, Op: l.op, OldLine: l.oldNo, NewLine: l.newNo, Text: l.text}
}

// hunkLines returns the changed lines of hunk h.
func (d *DiffView) hunkLines(h int) []DiffLine {
	var out []DiffLine
	for i, l := range d.hunks[h].lines {
		if l.op != diff.Equal {
			out = append(out, d.line(diffKey{h, i}))
		}
	}
	return out
}

// changeLines returns the changed lines of change c, in line order.
func (d *DiffView) changeLines(c int) []DiffLine {
	ch := d.changes[c]
	var keys []diffKey
	for i := ch.first; i <= ch.last; i++ {
		r := d.rows[i]
		for _, x := range [2]int{r.a, r.b} {
			if x >= 0 {
				keys = append(keys, diffKey{r.hunk, x})
			}
		}
	}
	slices.SortFunc(keys, func(a, b diffKey) int { return a.i - b.i })
	out := make([]DiffLine, len(keys))
	for n, k := range keys {
		out[n] = d.line(k)
	}
	return out
}

// actionLines returns the lines a line action runs on: the selection,
// else the current change's lines.
func (d *DiffView) actionLines() []DiffLine {
	if len(d.sel) > 0 {
		return d.SelectedLines()
	}
	if d.cur >= 0 && d.cur < len(d.changes) {
		return d.changeLines(d.cur)
	}
	return nil
}

// Menu returns the context menu: the LineActions, then the HunkActions
// for the hunk last right-clicked (or the current change's), then Copy
// for the selected lines. NewDiffView makes it the ContextMenu.
func (d *DiffView) Menu() []*MenuItem {
	var items []*MenuItem
	lines := d.actionLines()
	for _, a := range d.LineActions {
		run := a.Run
		items = append(items, &MenuItem{Label: a.Label, Disabled: len(lines) == 0 || run == nil, Action: func() { run(lines) }})
	}
	h := d.menuHunk
	if h < 0 && d.cur >= 0 && d.cur < len(d.changes) {
		h = d.rows[d.changes[d.cur].first].hunk
	}
	if h >= 0 && h < len(d.hunks) && len(d.HunkActions) > 0 {
		if len(items) > 0 {
			items = append(items, &MenuItem{Separator: true})
		}
		hl := d.hunkLines(h)
		for _, a := range d.HunkActions {
			run := a.Run
			items = append(items, &MenuItem{Label: a.Label, Disabled: run == nil, Action: func() { run(hl) }})
		}
	}
	if len(items) > 0 {
		items = append(items, &MenuItem{Separator: true})
	}
	items = append(items, &MenuItem{Label: stringsOf(d).Copy, Shortcut: "Primary+C", Disabled: len(d.sel) == 0, Action: d.Copy})
	return items
}

// Copy puts the selected lines' text on the clipboard.
func (d *DiffView) Copy() {
	if d.root == nil || len(d.sel) == 0 {
		return
	}
	var b strings.Builder
	for _, l := range d.SelectedLines() {
		b.WriteString(l.Text)
		if !strings.HasSuffix(l.Text, "\n") {
			b.WriteByte('\n')
		}
	}
	d.root.SetClipboard(b.String())
}

// --- geometry ---

func (d *DiffView) tabWidth() int {
	if d.TabWidth > 0 {
		return d.TabWidth
	}
	return DefaultCodeTabWidth
}

func (d *DiffView) face() *text.Face { return d.Theme().Face(Mono, 0) }
func (d *DiffView) lineH() float64   { return math.Ceil(d.face().Metrics().LineHeight()) }
func (d *DiffView) cellW() float64   { return d.face().Advance("0") }
func (d *DiffView) pad() float64     { return d.Theme().Padding * 0.5 }

// numW is the width of one line-number column.
func (d *DiffView) numW() float64 {
	n := 0
	if k := len(d.hunks); k > 0 {
		if h := d.fp.Hunks[k-1]; h != nil {
			n = max(h.OldStart+h.OldLines, h.NewStart+h.NewLines)
		}
	}
	return math.Ceil(float64(max(3, len(strconv.Itoa(n)))+1) * d.cellW())
}

// paneW is the width of one pane: the whole view unified, half side by
// side.
func (d *DiffView) paneW() float64 {
	if d.side {
		return math.Floor(d.rect.W / 2)
	}
	return d.rect.W
}

// gutterW is the width of a pane's gutter: two number columns unified,
// one side by side, and the column of + and - signs.
func (d *DiffView) gutterW() float64 {
	n := 2.0
	if d.side {
		n = 1
	}
	return n*d.numW() + 2*d.cellW()
}

// textLeft is where text starts in a pane, before scrolling.
func (d *DiffView) textLeft() float64 { return d.gutterW() + math.Ceil(d.cellW()*0.5) }

// rowY returns the top of row i in the view's coordinates.
func (d *DiffView) rowY(i int) float64 { return d.pad() + float64(i)*d.lineH() - d.s.off.Y }

// rowAtY returns the row at height y, clamped to the rows, or -1 when
// there are none.
func (d *DiffView) rowAtY(y float64) int {
	if len(d.rows) == 0 {
		return -1
	}
	i := int(math.Floor((y + d.s.off.Y - d.pad()) / d.lineH()))
	return max(0, min(i, len(d.rows)-1))
}

// Measure returns the size the DiffView wants within c (Widget).
func (d *DiffView) Measure(c Constraints) Size {
	return c.Clamp(Size{max(c.MinW, 400), 20*d.lineH() + 2*d.pad()})
}

// Arrange updates the scroll range (Widget).
func (d *DiffView) Arrange() {
	d.scrollRange()
	if i := d.revealDue - 1; i >= 0 && i < len(d.changes) && !d.rect.Empty() {
		d.revealChange(i)
	}
}

func (d *DiffView) scrollRange() {
	if d.Theme() == nil {
		return
	}
	cw := d.cellW()
	d.s.view = Size{W: max(0, d.paneW()-d.textLeft()), H: d.rect.H}
	d.s.content = Size{
		W: float64(d.maxCols+2)*cw + barWide,
		H: float64(len(d.rows))*d.lineH() + 2*d.pad() + barWide,
	}
	lh, pad := d.lineH(), d.pad()
	if y := d.s.off.Y; y > 0 && d.rowH > 0 && d.rowH != lh {
		d.s.jump(gfx.Point{X: d.s.off.X, Y: pad + (y-d.rowPad)*lh/d.rowH})
	}
	d.rowH, d.rowPad = lh, pad
	d.s.clampNow()
}

// Overflows reports that the DiffView draws outside its rectangle (its
// focus ring) (Overflower).
func (d *DiffView) Overflows() bool { return true }

// Intercepts lets the scroll bars take the pointer (Interceptor).
func (d *DiffView) Intercepts(p gfx.Point) bool { return d.s.barAt(p) != 0 || d.s.dragBar != 0 }

// Cursor returns the pointer shape (Cursorer).
func (d *DiffView) Cursor() window.Cursor { return window.CursorDefault }

// --- painting ---

func (d *DiffView) digit(k byte) *text.Layout {
	if d.digits[k] == nil {
		d.digits[k] = d.face().Layout(string('0'+rune(k)), text.Options{Align: text.AlignLeft})
	}
	return d.digits[k]
}

// row returns line k of side new (or old) laid out, from the cache.
func (d *DiffView) lineRow(k diffKey) *codeRow {
	f := d.face()
	if f != d.cacheFace || d.tabWidth() != d.cacheTab {
		d.cache, d.cacheFace, d.cacheTab = nil, f, d.tabWidth()
	}
	if r := d.cache[k]; r != nil {
		return r
	}
	l := d.hunks[k.h].lines[k.i]
	var sty TextStyler
	ln := l.newIdx
	if l.op == diff.Delete {
		sty, ln = d.oldSty, l.oldIdx
	} else {
		sty = d.newSty
	}
	var styles []TextStyle
	lazy := false
	if sty != nil && ln >= 0 {
		if ls, ok := sty.(LazyStyler); ok && ln >= ls.StyledLines()+lazyLookahead {
			lazy = true
		} else {
			// The styler's own text has the whole line; the shown part
			// is a prefix of it.
			styles = sty.StyleLine(ln, lineBody(l.text))
		}
	}
	disp, tabs := codeExpandTabs(l.shown, d.tabWidth())
	if len(styles) > 0 {
		styles = mapStyles(styles, tabs)
	}
	r := &codeRow{tabs: tabs, lazy: lazy}
	o := text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight}
	if len(styles) > 0 {
		spans, marks := styledSpans(disp, styles, f, func(bool, bool) *text.Face { return f })
		r.rich = text.LayoutRich(spans, o)
		r.lay, r.marks = r.rich.Layout, marks
	} else {
		r.lay = f.Layout(disp, o)
	}
	if lazy {
		d.lazyShown = true
		return r
	}
	if d.cache == nil {
		d.cache = map[diffKey]*codeRow{}
	}
	d.cache[k] = r
	return r
}

// colours returns the background of a line of kind op, its words' and
// its gutter's.
func diffColors(t *Theme, op diff.Op) (bg, word, gutter gfx.Color) {
	switch op {
	case diff.Delete:
		return Mix(t.Field, t.Danger, 0.13), Mix(t.Field, t.Danger, 0.32), Mix(t.Field, t.Danger, 0.22)
	case diff.Insert:
		return Mix(t.Field, t.Success, 0.13), Mix(t.Field, t.Success, 0.32), Mix(t.Field, t.Success, 0.22)
	}
	return t.Field, t.Field, Mix(t.Field, t.Window, 0.5)
}

// Paint draws the DiffView (Widget).
func (d *DiffView) Paint(p *Painter) {
	t := p.Theme
	d.scrollRange()
	r := d.Bounds()
	focused := d.focused && d.root != nil && d.root.WindowFocused()
	border := t.BorderStrong
	if focused {
		border = t.Accent
	}
	p.FillRound(r, t.Radius, t.Field)
	p.Save()
	p.Clip(r.Inset(1))
	d.lazyShown = false
	if len(d.rows) > 0 {
		first, last := d.rowAtY(0), d.rowAtY(r.H)
		pw := d.paneW()
		for i := first; i <= last; i++ {
			d.paintRow(p, i, pw)
		}
		if d.side {
			p.Fill(gfx.Rect{X: pw - 1, Y: 0, W: 1, H: r.H}, t.Border)
		}
	}
	d.paintMap(p)
	p.Restore()
	p.StrokeRound(r, t.Radius, t.BorderWidth, border)
	if focused {
		p.StrokeRound(r, t.Radius, t.FocusWidth, t.Accent.WithAlpha(110))
	}
	d.s.paintBars(p)
	d.trimCache()
	if d.lazyShown {
		d.styleLater()
	}
}

func (d *DiffView) paintRow(p *Painter, i int, pw float64) {
	t := p.Theme
	row := d.rows[i]
	y, lh := d.rowY(i), d.lineH()
	if row.header {
		p.Fill(gfx.Rect{X: 0, Y: y, W: d.rect.W, H: lh}, Mix(t.Field, t.Accent, 0.09))
		f := d.face()
		h := d.hunks[row.hunk].header
		lay := f.Layout(h, text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight})
		btns := d.buttons(i)
		p.Save()
		right := d.rect.W
		if len(btns) > 0 {
			right = btns[len(btns)-1].X - 4
		}
		p.Clip(gfx.Rect{X: 0, Y: y, W: max(0, right), H: lh})
		p.DrawLayout(lay, d.cellW(), y+(lh-lay.Height)/2, t.TextMuted)
		p.Restore()
		bf := t.Font(TypeSmall)
		for k, b := range btns {
			bg := t.Control
			if d.btnPress == [2]int{i, k} {
				bg = t.ControlPress
			} else if d.btnHover == [2]int{i, k} {
				bg = t.ControlHover
			}
			p.FillRound(b, t.Radius*0.6, bg)
			p.StrokeRound(b, t.Radius*0.6, 1, t.Border)
			bl := bf.Layout(d.HunkActions[k].Label, text.Options{Align: text.AlignLeft})
			p.DrawLayout(bl, b.X+(b.W-bl.Width)/2, b.Y+(b.H-bl.Height)/2, t.Text)
		}
		return
	}
	if !d.side {
		d.paintLine(p, row.hunk, row.a, 0, pw, y, true)
		return
	}
	d.paintLine(p, row.hunk, row.a, 0, pw, y, false)
	d.paintLine(p, row.hunk, row.b, pw, d.rect.W-pw, y, false)
}

// paintLine draws line li of hunk h (or an empty side, li < 0) in the
// pane from x0, w wide, at y. both shows both line numbers (unified).
func (d *DiffView) paintLine(p *Painter, h, li int, x0, w, y float64, both bool) {
	t := p.Theme
	lh, cw := d.lineH(), d.cellW()
	if li < 0 {
		p.Fill(gfx.Rect{X: x0, Y: y, W: w, H: lh}, Mix(t.Field, t.Window, 0.7))
		return
	}
	k := diffKey{h, li}
	l := d.lineWords(k)
	bg, wordBg, gut := diffColors(t, l.op)
	if l.wholeChange {
		bg = wordBg
	}
	if d.sel[k] {
		bg = Mix(bg, t.Selection, 0.75)
		gut = Mix(gut, t.Selection, 0.75)
	}
	gw := d.gutterW()
	p.Fill(gfx.Rect{X: x0, Y: y, W: gw, H: lh}, gut)
	p.Fill(gfx.Rect{X: x0 + gw, Y: y, W: max(0, w-gw), H: lh}, bg)
	// The current change: a bar at the gutter's start edge.
	if d.cur >= 0 && d.cur < len(d.changes) && l.op != diff.Equal && d.inChange(d.cur, k) {
		p.Fill(gfx.Rect{X: x0, Y: y, W: 3, H: lh}, t.Accent)
	}
	// Line numbers, right-aligned in their columns.
	nw := d.numW()
	num := func(n int, right float64) {
		if n <= 0 {
			return
		}
		s := strconv.Itoa(n)
		x := right - cw*0.5 - float64(len(s))*cw
		for j := 0; j < len(s); j++ {
			g := d.digit(s[j] - '0')
			p.DrawLayout(g, x+float64(j)*cw, y+(lh-g.Height)/2, t.TextMuted)
		}
	}
	if both {
		num(l.oldNo, x0+nw)
		num(l.newNo, x0+2*nw)
	} else if l.op == diff.Delete || (l.op == diff.Equal && x0 == 0) {
		num(l.oldNo, x0+nw)
	} else {
		num(l.newNo, x0+nw)
	}
	sign := ""
	switch l.op {
	case diff.Delete:
		sign = "-"
	case diff.Insert:
		sign = "+"
	}
	if sign != "" {
		sl := d.face().Layout(sign, text.Options{Align: text.AlignLeft})
		p.DrawLayout(sl, x0+gw-1.5*cw, y+(lh-sl.Height)/2, t.TextMuted)
	}
	// Text, clipped to the pane right of the gutter.
	cr := d.lineRow(k)
	ox := x0 + d.textLeft() - d.s.off.X
	p.Save()
	p.Clip(gfx.Rect{X: x0 + gw, Y: y, W: max(0, w-gw), H: lh})
	for _, wd := range l.words {
		for _, s := range cr.spans(cr.toDisp(wd[0]), cr.toDisp(wd[1])) {
			p.Fill(gfx.Rect{X: ox + s.lo, Y: y, W: s.hi - s.lo, H: lh}, wordBg)
		}
	}
	ty := y + (lh-cr.height())/2
	if cr.rich != nil {
		p.Text.DrawRich(p.Canvas, cr.rich, ox, ty, t.Text)
		if len(cr.marks) > 0 {
			pl := &paraLayout{paras: []paraBox{{paraEntry: paraEntry{lay: cr.lay, rich: cr.rich, marks: cr.marks}}}}
			pl.drawWavy(p, ox, ty, 0)
		}
	} else {
		p.DrawLayout(cr.lay, ox, ty, t.Text)
	}
	p.Restore()
}

// inChange reports whether line k is in change c.
func (d *DiffView) inChange(c int, k diffKey) bool {
	ch := d.changes[c]
	r := d.rows[ch.first]
	if r.hunk != k.h {
		return false
	}
	for i := ch.first; i <= ch.last; i++ {
		if r := d.rows[i]; r.a == k.i || r.b == k.i {
			return true
		}
	}
	return false
}

// buttons returns the rectangles of the HunkActions buttons on header
// row i, from the start edge, in the view's coordinates.
func (d *DiffView) buttons(i int) []gfx.Rect {
	if len(d.HunkActions) == 0 {
		return nil
	}
	t := d.Theme()
	f := t.Font(TypeSmall)
	lh := d.lineH()
	y := d.rowY(i)
	bh := max(lh-4, 1)
	padX := t.Padding * 0.75
	x := d.rect.W - barWide - 2*barGap
	out := make([]gfx.Rect, len(d.HunkActions))
	for k := len(d.HunkActions) - 1; k >= 0; k-- {
		w := math.Ceil(f.Advance(d.HunkActions[k].Label) + 2*padX)
		x -= w
		out[k] = gfx.Rect{X: x, Y: y + (lh-bh)/2, W: w, H: bh}
		x -= 4
	}
	return out
}

// paintMap marks the changes on the vertical scroll bar's track.
func (d *DiffView) paintMap(p *Painter) {
	track, _, ok := d.s.thumb(1)
	if !ok || len(d.changes) == 0 {
		return
	}
	t := p.Theme
	lh, pad := d.lineH(), d.pad()
	ch := d.s.content.H
	x := d.rect.W - barThin - barGap
	for _, c := range d.changes {
		var del, ins bool
		for i := c.first; i <= c.last; i++ {
			r := d.rows[i]
			for _, x := range [2]int{r.a, r.b} {
				if x >= 0 {
					switch d.hunks[r.hunk].lines[x].op {
					case diff.Delete:
						del = true
					case diff.Insert:
						ins = true
					}
				}
			}
		}
		col := t.Accent
		switch {
		case del && !ins:
			col = t.Danger
		case ins && !del:
			col = t.Success
		}
		y0 := track.Y + (pad+float64(c.first)*lh)/ch*track.H
		h := max(3, float64(c.last-c.first+1)*lh/ch*track.H)
		p.Fill(gfx.Rect{X: x, Y: y0, W: barThin, H: h}, col.WithAlpha(170))
	}
}

// trimCache keeps the layout cache to about the rows in view.
func (d *DiffView) trimCache() {
	if d.Theme() == nil || len(d.rows) == 0 {
		return
	}
	first, last := d.rowAtY(0), d.rowAtY(d.rect.H)
	n := last - first + 1
	if len(d.cache) <= 8*n+128 {
		return
	}
	keep := map[diffKey]*codeRow{}
	for i := max(0, first-n); i <= min(len(d.rows)-1, last+n); i++ {
		r := d.rows[i]
		for _, x := range [2]int{r.a, r.b} {
			if k := (diffKey{r.hunk, x}); x >= 0 && d.cache[k] != nil {
				keep[k] = d.cache[k]
			}
		}
	}
	d.cache = keep
}

// styleLater styles lines between frames until the lines in view are
// styled, for LazyStylers.
func (d *DiffView) styleLater() {
	r := d.root
	if r == nil || d.idleStop != nil && d.idleOn == r {
		return // a step on a window since closed never runs
	}
	d.idleOn = r
	var step func()
	step = func() {
		d.idleStop = nil
		if d.root != r {
			return
		}
		need := d.lastShownLines()
		more := false
		for k, sty := range [2]TextStyler{d.oldSty, d.newSty} {
			ls, ok := sty.(LazyStyler)
			if !ok || ls.StyledLines()+lazyLookahead > need[k] {
				continue
			}
			if !ls.Advance(lazyIdleStep) {
				more = more || ls.StyledLines()+lazyLookahead <= need[k]
			}
		}
		if !more {
			d.Invalidate() // the plain lines in view get their styles
			return
		}
		d.idleStop = r.After(time.Millisecond, step)
	}
	d.idleStop = r.After(time.Millisecond, step)
}

// lastShownLines returns the highest old and new line index (0-based)
// in view.
func (d *DiffView) lastShownLines() [2]int {
	var out [2]int
	if d.Theme() == nil || len(d.rows) == 0 {
		return out
	}
	for i := d.rowAtY(0); i <= d.rowAtY(d.rect.H); i++ {
		r := d.rows[i]
		for _, x := range [2]int{r.a, r.b} {
			if x >= 0 {
				l := d.hunks[r.hunk].lines[x]
				out[0] = max(out[0], l.oldIdx)
				out[1] = max(out[1], l.newIdx)
			}
		}
	}
	return out
}

// --- input ---

// hit returns the row and line under p (view coordinates): the line is
// the one on the side clicked, with i < 0 for none.
func (d *DiffView) hit(p gfx.Point) (row int, k diffKey) {
	k = diffKey{-1, -1}
	if len(d.rows) == 0 || d.Theme() == nil {
		return -1, k
	}
	y := p.Y + d.s.off.Y - d.pad()
	if y < 0 || y >= float64(len(d.rows))*d.lineH() {
		return -1, k
	}
	row = d.rowAtY(p.Y)
	r := d.rows[row]
	if r.header {
		return row, k
	}
	x := r.a
	if d.side && p.X >= d.paneW() {
		x = r.b
	}
	if x >= 0 {
		k = diffKey{r.hunk, x}
	}
	return row, k
}

// Event handles scrolling, clicks and keys (Widget).
func (d *DiffView) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		if d.s.event(e) {
			return true
		}
		if e.Kind == PointerScroll {
			return false
		}
		return d.pointer(e)
	case *KeyEvent:
		return d.key(e)
	}
	return false
}

func (d *DiffView) pointer(e *PointerEvent) bool {
	row, k := d.hit(e.Pos)
	switch e.Kind {
	case PointerMove:
		hv := [2]int{-1, -1}
		if row >= 0 && d.rows[row].header {
			for b, r := range d.buttons(row) {
				if contains(r, e.Pos) {
					hv = [2]int{row, b}
				}
			}
		}
		if hv != d.btnHover {
			d.btnHover = hv
			d.Invalidate()
		}
		return d.btnPress[0] >= 0
	case PointerLeave:
		if d.btnHover[0] >= 0 {
			d.btnHover = [2]int{-1, -1}
			d.Invalidate()
		}
	case PointerDown:
		if row < 0 {
			d.menuHunk = -1
			if e.Button == window.ButtonLeft && len(d.sel) > 0 {
				d.ClearSelection()
				d.selected()
			}
			return e.Button == window.ButtonLeft
		}
		// Only a right press names the hunk the context menu is for;
		// any other press leaves the menu to the current change.
		d.menuHunk = -1
		if e.Button == window.ButtonRight {
			d.menuHunk = d.rows[row].hunk
		}
		if d.rows[row].header {
			if e.Button == window.ButtonLeft {
				for b, r := range d.buttons(row) {
					if contains(r, e.Pos) {
						d.btnPress = [2]int{row, b}
						d.Invalidate()
					}
				}
			}
			return e.Button == window.ButtonLeft
		}
		switch e.Button {
		case window.ButtonRight:
			if d.changed(k) && !d.sel[k] {
				d.pick(k, 0)
			}
			return false // the context menu opens
		case window.ButtonLeft:
			d.pick(k, e.Mods)
			return true
		}
	case PointerUp, PointerCancel:
		if b := d.btnPress; b[0] >= 0 {
			d.btnPress = [2]int{-1, -1}
			d.Invalidate()
			if e.Kind == PointerUp && b[0] < len(d.rows) && b[1] < len(d.HunkActions) {
				if bs := d.buttons(b[0]); b[1] < len(bs) && contains(bs[b[1]], e.Pos) {
					if run := d.HunkActions[b[1]].Run; run != nil {
						run(d.hunkLines(d.rows[b[0]].hunk))
					}
				}
			}
			return true
		}
	}
	return false
}

// pick changes the selection for a click on line k with mods, and calls
// OnSelect when it changed.
func (d *DiffView) pick(k diffKey, mods window.Mods) {
	before := sortedDiffKeys(d.sel)
	switch {
	case !d.changed(k):
		clear(d.sel)
		d.hasAnc = false
	case mods.Has(window.ModShift) && d.hasAnc:
		clear(d.sel)
		for _, l := range d.between(d.anchor, k) {
			d.sel[l] = true
		}
	case mods.Has(window.ModPrimary):
		if d.sel[k] {
			delete(d.sel, k)
		} else {
			d.sel[k] = true
		}
		d.anchor, d.hasAnc = k, true
	default:
		clear(d.sel)
		d.sel[k] = true
		d.anchor, d.hasAnc = k, true
	}
	d.Invalidate()
	if !slices.Equal(before, sortedDiffKeys(d.sel)) {
		d.accessChanged()
		d.selected()
	}
}

func (d *DiffView) selected() {
	if d.OnSelect != nil {
		d.OnSelect()
	}
}

// sortedDiffKeys returns the keys of m in order.
func sortedDiffKeys(m map[diffKey]bool) []diffKey {
	out := make([]diffKey, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b diffKey) int {
		if a.h != b.h {
			return a.h - b.h
		}
		return a.i - b.i
	})
	return out
}

// between returns the changed lines from a to b, both included, in
// line order across hunks.
func (d *DiffView) between(a, b diffKey) []diffKey {
	if b.h < a.h || (b.h == a.h && b.i < a.i) {
		a, b = b, a
	}
	var out []diffKey
	for h := a.h; h <= b.h; h++ {
		lo, hi := 0, len(d.hunks[h].lines)-1
		if h == a.h {
			lo = a.i
		}
		if h == b.h {
			hi = b.i
		}
		for i := lo; i <= hi; i++ {
			if d.hunks[h].lines[i].op != diff.Equal {
				out = append(out, diffKey{h, i})
			}
		}
	}
	return out
}

func (d *DiffView) key(e *KeyEvent) bool {
	if !e.Pressed {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case (e.Key == window.KeyDown && m == window.ModAlt) || (e.Key == window.KeyF7 && m == 0):
		d.NextChange()
		return true
	case (e.Key == window.KeyUp && m == window.ModAlt) || (e.Key == window.KeyF7 && m == window.ModShift):
		d.PrevChange()
		return true
	case e.Key == window.KeyC && m == window.ModPrimary && len(d.sel) > 0:
		d.Copy()
		return true
	case e.Key == window.KeyEscape && m == 0 && len(d.sel) > 0:
		d.ClearSelection()
		d.selected()
		return true
	}
	return d.s.keyScroll(e, true)
}

// --- accessibility ---

// Access describes the DiffView to assistive technology as a list of
// the rows in view (Accessible): each line is an item named by its text
// and described as added or removed, each hunk header an item named by
// the header.
func (d *DiffView) Access(c *AccessContext) {
	n := c.Node
	n.Role = a11y.RoleList
	n.States |= a11y.MultiSelect
	if d.Label == "" {
		n.Name = stringsOf(d).Differences
	}
	if d.Theme() == nil || d.rect.Empty() || len(d.rows) == 0 {
		return
	}
	n.Scroll = d.s.access(d.lineH())
	str := stringsOf(d)
	pw := d.paneW()
	lh := d.lineH()
	for i := d.rowAtY(0); i <= d.rowAtY(d.rect.H); i++ {
		r := d.rows[i]
		y := d.rowY(i)
		if r.header {
			v := c.Virtual(d.accessKey(r.hunk, -1), gfx.Rect{Y: y, W: d.rect.W, H: lh})
			v.Role = a11y.RoleListItem
			v.Name = d.hunks[r.hunk].header
			continue
		}
		sides := [2]int{r.a, r.b}
		if !d.side {
			sides[1] = -1
		}
		for s, x := range sides {
			if x < 0 || (s == 1 && r.b == r.a) {
				continue
			}
			b := gfx.Rect{Y: y, W: pw, H: lh}
			if d.side && s == 1 {
				b.X, b.W = pw, d.rect.W-pw
			}
			if d.side && r.a == r.b {
				b.W = d.rect.W // an unchanged line, on both sides
			}
			l := d.hunks[r.hunk].lines[x]
			v := c.Virtual(d.accessKey(r.hunk, x), b)
			v.Role = a11y.RoleListItem
			v.Name = l.shown
			switch l.op {
			case diff.Delete:
				v.Description = str.LineRemoved
			case diff.Insert:
				v.Description = str.LineAdded
			}
			if l.op != diff.Equal {
				v.States |= a11y.Selectable
				v.Actions = []a11y.Action{a11y.Click}
				if d.sel[diffKey{r.hunk, x}] {
					v.States |= a11y.Selected
				}
			}
		}
	}
}

// accessKey returns the virtual node key of line i of hunk h, or of
// its header for i = -1: the lines and headers counted in order.
func (d *DiffView) accessKey(h, i int) int { return d.base[h] + 1 + i }

// accessLine returns the line of a virtual node key.
func (d *DiffView) accessLine(key int) diffKey {
	h, _ := slices.BinarySearch(d.base, key+1)
	h--
	if h < 0 {
		return diffKey{-1, -1}
	}
	return diffKey{h, key - d.base[h] - 1}
}

// AccessRequest carries out an assistive technology request on a
// changed line (AccessActor): Click adds it to the selection or takes
// it out, as Ctrl+click does; Focus adds it, leaving it selected.
func (d *DiffView) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || d.Disabled() {
		return false
	}
	k := d.accessLine(key)
	if r.Kind == a11y.DoAction && (r.Action == a11y.Click || r.Action == a11y.Focus) && d.changed(k) {
		if r.Action == a11y.Click || !d.sel[k] {
			d.pick(k, window.ModPrimary)
		}
		return true
	}
	return false
}
